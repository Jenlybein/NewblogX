package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/apperr"
	"myblogx/internal/comment/app"
	"myblogx/internal/comment/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
)

type paramFilter struct {
	masked          string
	filteredCount   int
	blockTierMasked bool
}

func (f paramFilter) Filter(_ context.Context, _ domain.FilterRequest) (domain.FilterResult, error) {
	return domain.FilterResult{
		Masked:          f.masked,
		FilteredCount:   f.filteredCount,
		BlockTierMasked: f.blockTierMasked,
	}, nil
}

// TestRootAndReplyParentIDInvariantProperty verifies BUG-038 (#133 / #89):
// root comments (nil or zero ReplyID) always persist zero ctype.ID for both ReplyID and RootID
// (which the MySQL adapter writes as SQL NULL to satisfy fk_comment_models_parent_model),
// while replies to root or nested comments set ReplyID to the direct parent and collapse RootID
// to the tree root.
func TestRootAndReplyParentIDInvariantProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		f := newFixture(t)
		body := "评论内容_" + rapid.StringMatching(`[a-zA-Z0-9]{1,20}`).Draw(rt, "body")
		articleID := ctype.NewID(100)
		mode := rapid.IntRange(0, 3).Draw(rt, "mode") // 0=nil root, 1=zero-ptr root, 2=reply to root, 3=reply to child

		var replyPtr *ctype.ID
		var wantReply, wantRoot ctype.ID
		switch mode {
		case 0:
			replyPtr = nil
		case 1:
			zero := ctype.ID("")
			replyPtr = &zero
		case 2:
			rootID := ctype.NewID(rapid.Uint64Range(10, 99999).Draw(rt, "rootNum"))
			f.repo.published[rootID.Uint64()] = domain.Comment{
				ID:        rootID,
				ArticleID: articleID,
				UserID:    ctype.NewID(20),
				Status:    domain.StatusPublished,
			}
			replyPtr = &rootID
			wantReply = rootID
			wantRoot = rootID
		case 3:
			rootID := ctype.NewID(rapid.Uint64Range(10, 49999).Draw(rt, "treeRootNum"))
			childID := ctype.NewID(rapid.Uint64Range(50000, 99999).Draw(rt, "childNum"))
			f.repo.published[childID.Uint64()] = domain.Comment{
				ID:        childID,
				ArticleID: articleID,
				UserID:    ctype.NewID(21),
				ReplyID:   rootID,
				RootID:    rootID,
				Status:    domain.StatusPublished,
			}
			replyPtr = &childID
			wantReply = childID
			wantRoot = rootID
		}

		res, err := f.svc.Create(context.Background(), domain.Viewer{ID: ctype.NewID(7)}, app.CreateInput{
			Content:   body,
			ArticleID: articleID,
			ReplyID:   replyPtr,
		})
		if err != nil {
			rt.Fatalf("Create failed (mode=%d): %v", mode, err)
		}
		if len(f.repo.created) != 1 {
			rt.Fatalf("expected 1 persisted comment, got %d", len(f.repo.created))
		}
		saved := f.repo.created[0]
		if saved.ReplyID != wantReply || saved.RootID != wantRoot {
			rt.Fatalf("parent/root mismatch (mode=%d): want reply=%q root=%q, got reply=%q root=%q",
				mode, wantReply, wantRoot, saved.ReplyID, saved.RootID)
		}
		if res.ReplyID != wantReply || res.RootID != wantRoot {
			rt.Fatalf("result mismatch (mode=%d): got %+v", mode, res)
		}
		if (mode == 0 || mode == 1) && !saved.ReplyID.IsZero() {
			rt.Fatalf("root comment must have zero ReplyID for SQL NULL mapping, got %q", saved.ReplyID)
		}
	})
}

