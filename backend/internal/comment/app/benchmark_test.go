package app_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/internal/comment/app"
	"myblogx/internal/comment/domain"
	"myblogx/internal/kernel/ctype"
)

type benchCommentRepo struct {
	fakeRepo
	replies []domain.Comment
}

func (r *benchCommentRepo) ListReplies(_ context.Context, _ uint64, _ uint64, _ domain.Page) ([]domain.Comment, bool, error) {
	return r.replies, true, nil
}

type benchCountingCounters struct {
	calls atomic.Int64
}

func (c *benchCountingCounters) Batch(_ context.Context, ids []uint64) (map[uint64]int, map[uint64]int) {
	c.calls.Add(1)
	digg := make(map[uint64]int, len(ids))
	reply := make(map[uint64]int, len(ids))
	for _, id := range ids {
		digg[id] = 1
		reply[id] = 2
	}
	return digg, reply
}

type benchCountingDiggs struct {
	fakeDiggs
	calls atomic.Int64
}

func (d *benchCountingDiggs) DiggedSet(_ context.Context, _ uint64, ids []uint64) (map[uint64]bool, error) {
	d.calls.Add(1)
	return make(map[uint64]bool, len(ids)), nil
}

func BenchmarkServiceListReplies_20_Anonymous(b *testing.B) {
	articleID := ctype.NewID(1001)
	rootID := ctype.NewID(2001)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	repo := &benchCommentRepo{fakeRepo: *newFakeRepo()}
	repo.published[rootID.Uint64()] = domain.Comment{
		ID:           rootID,
		ArticleID:    articleID,
		RootID:       ctype.ID(""),
		Status:       domain.StatusPublished,
		ReplyCount:   20,
		UserID:       ctype.NewID(10),
		UserNickname: "根作者",
		UserAvatar:   "/a.png",
		CreatedAt:    now,
	}
	repo.replies = make([]domain.Comment, 0, 20)
	for i := uint64(1); i <= 20; i++ {
		repo.replies = append(repo.replies, domain.Comment{
			ID:                ctype.NewID(3000 + i),
			ArticleID:         articleID,
			RootID:            rootID,
			ReplyID:           rootID,
			ReplyUserID:       ctype.NewID(10),
			ReplyUserNickname: "根作者",
			UserID:            ctype.NewID(100 + i),
			UserNickname:      "回复用户",
			UserAvatar:        "/u.png",
			Content:           "这是一条二级回复内容",
			Status:            domain.StatusPublished,
			CreatedAt:         now,
		})
	}

	counters := &benchCountingCounters{}
	diggs := &benchCountingDiggs{}
	svc := app.New(repo, diggs, counters, fakeRelations{}, fakeUsers{}, fakeArticles{comments: true}, nil, nil, fakeIDs{}, nil)
	ctx := context.Background()
	page := domain.Page{Page: 1, Limit: 20}

	items, total, hasMore, err := svc.ListReplies(ctx, articleID, rootID, page, "")
	if err != nil || len(items) != 20 || total != 22 || !hasMore {
		b.Fatalf("warmup ListReplies failed: err=%v len=%d total=%d hasMore=%v", err, len(items), total, hasMore)
	}

	cntBefore := counters.calls.Load()
	diggBefore := diggs.calls.Load()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, tot, _, err := svc.ListReplies(ctx, articleID, rootID, page, "")
		if err != nil || len(out) != 20 || tot != 22 {
			b.Fatalf("ListReplies failed: err=%v len=%d tot=%d", err, len(out), tot)
		}
	}
	b.StopTimer()

	b.ReportMetric(float64(counters.calls.Load()-cntBefore)/float64(b.N), "counter-batches/op")
	b.ReportMetric(float64(diggs.calls.Load()-diggBefore)/float64(b.N), "digg-queries/op")
}
