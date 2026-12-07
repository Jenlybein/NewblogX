//go:build integration

package mysql_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"myblogx/internal/article/adapter/mysql"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/kernel/enum/article_review_enum"
	"myblogx/internal/testkit/schema"
)

// TestComplianceLockingReadsSerializeConcurrentTaskCreation 验证 INV-PUB-007（真 MySQL 8 REPEATABLE READ）：
// 模拟延迟重审（backToReviewForCompliance）与 05:10 兜底扫描（EscalateForReview）并发进入同一篇
// StatusExamining 文章的写事务。两条事务各自先对 article_models 主键行执行 FindForUpdate，
// 再执行 ListPendingByArticleForUpdate；InnoDB 行锁与加锁当前读保证第二条事务看到第一条
// 已提交的审核任务，最终只创建严格 1 条 pending 任务（零写偏斜、零 DDL）。
func TestComplianceLockingReadsSerializeConcurrentTaskCreation(t *testing.T) {
	db := migrate(t)
	seedUsers(t, db)
	ctx := context.Background()

	artID := ctype.NewID(6701)
	authorID := ctype.NewID(100)
	now := time.Now()
	if err := db.Create(&schema.ArticleRow{
		BaseRow:          schema.BaseRow{ID: artID, CreatedAt: now, UpdatedAt: now},
		Title:            "延迟重审并发锁测试",
		Content:          "正文",
		AuthorID:         authorID,
		PublishStatus:    enum.ArticleStatusExamining,
		VisibilityStatus: enum.ArticleVisibilityVisible,
	}).Error; err != nil {
		t.Fatalf("seed article: %v", err)
	}

	tx1Locked := make(chan struct{})
	releaseTx1 := make(chan struct{})
	var (
		wg          sync.WaitGroup
		createdCnt  int
		createdMu   sync.Mutex
		txErrs      []error
		recordError = func(err error) {
			createdMu.Lock()
			txErrs = append(txErrs, err)
			createdMu.Unlock()
		}
	)

	runEscalateTx := func(taskID ctype.ID, src article_review_enum.Source, holdLock bool) {
		defer wg.Done()
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			articles := mysql.NewArticleRepo(tx)
			reviews := mysql.NewReviewRepo(tx)

			a, err := articles.FindForUpdate(ctx, artID)
			if err != nil {
				return err
			}
			if holdLock {
				close(tx1Locked)
				<-releaseTx1
			}
			if a.Status() != domain.StatusExamining {
				return nil
			}
			pending, err := reviews.ListPendingByArticleForUpdate(ctx, artID)
			if err != nil {
				return err
			}
			if len(pending) > 0 {
				return nil
			}
			task := review.NewTask(review.NewTaskParams{
				ID:            taskID,
				ArticleID:     artID,
				AuthorID:      authorID,
				ArticleTitle:  a.Title(),
				PublishStatus: a.Status(),
				Source:        review.Source(src),
				Now:           time.Now(),
			})
			if err := reviews.Save(ctx, task); err != nil {
				return err
			}
			createdMu.Lock()
			createdCnt++
			createdMu.Unlock()
			return nil
		})
		if err != nil {
			recordError(err)
		}
	}

	wg.Add(2)
	go runEscalateTx(ctype.NewID(9701), article_review_enum.SourceModelSuspect, true)
	<-tx1Locked
	// 启动第二条事务，让它并发撞到 tx1 持有的 article_models PK 行锁上，随后释放 tx1。
	go runEscalateTx(ctype.NewID(9702), article_review_enum.SourceQuotaDeferred, false)
	time.Sleep(50 * time.Millisecond)
	close(releaseTx1)
	wg.Wait()

	if len(txErrs) != 0 {
		t.Fatalf("并发事务返回意外错误: %v", txErrs)
	}
	if createdCnt != 1 {
		t.Fatalf("并发 FindForUpdate + ListPendingByArticleForUpdate 应只创建 1 条任务，实际 %d", createdCnt)
	}
	pending, err := mysql.NewReviewRepo(db).ListPendingByArticle(ctx, artID)
	if err != nil {
		t.Fatalf("回查待审任务失败: %v", err)
	}
	if len(pending) != 1 {
		t.Fatalf("库内应严格只有 1 条待审任务（INV-PUB-007），实际 %d 条", len(pending))
	}
}
