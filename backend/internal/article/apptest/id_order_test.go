package apptest

import (
	"context"
	"testing"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/risk"
	"myblogx/internal/kernel/ctype"
)

func TestArticleRepoIDs_NumericOrder(t *testing.T) {
	repo := NewArticleRepo()
	repo.Seed(NewArticle().ID(ctype.NewID(10)).Author(ctype.NewID(1)).Status(domain.StatusDraft).Title("a10").Build())
	repo.Seed(NewArticle().ID(ctype.NewID(9)).Author(ctype.NewID(1)).Status(domain.StatusDraft).Title("a9").Build())

	got := repo.IDs()
	if len(got) != 2 || got[0] != ctype.NewID(9) || got[1] != ctype.NewID(10) {
		t.Fatalf("ArticleRepo.IDs 应按数值升序返回 [9, 10]（避免 \"10\" < \"9\"），实际 %v", got)
	}
}

func TestRiskRepoAll_NumericOrder(t *testing.T) {
	repo := NewRiskRepo()
	if err := repo.Upsert(context.Background(), &risk.Record{ArticleID: ctype.NewID(10)}); err != nil {
		t.Fatalf("Upsert 10 失败: %v", err)
	}
	if err := repo.Upsert(context.Background(), &risk.Record{ArticleID: ctype.NewID(9)}); err != nil {
		t.Fatalf("Upsert 9 失败: %v", err)
	}

	got := repo.All()
	if len(got) != 2 || got[0].ArticleID != ctype.NewID(9) || got[1].ArticleID != ctype.NewID(10) {
		t.Fatalf("RiskRepo.All 应按文章 ID 数值升序返回 [9, 10]（避免 \"10\" < \"9\"），实际 %v", got)
	}
}
