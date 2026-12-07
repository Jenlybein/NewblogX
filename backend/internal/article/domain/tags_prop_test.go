package domain_test

import (
	"errors"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/article/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
)

// TestArticleTagLimitAndNormalizationProperty verifies BUG-034 (#485):
//   - NormalizeTagIDs drops zero IDs, deduplicates keeping first appearance order, and is idempotent.
//   - NormalizeTagLimit preserves values in [MinArticleTagLimit, MaxArticleTagLimit] and falls back
//     to MaxArticleTags for out-of-range (<= 0 or > MaxArticleTagLimit) values.
//   - ValidateArticleTags accepts iff len(NormalizeTagIDs(ids)) <= NormalizeTagLimit(limit),
//     returning ErrTooManyTags otherwise.
func TestArticleTagLimitAndNormalizationProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		rawNums := rapid.SliceOfN(rapid.Uint64Range(0, 12), 0, 30).Draw(rt, "rawNums")
		raw := make([]domain.TagID, len(rawNums))
		var want []domain.TagID
		seen := make(map[domain.TagID]struct{})
		for i, n := range rawNums {
			if n == 0 {
				raw[i] = ctype.ID("")
				continue
			}
			id := domain.TagID(ctype.NewID(n))
			raw[i] = id
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				want = append(want, id)
			}
		}

		norm := domain.NormalizeTagIDs(raw)
		if len(norm) != len(want) {
			rt.Fatalf("NormalizeTagIDs len mismatch: want=%d got=%d (raw=%v)", len(want), len(norm), raw)
		}
		for i := range want {
			if norm[i] != want[i] {
				rt.Fatalf("NormalizeTagIDs[%d]: want=%s got=%s", i, want[i], norm[i])
			}
		}
		twice := domain.NormalizeTagIDs(norm)
		if len(twice) != len(norm) {
			rt.Fatalf("NormalizeTagIDs not idempotent: %d -> %d", len(norm), len(twice))
		}

		rawLimit := rapid.IntRange(-10, 40).Draw(rt, "rawLimit")
		eff := domain.NormalizeTagLimit(rawLimit)
		if rawLimit >= domain.MinArticleTagLimit && rawLimit <= domain.MaxArticleTagLimit {
			if eff != rawLimit {
				rt.Fatalf("expected limit %d preserved, got %d", rawLimit, eff)
			}
		} else if eff != domain.MaxArticleTags {
			rt.Fatalf("expected out-of-range limit %d fallback to %d, got %d", rawLimit, domain.MaxArticleTags, eff)
		}

		validated, err := domain.ValidateArticleTags(raw, rawLimit)
		if len(want) > eff {
			if !errors.Is(err, domain.ErrTooManyTags) {
				rt.Fatalf("expected ErrTooManyTags for unique=%d > eff=%d (rawLimit=%d), got err=%v",
					len(want), eff, rawLimit, err)
			}
			return
		}
		if err != nil {
			rt.Fatalf("unexpected error for unique=%d <= eff=%d: %v", len(want), eff, err)
		}
		if len(validated) != len(want) {
			rt.Fatalf("validated len=%d != want=%d", len(validated), len(want))
		}
	})
}
