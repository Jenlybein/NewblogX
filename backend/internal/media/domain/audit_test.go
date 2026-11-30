package domain_test

import (
	"testing"

	"myblogx/internal/media/domain"
)

func TestStatusDisplayableAndAttachable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status      domain.Status
		displayable bool
		attachable  bool
	}{
		{domain.StatusUnknown, false, false},
		{domain.StatusPass, true, true},
		{domain.StatusPending, false, true},
		{domain.StatusReviewing, false, true},
		{domain.StatusBlocked, false, false},
		{domain.StatusDeleted, false, false},
		{domain.StatusOrphaned, false, false},
	}

	for _, tc := range cases {
		if got := tc.status.Displayable(); got != tc.displayable {
			t.Errorf("%s.Displayable() = %v, want %v", tc.status, got, tc.displayable)
		}
		if got := tc.status.Attachable(); got != tc.attachable {
			t.Errorf("%s.Attachable() = %v, want %v", tc.status, got, tc.attachable)
		}
	}
}

func TestConfigGateActive(t *testing.T) {
	t.Parallel()

	if (domain.Config{AuditEnabled: false, AuditGateEnabled: true}).GateActive() {
		t.Fatal("AuditEnabled=false 时闸门不应生效")
	}
	if (domain.Config{AuditEnabled: true, AuditGateEnabled: false}).GateActive() {
		t.Fatal("AuditGateEnabled=false 时闸门不应生效")
	}
	if !(domain.Config{AuditEnabled: true, AuditGateEnabled: true}).GateActive() {
		t.Fatal("两个开关同开时闸门应生效")
	}
}

func TestStatusCanTransition_AutomatedLattice(t *testing.T) {
	t.Parallel()

	autoSources := []domain.AuditSource{
		domain.AuditSourceCallback,
		domain.AuditSourcePendingCallback,
		domain.AuditSourceActive,
	}

	cases := []struct {
		name string
		cur  domain.Status
		next domain.Status
		want bool
	}{
		// pending 接受任何有效自动结论
		{"pending->pass", domain.StatusPending, domain.StatusPass, true},
		{"pending->review", domain.StatusPending, domain.StatusReviewing, true},
		{"pending->block", domain.StatusPending, domain.StatusBlocked, true},
		{"pending->pending", domain.StatusPending, domain.StatusPending, false},
		{"pending->unknown", domain.StatusPending, domain.StatusUnknown, false},
		{"pending->deleted", domain.StatusPending, domain.StatusDeleted, false},

		// 历史 unknown 接受自动结论
		{"unknown->pass", domain.StatusUnknown, domain.StatusPass, true},
		{"unknown->review", domain.StatusUnknown, domain.StatusReviewing, true},
		{"unknown->block", domain.StatusUnknown, domain.StatusBlocked, true},

		// 已有结论严格按 block > review > pass 单调升级
		{"pass->review", domain.StatusPass, domain.StatusReviewing, true},
		{"pass->block", domain.StatusPass, domain.StatusBlocked, true},
		{"pass->pending", domain.StatusPass, domain.StatusPending, false},
		{"pass->pass", domain.StatusPass, domain.StatusPass, false},

		{"review->block", domain.StatusReviewing, domain.StatusBlocked, true},
		{"review->pass_forbidden", domain.StatusReviewing, domain.StatusPass, false},
		{"review->pending_forbidden", domain.StatusReviewing, domain.StatusPending, false},
		{"review->review", domain.StatusReviewing, domain.StatusReviewing, false},

		// block 终局
		{"block->pass", domain.StatusBlocked, domain.StatusPass, false},
		{"block->review", domain.StatusBlocked, domain.StatusReviewing, false},
		{"block->pending", domain.StatusBlocked, domain.StatusPending, false},
		{"block->block", domain.StatusBlocked, domain.StatusBlocked, false},

		// deleted / orphaned 不接受自动审核覆盖
		{"deleted->pass", domain.StatusDeleted, domain.StatusPass, false},
		{"deleted->block", domain.StatusDeleted, domain.StatusBlocked, false},
		{"orphaned->pass", domain.StatusOrphaned, domain.StatusPass, false},
		{"orphaned->review", domain.StatusOrphaned, domain.StatusReviewing, false},
	}

	for _, src := range autoSources {
		for _, tc := range cases {
			if got := tc.cur.CanTransition(tc.next, src); got != tc.want {
				t.Errorf("source=%s %s (%s->%s) = %v, want %v", src, tc.name, tc.cur, tc.next, got, tc.want)
			}
		}
	}
}

func TestStatusCanTransition_TimeoutAndManual(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		cur    domain.Status
		next   domain.Status
		source domain.AuditSource
		want   bool
	}{
		// timeout 只把 pending 推进 review
		{"timeout pending->review", domain.StatusPending, domain.StatusReviewing, domain.AuditSourceTimeout, true},
		{"timeout review->review", domain.StatusReviewing, domain.StatusReviewing, domain.AuditSourceTimeout, false},
		{"timeout pass->review", domain.StatusPass, domain.StatusReviewing, domain.AuditSourceTimeout, false},
		{"timeout block->review", domain.StatusBlocked, domain.StatusReviewing, domain.AuditSourceTimeout, false},
		{"timeout pending->block", domain.StatusPending, domain.StatusBlocked, domain.AuditSourceTimeout, false},

		// manual approve
		{"manual pending->pass", domain.StatusPending, domain.StatusPass, domain.AuditSourceManual, true},
		{"manual review->pass", domain.StatusReviewing, domain.StatusPass, domain.AuditSourceManual, true},
		{"manual block->pass", domain.StatusBlocked, domain.StatusPass, domain.AuditSourceManual, false},
		{"manual pass->pass", domain.StatusPass, domain.StatusPass, domain.AuditSourceManual, false},
		{"manual deleted->pass", domain.StatusDeleted, domain.StatusPass, domain.AuditSourceManual, false},
		{"manual unknown->pass", domain.StatusUnknown, domain.StatusPass, domain.AuditSourceManual, false},

		// manual reject
		{"manual pending->block", domain.StatusPending, domain.StatusBlocked, domain.AuditSourceManual, true},
		{"manual review->block", domain.StatusReviewing, domain.StatusBlocked, domain.AuditSourceManual, true},
		{"manual pass->block", domain.StatusPass, domain.StatusBlocked, domain.AuditSourceManual, true},
		{"manual block->block", domain.StatusBlocked, domain.StatusBlocked, domain.AuditSourceManual, false},
		{"manual pending->review", domain.StatusPending, domain.StatusReviewing, domain.AuditSourceManual, false},

		// unknown source
		{"unknown source", domain.StatusPending, domain.StatusPass, domain.AuditSource("other"), false},
	}

	for _, tc := range cases {
		if got := tc.cur.CanTransition(tc.next, tc.source); got != tc.want {
			t.Errorf("%s (%s->%s, %s) = %v, want %v", tc.name, tc.cur, tc.next, tc.source, got, tc.want)
		}
	}
}
