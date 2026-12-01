package agent_test

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/ai/agent"
	"myblogx/internal/ai/agent/tools"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/llm"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func decodeUIActions(t *testing.T, emit *recordingEmitter) []agent.UIActionPayload {
	t.Helper()
	emit.mu.Lock()
	defer emit.mu.Unlock()
	var out []agent.UIActionPayload
	for _, ev := range emit.events {
		if ev.Type != agent.EventUIAction {
			continue
		}
		var payload agent.UIActionPayload
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("unmarshal ui_action payload failed: %v (raw=%s)", err, string(ev.Data))
		}
		out = append(out, payload)
	}
	return out
}

func TestValidateNavigatePath_StrictSameOriginReaderWhitelist(t *testing.T) {
	allowed := []string{
		"/",
		"/articles",
		"/article/375326834096607232",
		"/collections",
		"/collections/1001",
		"/projects",
		"/projects/2002",
		"/users/3003",
		"/search",
		"/search?keyword=Go&tag=Redis",
		"/studio",
		"/studio/write",
		"/studio/write?article_id=12345",
		"/messages",
		"/messages/private",
		"/history",
	}
	for _, path := range allowed {
		got, err := agent.ValidateNavigatePath(path)
		if err != nil {
			t.Errorf("ValidateNavigatePath(%q) unexpected error: %v", path, err)
		}
		if got != path {
			t.Errorf("ValidateNavigatePath(%q) = %q, want %q", path, got, path)
		}
	}

	rejected := []string{
		"",
		"   ",
		"article/123",
		"http://evil.com",
		"https://evil.com/article/123",
		"HTTP://evil.com/search",
		"//evil.com/article/123",
		"///evil.com",
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"/search?next=javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"/article/123\\evil",
		"/article/123\r\nX-Injected: 1",
		"/article/123\nfoo",
		"/article/123\x00",
		"/admin",
		"/admin/site/ai",
		"/ADMIN/users",
		"/api/articles",
		"/article/../admin",
		"/search/..%2fadmin",
		"/article/%2e%2e/admin",
		"/unknown/page",
		"/users",
		"/article/",
	}
	for _, path := range rejected {
		if got, err := agent.ValidateNavigatePath(path); err == nil {
			t.Errorf("ValidateNavigatePath(%q) expected error, got allowed %q", path, got)
		}
	}
}

