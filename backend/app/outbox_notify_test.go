package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	articleapp "myblogx/internal/article/app"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/kernel/enum/article_review_enum"
	notificationapp "myblogx/internal/notification/app"
	notificationapptest "myblogx/internal/notification/apptest"
	"myblogx/internal/platform/cdc/outboxrelay"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"

	"gorm.io/gorm"
)

func setupOutboxNoticeMessages(t *testing.T) *notificationapptest.Messages {
	t.Helper()
	messages := notificationapptest.NewMessages()
	t.Cleanup(swapNotificationService(notificationapp.New(messages, nil, nil, nil, nil, nil, nil)))
	return messages
}

func dispatchArticleOutbox(t *testing.T, db *gorm.DB, eventName string, articleID ctype.ID, times int) *notificationapptest.Messages {
	t.Helper()
	messages := setupOutboxNoticeMessages(t)
	infra := &Infra{DB: db, Logger: testutil.Logger()}
	relay := outboxrelay.New(db, infra.Logger, outboxrelay.Options{})
	registerOutboxSubscribers(relay, infra)
	t.Cleanup(relay.Close)

	event := &schema.OutboxRow{
		EventName:     eventName,
		AggregateType: "article",
		AggregateID:   articleID.Uint64(),
		Payload:       fmt.Sprintf(`{"article_id":%d}`, articleID.Uint64()),
		Status:        outboxrelay.OutboxStatusPending,
		AvailableAt:   time.Now().Add(-time.Second),
	}
	if err := db.Create(event).Error; err != nil {
		t.Fatalf("写入发件箱事件失败: %v", err)
	}
	for i := 0; i < times; i++ {
		if err := relay.Dispatch(context.Background(), event.ID); err != nil {
			t.Fatalf("第 %d 次投递 %s 失败: %v", i+1, eventName, err)
		}
	}
	return messages
}

func seedOutboxArticle(t *testing.T, db *gorm.DB, row schema.ArticleRow) {
	t.Helper()
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("写入文章失败: %v", err)
	}
}

func TestRejectNoticeCarriesReviewReason(t *testing.T) {
	cases := []struct {
		name       string
		taskReason string
		noTask     bool
		source     article_review_enum.Source
		want       string
	}{
		{name: "有原因", taskReason: "内容不完整", want: "内容不完整"},
		{name: "历史任务没填原因", want: "审核员未填写具体原因"},
		{name: "没有审核任务行", noTask: true, want: "审核员未填写具体原因"},
		{name: "内容检查直接拒", source: article_review_enum.SourceRiskCheck, want: "内容检查未通过"},
		{name: "合规自动拒", source: article_review_enum.SourceCompliance, want: "内容不合规"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := testutil.SetupSQLite(t, &schema.ArticleRow{}, &schema.ArticleReviewTaskRow{},
				&schema.ArticleRiskRow{}, &schema.ArticleMessageRow{}, &schema.OutboxRow{})
			articleID := ctype.NewID(303000000000000001)
			authorID := ctype.NewID(303000000000000002)
			seedOutboxArticle(t, db, schema.ArticleRow{BaseRow: schema.BaseRow{ID: articleID}, Title: "待审文章", AuthorID: authorID})

			if !c.noTask {
				now := time.Now()
				reviewedAt := &now
				taskStatus, taskSource := article_review_enum.StatusRejected, article_review_enum.SourceCreate
				if c.source != "" {
					taskStatus, taskSource, reviewedAt = article_review_enum.StatusPending, c.source, nil
				}
				if err := db.Create(&schema.ArticleReviewTaskRow{
					BaseRow:   schema.BaseRow{ID: ctype.NewID(303000000000000003)},
					ArticleID: articleID, AuthorID: authorID, ArticleTitle: "待审文章", AuthorName: "作者",
					Stage: article_review_enum.StageManual, Source: taskSource, Status: taskStatus,
					Reason: c.taskReason, ReviewedAt: reviewedAt,
				}).Error; err != nil {
					t.Fatalf("写入审核任务失败: %v", err)
				}
			}

			sent := dispatchArticleOutbox(t, db, articleapp.EventArticleRejected, articleID, 1).All()
			if len(sent) != 1 || sent[0].Receiver != authorID.Uint64() {
				t.Fatalf("驳回通知数量或接收人异常: %+v", sent)
			}
			got := sent[0].Content
			if c.source != "" {
				if !strings.Contains(got, "已被拒绝") || strings.Contains(got, "请修改后再提交") {
					t.Fatalf("系统拒文案异常: %q", got)
				}
			} else if !strings.Contains(got, "审核失败") {
				t.Fatalf("人工驳回文案应含审核失败: %q", got)
			}
			if !strings.Contains(got, c.want) {
				t.Fatalf("正文应包含 %q，实际 %q", c.want, got)
			}
			const label = "原因："
			at := strings.Index(got, label)
			if at < 0 || strings.TrimSpace(got[at+len(label):]) == "" {
				t.Fatalf("原因后不能为空白: %q", got)
			}
		})
	}
}

