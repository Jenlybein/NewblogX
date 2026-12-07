package app_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"

	"myblogx/internal/apperr"
	"myblogx/internal/filter/app"
	"myblogx/internal/filter/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/contentfilter"
	"myblogx/internal/testkit/proptest"
)

var allSurfaces = []domain.Surface{
	domain.SurfaceArticle,
	domain.SurfaceComment,
	domain.SurfaceNickname,
	domain.SurfaceUsername,
	domain.SurfaceAbstract,
	domain.SurfaceChat,
	domain.SurfaceCollection,
}

type propDisposer struct {
	articles    []ctype.ID
	comments    []ctype.ID
	collections []ctype.ID
	resets      []struct {
		userID   ctype.ID
		nickname string
	}
}

func (d *propDisposer) DeleteArticle(_ context.Context, _, id ctype.ID) error {
	d.articles = append(d.articles, id)
	return nil
}

func (d *propDisposer) DeleteComment(_ context.Context, _, id ctype.ID) error {
	d.comments = append(d.comments, id)
	return nil
}

func (d *propDisposer) DeleteCollection(_ context.Context, _, id ctype.ID) error {
	d.collections = append(d.collections, id)
	return nil
}

func (d *propDisposer) ResetProfile(_ context.Context, _, userID ctype.ID, nickname string) error {
	d.resets = append(d.resets, struct {
		userID   ctype.ID
		nickname string
	}{userID: userID, nickname: nickname})
	return nil
}