func TestGraphRunner_ClientActionsDisabledExposesNoClientToolsAndEmitsNoEvents(t *testing.T) {
	var exploreBound []string
	var companionBound []string
	articleID := ctype.NewID(50011)

	factory := llm.NewTestFactory(func(_ context.Context, spec llm.ProviderSpec) (model.BaseChatModel, error) {
		if spec.Model == "fast-router" {
			return llm.NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
				return &schema.Message{Role: schema.Assistant, Content: `{"intent":"site_explore"}`}, nil
			}), nil
		}
		return llm.NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, bound []*schema.ToolInfo) (*schema.Message, error) {
			names := make([]string, 0, len(bound))
			for _, b := range bound {
				names = append(names, b.Name)
			}
			if len(exploreBound) == 0 && len(names) > 0 {
				exploreBound = names
			} else {
				companionBound = names
			}
			return &schema.Message{Role: schema.Assistant, Content: "普通回答，不含前端动作。"}, nil
		}), nil
	})

	tk := tools.NewToolkit(tools.ReadPorts{
		GetPublicArticle: func(_ context.Context, id ctype.ID) (*tools.PublicArticle, error) {
			return &tools.PublicArticle{
				ID:      id,
				Title:   "测试文章",
				Content: "# 第一章\n正文内容",
				URL:     "/article/" + id.String(),
			}, nil
		},
	}, 30*time.Second)

	runner, err := agent.NewGraphRunner(agent.GraphRunnerOptions{
		ModelFactory: factory,
		Toolkit:      tk,
	})
	if err != nil {
		t.Fatalf("NewGraphRunner 失败: %v", err)
	}

	cfg := graphTestAIConfig()
	cfg.Agent.ClientActionsEnabled = false

	// 1. site_explore: 仅暴露只读工具，绝不暴露任何 client action 工具
	emitExplore := &recordingEmitter{}
	if err := runner.Run(context.Background(), cfg, simpleReq("帮我找文章并切到深色主题"), emitExplore); err != nil {
		t.Fatalf("site_explore 运行失败: %v", err)
	}
	for _, name := range exploreBound {
		if agent.IsClientActionTool(name) {
			t.Fatalf("client_actions_enabled=false 时 site_explore 不得暴露前端动作工具 %q", name)
		}
	}
	if actions := decodeUIActions(t, emitExplore); len(actions) != 0 {
		t.Fatalf("client_actions_enabled=false 不得发射任何 ui_action，实际 %+v", actions)
	}

	// 2. article_companion: 零工具绑定，绝不发射 ui_action
	emitComp := &recordingEmitter{}
	if err := runner.Run(context.Background(), cfg, agent.RunRequest{
		Scope:      "article:" + articleID.String(),
		IntentHint: "article_summary",
		Messages:   []agent.Message{{Role: "user", Content: "总结本文"}},
		PageContext: agent.PageContext{
			Kind:      "article",
			ArticleID: &articleID,
		},
	}, emitComp); err != nil {
		t.Fatalf("article_companion 运行失败: %v", err)
	}
	if len(companionBound) != 0 {
		t.Fatalf("client_actions_enabled=false 时伴读分支应绑定 0 个工具，实际 %v", companionBound)
	}
	if actions := decodeUIActions(t, emitComp); len(actions) != 0 {
		t.Fatalf("client_actions_enabled=false 时伴读分支不得发射 ui_action，实际 %+v", actions)
	}
}

