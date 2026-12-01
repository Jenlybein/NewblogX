package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/ai/agent/tools"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/llm"
	"myblogx/internal/platform/safego"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type recordingDeltaEmitter struct {
	mu     sync.Mutex
	deltas []string
	events []Event
}

func (e *recordingDeltaEmitter) EmitDelta(_ context.Context, chunk string) error {
	e.mu.Lock()
	e.deltas = append(e.deltas, chunk)
	e.mu.Unlock()
	return nil
}

func (e *recordingDeltaEmitter) EmitEvent(_ context.Context, eventType EventType, payload any) error {
	raw, _ := json.Marshal(payload)
	e.mu.Lock()
	e.events = append(e.events, Event{Type: eventType, Data: raw})
	e.mu.Unlock()
	return nil
}

func TestGraphRunner_TrueStreamingWithClientActionsEnabled(t *testing.T) {
	articleID := ctype.NewID(7788)
	tk := tools.NewToolkit(tools.ReadPorts{
		GetPublicArticle: func(_ context.Context, id ctype.ID) (*tools.PublicArticle, error) {
			if id != articleID {
				return nil, nil
			}
			return &tools.PublicArticle{
				ID:      articleID,
				Title:   "Go 流式实战",
				Content: "# 核心架构\n正文内容\n## 并发控制\n更多正文",
				URL:     "/article/" + articleID.String(),
			}, nil
		},
	}, time.Minute)

	for _, tc := range []struct {
		name string
		req  RunRequest
	}{
		{
			name: "article_companion_streams_incrementally",
			req: RunRequest{
				Scope:       "article:" + articleID.String(),
				Messages:    []Message{{Role: "user", Content: "总结本文"}},
				PageContext: PageContext{Kind: "article", ArticleID: &articleID},
				IntentHint:  "article_quiz",
			},
		},
		{
			name: "site_help_streams_incrementally",
			req: RunRequest{
				Scope:      "global",
				Messages:   []Message{{Role: "user", Content: "怎么投稿"}},
				IntentHint: "site_help",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var routerCalls atomic.Int32
			factory := llm.NewTestFactory(func(_ context.Context, spec llm.ProviderSpec) (model.BaseChatModel, error) {
				if spec.MaxTokens == routerMaxTokens {
					routerCalls.Add(1)
				}
				return llm.NewFakeToolCallingChatModel(nil).WithStreamFunc(
					func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.StreamReader[*schema.Message], error) {
						return schema.StreamReaderFromArray([]*schema.Message{
							{Role: schema.Assistant, Content: "第1块"},
							{Role: schema.Assistant, Content: "第2块"},
							{Role: schema.Assistant, Content: "第3块"},
						}), nil
					},
				), nil
			})

			runner, err := NewGraphRunner(GraphRunnerOptions{
				ModelFactory:    factory,
				Toolkit:         tk,
				CompanionPrompt: NewPromptBuilder(),
			})
			if err != nil {
				t.Fatalf("NewGraphRunner: %v", err)
			}

			emitter := &recordingDeltaEmitter{}
			aiConf := conf.AI{
				Enable:           true,
				AssistantEnabled: true,
				Active:           &conf.AIProvider{ID: "p1", Vendor: "openai", Model: "gpt-4o-mini", Fields: map[string]string{"api_key": "k"}},
				Agent: conf.AIAgentConfig{
					ExploreEnabled:       true,
					CompanionEnabled:     true,
					FAQEnabled:           true,
					ClientActionsEnabled: true,
					EnabledClientActions: conf.AllAIAgentClientActions(),
					MaxToolSteps:         3,
					SiteFAQ:              "点击顶部写文章投稿。",
				},
			}
			if err := runner.Run(context.Background(), aiConf, tc.req, emitter); err != nil {
				t.Fatalf("runner.Run failed: %v", err)
			}
			if routerCalls.Load() != 0 {
				t.Fatalf("intent_hint=%q must short-circuit without router call, got %d calls", tc.req.IntentHint, routerCalls.Load())
			}
			if len(emitter.deltas) != 3 {
				t.Fatalf("expected 3 incremental stream deltas, got %d: %v", len(emitter.deltas), emitter.deltas)
			}
		})
	}
}

func TestFormatArticleContextBlock_IncludesHeadingsWithIDs(t *testing.T) {
	block := FormatArticleContextBlock(&PublicArticle{
		ID:      ctype.NewID(101),
		Title:   "测试文章",
		Content: "# 第一章 引言\n内容\n## 2.1 深度解析\n更多内容",
	}, 20000)

	if !strings.Contains(block, "章节大纲:") {
		t.Fatalf("expected 章节大纲 in block:\n%s", block)
	}
	if !strings.Contains(block, "(id=第一章-引言)") || !strings.Contains(block, "(id=2-1-深度解析)") {
		t.Fatalf("expected heading IDs in block:\n%s", block)
	}
}

