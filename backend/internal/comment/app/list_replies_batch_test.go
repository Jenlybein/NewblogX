package app_test

import (
	"context"
	"testing"
	"time"

	"myblogx/internal/comment/app"
	"myblogx/internal/comment/domain"
	"myblogx/internal/kernel/ctype"
)

// TestListRepliesCombinesRootCounterBatchAndSkipsAnonDigg 验证二级回复列表将根评论的回复增量
// 合并进单次批量计数查询，且匿名访问跳过 diggedSet 查询。
func TestListRepliesCombinesRootCounterBatchAndSkipsAnonDigg(t *testing.T) {
	t.Parallel()

	articleID := ctype.NewID(1001)
	rootID := ctype.NewID(2001)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	repo := &benchCommentRepo{fakeRepo: *newFakeRepo()}
	repo.published[rootID.Uint64()] = domain.Comment{
		ID:           rootID,
		ArticleID:    articleID,
		Status:       domain.StatusPublished,
		ReplyCount:   5,
		UserID:       ctype.NewID(10),
		UserNickname: "作者",
		CreatedAt:    now,
	}
	repo.replies = []domain.Comment{
		{
			ID:                ctype.NewID(3001),
			ArticleID:         articleID,
			RootID:            rootID,
			ReplyID:           rootID,
			ReplyUserID:       ctype.NewID(10),
			ReplyUserNickname: "作者",
			UserID:            ctype.NewID(20),
			UserNickname:      "读者",
			Content:           "回复一",
			Status:            domain.StatusPublished,
			DiggCount:         3,
			CreatedAt:         now,
		},
	}

	counters := &benchCountingCounters{}
	diggs := &benchCountingDiggs{}
	svc := app.New(repo, diggs, counters, fakeRelations{}, fakeUsers{}, fakeArticles{comments: true}, nil, nil, fakeIDs{}, nil)

	items, total, hasMore, err := svc.ListReplies(context.Background(), articleID, rootID, domain.Page{Page: 1, Limit: 10}, "")
	if err != nil {
		t.Fatalf("ListReplies failed: %v", err)
	}
	if len(items) != 1 || items[0].DiggCount != 4 || total != 7 || !hasMore {
		t.Fatalf("unexpected ListReplies result: items=%+v total=%d hasMore=%v", items, total, hasMore)
	}
	if counters.calls.Load() != 1 {
		t.Fatalf("expected 1 batched counter call, got %d", counters.calls.Load())
	}
	if diggs.calls.Load() != 0 {
		t.Fatalf("expected 0 diggedSet calls for anonymous viewer, got %d", diggs.calls.Load())
	}
}