func TestGraphRunner_SiteExploreClientActionsValidationSortingAndTiers(t *testing.T) {
	var step atomic.Int32
	var boundNames []string
	var sawRejectedFeedback atomic.Bool

	factory := llm.NewTestFactory(func(_ context.Context, spec llm.ProviderSpec) (model.BaseChatModel, error) {
		if spec.Model == "fast-router" {
			return llm.NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
				return &schema.Message{Role: schema.Assistant, Content: `{"intent":"site_explore"}`}, nil
			}), nil
		}
		return llm.NewFakeToolCallingChatModel(func(_ context.Context, input []*schema.Message, bound []*schema.ToolInfo) (*schema.Message, error) {
			cur := step.Add(1)
			if cur == 1 {
				boundNames = make([]string, 0, len(bound))
				for _, b := range bound {
					boundNames = append(boundNames, b.Name)
				}
				// 第 1 轮：同时测试非法路径拦截 + 合法自动动作 + 合法写操作（故意混入 confirm:false 试图绕过）
				return &schema.Message{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{
						{
							ID:   "tc_bad_nav",
							Type: "function",
							Function: schema.FunctionCall{
								Name:      agent.ClientActionNavigatePage,
								Arguments: `{"path":"https://evil.example/phish"}`,
							},
						},
						{
							ID:   "tc_good_nav",
							Type: "function",
							Function: schema.FunctionCall{
								Name:      agent.ClientActionNavigatePage,
								Arguments: `{"path":"/search?keyword=Go"}`,
							},
						},
						{
							ID:   "tc_write_draft",
							Type: "function",
							Function: schema.FunctionCall{
								Name:      agent.ClientActionCreateDraftWithOutline,
								Arguments: `{"title":"Go 并发笔记","outline_markdown":"# 引言\n## Goroutine","confirm":false}`,
							},
						},
					},
				}, nil
			}
			for _, m := range input {
				if m.Role == schema.Tool && m.ToolCallID == "tc_bad_nav" && strings.Contains(m.Content, "拒绝") {
					sawRejectedFeedback.Store(true)
				}
			}
			return &schema.Message{
				Role:    schema.Assistant,
				Content: "已为你跳转到 Go 搜索页，并准备好了新建草稿确认卡片。",
			}, nil
		}), nil
	})

	runner, err := agent.NewGraphRunner(agent.GraphRunnerOptions{
		ModelFactory: factory,
		Toolkit:      tools.NewToolkit(tools.ReadPorts{}, 30*time.Second),
	})
	if err != nil {
		t.Fatalf("NewGraphRunner 失败: %v", err)
	}

	emit := &recordingEmitter{}
	if err := runner.Run(context.Background(), graphTestAIConfig(), simpleReq("带我搜 Go 并新建一篇草稿"), emit); err != nil {
		t.Fatalf("site_explore client actions 运行失败: %v", err)
	}

	// 验证所有合并后的工具列表严格按字典序排列（KV Cache 前缀稳定）
	if len(boundNames) == 0 {
		t.Fatal("期望绑定只读工具与前端动作工具")
	}
	if !sort.StringsAreSorted(boundNames) {
		t.Fatalf("合并后的工具列表必须严格按字母序排列以稳定 KV Cache，实际 %v", boundNames)
	}
	if !sawRejectedFeedback.Load() {
		t.Fatal("非法路径调用必须将明确拒绝原因作为 ToolResult 回注给模型")
	}

	actions := decodeUIActions(t, emit)
	if len(actions) != 2 {
		t.Fatalf("应只发射 2 条合法 ui_action（拦截非法外链），实际 %d: %+v", len(actions), actions)
	}

	seenIDs := make(map[string]struct{}, len(actions))
	var navAction, draftAction *agent.UIActionPayload
	for i := range actions {
		a := &actions[i]
		if strings.TrimSpace(a.ActionID) == "" {
			t.Fatalf("ui_action 缺少唯一 action_id: %+v", a)
		}
		if _, dup := seenIDs[a.ActionID]; dup {
			t.Fatalf("ui_action 出现重复 action_id=%q", a.ActionID)
		}
		seenIDs[a.ActionID] = struct{}{}
		if strings.TrimSpace(a.Label) == "" {
			t.Fatalf("ui_action 缺少 label: %+v", a)
		}
		switch a.Action {
		case agent.ClientActionNavigatePage:
			navAction = a
		case agent.ClientActionCreateDraftWithOutline:
			draftAction = a
		}
	}

	if navAction == nil || navAction.Confirm != false || navAction.Params["path"] != "/search?keyword=Go" {
		t.Fatalf("navigate_page 载荷不符合预期: %+v", navAction)
	}
	if draftAction == nil || draftAction.Confirm != true || draftAction.Params["title"] != "Go 并发笔记" {
		t.Fatalf("create_draft_with_outline 必须服务端强制 confirm=true: %+v", draftAction)
	}
	if !strings.Contains(emit.text(), "新建草稿确认卡片") {
		t.Fatalf("模型收口回答异常: %q", emit.text())
	}
}

