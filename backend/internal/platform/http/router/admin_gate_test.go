package router_test

// 管理端路由的鉴权门禁。
//
// # 为什么需要它
//
// `contract_routes_test.go` 只对账"契约里的接口在不在路由表上"，不关心"要不要管理员"。
// 谁把一条后台路由从 `adminGroup` 挪到 `group` 上（一个词的差别），契约对账照样全绿、
// 编译照过、vet 照过，而任何登录用户都能调它。
//
// 这类缺陷本项目已经有过同族先例：`user/adapter/http` 那 6 个幽灵端点（12 §7.1）——
// 注解与真实路由是两份独立事实，缺一条机械对账就会静默漂移。
//
// # 为什么用行为探测，而不是读代码
//
// gin 的 `Routes()` 只给"方法 + 路径 + 最终 handler 名"，**不暴露中间件链**，
// 没法静态断言"这条路由挂了 AdminMiddleware"。但可以发一个请求看它停在哪：
//   - 普通用户令牌 → 必须停在 AdminMiddleware，返回"权限错误"；
//   - 如果没挂，请求会继续走到真实 handler —— 本测试传入的是零值 handler，
//     它会立刻 panic 并被 gin.Recovery 兜成 500。
//
// 于是"500 / 非 JSON" 与 "权限错误" 的区别，正好等价于"有没有挂 AdminMiddleware"。
//
// # 单一清单 + 全量参数化探测
//
// 行为探针不再另维护一份手写的无参数路径表，而是直接从 `adminRouteTemplates`
// 派生：每条模板经 `materializeProbePath` 把 `:param` 替换成 `1`、`*wild` 替换成
// `sample`，从而**所有**管理端路由（含带路径参数的详情/操作接口）都必须被真实探测。
// 新增一条后台接口只需维护 `adminRouteTemplates` 这一处人工评审清单。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	mw "myblogx/internal/platform/http/middleware"
	"myblogx/internal/platform/http/res"
	"myblogx/internal/platform/http/router"
	"myblogx/utils/jwts"

	"github.com/gin-gonic/gin"
)

// adminAreaPrefixes 是"整段只给管理员"的路径前缀，用于契约完整性检查。
//
// 只收这类前缀：读写混在一起的区域（/site/<段名>、/articles、/comments）
// 没法靠前缀判断，由全量注册扫描（admin_gate_scan_test.go）要求人工归类。
var adminAreaPrefixes = []string{
	"/data/",
	"/logs/",
	"/users/admin",
	"/site/admin/",
	// 关键词风险（票 396）：整段只给管理员，读写混在一起的可能性为零。
	"/content-filter/",
}

// userTokenVerifier 让任何非空令牌都以"普通用户"身份通过。
//
// 用 RoleUser 是刻意的：本测试要证明的正是"普通用户进不去"。
type userTokenVerifier struct{}

func (userTokenVerifier) VerifyAccessToken(_ context.Context, raw string) (*jwts.MyClaims, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, apperr.New(apperr.CodeAuthRequired)
	}
	return &jwts.MyClaims{Claims: jwts.Claims{
		UserID:    ctype.NewID(1),
		SessionID: ctype.NewID(2),
		Role:      enum.RoleUser,
		Username:  "ordinary-user",
	}}, nil
}

// parseRouteTemplate 把 "METHOD /api/..." 拆成方法与路径模板。
func parseRouteTemplate(t *testing.T, tmpl string) (string, string) {
	t.Helper()
	parts := strings.SplitN(tmpl, " ", 2)
	if len(parts) != 2 || parts[0] == "" || !strings.HasPrefix(parts[1], "/") {
		t.Fatalf("非法路由模板 %q：应为 \"METHOD /path\"", tmpl)
	}
	return strings.ToUpper(parts[0]), parts[1]
}

// materializeProbePath 把 gin 路由模板转成可发起真实 HTTP 请求的探测路径：
//   - `:param` 路径段替换为 `1`
//   - `*wild` 通配段替换为 `sample`
//   - 静态段原样保留
func materializeProbePath(tmplPath string) string {
	segs := strings.Split(tmplPath, "/")
	for i, seg := range segs {
		switch {
		case strings.HasPrefix(seg, ":"):
			segs[i] = "1"
		case strings.HasPrefix(seg, "*"):
			segs[i] = "sample"
		}
	}
	return strings.Join(segs, "/")
}

func isAdminRejected(rec *httptest.ResponseRecorder) (ok bool, code int, msg string, jsonErr error) {
	var body struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		return false, 0, "", err
	}
	return body.Code == int(res.FailValidCode) && strings.Contains(body.Msg, "权限"), body.Code, body.Msg, nil
}

