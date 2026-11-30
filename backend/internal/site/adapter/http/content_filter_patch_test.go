package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"myblogx/conf"
	siteapp "myblogx/internal/site/app"
	"myblogx/internal/site/apptest"
)

// 2026-11-28 / ADR-0037 §6.2：PUT /site/content_filter 的字段级补丁语义（经真实 HTTP 入口验证）。
//
// 这一段的字段分给两个页面写：词表页管 words / whitelist / whitelist_phrases / retain_days，
// 关键词命中处理子页管 auto_dispose。缺键保留现值，空数组等零值显式覆盖。

func newContentFilterRouter(t *testing.T) (*gin.Engine, *siteapp.Service) {
	t.Helper()

	env := apptest.NewEnv(conf.Site{}, conf.AI{}, "v1.2.3", "")
	if err := env.Service.UpdateContentFilter(conf.ContentFilter{
		Words:            []conf.ContentFilterWord{{Word: "冰毒", Tier: "block", Category: "drugs"}},
		Whitelist:        []string{"独立"},
		WhitelistPhrases: []string{"安全套接层"},
		RetainDays:       180,
		AutoDispose: conf.ContentFilterAutoDispose{
			BlockAction:   conf.ContentFilterActionReject,
			WatchAction:   conf.ContentFilterActionDraft,
			CommentAction: conf.ContentFilterActionRelease,
		},
	}); err != nil {
		t.Fatalf("预置 content_filter 失败: %v", err)
	}

	h := NewHandler(env.Service, nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.PUT("/api/site/content_filter", h.UpdateContentFilterSection)
	return r, env.Service
}

func putContentFilter(t *testing.T, r *gin.Engine, body string) (int, int, string) {
	t.Helper()

	req := httptest.NewRequest(http.MethodPut, "/api/site/content_filter", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	var envelope struct {
		Code float64 `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
	return rec.Code, int(envelope.Code), rec.Body.String()
}

// TestContentFilterPatch只写传了的键 钉住"缺键保留现值"。
func TestContentFilterPatch只写传了的键(t *testing.T) {
	t.Parallel()

	r, svc := newContentFilterRouter(t)
	status, code, body := putContentFilter(t, r, `{
		"words": [],
		"retain_days": 90,
		"whitelist": ["独立", "进程"],
		"whitelist_phrases": []
	}`)
	if status != http.StatusOK || code != 0 {
		t.Fatalf("保存应成功: status=%d code=%d body=%s", status, code, body)
	}

	got := svc.AdminContentFilter()
	if len(got.Words) != 0 {
		t.Fatalf("words 应被覆盖成空表，实际 %d 条", len(got.Words))
	}
	if got.RetainDays != 90 {
		t.Fatalf("retain_days 应被覆盖成 90，实际 %d", got.RetainDays)
	}
	if len(got.Whitelist) != 2 {
		t.Fatalf("whitelist 应被覆盖成 2 条，实际 %v", got.Whitelist)
	}
	// 未传的 auto_dispose 必须原样保留。
	if got.AutoDispose.BlockAction != conf.ContentFilterActionReject ||
		got.AutoDispose.WatchAction != conf.ContentFilterActionDraft {
		t.Fatalf("未传的 auto_dispose 不该被改动，实际 %+v", got.AutoDispose)
	}
}

// TestContentFilterPatch只传处置时词表不动 钉住反方向的隔离。
func TestContentFilterPatch只传处置时词表不动(t *testing.T) {
	t.Parallel()

	r, svc := newContentFilterRouter(t)
	status, code, body := putContentFilter(t, r, `{
		"auto_dispose": {"block_action": "release", "watch_action": "release"}
	}`)
	if status != http.StatusOK || code != 0 {
		t.Fatalf("保存应成功: status=%d code=%d body=%s", status, code, body)
	}

	got := svc.AdminContentFilter()
	if got.AutoDispose.BlockAction != conf.ContentFilterActionRelease ||
		got.AutoDispose.WatchAction != conf.ContentFilterActionRelease {
		t.Fatalf("传了的 auto_dispose 应被覆盖，实际 %+v", got.AutoDispose)
	}
	if len(got.Words) != 1 || got.RetainDays != 180 || len(got.WhitelistPhrases) != 1 {
		t.Fatalf("词表 / 保留期 / 短语白名单都应原样保留，实际 %+v", got)
	}
}

// TestContentFilterPatch评论档单独可写 钉住 auto_dispose 子字段级补丁。
func TestContentFilterPatch评论档单独可写(t *testing.T) {
	t.Parallel()

	r, svc := newContentFilterRouter(t)
	status, code, body := putContentFilter(t, r, `{"auto_dispose": {"comment_action": "reject"}}`)
	if status != http.StatusOK || code != 0 {
		t.Fatalf("保存应成功: status=%d code=%d body=%s", status, code, body)
	}

	got := svc.AdminContentFilter()
	if got.AutoDispose.CommentAction != conf.ContentFilterActionReject {
		t.Fatalf("评论档应被写入，实际 %+v", got.AutoDispose)
	}
	if got.AutoDispose.BlockAction != conf.ContentFilterActionReject ||
		got.AutoDispose.WatchAction != conf.ContentFilterActionDraft {
		t.Fatalf("没传的 block/watch 应保持现值，实际 %+v", got.AutoDispose)
	}
	if len(got.Words) != 1 || got.RetainDays != 180 {
		t.Fatalf("词表 / 保留期应原样保留，实际 %+v", got)
	}
}

// TestContentFilterPatch非法JSON报段错误码 钉住错误码归属。
func TestContentFilterPatch非法JSON报段错误码(t *testing.T) {
	t.Parallel()

	r, _ := newContentFilterRouter(t)
	status, code, body := putContentFilter(t, r, `{"words": "不是数组"}`)
	if status == http.StatusOK && code == 0 {
		t.Fatalf("非法 JSON 必须报错，实际 %s", body)
	}
}

// TestContentFilterPatch未知键不改任何东西 钉住只读计算字段不可写。
func TestContentFilterPatch未知键不改任何东西(t *testing.T) {
	t.Parallel()

	r, svc := newContentFilterRouter(t)
	status, code, body := putContentFilter(t, r, `{
		"required_categories": ["politics"],
		"missing_required_categories": []
	}`)
	if status != http.StatusOK || code != 0 {
		t.Fatalf("未知键不该报错: status=%d code=%d body=%s", status, code, body)
	}
	got := svc.AdminContentFilter()
	if got.AutoDispose.BlockAction != conf.ContentFilterActionReject || got.RetainDays != 180 {
		t.Fatalf("白名单外的键不应影响现值，实际 %+v", got)
	}
}