func TestRejectNoticeUsesLatestRejection(t *testing.T) {
	db := testutil.SetupSQLite(t, &schema.ArticleRow{}, &schema.ArticleReviewTaskRow{},
		&schema.ArticleMessageRow{}, &schema.OutboxRow{})
	articleID := ctype.NewID(303000000000000011)
	authorID := ctype.NewID(303000000000000012)
	seedOutboxArticle(t, db, schema.ArticleRow{BaseRow: schema.BaseRow{ID: articleID}, Title: "改过一版的文章", AuthorID: authorID})

	older, newer := time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)
	tasks := []*schema.ArticleReviewTaskRow{
		{BaseRow: schema.BaseRow{ID: ctype.NewID(303000000000000013)}, ArticleID: articleID, AuthorID: authorID, ArticleTitle: "改过一版的文章", AuthorName: "作者", Stage: article_review_enum.StageManual, Source: article_review_enum.SourceCreate, Status: article_review_enum.StatusRejected, Reason: "第一轮：排版太乱", ReviewedAt: &older},
		{BaseRow: schema.BaseRow{ID: ctype.NewID(303000000000000014)}, ArticleID: articleID, AuthorID: authorID, ArticleTitle: "改过一版的文章", AuthorName: "作者", Stage: article_review_enum.StageManual, Source: article_review_enum.SourceResubmit, Status: article_review_enum.StatusRejected, Reason: "第二轮：论证缺证据", ReviewedAt: &newer},
	}
	if err := db.Create(&tasks).Error; err != nil {
		t.Fatalf("写入审核任务失败: %v", err)
	}

	sent := dispatchArticleOutbox(t, db, articleapp.EventArticleRejected, articleID, 1).All()
	if len(sent) != 1 || !strings.Contains(sent[0].Content, "第二轮：论证缺证据") || strings.Contains(sent[0].Content, "第一轮：排版太乱") {
		t.Fatalf("通知应仅带最近一次驳回原因: %+v", sent)
	}
}

func TestPublishedNoticeSkipsUnvisibleOrNonPublishedArticle(t *testing.T) {
	cases := []struct {
		name       string
		status     enum.ArticleStatus
		visibility enum.ArticleVisibilityStatus
		wantSent   int
	}{
		{"已发布且公开可见", enum.ArticleStatusPublished, enum.ArticleVisibilityVisible, 1},
		{"已发布但待可见", enum.ArticleStatusPublished, enum.ArticleVisibilityPendingReview, 0},
		{"已退回草稿", enum.ArticleStatusDraft, enum.ArticleVisibilityVisible, 0},
		{"进入审核中", enum.ArticleStatusExamining, enum.ArticleVisibilityVisible, 0},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := testutil.SetupSQLite(t, &schema.ArticleRow{}, &schema.ArticleMessageRow{}, &schema.OutboxRow{})
			articleID := ctype.NewID(uint64(305000000000000001 + i*2))
			authorID := ctype.NewID(uint64(305000000000000002 + i*2))
			seedOutboxArticle(t, db, schema.ArticleRow{
				BaseRow: schema.BaseRow{ID: articleID}, Title: "测试发布通知", AuthorID: authorID,
				PublishStatus: tc.status, VisibilityStatus: tc.visibility,
			})
			messages := setupOutboxNoticeMessages(t)
			sub := notifySubscriber(&Infra{DB: db, Logger: testutil.Logger()})
			if err := sub(context.Background(), outboxrelay.Event{
				EventName: articleapp.EventArticlePublished, AggregateType: "article", AggregateID: articleID,
			}); err != nil {
				t.Fatalf("notifySubscriber 返回错误: %v", err)
			}
			if got := len(messages.All()); got != tc.wantSent {
				t.Fatalf("通知条数: got=%d want=%d (msgs=%+v)", got, tc.wantSent, messages.All())
			}
		})
	}
}

func swapNotificationService(next *notificationapp.Service) func() {
	prev := notificationService
	notificationService = next
	return func() { notificationService = prev }
}
