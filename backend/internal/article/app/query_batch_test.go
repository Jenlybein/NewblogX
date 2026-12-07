package app_test

import (
	"context"
	"testing"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/taxonomy"
	"myblogx/internal/kernel/ctype"
)

// TestListBatchesCategoriesAndSkipsTransaction 验证 List 批量查询分类（消除 N+1）
// 且纯读路径不开启显式数据库事务。
func TestListBatchesCategoriesAndSkipsTransaction(t *testing.T) {
	t.Parallel()

	svc, repos, tx := newService(t)
	ctx := context.Background()

	cat1 := ctype.NewID(201)
	cat2 := ctype.NewID(202)
	repos.FakeCategories().Seed(
		taxonomy.RestoreCategory(cat1, author, "Go"),
		taxonomy.RestoreCategory(cat2, author, "MySQL"),
	)
	for i := uint64(1); i <= 6; i++ {
		cid := cat1
		if i%2 == 0 {
			cid = cat2
		}
		repos.FakeArticles().Seed(domain.Restore(domain.RestoreParams{
			ID:             ctype.NewID(1000 + i),
			AuthorID:       author,
			Title:          "标题",
			CategoryID:     &cid,
			Status:         domain.StatusPublished,
			Visibility:     domain.VisibilityVisible,
			CommentsToggle: true,
		}))
	}

	views, total, err := svc.List(ctx, domain.Filter{OnlyPublic: true}, domain.Page{Limit: 10}, domain.Anonymous())
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if total != 6 || len(views) != 6 {
		t.Fatalf("expected 6 articles, got total=%d len=%d", total, len(views))
	}
	for _, v := range views {
		want := "Go"
		if v.Article.CategoryID() != nil && *v.Article.CategoryID() == cat2 {
			want = "MySQL"
		}
		if v.CategoryName != want {
			t.Fatalf("article %s category=%q want %q", v.Article.ID(), v.CategoryName, want)
		}
	}
	if findCalls := repos.FakeCategories().Calls("Find"); findCalls != 0 {
		t.Fatalf("expected 0 per-article Categories.Find calls, got %d", findCalls)
	}
	if batchCalls := repos.FakeCategories().Calls("FindMany"); batchCalls != 1 {
		t.Fatalf("expected 1 batched Categories.FindMany call, got %d", batchCalls)
	}
	if tx.Calls() != 0 || tx.Reads() != 1 {
		t.Fatalf("expected pure-read without tx (tx.Calls=0, tx.Reads=1), got calls=%d reads=%d", tx.Calls(), tx.Reads())
	}
}
