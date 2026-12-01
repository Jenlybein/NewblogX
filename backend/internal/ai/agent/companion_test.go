package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/ai"
	"myblogx/internal/ai/agent"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
)

type capturedLLMRequest struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
}

func newCompanionSSEStub(t *testing.T, reply string, cachedTokens int) (*httptest.Server, func() []capturedLLMRequest) {
	t.Helper()
	var mu sync.Mutex
	var captured []capturedLLMRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req capturedLLMRequest
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		captured = append(captured, req)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		chunk1, _ := json.Marshal(map[string]any{
			"id":      "chatcmpl-1",
			"object":  "chat.completion.chunk",
			"created": 1700000000,
			"model":   req.Model,
			"choices": []map[string]any{
				{"index": 0, "delta": map[string]any{"content": reply}, "finish_reason": nil},
			},
		})
		chunkUsage, _ := json.Marshal(map[string]any{
			"id":      "chatcmpl-1",
			"object":  "chat.completion.chunk",
			"created": 1700000000,
			"model":   req.Model,
			"choices": []map[string]any{},
			"usage": map[string]any{
				"prompt_tokens":     1600,
				"completion_tokens": 120,
				"total_tokens":      1720,
				"prompt_tokens_details": map[string]any{
					"cached_tokens": cachedTokens,
				},
			},
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk1)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", chunkUsage)
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	return srv, func() []capturedLLMRequest {
		mu.Lock()
		defer mu.Unlock()
		out := make([]capturedLLMRequest, len(captured))
		copy(out, captured)
		return out
	}
}

func TestArticleCompanion_CrossUserAndMultiTurnByteIdenticalPrefixAndCachedTokensLog(t *testing.T) {
	articleID := ctype.NewID(375326834096607232)
	const wantCachedTokens = 1280

	companionSrv, getCompanionReqs := newCompanionSSEStub(t, "这是伴读回答。", wantCachedTokens)
	defaultSrv, getDefaultReqs := newCompanionSSEStub(t, "这是默认回答。", 0)

	var readerHits atomic.Int32
	articleLoader := agent.NewCachedArticleLoader(stubArticleReader{
		fn: func(_ context.Context, id ctype.ID) (*agent.PublicArticle, error) {
			readerHits.Add(1)
			if id != articleID {
				return nil, apperr.New(apperr.CodeArticleNotFound)
			}
			return &agent.PublicArticle{
				ID:       id,
				Title:    "深入理解 Redis Stream 与 KV Cache",
				Author:   "作者 A",
				Abstract: "介绍高并发断线续传与前缀缓存",
				Tags:     []string{"Redis", "AI"},
				Content:  "全文核心：只要系统提示、工具列表和文章资料区字节不变，上游就能命中前缀缓存。",
			}, nil
		},
	}, agent.ArticleLoaderOptions{TTL: 45 * time.Second})

	// 捕获上报到 ai_call_logs 的 CallResult，验证 CachedTokens 与 Scene="article_companion"
	var reportMu sync.Mutex
	var reported []ai.CallResult
	ai.SetCallReporter(func(_ context.Context, res ai.CallResult) {
		reportMu.Lock()
		reported = append(reported, res)
		reportMu.Unlock()
	})
	t.Cleanup(func() { ai.SetCallReporter(nil) })

	cfg := conf.AI{
		Enable:            true,
		AssistantEnabled:  true,
		MaxInputChars:     12000,
		TimeoutSec:        15,
		MaxConcurrentRuns: 20,
		Nickname:          "捏捏",
		Abstract:          "个人技术博客助手",
		DailyLimits:       conf.DailyLimits{AgentChat: 50},
		Profiles: map[string]conf.AIProfile{
			conf.AIProfileDefaultKey: {
				Label:      "默认主力",
				ProviderID: "p-default",
			},
			"companion": {
				Label:      "伴读专用",
				ProviderID: "p-companion",
			},
		},
		SceneRoutes: map[string]string{
			ai.SceneArticleCompanion: "companion",
		},
		Providers: map[string]*conf.AIProvider{
			"p-default": {
				ID:     "p-default",
				Name:   "default-model",
				Vendor: "openai",
				Model:  "gpt-default",
				Fields: map[string]string{"api_key": "k1", "base_url": defaultSrv.URL},
			},
			"p-companion": {
				ID:     "p-companion",
				Name:   "companion-model",
				Vendor: "openai",
				Model:  "gpt-companion",
				Fields: map[string]string{"api_key": "k2", "base_url": companionSrv.URL},
			},
		},
	}

	runner := agent.NewDirectRunner(nil).WithArticleReader(articleLoader)
	mgr, _ := newTestManager(t, runner, func(opts *agent.ManagerOptions) {
		opts.AIConfig = func() conf.AI { return cfg }
		opts.ArticleReader = articleLoader
	})

	userA := ctype.NewID(10001)
	userB := ctype.NewID(10002)

	// 1. 用户 A 第 1 轮：点击「30 秒看懂本文」
	runA1, err := mgr.CreateRun(context.Background(), userA, false, agent.RunRequest{
		Scope: "article:" + articleID.String(),
		Messages: []agent.Message{
			{Role: "user", Content: "30 秒看懂本文"},
		},
		PageContext: agent.PageContext{
			Kind:      "article",
			ArticleID: &articleID,
		},
		IntentHint: agent.IntentArticleSummary,
	})
	if err != nil {
		t.Fatalf("用户 A 第 1 轮创建失败: %v", err)
	}
	collectEvents(t, mgr, userA, runA1, "")

	// 2. 用户 A 第 2 轮：带历史 + 划词追问
	runA2, err := mgr.CreateRun(context.Background(), userA, false, agent.RunRequest{
		Scope: "article:" + articleID.String(),
		Messages: []agent.Message{
			{Role: "user", Content: "30 秒看懂本文"},
			{Role: "assistant", Content: "这是伴读回答。"},
			{Role: "user", Content: "请展开讲讲这段"},
		},
		PageContext: agent.PageContext{
			Kind:         "article",
			ArticleID:    &articleID,
			SelectedText: "只要系统提示、工具列表和文章资料区字节不变",
		},
	})
	if err != nil {
		t.Fatalf("用户 A 第 2 轮创建失败: %v", err)
	}
	collectEvents(t, mgr, userA, runA2, "")

	// 3. 用户 B 第 1 轮：不同用户访问同一篇文章，点「梳理核心观点」
	runB1, err := mgr.CreateRun(context.Background(), userB, false, agent.RunRequest{
		Scope: "article:" + articleID.String(),
		Messages: []agent.Message{
			{Role: "user", Content: "梳理核心观点"},
		},
		PageContext: agent.PageContext{
			Kind:      "article",
			ArticleID: &articleID,
		},
		IntentHint: agent.IntentArticleKeyPoints,
	})
	if err != nil {
		t.Fatalf("用户 B 第 1 轮创建失败: %v", err)
	}
	collectEvents(t, mgr, userB, runB1, "")

	// 断言 1：走了 article_companion 专属路由（未落到 default）
	if len(getDefaultReqs()) != 0 {
		t.Fatalf("article_companion 已绑定 companion 档位，不应打到 default 供应商")
	}
	reqs := getCompanionReqs()
	if len(reqs) != 3 {
		t.Fatalf("期望伴读供应商收到 3 次请求，实际 %d 次", len(reqs))
	}

	// 断言 2：热门文章 3 次伴读请求仅回源读库 1 次
	if readerHits.Load() != 1 {
		t.Fatalf("同一热文 3 次伴读请求应命中短缓存仅回源 1 次，实际 %d 次", readerHits.Load())
	}

	// 断言 3：多轮与跨用户发送给上游的 system 前缀（含防注入声明 + <article_context>）逐字节完全一致
	sysA1 := reqs[0].Messages[0].Content
	sysA2 := reqs[1].Messages[0].Content
	sysB1 := reqs[2].Messages[0].Content
	if sysA1 != sysA2 {
		t.Fatalf("同一用户多轮追问的 system 前缀字节不一致")
	}
	if sysA1 != sysB1 {
		t.Fatalf("不同用户读取同一文章的 system 前缀字节不一致（破坏跨用户 KV Cache 命中）")
	}
	if !strings.Contains(sysA1, "<article_context>") || !strings.Contains(sysA1, "深入理解 Redis Stream 与 KV Cache") {
		t.Fatalf("system 前缀未正确注入 <article_context> 公开正文:\n%s", sysA1)
	}
	if !strings.Contains(sysA1, "不可信参考资料") {
		t.Fatalf("system 前缀缺少防提示词注入边界指令:\n%s", sysA1)
	}
	// 划词只出现在 A2 最后一条 user 消息，绝不能出现在 system 前缀
	if strings.Contains(sysA2, "<selected_text>\n") {
		t.Fatalf("划词摘录块不应进入 system 前缀")
	}
	lastA2 := reqs[1].Messages[len(reqs[1].Messages)-1].Content
	if !strings.Contains(lastA2, "<selected_text>") || !strings.Contains(lastA2, "只要系统提示、工具列表和文章资料区字节不变") {
		t.Fatalf("A2 最后一条 user 消息应包含 <selected_text> 划词摘录，实际:\n%s", lastA2)
	}

	// 断言 4：ai_call_logs 上报链路正常记录 Scene="article_companion" 与 CachedTokens
	reportMu.Lock()
	gotReports := append([]ai.CallResult(nil), reported...)
	reportMu.Unlock()
	if len(gotReports) != 3 {
		t.Fatalf("期望上报 3 条 CallResult，实际 %d 条", len(gotReports))
	}
	for i, rep := range gotReports {
		if rep.Meta.Scene != ai.SceneArticleCompanion {
			t.Fatalf("第 %d 条日志 Scene = %q，期望 %q", i, rep.Meta.Scene, ai.SceneArticleCompanion)
		}
		if rep.Usage.CachedTokens != wantCachedTokens {
			t.Fatalf("第 %d 条日志 CachedTokens = %d，期望 %d", i, rep.Usage.CachedTokens, wantCachedTokens)
		}
		if !rep.Usage.Available || rep.Usage.PromptTokens != 1600 {
			t.Fatalf("第 %d 条日志用量未完整采集: %+v", i, rep.Usage)
		}
	}
}

func TestArticleCompanion_FallsBackToDefaultRouteWhenUnbound(t *testing.T) {
	articleID := ctype.NewID(375326834096607233)
	defaultSrv, getDefaultReqs := newCompanionSSEStub(t, "默认档位伴读成功", 640)

	articleLoader := agent.NewCachedArticleLoader(stubArticleReader{
		fn: func(_ context.Context, id ctype.ID) (*agent.PublicArticle, error) {
			return &agent.PublicArticle{ID: id, Title: "公开文章", Content: "正文内容"}, nil
		},
	}, agent.ArticleLoaderOptions{})

	cfg := readyAIConfig()
	cfg.Active.Fields["base_url"] = defaultSrv.URL
	cfg.SceneRoutes = map[string]string{} // 未单独配置 article_companion

	runner := agent.NewDirectRunner(nil).WithArticleReader(articleLoader)
	mgr, _ := newTestManager(t, runner, func(opts *agent.ManagerOptions) {
		opts.AIConfig = func() conf.AI { return cfg }
		opts.ArticleReader = articleLoader
	})

	runID, err := mgr.CreateRun(context.Background(), ctype.NewID(20001), false, agent.RunRequest{
		Scope:    "article:" + articleID.String(),
		Messages: []agent.Message{{Role: "user", Content: "总结一下"}},
		PageContext: agent.PageContext{
			Kind:      "article",
			ArticleID: &articleID,
		},
	})
	if err != nil {
		t.Fatalf("未绑定 article_companion 时应回落 default，实际错误: %v", err)
	}
	events := collectEvents(t, mgr, ctype.NewID(20001), runID, "")
	if len(events) == 0 || events[len(events)-1].Type != agent.EventDone {
		t.Fatalf("期望正常完成，实际事件: %+v", events)
	}
	if len(getDefaultReqs()) != 1 {
		t.Fatalf("期望回落到 default 模型执行 1 次，实际 %d 次", len(getDefaultReqs()))
	}
}

func TestArticleCompanion_RejectsDraftOrHiddenArticleWithoutCallingLLMOrChargingQuota(t *testing.T) {
	draftID := ctype.NewID(999001)
	llmSrv, getReqs := newCompanionSSEStub(t, "绝不该调用", 0)

	gate := &fakeQuotaGate{allowed: true}
	ai.SetQuotaGate(gate)
	t.Cleanup(func() { ai.SetQuotaGate(nil) })

	articleLoader := agent.NewCachedArticleLoader(stubArticleReader{
		fn: func(_ context.Context, _ ctype.ID) (*agent.PublicArticle, error) {
			// 模拟草稿 / 待审 / 隐藏文章
			return nil, apperr.New(apperr.CodeArticleNotFound)
		},
	}, agent.ArticleLoaderOptions{})

	cfg := readyAIConfig()
	cfg.Active.Fields["base_url"] = llmSrv.URL

	runner := agent.NewDirectRunner(nil).WithArticleReader(articleLoader)
	mgr, _ := newTestManager(t, runner, func(opts *agent.ManagerOptions) {
		opts.AIConfig = func() conf.AI { return cfg }
		opts.ArticleReader = articleLoader
	})

	_, err := mgr.CreateRun(context.Background(), ctype.NewID(30001), false, agent.RunRequest{
		Scope:    "article:" + draftID.String(),
		Messages: []agent.Message{{Role: "user", Content: "帮我总结这篇草稿"}},
		PageContext: agent.PageContext{
			Kind:      "article",
			ArticleID: &draftID,
		},
	})
	if !apperr.IsCode(err, apperr.CodeAIArticleUnavailable) {
		t.Fatalf("未公开文章期望返回 CodeAIArticleUnavailable，实际: %v", err)
	}
	if len(getReqs()) != 0 {
		t.Fatalf("未公开文章绝不能调用上游 LLM，实际调用 %d 次", len(getReqs()))
	}
	if gate.calls != 0 {
		t.Fatalf("未公开文章在入口被拒时不应扣减用户日额度，实际预扣 %d 次", gate.calls)
	}

	// 直接调 DirectRunner 也必须独立拦截，保证安全底线不依赖调用方
	err = runner.Run(context.Background(), cfg, agent.RunRequest{
		Scope:    "article:" + draftID.String(),
		Messages: []agent.Message{{Role: "user", Content: "总结"}},
		PageContext: agent.PageContext{
			Kind:      "article",
			ArticleID: &draftID,
		},
	}, noopEmitter{})
	if !apperr.IsCode(err, apperr.CodeAIArticleUnavailable) {
		t.Fatalf("DirectRunner 直接调用未公开文章应返回 CodeAIArticleUnavailable，实际: %v", err)
	}
	if len(getReqs()) != 0 {
		t.Fatalf("DirectRunner 拦截未公开文章后绝不能调用 LLM")
	}
}

type noopEmitter struct{}

func (noopEmitter) EmitDelta(context.Context, string) error              { return nil }
func (noopEmitter) EmitEvent(context.Context, agent.EventType, any) error { return nil }
