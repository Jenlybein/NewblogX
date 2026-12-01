package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"myblogx/conf"
	"myblogx/internal/apperr"
	"myblogx/internal/platform/llm"
)

func testProvider(id, vendor, model, baseURL string) *conf.AIProvider {
	return &conf.AIProvider{
		ID:     id,
		Name:   model,
		Vendor: vendor,
		Model:  model,
		Fields: map[string]string{
			"api_key":  "sk-test-" + id,
			"base_url": baseURL,
		},
	}
}

func TestResolveRoute_ThreeTierAndLegacyCompat(t *testing.T) {
	pDefault := testProvider("1001", llm.VendorOpenAI, "gpt-4.1", "https://default.example/v1")
	pFast := testProvider("1002", llm.VendorDeepSeek, "deepseek-chat", "https://fast.example/v1")
	pFallback := testProvider("1003", llm.VendorQwen, "qwen-plus", "https://fallback.example/v1")

	t.Run("场景命中自定义档位并解析主备模型、温度与思考深度", func(t *testing.T) {
		cfg := conf.AI{
			Enable:      true,
			Temperature: 0.7,
			TimeoutSec:  30,
			Providers: map[string]*conf.AIProvider{
				"1001": pDefault,
				"1002": pFast,
				"1003": pFallback,
			},
			Profiles: map[string]conf.AIProfile{
				"default": {ProviderID: "1001", Temperature: 0.7},
				"fast": {
					ProviderID:         "1002",
					FallbackProviderID: "1003",
					Temperature:        0.2,
					Effort:             conf.AIEffortOff,
				},
			},
			SceneRoutes: map[string]string{
				SceneOverwrite: "fast",
			},
		}

		route, err := ResolveRoute(cfg, SceneOverwrite)
		if err != nil {
			t.Fatalf("ResolveRoute 失败: %v", err)
		}
		if route.Profile != "fast" {
			t.Fatalf("Profile = %q, want fast", route.Profile)
		}
		if route.Primary.Vendor != llm.VendorDeepSeek || route.Primary.Model != "deepseek-chat" {
			t.Fatalf("Primary = %+v, want deepseek-chat", route.Primary)
		}
		if route.Primary.Temperature != 0.2 || route.Primary.Effort != conf.AIEffortOff {
			t.Fatalf("Primary 参数不对: temp=%v effort=%q", route.Primary.Temperature, route.Primary.Effort)
		}
		if route.Fallback == nil || route.Fallback.Vendor != llm.VendorQwen || route.Fallback.Model != "qwen-plus" {
			t.Fatalf("Fallback = %+v, want qwen-plus", route.Fallback)
		}
		if route.Fallback.Temperature != 0.2 || route.Fallback.Effort != conf.AIEffortOff {
			t.Fatalf("Fallback 应继承档位参数: %+v", route.Fallback)
		}

		// 未配置路由的场景自动回落 default
		defRoute, err := ResolveRoute(cfg, SceneScoring)
		if err != nil {
			t.Fatalf("回落 default 失败: %v", err)
		}
		if defRoute.Profile != conf.AIProfileDefaultKey || defRoute.Primary.Model != "gpt-4.1" {
			t.Fatalf("未绑定场景应回落 default，得到 %+v", defRoute)
		}
	})

	t.Run("存量兼容：default 未显式绑定 provider_id 时兜底 Active", func(t *testing.T) {
		cfg := conf.AI{
			Enable:      true,
			Temperature: 0.7,
			Active:      pDefault,
			Profiles: map[string]conf.AIProfile{
				"default": {Label: "默认主力", ProviderID: "", Temperature: 0.6},
			},
		}
		if !HasDefaultProvider(cfg) {
			t.Fatal("default 未指定 provider_id 且存在 Active 时应就绪")
		}
		route, err := ResolveRoute(cfg, SceneScoring)
		if err != nil {
			t.Fatalf("存量兜底失败: %v", err)
		}
		if route.Primary.Model != "gpt-4.1" || route.Primary.Temperature != 0.6 {
			t.Fatalf("应兜底 Active 并采用档位温度，得到 %+v", route.Primary)
		}
	})

	t.Run("default 显式绑定了已失效 provider_id 时不悄悄退回无关 Active", func(t *testing.T) {
		cfg := conf.AI{
			Enable: true,
			Active: pDefault,
			Providers: map[string]*conf.AIProvider{
				"1001": pDefault,
			},
			Profiles: map[string]conf.AIProfile{
				"default": {ProviderID: "9999"},
			},
		}
		if HasDefaultProvider(cfg) {
			t.Fatal("default 指向不存在配置时不应判定为就绪")
		}
		if _, err := ResolveRoute(cfg, SceneScoring); !apperr.IsCode(err, apperr.CodeAIProviderMissing) {
			t.Fatalf("期望 CodeAIProviderMissing，得到 %v", err)
		}
	})
}

