package app

import (
	siteconf "myblogx/conf/site"
	"myblogx/internal/article/domain"
)

// PublishPolicy 是文章发布链路（同步提交 + 异步发布判定）共用的运行时策略快照。
//
// 收成单一结构体并由 PublishPolicyReader 注入 Service，消除两处漂移：
//   - HTTP handler 不再逐字段把 6 个站点开关抄进 CreateArticleCmd / UpdateArticleCmd；
//   - 同步落点（decideSubmit）与异步发布判定（publishJudge）共用 NeedsAsyncJudge，
//     杜绝"同步落 visible、异步因不是 pending_review 直接早退"的分歧（ADR-0030 / ADR-0037）。
type PublishPolicy struct {
	SkipExamining       bool
	WritePolicy         domain.WritePolicy
	QualityGate         QualityGatePolicy
	TagLimit            int
	ScoreEnabled        bool
	AIComplianceEnabled bool
	AIFailureAction     string
}

// EffectiveQualityGateEnabled 表示质量闸门当前是否真正生效。
//
// ADR-0037 §3：score_enabled=false 时没有评分判据，质量闸门必然关闭。
func (p PublishPolicy) EffectiveQualityGateEnabled() bool {
	return p.ScoreEnabled && p.QualityGate.Enabled
}

// NeedsDeferredQualityGate 表示提交后是否需要异步质量闸门判定。
func (p PublishPolicy) NeedsDeferredQualityGate() bool {
	return !p.SkipExamining && p.EffectiveQualityGateEnabled() && p.QualityGate.Deferred
}

// NeedsSyncQualityGate 表示提交时是否需要同步质量闸门判定（仅保留给非 Deferred 场景与单测）。
func (p PublishPolicy) NeedsSyncQualityGate() bool {
	return p.EffectiveQualityGateEnabled() && !p.QualityGate.Deferred
}

// NeedsAsyncJudge 是同步落点与异步发布判定共用的唯一分流口径：
// 只有在没有任何待执行的异步机器判据时（免审核，或异步质量闸门关闭 AND AI 合规判定关闭），
// 提交才直接落 Published + visible；否则落 Published + pending_review 交异步发布判定。
func (p PublishPolicy) NeedsAsyncJudge() bool {
	if p.SkipExamining {
		return false
	}
	return p.NeedsDeferredQualityGate() || p.AIComplianceEnabled
}

// EffectiveAIFailureAction 返回收敛后的 AI 不可用落点（未知或空串回落 manual）。
func (p PublishPolicy) EffectiveAIFailureAction() string {
	switch p.AIFailureAction {
	case siteconf.AIFailureDraft, siteconf.AIFailureHold, siteconf.AIFailureRelease, siteconf.AIFailureManual:
		return p.AIFailureAction
	default:
		return siteconf.AIFailureManual
	}
}

// PublishPolicyReader 现读站点发布策略（由使用方定义，装配层实现）。
type PublishPolicyReader interface {
	PublishPolicy() PublishPolicy
}

// PublishPolicyFunc 是函数形式的 PublishPolicyReader 适配器。
type PublishPolicyFunc func() PublishPolicy

// PublishPolicy 实现 PublishPolicyReader。
func (f PublishPolicyFunc) PublishPolicy() PublishPolicy {
	return f()
}

// resolveCommandPublishPolicy 解析命令侧发布策略：
// 注入了 PublishPolicyReader 时一律现读端口；未注入（纯单元测试）时回退到命令自带字段。
func (s *Service) resolveCommandPublishPolicy(fallback PublishPolicy) PublishPolicy {
	if s.publishPolicy != nil {
		return s.publishPolicy.PublishPolicy()
	}
	if fallback.AIFailureAction == "" {
		fallback.AIFailureAction = siteconf.AIFailureManual
	}
	return fallback
}

// publishPolicyForCreate 解析创建文章使用的发布策略。
func (s *Service) publishPolicyForCreate(cmd CreateArticleCmd) PublishPolicy {
	return s.resolveCommandPublishPolicy(PublishPolicy{
		SkipExamining:       cmd.SkipExamining,
		WritePolicy:         cmd.Policy,
		QualityGate:         cmd.QualityGate,
		TagLimit:            cmd.TagLimit,
		ScoreEnabled:        cmd.ScoreEnabled,
		AIComplianceEnabled: cmd.AIComplianceEnabled,
	})
}

// publishPolicyForUpdate 解析更新文章使用的发布策略。
func (s *Service) publishPolicyForUpdate(cmd UpdateArticleCmd) PublishPolicy {
	return s.resolveCommandPublishPolicy(PublishPolicy{
		SkipExamining:       cmd.SkipExamining,
		WritePolicy:         cmd.Policy,
		QualityGate:         cmd.QualityGate,
		TagLimit:            cmd.TagLimit,
		ScoreEnabled:        cmd.ScoreEnabled,
		AIComplianceEnabled: cmd.AIComplianceEnabled,
	})
}

// QualityGatePolicy 返回当前生效的质量闸门策略（供审核列表与人工审批记录放行线）。
func (s *Service) QualityGatePolicy() QualityGatePolicy {
	return s.currentPublishPolicy().QualityGate
}

// currentPublishPolicy 供异步发布判定现读策略；未注入端口时按最保守口径兜底
// （评分开 + AI 合规开 + 失败转人工），绝不因装配缺失静默放行。
func (s *Service) currentPublishPolicy() PublishPolicy {
	if s.publishPolicy != nil {
		return s.publishPolicy.PublishPolicy()
	}
	return PublishPolicy{
		ScoreEnabled:        true,
		AIComplianceEnabled: true,
		AIFailureAction:     siteconf.AIFailureManual,
	}
}
