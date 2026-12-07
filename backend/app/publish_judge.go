package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	siteconf "myblogx/conf/site"
	aipkg "myblogx/internal/ai"
	aiapp "myblogx/internal/ai/app"
	"myblogx/internal/apperr"
	articleapp "myblogx/internal/article/app"
	articledomain "myblogx/internal/article/domain"
	outboxrelay "myblogx/internal/platform/cdc/outboxrelay"
	sitecfg "myblogx/internal/platform/config"

	"github.com/go-redis/redis/v8"
	"github.com/sirupsen/logrus"
)

const (
	scoreWaitTimeout      = 60 * time.Second
	scoreFailureKeyPrefix = "article:quality:fail:"
	scoreFailureTTL       = 6 * time.Hour
)

// publishJudgeSubscriber 是发布判定的薄适配器：把发件箱事件交给 article/app.Service.JudgePendingPublish，
// 并把返回的重调度意图翻译为 outboxrelay.RescheduleError。
//
// 所有编排（评分 → 质量闸门 → 合规判定 → 公开可见）全部在 internal/article/app 内部完成，
// 合成根不再持有业务分支、裸 SQL 或多份 service 构造。
func publishJudgeSubscriber(infra *Infra) outboxrelay.Subscriber {
	return func(ctx context.Context, e outboxrelay.Event) error {
		if infra == nil || infra.DB == nil || e.AggregateID.IsZero() {
			return nil
		}
		outcome, err := newArticleService(infra).JudgePendingPublish(ctx, e.AggregateID)
		if err != nil {
			return err
		}
		if outcome.RescheduleAt != nil {
			return &outboxrelay.RescheduleError{
				At:     *outcome.RescheduleAt,
				Reason: outcome.RescheduleReason,
			}
		}
		return nil
	}
}

// effectivePublishPolicyReader 把站点生效配置适配为 article/app 的 PublishPolicyReader。
//
// 同步提交与异步发布判定共用这一份读端口，保证两处永远看到一致的运行时开关。
type effectivePublishPolicyReader struct {
	effective *sitecfg.EffectiveConfig
}

func (r effectivePublishPolicyReader) PublishPolicy() articleapp.PublishPolicy {
	if r.effective == nil {
		// 装配缺失时保守兜底：评分与合规开启、失败转人工、写作权限按默认值开放。
		return articleapp.PublishPolicy{
			WritePolicy: articledomain.WritePolicy{
				AllowNonAdminPublish: true,
				AllowNonAdminDraft:   true,
			},
			ScoreEnabled:        true,
			AIComplianceEnabled: true,
			AIFailureAction:     siteconf.AIFailureManual,
		}
	}
	a := r.effective.Article()
	gate := a.QualityGate.Effective()
	return articleapp.PublishPolicy{
		SkipExamining: a.SkipExamining,
		WritePolicy: articledomain.WritePolicy{
			AllowNonAdminPublish: a.AllowNonAdminPublish,
			AllowNonAdminDraft:   a.AllowNonAdminDraft,
		},
		QualityGate: articleapp.QualityGatePolicy{
			Enabled:            gate.Enabled,
			Deferred:           true,
			PassScore:          gate.PassScore,
			GrayBandWidth:      gate.GrayBandWidth,
			BandPoorMax:        gate.BandPoorMax,
			BandUnqualifiedMax: gate.BandUnqualifiedMax,
			BandNormalMax:      gate.BandNormalMax,
			BandGoodMax:        gate.BandGoodMax,
		},
		TagLimit:            a.MaxTagsPerArticle,
		ScoreEnabled:        a.ScoreEnabled,
		AIComplianceEnabled: a.AIComplianceEnabled,
		AIFailureAction:     a.AIFailureAction,
	}
}

// aiScoreEnsurer 把 AI 模块的补评分能力适配为 article/app.ScoreEnsurer。
type aiScoreEnsurer struct {
	ai *aiapp.Service
}

func (e aiScoreEnsurer) EnsureScore(ctx context.Context, articleID articledomain.ArticleID) error {
	if e.ai == nil {
		return apperr.New(apperr.CodeArticleScoreUnavailable)
	}
	waitCtx, cancel := context.WithTimeout(ctx, scoreWaitTimeout)
	defer cancel()
	if err := e.ai.EnsureScoreIfMissing(waitCtx, articleID.Uint64()); err != nil {
		return apperr.Wrap(apperr.CodeArticleScoreUnavailable, err)
	}
	return nil
}

// aiComplianceChecker 把 AI 模块的合规判定能力适配为 article/app.ComplianceChecker。
type aiComplianceChecker struct {
	infra *Infra
	ai    *aiapp.Service
}

func (c aiComplianceChecker) CheckCompliance(
	ctx context.Context, articleID articledomain.ArticleID, authorID articledomain.UserID,
) (articleapp.ComplianceResult, error) {
	if c.ai == nil {
		return articleapp.ComplianceResult{}, apperr.New(apperr.CodeAIServiceOff)
	}
	isAdmin, err := userIsAdmin(ctx, c.infra, authorID)
	if err != nil {
		return articleapp.ComplianceResult{}, err
	}
	checkCtx := aipkg.WithCallMeta(ctx, aipkg.CallMeta{
		UserID:  authorID,
		IsAdmin: isAdmin,
	})
	result, err := c.ai.CheckArticleCompliance(checkCtx, articleID.Uint64())
	if err != nil {
		return articleapp.ComplianceResult{}, err
	}
	return articleapp.ComplianceResult{
		Verdict:       result.Verdict,
		RiskLevel:     result.RiskLevel,
		Categories:    result.Categories,
		Reasons:       result.Reasons,
		PromptVersion: result.PromptVersion,
		ModelName:     result.ModelName,
	}, nil
}

// redisQualityFailureCounter 用 Redis 记录单篇文章连续拿不到质量评分的次数。
type redisQualityFailureCounter struct {
	redis *redis.Client
}

func (c redisQualityFailureCounter) Increment(ctx context.Context, articleID articledomain.ArticleID) (int, error) {
	if c.redis == nil {
		return 0, errors.New("redis quality failure counter unavailable")
	}
	key := scoreFailureKeyPrefix + articleID.String()
	pipe := c.redis.Pipeline()
	incr := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, scoreFailureTTL)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return 0, err
	}
	return int(incr.Val()), nil
}

func (c redisQualityFailureCounter) Clear(ctx context.Context, articleID articledomain.ArticleID) error {
	if c.redis == nil {
		return nil
	}
	return c.redis.Del(ctx, scoreFailureKeyPrefix+articleID.String()).Err()
}

// dedupPublishNotifier 把发布判定通知转发给全仓唯一的幂等去重系统通知实现。
type dedupPublishNotifier struct {
	infra *Infra
}

func (n dedupPublishNotifier) NotifyAuthor(ctx context.Context, notice articleapp.AuthorNotice) error {
	return sendDedupSystemNotice(
		ctx, n.infra,
		notice.ReceiverID, notice.ActionUser,
		notice.Title, fmt.Sprintf("/article/%s", notice.ArticleID),
		notice.Content,
	)
}

// judgeLoggerAdapter 把 logrus 适配为 article/app.JudgeLogger。
type judgeLoggerAdapter struct {
	logger *logrus.Logger
}

func (l judgeLoggerAdapter) Warnf(format string, args ...any) {
	if l.logger != nil {
		l.logger.Warnf(format, args...)
	}
}
