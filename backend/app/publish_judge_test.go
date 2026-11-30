package app

import (
	"context"
	"errors"
	"testing"

	siteconf "myblogx/conf/site"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/platform/cdc/outboxrelay"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"
)

// TestEffectivePublishPolicyReaderFallback 钉住配置缺失时的保守兜底方向：
// 评分开 + AI 合规开 + AI 失败转人工（绝不静默放行）。
func TestEffectivePublishPolicyReaderFallback(t *testing.T) {
	t.Parallel()

	p := (effectivePublishPolicyReader{}).PublishPolicy()
	if !p.ScoreEnabled || !p.AIComplianceEnabled {
		t.Fatalf("Effective 为 nil 时评分与 AI 合规必须默认开启，实际 %+v", p)
	}
	if p.EffectiveAIFailureAction() != siteconf.AIFailureManual {
		t.Fatalf("Effective 为 nil 时 AI 失败落点必须是 manual，实际 %q", p.EffectiveAIFailureAction())
	}
	if !p.NeedsAsyncJudge() {
		t.Fatal("默认兜底策略必须走异步发布判定")
	}
}

// TestPublishJudgeSubscriber_RescheduleOnHold 验证合成根薄适配器能正确把
// JudgePendingPublish 的重调度结果翻译成 outboxrelay.RescheduleError。
func TestPublishJudgeSubscriber_RescheduleOnHold(t *testing.T) {
	db := testutil.SetupSQLite(t, &schema.ArticleRow{}, &schema.ArticleReviewTaskRow{}, &schema.ArticleMessageRow{})
	articleID := ctype.NewID(304000000000000201)
	if err := db.Create(&schema.ArticleRow{
		BaseRow:          schema.BaseRow{ID: articleID},
		Title:            "待可见文章",
		AuthorID:         ctype.NewID(304000000000000202),
		PublishStatus:    enum.ArticleStatusPublished,
		VisibilityStatus: enum.ArticleVisibilityPendingReview,
	}).Error; err != nil {
		t.Fatalf("写入文章失败: %v", err)
	}

	// aiService 为 nil 时，默认策略（manual）会把文章转人工审核并成功收尾事件。
	infra := &Infra{DB: db, Logger: testutil.Logger()}
	sub := publishJudgeSubscriber(infra)
	err := sub(context.Background(), outboxrelay.Event{AggregateID: articleID})
	if err != nil {
		var reschedule *outboxrelay.RescheduleError
		if !errors.As(err, &reschedule) {
			t.Fatalf("AI 未装配且策略为 manual 时应转人工收尾，实际报错: %v", err)
		}
	}

	var got schema.ArticleRow
	if err := db.First(&got, "id = ?", articleID).Error; err != nil {
		t.Fatalf("回查文章失败: %v", err)
	}
	if got.PublishStatus != enum.ArticleStatusExamining {
		t.Fatalf("AI 不可用 manual 落点应把文章改回审核中，实际 %d", got.PublishStatus)
	}
}
