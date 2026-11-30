package domain

import (
	"errors"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
)

func TestPublishForComplianceRequiresValidClearance(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	makePending := func() *Article {
		return Restore(RestoreParams{
			ID:         ctype.NewID(100),
			AuthorID:   ctype.NewID(10),
			Title:      "测试文章",
			Content:    "正文",
			Status:     StatusPublished,
			Visibility: VisibilityPendingReview,
			CreatedAt:  now,
			UpdatedAt:  now,
		})
	}

	// 零值凭据必须被拒绝。
	a := makePending()
	if err := a.PublishForCompliance(now, QualityClearance{}); !errors.Is(err, ErrQualityNotApproved) {
		t.Fatalf("零值 QualityClearance 应返回 ErrQualityNotApproved，实际 %v", err)
	}
	if a.Visibility() != VisibilityPendingReview {
		t.Fatalf("拒绝后可见性不应变化，实际 %s", a.Visibility())
	}

	// 闸门通过凭据放行。
	if err := a.PublishForCompliance(now, QualityClearancePassed()); err != nil {
		t.Fatalf("QualityClearancePassed 应放行: %v", err)
	}
	if a.Visibility() != VisibilityVisible {
		t.Fatalf("放行后可见性应为 visible，实际 %s", a.Visibility())
	}

	// 闸门未配置凭据放行。
	b := makePending()
	if err := b.PublishForCompliance(now, QualityClearanceNotConfigured()); err != nil {
		t.Fatalf("QualityClearanceNotConfigured 应放行: %v", err)
	}
	if b.Visibility() != VisibilityVisible {
		t.Fatalf("放行后可见性应为 visible，实际 %s", b.Visibility())
	}
}
