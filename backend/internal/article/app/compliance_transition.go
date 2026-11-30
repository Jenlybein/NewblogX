package app

import (
	"context"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/kernel/enum/article_review_enum"
)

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

// backToReviewForCompliance 把"已发布待可见"的文章改回审核中，交人工处置。
func (s *Service) backToReviewForCompliance(ctx context.Context, articleID domain.ArticleID, source article_review_enum.Source) error {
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
		if err := cancelPendingReviewTasks(ctx, r, articleID, "模型判定未放行，转人工", now); err != nil {
			return err
		}
		return createReviewTask(ctx, s, r, a, review.Source(source), now)
	})
}

// demoteForComplianceFailure 把「已发布待可见」的文章退回草稿（AI 不可用 / 失败时的 draft 落点）。
//
// 返回 demoted=false 表示文章已不在待可见状态（幂等跳过，不再发重复通知）。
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
