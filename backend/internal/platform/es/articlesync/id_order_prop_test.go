package articlesync

import (
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
)

func genVaryingWidthID() *rapid.Generator[ctype.ID] {
	return rapid.Map(rapid.OneOf(
		rapid.Uint64Range(1, 9),
		rapid.Uint64Range(10, 99),
		rapid.Uint64Range(100, 9999),
		rapid.Uint64Range(1<<53, (1<<53)+100000),
	), ctype.NewID)
}

// TestArticleSyncIDNormalizationNumericOrderProperty verifies INV-ARCH-005:
// because ctype.ID is string-backed, normalizeArticleIDs, normalizeArticleModelDeltas,
// and normalizeArticleSnapshots must sort strictly by Uint64() numeric order
// (e.g., 2 < 10), not lexicographic order ("10" < "2").
func TestArticleSyncIDNormalizationNumericOrderProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		ids := rapid.SliceOfN(rapid.OneOf(rapid.Just(ctype.ID("")), genVaryingWidthID()), 0, 16).Draw(rt, "ids")

		normIDs := normalizeArticleIDs(ids)
		for i := 1; i < len(normIDs); i++ {
			if normIDs[i-1].Uint64() >= normIDs[i].Uint64() {
				rt.Fatalf("normalizeArticleIDs not strictly ascending numerically: %v", normIDs)
			}
		}

		deltas := make([]ArticleModelDelta, 0, len(ids))
		snaps := make([]ArticleRowSnapshot, 0, len(ids))
		for _, id := range ids {
			deltas = append(deltas, ArticleModelDelta{
				ArticleID: id,
				Changed:   map[string]any{"title": "t"},
			})
			snaps = append(snaps, ArticleRowSnapshot{ID: id, Title: "t"})
		}

		normDeltas := normalizeArticleModelDeltas(deltas)
		for i := 1; i < len(normDeltas); i++ {
			if normDeltas[i-1].ArticleID.Uint64() >= normDeltas[i].ArticleID.Uint64() {
				rt.Fatalf("normalizeArticleModelDeltas not strictly ascending numerically: [%q, %q]",
					normDeltas[i-1].ArticleID, normDeltas[i].ArticleID)
			}
		}

		normSnaps := normalizeArticleSnapshots(snaps)
		for i := 1; i < len(normSnaps); i++ {
			if normSnaps[i-1].ID.Uint64() >= normSnaps[i].ID.Uint64() {
				rt.Fatalf("normalizeArticleSnapshots not strictly ascending numerically: [%q, %q]",
					normSnaps[i-1].ID, normSnaps[i].ID)
			}
		}
	})
}