func TestMaterializeProbePath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   string
		want string
	}{
		{"/api/data/sum", "/api/data/sum"},
		{"/api/logs/runtime/:id", "/api/logs/runtime/1"},
		{"/api/articles/:id/admin/:visibility", "/api/articles/1/admin/1"},
		{"/api/content-filter/hits/:id/handle", "/api/content-filter/hits/1/handle"},
		{"/uploads/*filepath", "/uploads/sample"},
	}
	for _, tc := range cases {
		if got := materializeProbePath(tc.in); got != tc.want {
			t.Errorf("materializeProbePath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestAdminRoutesRejectOrdinaryUser 逐个探测 adminRouteTemplates 中的每一条路由
// （含所有带 :param / *wild 参数的路由）：普通用户令牌必须停在 AdminMiddleware，
// 且鉴权必须先于参数/请求体绑定执行。
func TestAdminRoutesRejectOrdinaryUser(t *testing.T) {
	t.Parallel()

	engine := router.NewEngine(mw.RuntimeOptions{Verifier: userTokenVerifier{}}, nil, zeroHandlers())

	for _, tmpl := range adminRouteTemplates {
		tmpl := tmpl
		method, pathTmpl := parseRouteTemplate(t, tmpl)
		probePath := materializeProbePath(pathTmpl)

		t.Run(tmpl, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(method, probePath, nil)
			req.Header.Set("Authorization", "Bearer ordinary-user-token")
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)

			rejected, code, msg, err := isAdminRejected(rec)
			if err != nil {
				t.Fatalf("探测 %s %s 响应不是 JSON（status=%d body=%q）：这条路由可能没挂 AdminMiddleware"+
					" 或路径模板未匹配到注册路由", method, probePath, rec.Code, rec.Body.String())
			}
			if !rejected {
				t.Fatalf("探测 %s %s 普通用户应被拒绝（code=%d msg=权限错误），实际 status=%d code=%d msg=%q"+
					"（若返回参数/绑定错误，说明绑定中间件排在了 AdminMiddleware 之前）",
					method, probePath, int(res.FailValidCode), rec.Code, code, msg)
			}
		})
	}
}

// TestProbeDistinguishesUnprotectedRoute 证明上面的探测**真的会红**。
//
// 门禁的教训（见 06 号文档）：一个永远通过的断言等于没有。这里分别用：
//  1. 静态非后台路由（GET /api/users/detail）；
//  2. 参数化非后台路由（GET /api/articles/:id 经 materializeProbePath 物化后）；
//  3. 人造“从 adminGroup 挪出”的参数化路由
//
// 做对照：它们都应当放行到 handler（零值 handler panic 成 500 或返回 200），
// 而不是返回"权限错误"。一旦任何一条后台路由被挪出 adminGroup，探针必定判红。
func TestProbeDistinguishesUnprotectedRoute(t *testing.T) {
	t.Parallel()

	engine := router.NewEngine(mw.RuntimeOptions{Verifier: userTokenVerifier{}}, nil, zeroHandlers())

	for _, tmpl := range []string{
		"GET /api/users/detail",
		"GET /api/articles/:id",
	} {
		method, pathTmpl := parseRouteTemplate(t, tmpl)
		probePath := materializeProbePath(pathTmpl)

		req := httptest.NewRequest(method, probePath, nil)
		req.Header.Set("Authorization", "Bearer ordinary-user-token")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)

		if rejected, _, _, err := isAdminRejected(rec); err == nil && rejected {
			t.Fatalf("对照路由 %s（探测路径 %s）不该要求管理员 —— 但如果真返回了权限错误，"+
				"说明探测本身分不清'拦住'与'放行'，上面的门禁是假绿", tmpl, probePath)
		}
	}

	// 人造反例：模拟把一条带参数的后台路由从 adminGroup 挪到普通 authGroup。
	canary := gin.New()
	runtimeMw := mw.NewRuntime(mw.RuntimeOptions{Verifier: userTokenVerifier{}})
	canary.Group("/api", runtimeMw.AuthMiddleware).POST("/articles/:id/force-demote", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "ok"})
	})
	req := httptest.NewRequest(http.MethodPost, materializeProbePath("/api/articles/:id/force-demote"), nil)
	req.Header.Set("Authorization", "Bearer ordinary-user-token")
	rec := httptest.NewRecorder()
	canary.ServeHTTP(rec, req)
	if rejected, _, _, err := isAdminRejected(rec); err == nil && rejected {
		t.Fatal("canary 失效：未挂 AdminMiddleware 的参数化路由被误判为已拦截")
	}
}

// TestAdminOnlyListCoversContract 完整性检查：契约里落在后台区域的所有 operation
// （含带路径参数的详情与操作端点）必须登记到 adminRouteTemplates，否则新增的后台接口
// 会悄悄逃过鉴权探测。
func TestAdminOnlyListCoversContract(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs", "swagger.json"))
	if err != nil {
		t.Fatalf("读取契约失败: %v", err)
	}
	var spec struct {
		Paths map[string]map[string]struct{} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("解析契约失败: %v", err)
	}

	registered := make(map[string]struct{}, len(adminRouteTemplates))
	for _, tmpl := range adminRouteTemplates {
		method, pathTmpl := parseRouteTemplate(t, tmpl)
		registered[normalizeRoute(method, pathTmpl)] = struct{}{}
	}

	for path := range spec.Paths {
		inArea := false
		for _, prefix := range adminAreaPrefixes {
			if strings.HasPrefix(path, prefix) {
				inArea = true
				break
			}
		}
		if !inArea {
			continue
		}
		for method := range spec.Paths[path] {
			op := strings.ToUpper(method) + " " + path
			if _, ok := registered[op]; !ok {
				t.Fatalf("契约里有后台接口 %s，但没登记到 adminRouteTemplates。\n"+
					"它是否真的要求管理员需要人来判断：要求就加进表里；不要求就把它从后台区域挪出去", op)
			}
		}
	}
}
