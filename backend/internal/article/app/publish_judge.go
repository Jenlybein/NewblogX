package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	siteconf "myblogx/conf/site"
	"myblogx/internal/apperr"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/risk"
	"myblogx/internal/kernel/enum/article_review_enum"
)

const (
	// scoreEscalateFailures 是拿不到质量结论允许的连续失败次数，达到后转人工。
	scoreEscalateFailures = 3

	// autoRejectRiskLevel 是模型合规自动拒的高置信门槛：violation 且 risk_level >= 2。
	autoRejectRiskLevel = 2
)

// JudgePendingPublish 是文章异步发布判定的唯一入口（ADR-0030 / ADR-0037）。
//
// 在一处串行执行「评分 → 质量闸门 → 合规判定 → 公开可见」，前一步未通过绝不进入下一步；
// 只有质量闸门实际通过或显式未启用时，才能获得合法的 domain.QualityClearance 放行可见。
func (s *Service) JudgePendingPublish(ctx context.Context, articleID domain.ArticleID) (PublishJudgeOutcome, error) {
	return publishJudge{svc: s}.run(ctx, articleID)
}

// publishJudge 是发布判定的未导出深协作者（ADR-0001 规则 5）。
type publishJudge struct {
	svc *Service
}

func (j publishJudge) run(ctx context.Context, articleID domain.ArticleID) (PublishJudgeOutcome, error) {
	if articleID.IsZero() {
		return PublishJudgeOutcome{}, nil
	}

	var (
		article          *domain.Article
		hasPendingReview bool
	)
	err := j.svc.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().Find(ctx, articleID)
		if err != nil {
			return err
		}
		article = a
		if a.Status() == domain.StatusExamining {
			hasPending, err := hasPendingReviewTask(ctx, r, articleID)
			if err != nil {
				return err
			}
			hasPendingReview = hasPending
		}
		return nil
	})
	if errors.Is(err, domain.ErrArticleNotFound) {
		// 文章已删除：安静退出，不报错进死信。
		return PublishJudgeOutcome{}, nil
	}
	if err != nil {
		return PublishJudgeOutcome{}, err
	}

	// 只判两类待定文章：
	//  1. 已发布待可见（Published + pending_review）：首次异步发布判定；
	//  2. 延迟重审（StatusExamining 且无待处理人工任务）：次日额度恢复或 AIFailureHold 重试（ADR-0028）。
	// 已有待处理人工任务的审核中文章归人工审核队列管，此处绝不插手。
	isPendingPublish := article.Status() == domain.StatusPublished && article.Visibility() == domain.VisibilityPendingReview
	isDeferredCompliance := article.Status() == domain.StatusExamining && !hasPendingReview
	if !isPendingPublish && !isDeferredCompliance {
		return PublishJudgeOutcome{}, nil
	}

	rev := captureJudgeRevision(article)

	policy := j.svc.currentPublishPolicy()
	if policy.SkipExamining {
		return PublishJudgeOutcome{}, j.svc.publishForCompliance(ctx, article.ID(), rev, domain.QualityClearanceNotConfigured())
	}

	// ② 质量判定（评分总开关关闭时整段跳过：不补算、不读分、不判闸门）。
	if !policy.ScoreEnabled {
		return j.continueAfterQuality(ctx, article, rev, policy, domain.QualityClearanceNotConfigured())
	}

	scoreErr := j.ensureScore(ctx, article.ID())
	if scoreErr != nil {
		if !policy.QualityGate.Enabled {
			j.warnf("发布判定：闸门关闭，评分不可用但不阻塞合规判定: article=%s err=%v", article.ID(), scoreErr)
			return j.continueAfterQuality(ctx, article, rev, policy, domain.QualityClearanceNotConfigured())
		}
		return j.settleQualityUnavailable(ctx, article, rev, scoreErr)
	}

	if !policy.QualityGate.Enabled {
		return j.continueAfterQuality(ctx, article, rev, policy, domain.QualityClearanceNotConfigured())
	}

	verdict, err := j.svc.assessDeferredQuality(ctx, article.ID(), article.Content(), policy.QualityGate)
	if err != nil {
		return j.settleQualityUnavailable(ctx, article, rev, err)
	}
	if !verdict.Passed {
		stale, sErr := j.svc.isJudgeRevisionStale(ctx, article.ID(), rev)
		if sErr != nil {
			return PublishJudgeOutcome{}, sErr
		}
		if stale {
			return PublishJudgeOutcome{}, nil
		}
		j.clearFailures(ctx, article.ID())
		demoted, err := j.svc.demotePendingForQuality(ctx, article.ID(), "文章质量未达标")
		if err != nil {
			return PublishJudgeOutcome{}, err
		}
		if demoted {
			if err := j.notifyAuthor(ctx, article, fmt.Sprintf(
				"您的文章《%s》未通过发布质量线：%d 分，放行线 %d 分。已退回草稿，修改后可重新提交。",
				article.Title(), verdict.Score, verdict.Required,
			)); err != nil {
				return PublishJudgeOutcome{}, err
			}
		}
		return PublishJudgeOutcome{}, nil
	}

	j.clearFailures(ctx, article.ID())
	return j.continueAfterQuality(ctx, article, rev, policy, domain.QualityClearancePassed())
}