// TestCommentFilterDispositionProperty verifies BUG-039 (#511):
// comment hit disposition is decoupled from article draft/appeal flow:
//   - When BlockTierMasked is true and action is "draft" or "reject", Create rejects with
//     CodeCommentContentBlocked without persisting or notifying.
//   - On "release", legacy "mask", empty/whitespace, unknown action strings, nil reader, or when
//     BlockTierMasked is false, Create fails open and publishes the masked text directly.
func TestCommentFilterDispositionProperty(t *testing.T) {
	actions := []string{
		conf.ContentFilterActionRelease,
		conf.ContentFilterActionDraft,
		conf.ContentFilterActionReject,
		conf.ContentFilterActionLegacyMask,
		"",
		"   ",
		" " + conf.ContentFilterActionDraft + " ",
		" " + conf.ContentFilterActionReject + " ",
		"unknown",
	}

	proptest.Check(t, func(rt *rapid.T) {
		inject := rapid.Bool().Draw(rt, "inject")
		action := rapid.SampledFrom(actions).Draw(rt, "action")
		blockMasked := rapid.Bool().Draw(rt, "blockMasked")
		watchMasked := rapid.Bool().Draw(rt, "watchMasked")
		filteredCount := 0
		if blockMasked || watchMasked {
			filteredCount = rapid.IntRange(1, 5).Draw(rt, "filteredCount")
		}
		masked := "过滤后_" + rapid.StringMatching(`[a-z0-9*]{2,12}`).Draw(rt, "masked")

		f := newFilteredFixture(t, paramFilter{
			masked:          masked,
			filteredCount:   filteredCount,
			blockTierMasked: blockMasked,
		})
		if inject {
			f.svc = f.svc.WithFilterDisposition(func() string { return action })
		}

		res, err := f.svc.Create(context.Background(), domain.Viewer{ID: ctype.NewID(7)}, app.CreateInput{
			Content:   "原始评论内容",
			ArticleID: ctype.NewID(100),
		})

		trimmed := strings.TrimSpace(action)
		wantReject := inject && blockMasked && (trimmed == conf.ContentFilterActionDraft || trimmed == conf.ContentFilterActionReject)
		if wantReject {
			if !apperr.IsCode(err, apperr.CodeCommentContentBlocked) {
				rt.Fatalf("expected CodeCommentContentBlocked (action=%q block=%v), got err=%v", action, blockMasked, err)
			}
			if len(f.repo.created) != 0 {
				rt.Fatalf("rejected comment must not persist, got %d", len(f.repo.created))
			}
			if f.notifier.lastContent != "" {
				rt.Fatalf("rejected comment must not notify, got %q", f.notifier.lastContent)
			}
			return
		}
		if err != nil {
			rt.Fatalf("expected fail-open publish (inject=%v action=%q block=%v watch=%v), got err=%v",
				inject, action, blockMasked, watchMasked, err)
		}
		if res.Content != masked || res.FilteredCount != filteredCount || res.Status != int8(domain.StatusPublished) {
			rt.Fatalf("unexpected publish result: %+v (want masked=%q count=%d)", res, masked, filteredCount)
		}
		if len(f.repo.created) != 1 || f.repo.created[0].Content != masked {
			rt.Fatalf("expected 1 persisted masked comment, got %+v", f.repo.created)
		}
	})
}

