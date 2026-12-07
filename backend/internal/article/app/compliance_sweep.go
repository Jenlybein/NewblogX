package app

import (
	"context"
	"errors"
	"time"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/article/domain/risk"
	"myblogx/internal/kernel/enum/article_review_enum"
)

// EscalateForReview 把一篇「审核中但没有任何待处理任务」的文章转回人工。
//
// 它只服务于额度延迟重审的兜底（ADR-0028）：正常路径下这类文章次日会被自动
// 重审，不会走到这里；只有延迟事件丢失（库恢复、误删、清洗）时才靠每日扫描
// 把它们捞回来，否则作者看到「审核中」、管理员队列里却永远没有这一行。
//
// 幂等：文章已经不在审核中就什么都不做；已经存在待处理任务也不重复建。
func (s *Service) EscalateForReview(ctx context.Context, articleID domain.ArticleID, source article_review_enum.Source) error {
	if articleID.IsZero() {
		return nil
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		// 先锁文章行再以加锁当前读查待审任务，串行化与 backToReviewForCompliance 的并发竞争（INV-PUB-007）。
		article, err := r.Articles().FindForUpdate(ctx, articleID)
		if err != nil {
			if errors.Is(err, domain.ErrArticleNotFound) {
				// 文章已被删除：没有可处理的文章，也算"目的已达成"。
				return nil
			}
			return err
		}
		if article.Status() != domain.StatusExamining {
			// 已经被人放行 / 驳回 / 改回草稿：不再插手。
			return nil
		}
		tasks, err := r.Reviews().ListPendingByArticleForUpdate(ctx, articleID)
		if err != nil {
			return err
		}
		if len(tasks) > 0 {
			// 已经有人在处理，不重复建任务。
			return nil
		}
		return createReviewTask(ctx, s, r, article, review.Source(source), s.clock.Now())
	})
}

// SweepDeferredCompliance 扫描「审核中 + 无待处理任务 + 超过 grace」的文章并批量转人工（ADR-0028）。
//
// 由 cron 兜底任务调用；单篇转人工失败不中断整批，返回成功转人工的篇数。
func (s *Service) SweepDeferredCompliance(ctx context.Context, now time.Time, grace time.Duration, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	var ids []domain.ArticleID
	if err := s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		var err error
		ids, err = r.Articles().ListStaleExaminingWithoutPendingTask(ctx, now.Add(-grace), limit)
		return err
	}); err != nil {
		return 0, err
	}

	escalated := 0
	for _, id := range ids {
		if err := s.EscalateForReview(ctx, id, article_review_enum.SourceQuotaDeferred); err != nil {
			if s.judgeLogger != nil {
				s.judgeLogger.Warnf("额度延迟重审兜底转人工失败 article=%s: %v", id, err)
			}
			continue
		}
		escalated++
	}
	return escalated, nil
}

// RejectionReason 取文章最近一次驳回原因（供站内信通知使用，消除合成根里的裸 SQL）。
//
// 优先级：
//  1. 最近一条已拒绝审核任务的 reason；
//  2. 待处理复盘任务（risk_check → 风险检查文案，compliance → 合规固定文案）；
//  3. 合规风险记录为 violation → 合规固定文案；
//  4. 其余返回空串，由 review.ReasonText 统一兜底。
func (s *Service) RejectionReason(ctx context.Context, articleID domain.ArticleID) (string, error) {
	if articleID.IsZero() {
		return "", nil
	}
	var reason string
	err := s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		latest, err := r.Reviews().LatestRejectedByArticle(ctx, articleID)
		if err != nil {
			return err
		}
		if latest != nil {
			reason = latest.Reason()
			return nil
		}

		pending, err := r.Reviews().ListPendingByArticle(ctx, articleID)
		if err != nil {
			return err
		}
		for i := len(pending) - 1; i >= 0; i-- {
			switch article_review_enum.Source(pending[i].Source()) {
			case article_review_enum.SourceRiskCheck:
				reason = review.ReasonLabel(review.ReasonRiskCheck)
				return nil
			case article_review_enum.SourceCompliance:
				reason = ComplianceRejectionLabel()
				return nil
			}
		}

		rec, err := r.Risks().FindByArticle(ctx, articleID)
		if err != nil {
			return err
		}
		if rec != nil && rec.Verdict == risk.VerdictViolation {
			reason = ComplianceRejectionLabel()
		}
		return nil
	})
	return reason, err
}