// TestFilterServiceSurfaceAndMaskedTierProperty verifies BUG-050 and BUG-051:
//   - All 7 surfaces (including nickname and username) parse validly and report BlockTierMasked /
//     WatchTierMasked strictly from actually masked (non-whitelisted) hits.
//   - Audit records are always written for any raw hit (even whitelisted or block-tier rejected).
//   - Handle(ActionDelete) dispatches username/nickname/abstract to ResetProfile with zero-padded
//     ProblemNickname(uid), rejects chat surface, and is idempotent on replay.
func TestFilterServiceSurfaceAndMaskedTierProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		surface := rapid.SampledFrom(allSurfaces).Draw(rt, "surface")
		if parsed, ok := domain.ParseSurface(string(surface)); !ok || parsed != surface {
			rt.Fatalf("ParseSurface(%q) = (%q, %v)", surface, parsed, ok)
		}

		hasBlock := rapid.Bool().Draw(rt, "hasBlock")
		hasBlockSafe := rapid.Bool().Draw(rt, "hasBlockSafe")
		hasWatch := rapid.Bool().Draw(rt, "hasWatch")
		hasWatchSafe := rapid.Bool().Draw(rt, "hasWatchSafe")
		userRaw := rapid.Uint64Range(1, 1<<40).Draw(rt, "userRaw")
		contentRaw := rapid.Uint64Range(1, 1<<40).Draw(rt, "contentRaw")
		userID := ctype.NewID(userRaw)
		contentID := ctype.NewID(contentRaw)

		var parts []string
		parts = append(parts, "前缀")
		if hasBlock {
			parts = append(parts, "冰毒")
		}
		if hasBlockSafe {
			parts = append(parts, "冰毒科普")
		}
		if hasWatch {
			parts = append(parts, "加微信")
		}
		if hasWatchSafe {
			parts = append(parts, "勿加微信防骗")
		}
		text := strings.Join(parts, " ")

		engine, err := contentfilter.NewEngine(
			[]contentfilter.Word{
				{Word: "冰毒", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryDrugs},
				{Word: "加微信", Tier: contentfilter.TierWatch, Category: contentfilter.CategoryFraud},
			},
			[]string{"冰毒科普", "勿加微信防骗"},
		)
		if err != nil {
			rt.Fatalf("NewEngine failed: %v", err)
		}

		repo := &handleRepo{updated: true}
		disposer := &propDisposer{}
		svc := app.New(engine, repo, &fakeLogger{}).WithDisposer(disposer)

		out, err := svc.Filter(context.Background(), app.FilterInput{
			Surface:   surface,
			UserID:    userID,
			ContentID: contentID,
			Text:      text,
		})
		if err != nil {
			rt.Fatalf("Filter returned unexpected error: %v", err)
		}
		if utf8.RuneCountInString(out.Masked) != utf8.RuneCountInString(text) {
			rt.Fatalf("masked rune length mismatch")
		}
		if out.BlockTierMasked != hasBlock {
			rt.Fatalf("BlockTierMasked: want=%v got=%v text=%q", hasBlock, out.BlockTierMasked, text)
		}
		if out.WatchTierMasked != hasWatch {
			rt.Fatalf("WatchTierMasked: want=%v got=%v text=%q", hasWatch, out.WatchTierMasked, text)
		}

		wantAnyHit := hasBlock || hasBlockSafe || hasWatch || hasWatchSafe
		if (len(repo.created) == 1) != wantAnyHit {
			rt.Fatalf("audit created=%d wantAnyHit=%v text=%q", len(repo.created), wantAnyHit, text)
		}
		if !wantAnyHit {
			return
		}
		if repo.created[0].Surface != surface || repo.created[0].Status != domain.StatusPending {
			rt.Fatalf("unexpected hit metadata: %+v", repo.created[0])
		}

		// Exercise Handle(ActionDelete) surface dispatch and idempotency.
		hitID := ctype.NewID(rapid.Uint64Range(1, 1<<30).Draw(rt, "hitRaw"))
		stored := repo.created[0]
		stored.ID = hitID
		repo.row = stored
		repo.found = true

		actorID := ctype.NewID(99)
		res, handleErr := svc.Handle(context.Background(), app.HandleInput{
			ID:        hitID,
			Action:    domain.ActionDelete,
			HandlerID: actorID,
			Note:      "  audit  ",
		})
		if surface == domain.SurfaceChat {
			if !apperr.IsCode(handleErr, apperr.CodeFilterSurfaceNoContent) {
				rt.Fatalf("chat delete expected CodeFilterSurfaceNoContent, got %v", handleErr)
			}
			return
		}
		if handleErr != nil {
			rt.Fatalf("Handle(delete, %s) failed: %v", surface, handleErr)
		}
		if res.AlreadyHandled || res.Hit.Status != domain.StatusDeleted {
			rt.Fatalf("unexpected Handle result: %+v", res)
		}

		switch surface {
		case domain.SurfaceArticle:
			if len(disposer.articles) != 1 || disposer.articles[0] != contentID {
				rt.Fatalf("expected DeleteArticle(%s), got %v", contentID, disposer.articles)
			}
		case domain.SurfaceComment:
			if len(disposer.comments) != 1 || disposer.comments[0] != contentID {
				rt.Fatalf("expected DeleteComment(%s), got %v", contentID, disposer.comments)
			}
		case domain.SurfaceCollection:
			if len(disposer.collections) != 1 || disposer.collections[0] != contentID {
				rt.Fatalf("expected DeleteCollection(%s), got %v", contentID, disposer.collections)
			}
		case domain.SurfaceNickname, domain.SurfaceUsername, domain.SurfaceAbstract:
			wantNick := fmt.Sprintf("%s%04d", domain.ProblemNicknamePrefix, userID.Uint64()%10000)
			if len(disposer.resets) != 1 || disposer.resets[0].userID != userID || disposer.resets[0].nickname != wantNick {
				rt.Fatalf("expected ResetProfile(%s, %q), got %+v", userID, wantNick, disposer.resets)
			}
		}

		// Replay must be idempotent without calling disposer again.
		before := len(disposer.articles) + len(disposer.comments) + len(disposer.collections) + len(disposer.resets)
		replay, replayErr := svc.Handle(context.Background(), app.HandleInput{
			ID:        hitID,
			Action:    domain.ActionIgnore,
			HandlerID: actorID,
		})
		if replayErr != nil || !replay.AlreadyHandled || replay.Hit.Status != domain.StatusDeleted {
			rt.Fatalf("expected idempotent replay keeping StatusDeleted, got res=%+v err=%v", replay, replayErr)
		}
		after := len(disposer.articles) + len(disposer.comments) + len(disposer.collections) + len(disposer.resets)
		if after != before {
			rt.Fatalf("disposer called again on idempotent replay: %d -> %d", before, after)
		}
	})
}
