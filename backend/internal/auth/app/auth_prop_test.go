package app_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	"myblogx/internal/apperr"
	"myblogx/internal/auth/app"
	"myblogx/internal/auth/apptest"
	"myblogx/internal/auth/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
)

// TestAdminScopeLoginIsolationProperty verifies BUG-102:
// across arbitrary account roles, Login with RequireAdmin=true succeeds iff
// role == 1 (admin); rejected non-admin attempts return CodeAuthAdminRequired
// and leave zero orphan sessions, while RequireAdmin=false accepts any active role.
func TestAdminScopeLoginIsolationProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		role := rapid.OneOf(
			rapid.Just[int8](1),
			rapid.Just[int8](2),
			rapid.Just[int8](3),
			rapid.Int8Range(0, 10),
		).Draw(rt, "role")
		requireAdmin := rapid.Bool().Draw(rt, "requireAdmin")

		r := apptest.NewRepos(baseTime)
		r.Credentials().Seed(app.Account{
			ID:           ctype.NewID(1001),
			Username:     "user",
			Role:         role,
			TokenVersion: 1,
		}, "pw-secret")

		res, err := r.Service().Login(context.Background(), app.LoginInput{
			Account:      "user",
			Password:     "pw-secret",
			Meta:         meta(),
			RequireAdmin: requireAdmin,
		})

		if requireAdmin && role != 1 {
			if !apperr.IsCode(err, apperr.CodeAuthAdminRequired) {
				rt.Fatalf("role=%d requireAdmin=true expected CodeAuthAdminRequired, got %v", role, err)
			}
			if r.Sessions().Count() != 0 {
				rt.Fatalf("rejected admin login created %d orphan session(s)", r.Sessions().Count())
			}
			return
		}
		if err != nil {
			rt.Fatalf("role=%d requireAdmin=%v unexpected error: %v", role, requireAdmin, err)
		}
		if res.Account.Role != role || res.Tokens.Access == "" || r.Sessions().Count() != 1 {
			rt.Fatalf("unexpected login result for role=%d: %+v sessions=%d", role, res, r.Sessions().Count())
		}
	})
}

// TestRefreshTokenVersionSyncProperty verifies BUG-104:
// after any sequence of token_version bumps (even when FindAccount returns a
// stale replica version), Refresh issues an access token matching the account's
// current token_version that immediately passes Authenticate, and rotates the
// refresh token so the old refresh token is rejected.
func TestRefreshTokenVersionSyncProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		initVer := rapid.Uint32Range(1, 50).Draw(rt, "initVer")
		bump := rapid.Uint32Range(0, 50).Draw(rt, "bump")
		curVer := initVer + bump
		useStale := rapid.Bool().Draw(rt, "useStale")

		r := apptest.NewRepos(baseTime)
		r.Credentials().Seed(app.Account{
			ID:           aliceID,
			Username:     "alice",
			Role:         2,
			TokenVersion: initVer,
		}, alicePw)

		first, err := r.Service().Login(context.Background(), app.LoginInput{
			Account: "alice", Password: alicePw, Meta: meta(),
		})
		if err != nil {
			rt.Fatalf("initial login failed: %v", err)
		}

		// Simulate password change / version bump on primary.
		r.Credentials().Seed(app.Account{
			ID:           aliceID,
			Username:     "alice",
			Role:         2,
			TokenVersion: curVer,
		}, alicePw)
		if useStale && curVer > 1 {
			staleVer := rapid.Uint32Range(1, curVer).Draw(rt, "staleVer")
			r.Credentials().StaleFindAccount(aliceID, staleVer)
		}

		second, err := r.Service().Refresh(context.Background(), first.Tokens.Refresh, meta())
		if err != nil {
			rt.Fatalf("refresh failed (init=%d cur=%d stale=%v): %v", initVer, curVer, useStale, err)
		}
		if second.Tokens.Refresh == first.Tokens.Refresh {
			rt.Fatal("refresh token was not rotated")
		}
		if gotVer := tokenVersionOf(t, r, second.Tokens.Access); gotVer != curVer {
			rt.Fatalf("refreshed access token version=%d want=%d (init=%d stale=%v)", gotVer, curVer, initVer, useStale)
		}
		if _, err := r.Service().Authenticate(context.Background(), second.Tokens.Access); err != nil {
			rt.Fatalf("refreshed access token failed immediate Authenticate: %v", err)
		}
		if _, err := r.Service().Refresh(context.Background(), first.Tokens.Refresh, meta()); err == nil {
			rt.Fatal("old refresh token stayed usable after rotation")
		}
	})
}

