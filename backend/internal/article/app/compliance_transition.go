package app

import (
	"context"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/kernel/enum/article_review_enum"
)

// hasPendingReviewTask 判断文章当前是否已挂有待处理的人工审核任务。
//
// 延迟重审（ADR-0028）的文章同样停在 StatusExamining，但**没有**待处理任务；
// 凡是已经有待处理任务的文章归人工审核队列管，异步发布判定链路一律跳过。
func hasPendingReviewTask(ctx context.Context, r Repos, articleID domain.ArticleID) (bool, error) {
	tasks, err := r.Reviews().ListPendingByArticle(ctx, articleID)
	if err != nil {
		return false, err
	}
	return len(tasks) > 0, nil
}

// publishForCompliance 是模型判 clean（或无需 AI 合规判定）后的成功出口。
//
// clearance 必须由 publishJudge 的质量阶段真实产出（Passed 或 NotConfigured），
// 零值会被 domain.PublishForCompliance 拒绝并返回 ErrQualityNotApproved。
func (s *Service) publishForCompliance(ctx context.Context, articleID domain.ArticleID, clearance domain.QualityClearance) error {
	if articleID.IsZero() {
		return domain.ErrArticleNotFound
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().Find(ctx, articleID)
		if err != nil {
			return err
		}
		if a.Status() == domain.StatusExamining {
			hasPending, err := hasPendingReviewTask(ctx, r, articleID)
			if err != nil {
				return err
			}
			if hasPending {
				return nil
			}
		}
		if err := a.PublishForCompliance(s.clock.Now(), clearance); err != nil {
			return err
		}
		return r.Articles().Update(ctx, a)
	})
}

// deferForCompliance 把"已发布待可见"的文章改回审核中，但**不建人工任务**。
func (s *Service) deferForCompliance(ctx context.Context, articleID domain.ArticleID) error {
	if articleID.IsZero() {
		return domain.ErrArticleNotFound
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().Find(ctx, articleID)
		if err != nil {
			return err
		}
		if err := a.BackToReview(s.clock.Now()); err != nil {
			if err == domain.ErrInvalidTransition {
				return nil
			}
			return err
		}
		if err := r.Articles().Update(ctx, a); err != nil {
			return err
		}
		now := s.clock.Now()
		// 撤销原有的待处理任务：额度不足时不该有人工任务挂着这条文章。
		return cancelPendingReviewTasks(ctx, r, articleID, "合规判定额度不足，等待次日自动重审", now)
	})
}

// backToReviewForCompliance 把待判定文章（已发布待可见，或延迟重审的审核中无任务）交人工处置。
func (s *Service) backToReviewForCompliance(ctx context.Context, articleID domain.ArticleID, source article_review_enum.Source) error {
	if articleID.IsZero() {
		return domain.ErrArticleNotFound
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().Find(ctx, articleID)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		if a.Status() == domain.StatusExamining {
			hasPending, err := hasPendingReviewTask(ctx, r, articleID)
			if err != nil {
				return err
			}
			if hasPending {
				return nil
			}
			return createReviewTask(ctx, s, r, a, review.Source(source), now)
		}
		if err := a.BackToReview(now); err != nil {
			if err == domain.ErrInvalidTransition {
				return nil
			}
			return err
		}
		if err := r.Articles().Update(ctx, a); err != nil {
			return err
		}
		if err := cancelPendingReviewTasks(ctx, r, articleID, "模型判定未放行，转人工", now); err != nil {
			return err
		}
		return createReviewTask(ctx, s, r, a, review.Source(source), now)
	})
}

// demoteForComplianceFailure 把待判定文章退回草稿（AI 不可用 / 失败时的 draft 落点）。
//
// 返回 demoted=false 表示文章已不在待判定状态（幂等跳过，不再发重复通知）。
func (s *Service) demoteForComplianceFailure(ctx context.Context, articleID domain.ArticleID, reason string) (bool, error) {
	if articleID.IsZero() {
		return false, domain.ErrArticleNotFound
	}
	var demoted bool
	err := s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().Find(ctx, articleID)
		if err != nil {
			return err
		}
		if a.Status() == domain.StatusExamining {
			hasPending, err := hasPendingReviewTask(ctx, r, articleID)
			if err != nil {
				return err
			}
			if hasPending {
				return nil
			}
		}
		now := s.clock.Now()
		if err := a.DemoteForQuality(now); err != nil {
			if err == domain.ErrInvalidTransition {
				return nil
			}
			return err
		}
		if err := r.Articles().Update(ctx, a); err != nil {
			return err
		}
		if err := cancelPendingReviewTasks(ctx, r, articleID, reason, now); err != nil {
			return err
		}
		demoted = true
		return nil
	})
	return demoted, err
}