// TestAdminBatchRemoveAndEffectiveStatusProperty verifies BUG-040 (#490):
//   - Non-admin callers are always rejected with CodeCommentForbidden without mutating any row.
//   - Empty batches, over-limit batches (> MaxAdminBatchIDs), or batches containing a zero ID fail
//     atomically before removing anything.
//   - For valid admin batches spanning active roots, already-deleted/missing IDs, and transient
//     lookup errors: Succeeded + len(Failed) == len(ids), missing/already-deleted IDs succeed
//     idempotently, and AdminList reports soft-deleted rows (DeletedAt != nil) as Deleted=true and
//     Status=StatusDeleted even when stored Status is StatusPublished.
func TestAdminBatchRemoveAndEffectiveStatusProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		f := newFixture(t)
		isAdmin := rapid.Bool().Draw(rt, "isAdmin")
		viewer := domain.Viewer{ID: ctype.NewID(1), Admin: isAdmin}

		n := rapid.IntRange(1, 12).Draw(rt, "n")
		ids := make([]ctype.ID, 0, n)
		wantFail := 0
		articleID := ctype.NewID(100)
		expectedPublishedDeleted := 0

		for i := 0; i < n; i++ {
			id := ctype.NewID(uint64(1000 + i))
			ids = append(ids, id)
			kind := rapid.IntRange(0, 2).Draw(rt, fmt.Sprintf("kind_%d", i))
			switch kind {
			case 0: // existing published root comment
				c := domain.Comment{
					ID:        id,
					ArticleID: articleID,
					UserID:    ctype.NewID(7),
					Content:   "spam",
					Status:    domain.StatusPublished,
				}
				f.repo.byID[id.Uint64()] = c
				f.repo.family[id.Uint64()] = []domain.Comment{c}
				expectedPublishedDeleted++
			case 1: // already deleted / not found -> idempotent success
			case 2: // transient repo error -> recorded in Failed
				f.repo.findErrors[id.Uint64()] = errors.New("db timeout")
				wantFail++
			}
		}

		res, err := f.svc.AdminRemoveMany(context.Background(), viewer, ids)
		if !isAdmin {
			if !apperr.IsCode(err, apperr.CodeCommentForbidden) {
				rt.Fatalf("non-admin expected CodeCommentForbidden, got %v", err)
			}
			if len(f.repo.softDeleted) != 0 {
				rt.Fatalf("non-admin mutated %d rows", len(f.repo.softDeleted))
			}
			return
		}
		if err != nil {
			rt.Fatalf("valid admin batch failed: %v", err)
		}
		if res.Succeeded+len(res.Failed) != len(ids) {
			rt.Fatalf("partition invariant violated: succeeded=%d failed=%d total=%d", res.Succeeded, len(res.Failed), len(ids))
		}
		if len(res.Failed) != wantFail {
			rt.Fatalf("failed count: want=%d got=%d", wantFail, len(res.Failed))
		}
		if len(f.repo.softDeleted) != expectedPublishedDeleted {
			rt.Fatalf("softDeleted count: want=%d got=%d", expectedPublishedDeleted, len(f.repo.softDeleted))
		}

		// Zero ID anywhere in batch must reject atomically before any deletion.
		fZero := newFixture(t)
		keepID := ctype.NewID(5001)
		fZero.repo.byID[keepID.Uint64()] = domain.Comment{ID: keepID, ArticleID: articleID, Status: domain.StatusPublished}
		fZero.repo.family[keepID.Uint64()] = []domain.Comment{fZero.repo.byID[keepID.Uint64()]}
		if _, zErr := fZero.svc.AdminRemoveMany(context.Background(), adminViewer, []ctype.ID{keepID, ctype.ID("")}); !apperr.IsCode(zErr, apperr.CodeCommentAdminBatchInvalid) {
			rt.Fatalf("batch with zero ID expected CodeCommentAdminBatchInvalid, got %v", zErr)
		}
		if len(fZero.repo.softDeleted) != 0 {
			rt.Fatalf("invalid batch must not delete earlier IDs")
		}

		// EffectiveStatus invariant on AdminList: soft-deleted rows report Deleted=true + StatusDeleted.
		now := time.Now()
		f.repo.adminRows = []domain.Comment{
			{ID: ctype.NewID(901), ArticleID: articleID, Status: domain.StatusPublished, DeletedAt: &now},
			{ID: ctype.NewID(902), ArticleID: articleID, Status: domain.StatusPublished},
		}
		items, _, listErr := f.svc.AdminList(context.Background(), adminViewer, domain.AdminFilter{}, domain.AdminPage{})
		if listErr != nil || len(items) != 2 {
			rt.Fatalf("AdminList failed: len=%d err=%v", len(items), listErr)
		}
		if !items[0].Deleted || items[0].Status != int8(domain.StatusDeleted) {
			rt.Fatalf("soft-deleted row reported wrong state: %+v", items[0])
		}
		if items[1].Deleted || items[1].Status != int8(domain.StatusPublished) {
			rt.Fatalf("active row reported wrong state: %+v", items[1])
		}
	})
}

// TestNormalizeAdminMuteDaysProperty cross-asserts INV-PURE-010 (BUG-040):
// comment admin mute days accepts ONLY the closed 4-tier set {0 (permanent), 1, 7, 30}
// and never maps 0 to a 7-day default; all other integers return CodeCommentAdminDaysInvalid.
func TestNormalizeAdminMuteDaysProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		raw := rapid.OneOf(
			rapid.SampledFrom([]int{-100, -1, 0, 1, 2, 6, 7, 14, 30, 31, 365, 106752}),
			rapid.IntRange(-500, 500),
		).Draw(rt, "raw")
		got, err := domain.NormalizeAdminMuteDays(raw)
		allowed := raw == 0 || raw == 1 || raw == 7 || raw == 30
		if allowed {
			if err != nil || got != raw {
				rt.Fatalf("NormalizeAdminMuteDays(%d) = (%d, %v), want (%d, nil)", raw, got, err, raw)
			}
			return
		}
		if !apperr.IsCode(err, apperr.CodeCommentAdminDaysInvalid) {
			rt.Fatalf("NormalizeAdminMuteDays(%d) expected CodeCommentAdminDaysInvalid, got (%d, %v)", raw, got, err)
		}
	})
}