// continueAfterQuality 是质量判定之后唯一的可见性出口。
//
// clearance 必须由上游质量分支真实产出（Passed 或 NotConfigured），绝不硬编码伪造。
func (j publishJudge) continueAfterQuality(
	ctx context.Context,
	article *domain.Article,
	rev judgeRevision,
	policy PublishPolicy,
	clearance domain.QualityClearance,
) (PublishJudgeOutcome, error) {
	if !policy.AIComplianceEnabled {
		return PublishJudgeOutcome{}, j.svc.publishForCompliance(ctx, article.ID(), rev, clearance)
	}
	return j.runCompliance(ctx, article, rev, policy, clearance)
}

func (j publishJudge) runCompliance(
	ctx context.Context,
	article *domain.Article,
	rev judgeRevision,
	policy PublishPolicy,
	clearance domain.QualityClearance,
) (PublishJudgeOutcome, error) {
	if j.svc.compliance == nil {
		return j.settleAIFailure(ctx, article, rev, policy.EffectiveAIFailureAction(), clearance)
	}

	result, err := j.svc.compliance.CheckCompliance(ctx, article.ID(), article.AuthorID())
	if err != nil {
		if apperr.IsCode(err, apperr.CodeAIDailyLimitExceeded) {
			return j.deferComplianceForQuota(ctx, article, rev)
		}
		// 判定失败在内部严格重试一次，不依赖 outbox Event.Attempts。
		result, err = j.svc.compliance.CheckCompliance(ctx, article.ID(), article.AuthorID())
		if err != nil {
			if apperr.IsCode(err, apperr.CodeAIDailyLimitExceeded) {
				return j.deferComplianceForQuota(ctx, article, rev)
			}
			return j.settleAIFailure(ctx, article, rev, policy.EffectiveAIFailureAction(), clearance)
		}
	}

	stale, err := j.svc.isJudgeRevisionStale(ctx, article.ID(), rev)
	if err != nil {
		return PublishJudgeOutcome{}, err
	}
	if stale {
		// 判定期间作者已编辑重投新版本，安静丢弃旧结论，交由新版本的 outbox 事件重判（INV-PUB-005）。
		return PublishJudgeOutcome{}, nil
	}

	if err := j.svc.saveComplianceResult(ctx, article.ID(), result); err != nil {
		return PublishJudgeOutcome{}, err
	}

	switch risk.Normalize(result.Verdict) {
	case risk.VerdictClean:
		return PublishJudgeOutcome{}, j.svc.publishForCompliance(ctx, article.ID(), rev, clearance)
	case risk.VerdictViolation:
		if result.RiskLevel >= autoRejectRiskLevel {
			return PublishJudgeOutcome{}, j.svc.autoRejectForCompliance(ctx, article.ID())
		}
		return PublishJudgeOutcome{}, j.svc.backToReviewForCompliance(ctx, article.ID(), rev, article_review_enum.SourceModelSuspect)
	default:
		// suspect 与任何未知档位一律失败关闭，交人工。
		return PublishJudgeOutcome{}, j.svc.backToReviewForCompliance(ctx, article.ID(), rev, article_review_enum.SourceModelSuspect)
	}
}

func (j publishJudge) settleAIFailure(
	ctx context.Context,
	article *domain.Article,
	rev judgeRevision,
	action string,
	clearance domain.QualityClearance,
) (PublishJudgeOutcome, error) {
	switch action {
	case siteconf.AIFailureDraft:
		demoted, err := j.svc.demoteForComplianceFailure(ctx, article.ID(), rev, "AI 合规判定不可用，已退回草稿")
		if err != nil {
			return PublishJudgeOutcome{}, err
		}
		if demoted {
			if err := j.notifyAuthor(ctx, article, fmt.Sprintf(
				"审核服务暂时不可用，您的文章《%s》已退回草稿。服务恢复后请重新提交，内容无需修改。",
				article.Title(),
			)); err != nil {
				return PublishJudgeOutcome{}, err
			}
		}
		return PublishJudgeOutcome{}, nil
	case siteconf.AIFailureHold:
		deferred, err := j.svc.deferForCompliance(ctx, article.ID(), rev)
		if err != nil {
			return PublishJudgeOutcome{}, err
		}
		if !deferred {
			return PublishJudgeOutcome{}, nil
		}
		at := nextQuotaReviewTime(j.svc.clock.Now())
		return PublishJudgeOutcome{
			RescheduleAt:     &at,
			RescheduleReason: "AI 合规判定不可用，次日自动重试",
		}, nil
	case siteconf.AIFailureRelease:
		j.warnf("AI 合规判定不可用，按站点配置直接放行（该文章没有合规结论）: article=%s", article.ID())
		return PublishJudgeOutcome{}, j.svc.publishForCompliance(ctx, article.ID(), rev, clearance)
	default:
		return PublishJudgeOutcome{}, j.svc.backToReviewForCompliance(ctx, article.ID(), rev, article_review_enum.SourceModelFailure)
	}
}