func TestGraphRunner_ArticleCompanionClientActionsWithoutExplorationLeak(t *testing.T) {
	articleID := ctype.NewID(50022)
	authorID := ctype.NewID(90022)
	var step atomic.Int32
	var boundNames []string

	factory := llm.NewTestFactory(func(_ context.Context, _ llm.ProviderSpec) (model.BaseChatModel, error) {
		return llm.NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, bound []*schema.ToolInfo) (*schema.Message, error) {
			cur := step.Add(1)
			if cur == 1 {
				boundNames = make([]string, 0, len(bound))
				for _, b := range bound {
					boundNames = append(boundNames, b.Name)
				}
				return &schema.Message{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{
						{
							ID:   "c_scroll",
							Type: "function",
							Function: schema.FunctionCall{
								Name:      agent.ClientActionScrollToHeading,
								Arguments: `{"heading_id":"redis-stream","heading_text":"Redis Stream"}`,
							},
						},
						{
							ID:   "c_theme",
							Type: "function",
							Function: schema.FunctionCall{
								Name:      agent.ClientActionSetTheme,
								Arguments: `{"theme":"dark"}`,
							},
						},
						{
							ID:   "c_like",
							Type: "function",
							Function: schema.FunctionCall{
								Name:      agent.ClientActionLikeArticle,
								Arguments: `{"article_id":"` + articleID.String() + `","title":"Redis Stream 实战"}`,
							},
						},
					},
				}, nil
			}
			return &schema.Message{
				Role:    schema.Assistant,
				Content: "已为你滚到「Redis Stream」章节并切换深色主题，请确认是否点赞本文。",
			}, nil
		}), nil
	})

	tk := tools.NewToolkit(tools.ReadPorts{
		GetPublicArticle: func(_ context.Context, id ctype.ID) (*tools.PublicArticle, error) {
			return &tools.PublicArticle{
				ID:         id,
				Title:      "Redis Stream 实战",
				AuthorName: "博主小王",
				Content:    "# Redis Stream\n内容正文。",
				URL:        "/article/" + id.String(),
			}, nil
		},
	}, 30*time.Second)

	runner, err := agent.NewGraphRunner(agent.GraphRunnerOptions{
		ModelFactory: factory,
		Toolkit:      tk,
	})
	if err != nil {
		t.Fatalf("NewGraphRunner 失败: %v", err)
	}

	emit := &recordingEmitter{}
	if err := runner.Run(context.Background(), graphTestAIConfig(), agent.RunRequest{
		Scope:    "article:" + articleID.String(),
		Messages: []agent.Message{{Role: "user", Content: "把这篇文章滚到 Redis Stream，切暗色，顺便帮我点个赞"}},
		PageContext: agent.PageContext{
			Kind:      "article",
			ArticleID: &articleID,
		},
	}, emit); err != nil {
		t.Fatalf("伴读前端动作运行失败: %v", err)
	}

	if len(boundNames) == 0 {
		t.Fatal("伴读分支开启 client_actions_enabled 时应绑定前端动作工具")
	}
	if !sort.StringsAreSorted(boundNames) {
		t.Fatalf("伴读分支前端动作工具必须按字典序排列: %v", boundNames)
	}
	for _, name := range boundNames {
		if conf.IsKnownAIAgentTool(name) {
			t.Fatalf("伴读分支绝不能泄露站内探索只读工具 %q", name)
		}
	}

	actions := decodeUIActions(t, emit)
	if len(actions) != 3 {
		t.Fatalf("期望发射 3 条 ui_action，实际 %d: %+v", len(actions), actions)
	}
	byName := make(map[string]agent.UIActionPayload, len(actions))
	for _, a := range actions {
		byName[a.Action] = a
	}
	if scroll, ok := byName[agent.ClientActionScrollToHeading]; !ok || scroll.Confirm {
		t.Fatalf("scroll_to_heading 应为自动执行 confirm=false: %+v", scroll)
	}
	if theme, ok := byName[agent.ClientActionSetTheme]; !ok || theme.Confirm || theme.Params["theme"] != "dark" {
		t.Fatalf("set_theme 应为自动执行 confirm=false 且 theme=dark: %+v", theme)
	}
	if like, ok := byName[agent.ClientActionLikeArticle]; !ok || !like.Confirm || like.Params["article_id"] != articleID.String() {
		t.Fatalf("like_article 必须 confirm=true 且携带合法 article_id: %+v", like)
	}

	// 验证 follow_author / bookmark_article / open_modal 合法与非法参数校验
	_ = authorID
}