func TestChat_RouteFallbackAndCallLogReporting(t *testing.T) {
	// 主模型返回 500，备用模型正常返回 OpenAI 格式响应
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"upstream down","type":"server_error"}}`))
	}))
	defer primarySrv.Close()

	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-fb",
			"object":  "chat.completion",
			"created": 1700000000,
			"model":   "fallback-mini",
			"choices": []map[string]any{
				{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": "备用成功"},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     11,
				"completion_tokens": 5,
				"total_tokens":      16,
			},
		})
	}))
	defer fallbackSrv.Close()

	prevReporter := callReporter
	defer SetCallReporter(prevReporter)

	var reported []CallResult
	SetCallReporter(func(_ context.Context, res CallResult) {
		reported = append(reported, res)
	})

	cfg := conf.AI{
		Enable:     true,
		TimeoutSec: 5,
		Providers: map[string]*conf.AIProvider{
			"1001": testProvider("1001", llm.VendorOpenAI, "primary-model", primarySrv.URL),
			"1002": testProvider("1002", llm.VendorOpenRouter, "fallback-mini", fallbackSrv.URL),
		},
		Profiles: map[string]conf.AIProfile{
			"default": {ProviderID: "1001"},
			"fast": {
				ProviderID:         "1001",
				FallbackProviderID: "1002",
				Temperature:        0.3,
			},
		},
		SceneRoutes: map[string]string{
			SceneOverwrite: "fast",
		},
	}

	ctx := WithCallMeta(context.Background(), CallMeta{Scene: SceneOverwrite})
	got, err := Chat(ctx, cfg, []Message{{Role: "user", Content: "润色一下"}})
	if err != nil {
		t.Fatalf("降级后 Chat 应成功，得到 %v", err)
	}
	if strings.TrimSpace(got) != "备用成功" {
		t.Fatalf("got %q, want 备用成功", got)
	}
	if len(reported) != 1 {
		t.Fatalf("应上报 1 条调用日志，实际 %d 条", len(reported))
	}
	if reported[0].Meta.Scene != SceneOverwrite {
		t.Fatalf("日志 scene = %q, want %q", reported[0].Meta.Scene, SceneOverwrite)
	}
	if reported[0].Usage.Vendor != llm.VendorOpenRouter || reported[0].Usage.Model != "fallback-mini" {
		t.Fatalf("日志应记录最终执行的备用供应商与模型，得到 %+v", reported[0].Usage)
	}
	if reported[0].Err != nil {
		t.Fatalf("降级成功后日志 Err 应为 nil，得到 %v", reported[0].Err)
	}
}

func TestResolveRoute_AgentRouterPrefersFastProfile(t *testing.T) {
	pDefault := testProvider("1001", llm.VendorOpenAI, "gpt-4.1", "https://default.example/v1")
	pFast := testProvider("1002", llm.VendorDeepSeek, "deepseek-fast", "https://fast.example/v1")
	pStrong := testProvider("1003", llm.VendorClaude, "claude-sonnet", "https://strong.example/v1")

	t.Run("未显式绑定 scene_routes 且配置了 fast 档位时默认走 fast", func(t *testing.T) {
		cfg := conf.AI{
			Enable: true,
			Providers: map[string]*conf.AIProvider{
				"1001": pDefault,
				"1002": pFast,
			},
			Profiles: map[string]conf.AIProfile{
				"default": {ProviderID: "1001", Temperature: 0.7},
				"fast":    {ProviderID: "1002", Temperature: 0.1, Effort: conf.AIEffortOff},
			},
		}
		route, err := ResolveRoute(cfg, SceneAgentRouter)
		if err != nil {
			t.Fatalf("ResolveRoute 失败: %v", err)
		}
		if route.Profile != "fast" || route.Primary.Model != "deepseek-fast" {
			t.Fatalf("agent_router 应优先走 fast 档位，得到 %+v", route)
		}
	})

	t.Run("显式配置 scene_routes[agent_router] 时以显式路由为准", func(t *testing.T) {
		cfg := conf.AI{
			Enable: true,
			Providers: map[string]*conf.AIProvider{
				"1001": pDefault,
				"1002": pFast,
				"1003": pStrong,
			},
			Profiles: map[string]conf.AIProfile{
				"default": {ProviderID: "1001"},
				"fast":    {ProviderID: "1002"},
				"strong":  {ProviderID: "1003"},
			},
			SceneRoutes: map[string]string{
				SceneAgentRouter: "strong",
			},
		}
		route, err := ResolveRoute(cfg, SceneAgentRouter)
		if err != nil {
			t.Fatalf("ResolveRoute 失败: %v", err)
		}
		if route.Profile != "strong" || route.Primary.Model != "claude-sonnet" {
			t.Fatalf("显式路由应生效，得到 %+v", route)
		}
	})

	t.Run("未配置 fast 档位时安全回落 default", func(t *testing.T) {
		cfg := conf.AI{
			Enable: true,
			Providers: map[string]*conf.AIProvider{
				"1001": pDefault,
			},
			Profiles: map[string]conf.AIProfile{
				"default": {ProviderID: "1001"},
			},
		}
		route, err := ResolveRoute(cfg, SceneAgentRouter)
		if err != nil {
			t.Fatalf("ResolveRoute 失败: %v", err)
		}
		if route.Profile != conf.AIProfileDefaultKey || route.Primary.Model != "gpt-4.1" {
			t.Fatalf("无 fast 时应回落 default，得到 %+v", route)
		}
	})
}
