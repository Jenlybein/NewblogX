package app_test

import (
	"context"
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/ai/apptest"
	"myblogx/internal/ai/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
)

// TestScoreUpsertOverwritesPerArticleProperty verifies BUG-061:
// across arbitrary interleavings of repeated article rescores for multiple
// articles, Upsert always overwrites the existing row for the same article
// (keeping its primary key stable and returning the most recent total/dimensions
// from Latest, never remaining stuck at the first score) without cross-article interference.
func TestScoreUpsertOverwritesPerArticleProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		ctx := context.Background()
		repo := apptest.NewScores()

		articlePool := []ctype.ID{
			ctype.NewID(301900000000000001),
			ctype.NewID(301900000000000002),
			ctype.NewID(301900000000000003),
		}
		firstPK := make(map[ctype.ID]ctype.ID)
		wantScore := make(map[ctype.ID]int)

		steps := rapid.IntRange(1, 20).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			aid := rapid.SampledFrom(articlePool).Draw(rt, fmt.Sprintf("aid_%d", i))
			score := rapid.IntRange(0, 100).Draw(rt, fmt.Sprintf("score_%d", i))
			rec := domain.ScoreRecord{
				ArticleID:  aid,
				TotalScore: score,
				ScoreLevel: fmt.Sprintf("lvl-%d", score/20),
			}
			if err := repo.Upsert(ctx, &rec); err != nil {
				rt.Fatalf("step %d Upsert(%s, %d): %v", i, aid, score, err)
			}
			if prev, seen := firstPK[aid]; seen {
				if rec.ID != prev {
					rt.Fatalf("article %s rescore rotated PK from %s to %s (expected overwrite)", aid, prev, rec.ID)
				}
			} else {
				firstPK[aid] = rec.ID
			}
			wantScore[aid] = score
		}

		for _, aid := range articlePool {
			got, err := repo.Latest(ctx, aid.Uint64())
			if err != nil {
				rt.Fatalf("Latest(%s): %v", aid, err)
			}
			want, scored := wantScore[aid]
			if !scored {
				if got != nil {
					rt.Fatalf("unscored article %s returned %+v", aid, got)
				}
				continue
			}
			if got == nil || got.TotalScore != want || got.ID != firstPK[aid] {
				rt.Fatalf("article %s Latest=%+v want score=%d id=%s", aid, got, want, firstPK[aid])
			}
		}
	})
}