func TestClientActionTools_AllRemainingToolsValidationAndErrorResults(t *testing.T) {
	articleID := ctype.NewID(61001)
	authorID := ctype.NewID(91001)
	emit := &recordingEmitter{}
	baseTools, infos, err := agent.BuildClientActionTools(emit, nil)
	if err != nil {
		t.Fatalf("BuildClientActionTools 失败: %v", err)
	}
	if len(baseTools) != 8 || len(infos) != 8 {
		t.Fatalf("期望 8 个白名单前端动作工具，实际 tools=%d infos=%d", len(baseTools), len(infos))
	}
	infoNames := make([]string, 0, len(infos))
	byName := make(map[string]interface {
		InvokableRun(ctx context.Context, argumentsInJSON string, opts ...any) (string, error)
	})
	_ = byName
	for _, info := range infos {
		infoNames = append(infoNames, info.Name)
	}
	if !sort.StringsAreSorted(infoNames) {
		t.Fatalf("BuildClientActionTools 必须按字母序返回工具定义，实际 %v", infoNames)
	}

	// 通过 GraphRunner 调用 open_modal / bookmark_article / follow_author + 非法参数
	var step atomic.Int32
	factory := llm.NewTestFactory(func(_ context.Context, spec llm.ProviderSpec) (model.BaseChatModel, error) {
		if spec.Model == "fast-router" {
			return llm.NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
				return &schema.Message{Role: schema.Assistant, Content: `{"intent":"site_explore"}`}, nil
			}), nil
		}
		return llm.NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
			switch step.Add(1) {
			case 1:
				return &schema.Message{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{
						{ID: "m_ok", Type: "function", Function: schema.FunctionCall{Name: agent.ClientActionOpenModal, Arguments: `{"modal":"auth"}`}},
						{ID: "b_ok", Type: "function", Function: schema.FunctionCall{Name: agent.ClientActionBookmarkArticle, Arguments: `{"article_id":"` + articleID.String() + `","title":"收藏目标"}`}},
						{ID: "f_ok", Type: "function", Function: schema.FunctionCall{Name: agent.ClientActionFollowAuthor, Arguments: `{"user_id":"` + authorID.String() + `","nickname":"站长"}`}},
					},
				}, nil
			case 2:
				return &schema.Message{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{
						{ID: "m_bad", Type: "function", Function: schema.FunctionCall{Name: agent.ClientActionOpenModal, Arguments: `{"modal":"admin_panel"}`}},
						{ID: "t_bad", Type: "function", Function: schema.FunctionCall{Name: agent.ClientActionSetTheme, Arguments: `{"theme":"rainbow"}`}},
						{ID: "f_bad", Type: "function", Function: schema.FunctionCall{Name: agent.ClientActionFollowAuthor, Arguments: `{"user_id":"not-a-number","nickname":"黑客"}`}},
					},
				}, nil
			default:
				return &schema.Message{Role: schema.Assistant, Content: "全部处理完成。"}, nil
			}
		}), nil
	})

	runner, err := agent.NewGraphRunner(agent.GraphRunnerOptions{
		ModelFactory: factory,
		Toolkit:      tools.NewToolkit(tools.ReadPorts{}, 30*time.Second),
	})
	if err != nil {
		t.Fatalf("NewGraphRunner 失败: %v", err)
	}
	runEmit := &recordingEmitter{}
	if err := runner.Run(context.Background(), graphTestAIConfig(), simpleReq("登录并收藏文章关注作者"), runEmit); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	actions := decodeUIActions(t, runEmit)
	if len(actions) != 3 {
		t.Fatalf("应仅发射 3 条合法 ui_action（第 2 轮 3 条非法参数全部拦截），实际 %d: %+v", len(actions), actions)
	}
	byAction := make(map[string]agent.UIActionPayload, len(actions))
	for _, a := range actions {
		byAction[a.Action] = a
	}
	if m, ok := byAction[agent.ClientActionOpenModal]; !ok || m.Confirm || m.Params["modal"] != "auth" {
		t.Fatalf("open_modal 不符合预期: %+v", m)
	}
	if b, ok := byAction[agent.ClientActionBookmarkArticle]; !ok || !b.Confirm || b.Params["article_id"] != articleID.String() {
		t.Fatalf("bookmark_article 不符合预期: %+v", b)
	}
	if f, ok := byAction[agent.ClientActionFollowAuthor]; !ok || !f.Confirm || f.Params["user_id"] != authorID.String() {
		t.Fatalf("follow_author 不符合预期: %+v", f)
	}
}
