package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"pgregory.net/rapid"

	"myblogx/internal/apperr"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/notification/apptest"
	"myblogx/internal/notification/domain"
	"myblogx/internal/testkit/proptest"
)

// TestNotificationErrorProtocolConsistencyProperty verifies BUG-127 (error contract):
// regardless of which notification domain error code is returned or which HTTP
// handler branch surfaces it, the envelope protocol code, message (from apperr),
// and empty object payload {} are byte-for-byte identical.
func TestNotificationErrorProtocolConsistencyProperty(t *testing.T) {
	notifCodes := []apperr.Code{
		apperr.CodeNotifForbidden,
		apperr.CodeNotifAdminRequired,
		apperr.CodeNotifInvalidArgument,
		apperr.CodeNotifReadSelectionEmpty,
		apperr.CodeNotifDeleteSelectionEmpty,
		apperr.CodeNotifDeleteNotFound,
		apperr.CodeNotifNotFound,
		apperr.CodeNotifTitleDuplicated,
		apperr.CodeNotifExpireTooSoon,
		apperr.CodeNotifCreateFailed,
		apperr.CodeNotifUserMissing,
	}
	proptest.Check(t, func(rt *rapid.T) {
		code := rapid.SampledFrom(notifCodes).Draw(rt, "code")
		at := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)

		env := newNotificationEnv(at)
		injected := failingMessages{Messages: env.Messages, err: apperr.New(code)}
		eng := newNotificationEngine(t, newNotificationService(env, at, injected), enum.RoleUser)

		got, rawBody := callNotification(t, eng, http.MethodGet, "/api/sitemsg?t=1", "")
		if got.Msg != apperr.Message(code) {
			rt.Fatalf("code=%s msg=%q want=%q", code, got.Msg, apperr.Message(code))
		}
		if string(got.Data) != "{}" {
			rt.Fatalf("code=%s expected empty object data {}, got %s", code, got.Data)
		}

		// Cross-check CodeNotifUserMissing against the natural user-directory branch on /api/global_notif.
		if code == apperr.CodeNotifUserMissing {
			naturalEnv := newNotificationEnv(at)
			naturalEng := newNotificationEngine(t, newNotificationService(naturalEnv, at, naturalEnv.Messages), enum.RoleUser)
			_, naturalBody := callNotification(t, naturalEng, http.MethodGet, "/api/global_notif?type=1", "")
			if !bytes.Equal(rawBody, naturalBody) {
				rt.Fatalf("same domain error diverged across branches:\nsitemsg=%s\nglobal=%s", rawBody, naturalBody)
			}
		}
	})
}

// TestNotificationVisibilityBoundaryProperty verifies BUG-127 (global announcement
// visibility single source of truth): over arbitrary timestamps (including exact
// equality boundaries expire==now and userCreated==publish) and rule values
// (including unknown rule integers), GET /api/global_notif?type=1 matches the
// exact production SQL predicate.
func TestNotificationVisibilityBoundaryProperty(t *testing.T) {
	base := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	offsets := []time.Duration{
		-48 * time.Hour,
		-time.Hour,
		-time.Second,
		0,
		time.Second,
		time.Hour,
		48 * time.Hour,
	}
	rules := []domain.VisibleRule{
		domain.VisibleRule(0),
		domain.VisibleRegistered,
		domain.VisibleNew,
		domain.VisibleAll,
		domain.VisibleRule(4),
		domain.VisibleRule(99),
	}

	proptest.Check(t, func(rt *rapid.T) {
		userOffset := rapid.SampledFrom(offsets).Draw(rt, "userOffset")
		userCreatedAt := base.Add(userOffset)

		count := rapid.IntRange(0, 12).Draw(rt, "count")
		clockAt := new(time.Time)
		*clockAt = base
		env := apptest.NewEnv()
		env.Globals = apptest.NewGlobals(func() time.Time { return *clockAt })
		env.Users.Put(1, apptest.User{CreatedAt: userCreatedAt})

		want := make(map[string]bool)
		ctx := context.Background()
		for i := 0; i < count; i++ {
			created := base.Add(rapid.SampledFrom(offsets).Draw(rt, fmt.Sprintf("created_%d", i)))
			expire := base.Add(rapid.SampledFrom(offsets).Draw(rt, fmt.Sprintf("expire_%d", i)))
			rule := rapid.SampledFrom(rules).Draw(rt, fmt.Sprintf("rule_%d", i))
			title := fmt.Sprintf("ann-%d", i)

			*clockAt = created
			n := domain.GlobalNotif{
				VisibleRule: rule,
				ExpireAt:    expire,
				Title:       title,
				Content:     "body-" + title,
			}
			if err := env.Globals.Create(ctx, &n); err != nil {
				rt.Fatalf("seed announcement %s: %v", title, err)
			}

			// Independent specification matching production SQL WHERE clause in domain/visibility.go:
			// expire_time > now AND (
			//   rule == VisibleAll
			//   OR (rule == VisibleRegistered AND created_at >= userCreated AND expire_time >= userCreated)
			//   OR (rule == VisibleNew        AND created_at <  userCreated AND expire_time >= userCreated)
			// )
			unexpired := expire.After(base)
			var ruleMatches bool
			switch rule {
			case domain.VisibleAll:
				ruleMatches = true
			case domain.VisibleRegistered:
				ruleMatches = !created.Before(userCreatedAt) && !expire.Before(userCreatedAt)
			case domain.VisibleNew:
				ruleMatches = created.Before(userCreatedAt) && !expire.Before(userCreatedAt)
			}
			if unexpired && ruleMatches {
				want[title] = true
			}
		}
		*clockAt = base

		eng := newNotificationEngine(t, newNotificationService(env, base, env.Messages), enum.RoleUser)
		resp, _ := callNotification(t, eng, http.MethodGet, "/api/global_notif?type=1&limit=50", "")
		if resp.Code != 0 {
			rt.Fatalf("GET /api/global_notif failed: code=%d msg=%q", resp.Code, resp.Msg)
		}
		var data struct {
			List []struct {
				Title string `json:"title"`
			} `json:"list"`
		}
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			rt.Fatalf("decode list failed: %v", err)
		}
		got := make(map[string]bool, len(data.List))
		for _, item := range data.List {
			got[item.Title] = true
		}
		if len(got) != len(want) {
			rt.Fatalf("visibility count mismatch: got=%v want=%v (userCreated=%s)", got, want, userCreatedAt)
		}
		for title := range want {
			if !got[title] {
				rt.Fatalf("missing visible announcement %q: got=%v want=%v", title, got, want)
			}
		}
	})
}
