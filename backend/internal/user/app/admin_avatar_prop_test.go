package app_test

import (
	"context"
	"errors"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
	"myblogx/internal/user/app"
	"myblogx/internal/user/apptest"
	"myblogx/internal/user/domain"
)

type spyAvatarEnricher struct {
	urls  map[ctype.ID]string
	calls []ctype.ID
	err   error
}

func (s *spyAvatarEnricher) AvatarIDByURL(_ context.Context, _ string) (ctype.ID, bool, error) {
	return "", false, nil
}

func (s *spyAvatarEnricher) AvatarURLByID(_ context.Context, id ctype.ID) (string, error) {
	s.calls = append(s.calls, id)
	if s.err != nil {
		return "", s.err
	}
	return s.urls[id], nil
}

func (s *spyAvatarEnricher) TagTitles(_ context.Context, _ []ctype.ID) (map[ctype.ID]string, error) {
	return map[ctype.ID]string{}, nil
}

// TestAdminUpdateAvatarSemanticsProperty verifies BUG-101:
// AdminUpdate distinguishes three avatar states across arbitrary initial avatars and IDs:
//   - nil AvatarImageID: preserves existing avatar and never queries image resolver
//   - empty/zero AvatarImageID (""): explicitly clears avatar to "" without querying id=0
//   - non-zero AvatarImageID: resolves URL via enricher (propagating lookup errors without mutating user)
func TestAdminUpdateAvatarSemanticsProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		r := apptest.NewRepos(baseTime)
		initAvatar := rapid.SampledFrom([]string{"", "/a.png", "https://cdn.example.com/u/1.webp"}).Draw(rt, "initAvatar")
		r.Users().Seed(domain.User{
			ID:       aliceID,
			Username: "alice",
			Nickname: "爱丽丝",
			Avatar:   initAvatar,
			Status:   domain.StatusActive,
			Role:     domain.RoleUser,
		})

		targetID := ctype.NewID(rapid.Uint64Range(1, (1<<54)+999).Draw(rt, "imgNum"))
		resolvedURL := rapid.SampledFrom([]string{"/new.png", "https://cdn.example.com/new.jpg"}).Draw(rt, "resolvedURL")
		spy := &spyAvatarEnricher{urls: map[ctype.ID]string{targetID: resolvedURL}}

		mode := rapid.IntRange(0, 3).Draw(rt, "mode") // 0=nil, 1=empty(""), 2=validID, 3=lookupErr
		var patch app.AdminPatchInput
		switch mode {
		case 0:
			// leave AvatarImageID nil
		case 1:
			empty := ctype.ID("")
			patch.AvatarImageID = &empty
		case 2:
			patch.AvatarImageID = &targetID
		case 3:
			patch.AvatarImageID = &targetID
			spy.err = errors.New("image lookup failed")
		}

		svc := app.New(
			r.Users(),
			r.Settings(),
			r.Stats(),
			r.Snapshots(),
			spy,
			r.Clock(),
			apptest.Hasher{Prefix: "h:"},
			nil,
		)
		err := svc.AdminUpdate(testCtx(), admin, aliceID, patch)
		got := mustUser(t, r, aliceID).Avatar

		switch mode {
		case 0:
			if err != nil {
				rt.Fatalf("nil avatar patch failed: %v", err)
			}
			if got != initAvatar || len(spy.calls) != 0 {
				rt.Fatalf("nil patch altered avatar or queried enricher: got=%q want=%q calls=%v", got, initAvatar, spy.calls)
			}
		case 1:
			if err != nil {
				rt.Fatalf("empty avatar patch failed: %v", err)
			}
			if got != "" {
				rt.Fatalf("empty avatar patch must clear avatar, got=%q", got)
			}
			if len(spy.calls) != 0 {
				rt.Fatalf("empty avatar patch must NOT query AvatarURLByID(0), calls=%v", spy.calls)
			}
		case 2:
			if err != nil {
				rt.Fatalf("valid avatar patch failed: %v", err)
			}
			if got != resolvedURL || len(spy.calls) != 1 || spy.calls[0] != targetID {
				rt.Fatalf("valid patch mismatch: got=%q want=%q calls=%v", got, resolvedURL, spy.calls)
			}
		case 3:
			if err == nil {
				rt.Fatalf("expected enricher error to propagate")
			}
			if got != initAvatar {
				rt.Fatalf("failed enricher lookup must not mutate avatar: got=%q want=%q", got, initAvatar)
			}
		}
	})
}
