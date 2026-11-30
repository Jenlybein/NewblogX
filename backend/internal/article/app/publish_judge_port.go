package app

import (
	"context"
	"time"

	"myblogx/internal/article/domain"
)

// 发布判定的消费方窄端口（ADR-0001 / ADR-0030）。
//
// 所有异步发布判定编排收进 article/app 内部，只通过这些窄接口与 AI、Redis 计数、
// 站内信及日志交互；article/app 不认识 *gorm.DB、outboxrelay 或任何其他业务模块。

// ScoreEnsurer 保证文章有一条可用评分记录（缺失时触发补算）。
type ScoreEnsurer interface {
	EnsureScore(ctx context.Context, articleID domain.ArticleID) error
}

// ComplianceChecker 对一篇文章执行一次模型合规判定。
//
// 适配器负责补全调用元数据（作者 ID / 管理员豁免），返回标准化后的 ComplianceResult；
// 额度用尽时返回 apperr.CodeAIDailyLimitExceeded。
type ComplianceChecker interface {
	CheckCompliance(ctx context.Context, articleID domain.ArticleID, authorID domain.UserID) (ComplianceResult, error)
}

// QualityFailureCounter 统计单篇文章连续拿不到质量评分的次数（与 outbox Event.Attempts 解耦）。
type QualityFailureCounter interface {
	Increment(ctx context.Context, articleID domain.ArticleID) (int, error)
	Clear(ctx context.Context, articleID domain.ArticleID) error
}

// AuthorNotice 是发布判定向作者发送的站内信载荷。
type AuthorNotice struct {
	ReceiverID domain.UserID
	ActionUser domain.UserID
	ArticleID  domain.ArticleID
	Title      string
	Content    string
}

// PublishNotifier 发送去重幂等的作者系统通知。
type PublishNotifier interface {
	NotifyAuthor(ctx context.Context, notice AuthorNotice) error
}

// JudgeLogger 是发布判定的最小告警日志口。
type JudgeLogger interface {
	Warnf(format string, args ...any)
}

// PublishJudgeOutcome 是 JudgePendingPublish 的结构化结果。
//
// article/app 不 import outboxrelay：需要延迟重投（额度用尽 / AI 不可用 hold）时，
// 通过 RescheduleAt / RescheduleReason 交由合成根翻译为 outboxrelay.RescheduleError。
type PublishJudgeOutcome struct {
	RescheduleAt     *time.Time
	RescheduleReason string
}

// WithScoreEnsurer 注入异步评分补算端口。
func (s *Service) WithScoreEnsurer(e ScoreEnsurer) *Service {
	s.scoreEnsurer = e
	return s
}

// WithComplianceChecker 注入 AI 合规判定端口。
func (s *Service) WithComplianceChecker(c ComplianceChecker) *Service {
	s.compliance = c
	return s
}

// WithQualityFailureCounter 注入评分连续失败计数端口。
func (s *Service) WithQualityFailureCounter(c QualityFailureCounter) *Service {
	s.qualityFailures = c
	return s
}

// WithPublishNotifier 注入发布判定作者通知端口。
func (s *Service) WithPublishNotifier(n PublishNotifier) *Service {
	s.publishNotifier = n
	return s
}

// WithJudgeLogger 注入发布判定告警日志口。
func (s *Service) WithJudgeLogger(l JudgeLogger) *Service {
	s.judgeLogger = l
	return s
}
