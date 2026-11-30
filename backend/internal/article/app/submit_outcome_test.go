package app

import (
	"testing"

	"myblogx/internal/article/domain"
)

// TestDecideSubmit_全组合 钉住同步落点与异步发布判定共用的决策矩阵（ADR-0030 / ADR-0037）。
//
// 核心不变量：只有在没有任何待执行的异步机器判据时（免审核，或异步质量闸门关 AND AI 合规关），
// 提交才直接落 Published + visible；只要有任一异步机器判据开启，必须落 Published + pending_review。
func TestDecideSubmit_全组合(t *testing.T) {
	t.Parallel()

	deferredGate := QualityGatePolicy{Enabled: true, Deferred: true}
	syncGate := QualityGatePolicy{Enabled: true, Deferred: false}

	cases := []struct {
		name           string
		policy         PublishPolicy
		gateRejected   bool
		riskRejected   bool
		wantStatus     domain.Status
		wantVisibility domain.Visibility
		wantRejected   bool
	}{
		{
			name:           "风险命中优先于一切：即便免审核 + 两关全关，也落已拒绝",
			policy:         PublishPolicy{SkipExamining: true, ScoreEnabled: false, AIComplianceEnabled: false},
			riskRejected:   true,
			wantStatus:     domain.StatusRejected,
			wantVisibility: domain.VisibilityVisible,
			wantRejected:   true,
		},
		{
			name:           "质量不达标落草稿（即便免审核开启也不放行）",
			policy:         PublishPolicy{SkipExamining: true, ScoreEnabled: true, AIComplianceEnabled: true},
			gateRejected:   true,
			wantStatus:     domain.StatusDraft,
			wantVisibility: domain.VisibilityVisible,
		},
		{
			name:           "免审核 ⇒ 直接可见（异步闸门 + AI 合规都开也直接可见）",
			policy:         PublishPolicy{SkipExamining: true, ScoreEnabled: true, QualityGate: deferredGate, AIComplianceEnabled: true},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityVisible,
		},
		{
			name:           "评分关 + AI 关 ⇒ 无异步判据，直接可见",
			policy:         PublishPolicy{ScoreEnabled: false, AIComplianceEnabled: false},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityVisible,
		},
		{
			name:           "评分开但闸门关 + AI 关 ⇒ 无异步判据，直接可见",
			policy:         PublishPolicy{ScoreEnabled: true, QualityGate: QualityGatePolicy{Enabled: false, Deferred: true}, AIComplianceEnabled: false},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityVisible,
		},
		{
			name:           "回归 Bug B1：异步质量闸门开 + AI 合规关 ⇒ 必须落 pending_review 等异步质量闸门",
			policy:         PublishPolicy{ScoreEnabled: true, QualityGate: deferredGate, AIComplianceEnabled: false},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityPendingReview,
		},
		{
			name:           "回归 Bug B2：评分关 + AI 合规开 ⇒ 必须落 pending_review 等异步 AI 合规判定",
			policy:         PublishPolicy{ScoreEnabled: false, QualityGate: deferredGate, AIComplianceEnabled: true},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityPendingReview,
		},
		{
			name:           "评分开但闸门关 + AI 合规开 ⇒ 必须落 pending_review 等异步 AI 合规判定",
			policy:         PublishPolicy{ScoreEnabled: true, QualityGate: QualityGatePolicy{Enabled: false, Deferred: true}, AIComplianceEnabled: true},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityPendingReview,
		},
		{
			name:           "异步质量闸门开 + AI 合规开 ⇒ 落 pending_review",
			policy:         PublishPolicy{ScoreEnabled: true, QualityGate: deferredGate, AIComplianceEnabled: true},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityPendingReview,
		},
		{
			name:           "同步质量闸门已过 + AI 合规关 ⇒ 无剩余异步判据，直接可见",
			policy:         PublishPolicy{ScoreEnabled: true, QualityGate: syncGate, AIComplianceEnabled: false},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityVisible,
		},
		{
			name:           "同步质量闸门已过 + AI 合规开 ⇒ 落 pending_review 等异步 AI 合规判定",
			policy:         PublishPolicy{ScoreEnabled: true, QualityGate: syncGate, AIComplianceEnabled: true},
			wantStatus:     domain.StatusPublished,
			wantVisibility: domain.VisibilityPendingReview,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outcome := decideSubmit(tc.policy, tc.gateRejected, tc.riskRejected)
			if outcome.Status != tc.wantStatus || outcome.Visibility != tc.wantVisibility {
				t.Fatalf("落点期望 %s/%s，实际 %s/%s",
					tc.wantStatus, tc.wantVisibility, outcome.Status, outcome.Visibility)
			}
			if outcome.Rejected != tc.wantRejected {
				t.Fatalf("Rejected 期望 %v，实际 %v", tc.wantRejected, outcome.Rejected)
			}
		})
	}
}
