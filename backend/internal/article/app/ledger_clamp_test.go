package app_test

import (
	"context"
	"testing"

	"myblogx/internal/article/app"
	"myblogx/internal/article/domain"
	"myblogx/internal/kernel/ctype"
)

// TestCountLedgerAuthoritativeClampsNegativesToZero 覆盖 INV-LEDGER-003 / INV-LEDGER-009：
// 当 :syncing 刷盘窗口内 +1 已被 RENAME 移走而取消点赞将 -1 写入 active hash 时，
// CountLedger.Authoritative 必须将负值钳位到 0，不得把 -1 泄露到详情/列表/写响应。
func TestCountLedgerAuthoritativeClampsNegativesToZero(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, repos, _ := newService(t)
	id := domain.ArticleID(ctype.NewID(56510))
	counters := repos.FakeCounters()
	if err := counters.Add(ctx, id, domain.Counters{
		View:    -2,
		Digg:    -1,
		Comment: -1,
		Favor:   -3,
	}); err != nil {
		t.Fatalf("seed negative delta: %v", err)
	}

	ledger := app.NewCountLedger(counters)
	got, err := ledger.Authoritative(ctx, map[domain.ArticleID]domain.Counters{
		id: {View: 0, Digg: 0, Comment: 0, Favor: 0},
	})
	if err != nil {
		t.Fatalf("Authoritative: %v", err)
	}
	c := got[id]
	if c.View != 0 || c.Digg != 0 || c.Comment != 0 || c.Favor != 0 {
		t.Fatalf("expected negative sums clamped to 0, got %+v", c)
	}
}
