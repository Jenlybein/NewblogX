package app_test

import (
	"context"
	"testing"

	"myblogx/internal/article/app"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/risk"
)

// 审核列表带出合规结论；**没有记录必须是 nil（未判定）**，不能伪装成干净。
func TestListReviewTasksDistinguishesUncheckedFromClean(t *testing.T) {
	t.Parallel()

	svc, repos := newModerationService(t, nil)
	ctx := context.Background()

	// 两篇文章：一篇判定过且干净，一篇从未判定。
	clean := seedReviewedArticle(t, repos, 1, 11, "正文甲")
	unchecked := seedReviewedArticle(t, repos, 2, 22, "正文乙")

	if err := repos.FakeRisks().Upsert(ctx, &risk.Record{
		ArticleID:      clean.ID(),
		Verdict:        risk.VerdictClean,
		RiskLevel:      0,
		CategoriesJSON: "[]",
		ReasonsJSON:    "[]",
	}); err != nil {
		t.Fatalf("写入干净结论失败: %v", err)
	}

	views, _, err := svc.ListReviewTasks(ctx, adminViewer(), nil, app.ReviewSortCreatedAt, testQualityGate(), domain.Page{Limit: 50})
	if err != nil {
		t.Fatalf("列表失败: %v", err)
	}

	var foundClean, foundUnchecked bool
	for _, view := range views {
		switch view.Task.ArticleID() {
		case clean.ID():
			foundClean = true
			if view.Compliance == nil || view.Compliance.Verdict != "clean" {
				t.Fatalf("判定过的文章应带出 clean 结论，实际 %+v", view.Compliance)
			}
		case unchecked.ID():
			foundUnchecked = true
			if view.Compliance != nil {
				t.Fatalf("未判定的文章必须是 nil，实际 %+v", view.Compliance)
			}
		}
	}
	if !foundClean || !foundUnchecked {
		t.Fatalf("两篇文章都应出现在列表里（clean=%v unchecked=%v）", foundClean, foundUnchecked)
	}
}
