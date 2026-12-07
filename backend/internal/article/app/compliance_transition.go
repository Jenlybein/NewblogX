package app

import (
	"context"
	"errors"
	"time"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/kernel/enum/article_review_enum"
)

// judgeRevision 是 publishJudge 在 tx1 捕获的文章内容与提交快照（零 DDL，INV-PUB-005）。
//
// 外部 AI 调用（评分 / 合规判定）在事务外执行，可能持续数秒；写回结论前核对快照，
// 防止作者在判定期间编辑重投 v2 后，被 v1 的陈旧结论误放行或误改状态。
type judgeRevision struct {
	title          string
	abstract       string
	content        string
	cover          string
	hasCategory    bool
	categoryID     domain.CategoryID
	commentsToggle bool
	hasSubmittedAt bool
	submittedAt    time.Time
}

func captureJudgeRevision(a *domain.Article) judgeRevision {
	rev := judgeRevision{
		title:          a.Title(),
		abstract:       a.Abstract(),
		content:        a.Content(),
		cover:          a.Cover(),
		commentsToggle: a.CommentsToggle(),
	}
	if cid := a.CategoryID(); cid != nil {
		rev.hasCategory = true
		rev.categoryID = *cid
	}
	if ts := a.SubmittedAt(); ts != nil {
		rev.hasSubmittedAt = true
		rev.submittedAt = *ts
	}
	return rev
}

func (rev judgeRevision) matches(a *domain.Article) bool {
	if a.Title() != rev.title ||
		a.Abstract() != rev.abstract ||
		a.Content() != rev.content ||
		a.Cover() != rev.cover ||
		a.CommentsToggle() != rev.commentsToggle {
		return false
	}
	cid := a.CategoryID()
	if (cid != nil) != rev.hasCategory || (cid != nil && *cid != rev.categoryID) {
		return false
	}
	ts := a.SubmittedAt()
	if (ts != nil) != rev.hasSubmittedAt || (ts != nil && !ts.Equal(rev.submittedAt)) {
		return false
	}
	return true
}

// isJudgeRevisionStale 判断文章自 tx1 捕获快照后是否已变更或删除。
func (s *Service) isJudgeRevisionStale(ctx context.Context, articleID domain.ArticleID, rev judgeRevision) (bool, error) {
	var stale bool
	err := s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().Find(ctx, articleID)
		if err != nil {
			if errors.Is(err, domain.ErrArticleNotFound) {
				stale = true
				return nil
			}
			return err
		}
		stale = !rev.matches(a)
		return nil
	})
	return stale, err
}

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

func hasPendingReviewTaskForUpdate(ctx context.Context, r Repos, articleID domain.ArticleID) (bool, error) {
	tasks, err := r.Reviews().ListPendingByArticleForUpdate(ctx, articleID)
	if err != nil {
		return false, err
	}
	return len(tasks) > 0, nil
}

// publishForCompliance 是模型判 clean（或无需 AI 合规判定）后的成功出口。
//
// clearance 必须由 publishJudge 的质量阶段真实产出（Passed 或 NotConfigured），
// 零值会被 domain.PublishForCompliance 拒绝并返回 ErrQualityNotApproved。
func (s *Service) publishForCompliance(ctx context.Context, articleID domain.ArticleID, rev judgeRevision, clearance domain.QualityClearance) error {
	if articleID.IsZero() {
		return domain.ErrArticleNotFound
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().FindForUpdate(ctx, articleID)
		if err != nil {
			return err
		}
		if !rev.matches(a) {
			return nil
		}
		if a.Status() == domain.StatusExamining {
			hasPending, err := hasPendingReviewTaskForUpdate(ctx, r, articleID)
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
//
// 返回 deferred=false 表示文章已改版（rev 不匹配）或已离开可延迟重审态，调用方应安静跳过。
func (s *Service) deferForCompliance(ctx context.Context, articleID domain.ArticleID, rev judgeRevision) (bool, error) {
	if articleID.IsZero() {
		return false, domain.ErrArticleNotFound
	}
	var deferred bool
	err := s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().FindForUpdate(ctx, articleID)
		if err != nil {
			return err
		}
		if !rev.matches(a) {
			return nil
		}
		if err := a.BackToReview(s.clock.Now()); err != nil {
			if err == domain.ErrInvalidTransition {
				if a.Status() == domain.StatusExamining {
					hasPending, pErr := hasPendingReviewTaskForUpdate(ctx, r, articleID)
					if pErr != nil {
						return pErr
					}
					deferred = !hasPending
				}
				return nil
			}
			return err
		}
		if err := r.Articles().Update(ctx, a); err != nil {
			return err
		}
		now := s.clock.Now()
		// 撤销原有的待处理任务：额度不足时不该有人工任务挂着这条文章。
		if err := cancelPendingReviewTasks(ctx, r, articleID, "合规判定额度不足，等待次日自动重审", now); err != nil {
			return err
		}
		deferred = true
		return nil
	})
	return deferred, err
}

// backToReviewForCompliance 把待判定文章（已发布待可见，或延迟重审的审核中无任务）交人工处置。
func (s *Service) backToReviewForCompliance(ctx context.Context, articleID domain.ArticleID, rev judgeRevision, source article_review_enum.Source) error {
	if articleID.IsZero() {
		return domain.ErrArticleNotFound
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().FindForUpdate(ctx, articleID)
		if err != nil {
			return err
		}
		if !rev.matches(a) {
			return nil
		}
		now := s.clock.Now()
		if a.Status() == domain.StatusExamining {
			hasPending, err := hasPendingReviewTaskForUpdate(ctx, r, articleID)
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
// 返回 demoted=false 表示文章已改版或不在待判定状态（幂等跳过，不再发重复通知）。
func (s *Service) demoteForComplianceFailure(ctx context.Context, articleID domain.ArticleID, rev judgeRevision, reason string) (bool, error) {
	if articleID.IsZero() {
		return false, domain.ErrArticleNotFound
	}
	var demoted bool
	err := s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().FindForUpdate(ctx, articleID)
		if err != nil {
			return err
		}
		if !rev.matches(a) {
			return nil
		}
		if a.Status() == domain.StatusExamining {
			hasPending, err := hasPendingReviewTaskForUpdate(ctx, r, articleID)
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
