package app_test

import (
	"strings"
	"testing"

	"myblogx/conf"
	confsite "myblogx/conf/site"
	"myblogx/internal/apperr"
	siteapp "myblogx/internal/site/app"
	"myblogx/internal/site/apptest"
)

// 2026-11-28 / ADR-0037 §6.1：聚合端点在单次 Mutate 事务内完成校验、归一化与两段原子落库。

func strPtr(s string) *string { return &s }

// TestUpdateArticleReview评分关时强制关闸门 钉住 D3（闸门强写在后端）。
func TestUpdateArticleReview评分关时强制关闸门(t *testing.T) {
	env := newEnv()
	env.Service.UpdateSite(conf.Site{
		Article: confsite.Article{
			QualityGate:         confsite.QualityGate{Enabled: true, PassScore: 50},
			ScoreEnabled:        false,
			AIComplianceEnabled: true,
		},
	})

	if err := env.Service.UpdateArticleReview(&confsite.Article{
		QualityGate:         confsite.QualityGate{Enabled: true, PassScore: 50},
		ScoreEnabled:        false,
		AIComplianceEnabled: true,
	}, nil); err != nil {
		t.Fatalf("保存失败: %v", err)
	}

	got := env.Service.AdminSite().Article
	if got.ScoreEnabled {
		t.Fatal("score_enabled=false 不该被写回 true")
	}
	if got.QualityGate.Enabled {
		t.Fatal("评分关掉时闸门必须被强写为 false（没有判据的闸门只会把所有投稿拒掉）")
	}
}

// TestUpdateArticleReview评分关时重新开闸门也不生效 钉住"重新开评分时闸门不自动复活"。
func TestUpdateArticleReview评分关时重新开闸门也不生效(t *testing.T) {
	env := newEnv()
	if err := env.Service.UpdateArticleReview(&confsite.Article{
		QualityGate:  confsite.QualityGate{Enabled: true},
		ScoreEnabled: false,
	}, nil); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if env.Service.AdminSite().Article.QualityGate.Enabled {
		t.Fatal("评分关闭时，即便请求体写 true，闸门也必须落库为 false")
	}
}

// TestUpdateArticleReview闸门开但AI不可用时报错 钉住 D3 的第二半：
// 闸门失败关闭，叠上 AI 不可用就等于"所有投稿都被拒"。
func TestUpdateArticleReview闸门开但AI不可用时报错(t *testing.T) {
	env := apptest.NewEnvWithAIReady(func() bool { return false })

	err := env.Service.UpdateArticleReview(&confsite.Article{
		QualityGate:  confsite.QualityGate{Enabled: true},
		ScoreEnabled: true,
	}, nil)
	if err == nil {
		t.Fatal("AI 不可用 + 闸门开启时必须拒绝保存")
	}
	if !strings.Contains(userMessage(err), "需要先启用 AI") {
		t.Fatalf("拒绝理由应说清 AI 不可用，实际 %v", err)
	}
}

// TestUpdateArticleReview非法落点被拒 钉住四档校验。
func TestUpdateArticleReview非法落点被拒(t *testing.T) {
	env := newEnv()
	err := env.Service.UpdateArticleReview(&confsite.Article{
		ScoreEnabled:        true,
		AIComplianceEnabled: true,
		AIFailureAction:     "auto", // 不在四档之内
	}, nil)
	if err == nil {
		t.Fatal("非法 ai_failure_action 必须被拒绝")
	}
	if !apperr.IsCode(err, apperr.CodeSiteArticleInvalid) {
		t.Fatalf("应报 article 段错误码，实际 %v", err)
	}
}

// TestUpdateArticleReview两段非法时一段都不写 钉住同事务原子性。
func TestUpdateArticleReview两段非法时一段都不写(t *testing.T) {
	env := newEnv()
	before := env.Service.AdminSite().Article.ScoreEnabled

	err := env.Service.UpdateArticleReview(
		&confsite.Article{ScoreEnabled: true, AIComplianceEnabled: true},
		&siteapp.AutoDisposePatch{
			// 观察档没有 reject：合法值是 release / draft。
			BlockAction: strPtr("release"),
			WatchAction: strPtr("reject"),
		},
	)
	if err == nil {
		t.Fatal("观察档 reject 必须被拒绝（观察词没有禁用这一档）")
	}
	if !apperr.IsCode(err, apperr.CodeSiteContentFilterInvalid) {
		t.Fatalf("应报 content_filter 段错误码，实际 %v", err)
	}
	if got := env.Service.AdminSite().Article.ScoreEnabled; got != before {
		t.Fatalf("site 段不该被写入（原子回滚），实际 %v", got)
	}
}

// TestUpdateArticleReview只传处置时词表不动 钉住两段互不覆盖。
func TestUpdateArticleReview只传处置时词表不动(t *testing.T) {
	env := newEnv()
	if err := env.Service.UpdateContentFilter(conf.ContentFilter{
		Words: []conf.ContentFilterWord{{Word: "冰毒", Tier: "block", Category: "drugs"}},
		AutoDispose: conf.ContentFilterAutoDispose{
			BlockAction: "release",
			WatchAction: "release",
		},
	}); err != nil {
		t.Fatalf("预置失败: %v", err)
	}

	if err := env.Service.UpdateArticleReview(
		nil,
		&siteapp.AutoDisposePatch{
			BlockAction: strPtr("draft"),
			WatchAction: strPtr("draft"),
		},
	); err != nil {
		t.Fatalf("保存失败: %v", err)
	}

	got := env.Service.AdminContentFilter()
	if got.AutoDispose.BlockAction != "draft" || got.AutoDispose.WatchAction != "draft" {
		t.Fatalf("处置应被写入，实际 %+v", got.AutoDispose)
	}
	if len(got.Words) != 1 {
		t.Fatalf("词表应原样保留，实际 %v", got.Words)
	}
}

// TestUpdateArticleReview旧值mask升级成release 钉住 D7 的保存侧升级。
func TestUpdateArticleReview旧值mask升级成release(t *testing.T) {
	env := newEnv()
	if err := env.Service.UpdateArticleReview(
		nil,
		&siteapp.AutoDisposePatch{
			BlockAction: strPtr("mask"),
			WatchAction: strPtr("mask"),
		},
	); err != nil {
		t.Fatalf("旧值 mask 应被接受并升级，实际报错 %v", err)
	}
	got := env.Service.AdminContentFilter().AutoDispose
	if got.BlockAction != siteapp.ContentFilterActionRelease || got.WatchAction != siteapp.ContentFilterActionRelease {
		t.Fatalf("旧值 mask 应升级成 release，实际 %+v", got)
	}
}