func (j publishJudge) deferComplianceForQuota(ctx context.Context, article *domain.Article, rev judgeRevision) (PublishJudgeOutcome, error) {
	deferred, err := j.svc.deferForCompliance(ctx, article.ID(), rev)
	if err != nil {
		return PublishJudgeOutcome{}, err
	}
	if !deferred {
		return PublishJudgeOutcome{}, nil
	}
	if err := j.notifyAuthor(ctx, article, fmt.Sprintf(
		"今日的 AI 审核次数已用完，您的文章《%s》将在明日额度恢复后自动重审。重审通过前，读者看不到这篇文章。",
		article.Title(),
	)); err != nil {
		return PublishJudgeOutcome{}, err
	}
	at := nextQuotaReviewTime(j.svc.clock.Now())
	return PublishJudgeOutcome{
		RescheduleAt:     &at,
		RescheduleReason: "AI 合规判定额度已用完，次日自动重审",
	}, nil
}

func (j publishJudge) ensureScore(ctx context.Context, articleID domain.ArticleID) error {
	if j.svc.scoreEnsurer == nil {
		return apperr.New(apperr.CodeArticleScoreUnavailable)
	}
	return j.svc.scoreEnsurer.EnsureScore(ctx, articleID)
}

func (j publishJudge) settleQualityUnavailable(
	ctx context.Context, article *domain.Article, rev judgeRevision, cause error,
) (PublishJudgeOutcome, error) {
	stale, sErr := j.svc.isJudgeRevisionStale(ctx, article.ID(), rev)
	if sErr != nil {
		return PublishJudgeOutcome{}, sErr
	}
	if stale {
		return PublishJudgeOutcome{}, nil
	}
	if j.svc.qualityFailures == nil {
		j.warnf("发布判定：质量失败计数端口未装配，直接转人工避免死信滞留: article=%s cause=%v", article.ID(), cause)
		return PublishJudgeOutcome{}, j.svc.backToReviewForCompliance(ctx, article.ID(), rev, article_review_enum.SourceModelFailure)
	}
	failures, incErr := j.svc.qualityFailures.Increment(ctx, article.ID())
	if incErr != nil {
		j.warnf("发布判定：质量失败计数不可用，直接转人工避免死信滞留: article=%s counterErr=%v cause=%v", article.ID(), incErr, cause)
		return PublishJudgeOutcome{}, j.svc.backToReviewForCompliance(ctx, article.ID(), rev, article_review_enum.SourceModelFailure)
	}
	if failures < scoreEscalateFailures {
		return PublishJudgeOutcome{}, cause
	}
	j.clearFailures(ctx, article.ID())
	return PublishJudgeOutcome{}, j.svc.backToReviewForCompliance(ctx, article.ID(), rev, article_review_enum.SourceModelFailure)
}

func (j publishJudge) clearFailures(ctx context.Context, articleID domain.ArticleID) {
	if j.svc.qualityFailures != nil {
		_ = j.svc.qualityFailures.Clear(ctx, articleID)
	}
}

func (j publishJudge) notifyAuthor(ctx context.Context, article *domain.Article, content string) error {
	if j.svc.publishNotifier == nil {
		return nil
	}
	return j.svc.publishNotifier.NotifyAuthor(ctx, AuthorNotice{
		ReceiverID: article.AuthorID(),
		ActionUser: article.AuthorID(),
		ArticleID:  article.ID(),
		Title:      article.Title(),
		Content:    content,
	})
}

func (j publishJudge) warnf(format string, args ...any) {
	if j.svc.judgeLogger != nil {
		j.svc.judgeLogger.Warnf(format, args...)
	}
}

// nextQuotaReviewTime 是次日零点后 5 分钟 + 0–9 分钟抖动，避免额度恢复瞬间并发洪峰。
func nextQuotaReviewTime(now time.Time) time.Time {
	y, m, d := now.Date()
	next := time.Date(y, m, d, 0, 5, 0, 0, now.Location()).AddDate(0, 0, 1)
	return next.Add(time.Duration(now.UnixNano()%10) * time.Minute)
}