// TestDeviceSessionReloginStateMachineProperty verifies BUG-105 via a rapid
// state machine: repeated logins across named devices and blank UAs guarantee
// at most one live session per recognizable device (older same-device refresh
// tokens are revoked), without revoking other devices or blank-UA sessions.
func TestDeviceSessionReloginStateMachineProperty(t *testing.T) {
	namedUAs := []string{
		testUAChromeWindows,
		testUAFirefoxLinux,
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15",
	}

	proptest.Check(t, func(rt *rapid.T) {
		r := setup(t)
		ctx := context.Background()

		activeByDevice := make(map[string]string) // ua -> current refresh token
		var revokedTokens []string
		var blankTokens []string

		steps := rapid.IntRange(1, 15).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			r.Clock().Advance(time.Minute)
			op := rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("op_%d", i))
			switch op {
			case 0, 1: // login on named device
				ua := rapid.SampledFrom(namedUAs).Draw(rt, fmt.Sprintf("ua_%d", i))
				res, err := r.Service().Login(ctx, app.LoginInput{
					Account: "alice", Password: alicePw,
					Meta: domain.Meta{IP: fmt.Sprintf("10.0.0.%d", i+1), UA: ua},
				})
				if err != nil {
					rt.Fatalf("step %d login failed: %v", i, err)
				}
				if oldTok, ok := activeByDevice[ua]; ok {
					revokedTokens = append(revokedTokens, oldTok)
				}
				activeByDevice[ua] = res.Tokens.Refresh
			case 2: // login with blank UA (must NOT auto-revoke other blank sessions)
				res, err := r.Service().Login(ctx, app.LoginInput{
					Account: "alice", Password: alicePw,
					Meta: domain.Meta{IP: fmt.Sprintf("10.1.0.%d", i+1), UA: ""},
				})
				if err != nil {
					rt.Fatalf("step %d blank UA login failed: %v", i, err)
				}
				blankTokens = append(blankTokens, res.Tokens.Refresh)
			case 3: // refresh one active named device if present
				for ua, tok := range activeByDevice {
					ref, err := r.Service().Refresh(ctx, tok, domain.Meta{UA: ua})
					if err != nil {
						rt.Fatalf("step %d active device refresh failed: %v", i, err)
					}
					revokedTokens = append(revokedTokens, tok)
					activeByDevice[ua] = ref.Tokens.Refresh
					break
				}
			}
		}

		// Every superseded token must fail Refresh.
		for idx, tok := range revokedTokens {
			if _, err := r.Service().Refresh(ctx, tok, domain.Meta{}); err == nil {
				rt.Fatalf("revoked token[%d] unexpectedly succeeded Refresh", idx)
			}
		}
		// Every active named device and blank-UA session must still succeed Refresh.
		for ua, tok := range activeByDevice {
			if _, err := r.Service().Refresh(ctx, tok, domain.Meta{UA: ua}); err != nil {
				rt.Fatalf("latest session for device %q was unexpectedly revoked: %v", ua, err)
			}
		}
		for idx, tok := range blankTokens {
			if _, err := r.Service().Refresh(ctx, tok, domain.Meta{}); err != nil {
				rt.Fatalf("blank-UA session[%d] was unexpectedly auto-revoked: %v", idx, err)
			}
		}
	})
}