func TestGraphRunner_RespectsEnabledClientActionsWhitelist(t *testing.T) {
	var seenToolNames []string
	factory := llm.NewTestFactory(func(_ context.Context, _ llm.ProviderSpec) (model.BaseChatModel, error) {
		return llm.NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, boundTools []*schema.ToolInfo) (*schema.Message, error) {
			for _, ti := range boundTools {
				seenToolNames = append(seenToolNames, ti.Name)
			}
			return schema.AssistantMessage("ok", nil), nil
		}), nil
	})
	runner, err := NewGraphRunner(GraphRunnerOptions{ModelFactory: factory})
	if err != nil {
		t.Fatalf("NewGraphRunner: %v", err)
	}

	aiConf := conf.AI{
		Enable:           true,
		AssistantEnabled: true,
		Active:           &conf.AIProvider{ID: "p1", Vendor: "openai", Model: "gpt-4o-mini", Fields: map[string]string{"api_key": "k"}},
		Agent: conf.AIAgentConfig{
			ExploreEnabled:       true,
			FAQEnabled:           true,
			ClientActionsEnabled: true,
			EnabledClientActions: []string{conf.AIAgentActionNavigatePage},
			MaxToolSteps:         3,
			SiteFAQ:              "FAQ",
		},
	}
	emitter := &recordingDeltaEmitter{}
	err = runner.Run(context.Background(), aiConf, RunRequest{
		Scope:      "global",
		Messages:   []Message{{Role: "user", Content: "去哪投稿"}},
		IntentHint: "site_help",
	}, emitter)
	if err != nil {
		t.Fatalf("runner.Run: %v", err)
	}
	if len(seenToolNames) != 1 || seenToolNames[0] != conf.AIAgentActionNavigatePage {
		t.Fatalf("expected only navigate_page bound, got %v", seenToolNames)
	}
}

func TestBuildKVOrderedMessages_TrimsByWholePairs(t *testing.T) {
	history := []Message{
		{Role: "user", Content: strings.Repeat("A", 40)},
		{Role: "assistant", Content: strings.Repeat("B", 40)},
		{Role: "user", Content: "Q2"},
		{Role: "assistant", Content: "A2"},
		{Role: "user", Content: "Q3"},
	}
	// Budget allows Q2+A2+Q3 (6 runes) plus room that would fit only B(40) if trimmed singly,
	// but NOT A(40)+B(40)=80. Whole-pair trimming must drop BOTH A and B (no orphan assistant).
	msgs := buildKVOrderedMessages("SYS", "", history, "", 55)
	if len(msgs) != 4 {
		t.Fatalf("expected [system, Q2, A2, Q3], got %d msgs: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != schema.User || msgs[1].Content != "Q2" {
		t.Fatalf("expected first kept history message to be user Q2 (no orphan assistant), got role=%s content=%q", msgs[1].Role, msgs[1].Content)
	}
}

func TestRunManager_TimeoutUsesApperrCodeAITimeout(t *testing.T) {
	payload := buildErrorPayload(context.DeadlineExceeded)
	if payload.Code != string(apperr.CodeAITimeout) {
		t.Fatalf("code=%q, want %q", payload.Code, apperr.CodeAITimeout)
	}
	if payload.Message != apperr.Message(apperr.CodeAITimeout) {
		t.Fatalf("message=%q, want %q", payload.Message, apperr.Message(apperr.CodeAITimeout))
	}
}

func TestRunManager_SubscribeMarksReplayOnlyForCatchupOnResume(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	mgr := NewRunManager(ManagerOptions{
		Store: NewMemoryRunStore(),
		Runner: stubRunnerFunc(func(ctx context.Context, _ conf.AI, _ RunRequest, emit Emitter) error {
			_ = emit.EmitDelta(ctx, "chunk-1")
			_ = emit.EmitEvent(ctx, EventUIAction, UIActionPayload{ActionID: "act_old", Action: ClientActionSetTheme, Params: map[string]any{"theme": "dark"}})
			close(started)
			<-release
			_ = emit.EmitEvent(ctx, EventUIAction, UIActionPayload{ActionID: "act_live", Action: ClientActionNavigatePage, Params: map[string]any{"path": "/search"}})
			return nil
		}),
		AIConfig: func() conf.AI {
			return conf.AI{
				Enable:           true,
				AssistantEnabled: true,
				Active:           &conf.AIProvider{ID: "p1", Vendor: "openai", Model: "gpt-4o-mini", Fields: map[string]string{"api_key": "k"}},
			}
		},
		NextID:      func() (ctype.ID, error) { return ctype.NewID(9001), nil },
		BatchWindow: 5 * time.Millisecond,
	})
	defer func() {
		_ = mgr.Shutdown(context.Background())
	}()

	uid := ctype.NewID(42)
	runID, err := mgr.CreateRun(context.Background(), uid, false, RunRequest{
		Scope:    "global",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	<-started

	// First fetch all events to find cursor of chunk-1
	evs, err := mgr.store.ReadEventsAfter(context.Background(), runID, "")
	if err != nil || len(evs) < 2 {
		t.Fatalf("expected >=2 events before resume, got %d err=%v", len(evs), err)
	}
	resumeFrom := evs[0].Cursor

	var got []Event
	doneSub := make(chan error, 1)
	safego.Go(nil, func() {
		doneSub <- mgr.Subscribe(context.Background(), uid, runID, resumeFrom, func(ev Event) error {
			got = append(got, ev)
			if ev.Type == EventUIAction && strings.Contains(string(ev.Data), "act_old") {
				close(release)
			}
			return nil
		})
	})

	if err := <-doneSub; err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}

	var sawOldReplay, sawLiveNotReplay bool
	for _, ev := range got {
		if ev.Type == EventUIAction && strings.Contains(string(ev.Data), "act_old") && ev.Replay {
			sawOldReplay = true
		}
		if ev.Type == EventUIAction && strings.Contains(string(ev.Data), "act_live") && !ev.Replay {
			sawLiveNotReplay = true
		}
	}
	if !sawOldReplay || !sawLiveNotReplay {
		t.Fatalf("expected old action Replay=true and live action Replay=false, got=%+v", got)
	}
}

type stubRunnerFunc func(ctx context.Context, aiConf conf.AI, req RunRequest, emit Emitter) error

func (f stubRunnerFunc) Run(ctx context.Context, aiConf conf.AI, req RunRequest, emit Emitter) error {
	return f(ctx, aiConf, req, emit)
}
