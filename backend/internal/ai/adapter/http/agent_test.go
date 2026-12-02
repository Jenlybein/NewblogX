package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"myblogx/conf"
	"myblogx/internal/ai/agent"
	aiapp "myblogx/internal/ai/app"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/utils/jwts"
)

type httpStubRunner func(ctx context.Context, aiConf conf.AI, req agent.RunRequest, emit agent.Emitter) error

func (f httpStubRunner) Run(ctx context.Context, aiConf conf.AI, req agent.RunRequest, emit agent.Emitter) error {
	return f(ctx, aiConf, req, emit)
}

func newAgentTestHandler(t *testing.T, runner agent.Runner) *Handler {
	t.Helper()
	var seq atomic.Uint64
	aiConf := conf.AI{
		Enable:            true,
		AssistantEnabled:  true,
		MaxConcurrentRuns: 10,
		Active: &conf.AIProvider{
			ID:     "1001",
			Vendor: "openai",
			Model:  "gpt-4o-mini",
			Fields: map[string]string{"api_key": "k"},
		},
	}
	mgr := agent.NewRunManager(agent.ManagerOptions{
		Store:         agent.NewMemoryRunStore(),
		Runner:        runner,
		AIConfig:      func() conf.AI { return aiConf },
		MaxConcurrent: func() int { return 10 },
		NextID:        func() (ctype.ID, error) { return ctype.NewID(500000 + seq.Add(1)), nil },
		RunTimeout:    5 * time.Second,
		BatchWindow:   5 * time.Millisecond,
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = mgr.Shutdown(ctx)
	})
	svc := aiapp.New(nil, nil, nil, nil, func() conf.AI { return aiConf }, nil)
	return NewHandler(svc, nil, nil).WithRunManager(mgr)
}

func authedGinContext(method, target string, userID ctype.ID) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, nil)
	c.Set("claims", &jwts.MyClaims{
		Claims: jwts.Claims{
			UserID: userID,
			Role:   enum.RoleUser,
		},
	})
	return c, w
}

func TestAgentHTTPCreateStreamResumeAndForbidden(t *testing.T) {
	h := newAgentTestHandler(t, httpStubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		_ = emit.EmitDelta(ctx, "第一段")
		time.Sleep(15 * time.Millisecond)
		_ = emit.EmitDelta(ctx, "第二段")
		return nil
	}))

	owner := ctype.NewID(101)
	other := ctype.NewID(202)

	// 1. POST /api/ai/agent/runs
	cCreate, wCreate := authedGinContext(http.MethodPost, "/api/ai/agent/runs", owner)
	cCreate.Set("requestJson", AgentRunCreateRequest{
		Scope:    "global",
		Messages: []AgentMessage{{Role: "user", Content: "你好"}},
	})
	h.AgentRunCreate(cCreate)

	var createEnv struct {
		Code int                    `json:"code"`
		Data AgentRunCreateResponse `json:"data"`
	}
	if err := json.Unmarshal(wCreate.Body.Bytes(), &createEnv); err != nil {
		t.Fatalf("decode create response: %v (body=%s)", err, wCreate.Body.String())
	}
	if createEnv.Code != 0 || createEnv.Data.RunID.IsZero() {
		t.Fatalf("unexpected create response: %+v", createEnv)
	}
	runID := createEnv.Data.RunID

	// 2. Unauthorized user gets rejected BEFORE SSE headers are written.
	cOther, wOther := authedGinContext(http.MethodGet, "/api/ai/agent/runs/"+runID.String()+"/stream", other)
	cOther.Set("requestUri", AgentRunIDRequest{ID: runID})
	h.AgentRunStream(cOther)
	if ct := wOther.Header().Get("Content-Type"); strings.Contains(ct, "text/event-stream") {
		t.Fatalf("unauthorized request must not switch to SSE, got Content-Type=%q", ct)
	}
	var forbiddenEnv struct {
		Code int               `json:"code"`
		Data map[string]string `json:"data"`
		Msg  string            `json:"msg"`
	}
	if err := json.Unmarshal(wOther.Body.Bytes(), &forbiddenEnv); err != nil {
		t.Fatalf("decode forbidden response: %v body=%s", err, wOther.Body.String())
	}
	if got := wOther.Header().Get("X-Error-Code"); got != "ai.run_forbidden" {
		t.Fatalf("expected X-Error-Code=ai.run_forbidden, got %q (body=%s)", got, wOther.Body.String())
	}
	if forbiddenEnv.Code == 0 {
		t.Fatalf("expected non-zero business code, got %+v", forbiddenEnv)
	}

	// 3. Owner subscribes to SSE stream and receives headers + events.
	cStream, wStream := authedGinContext(http.MethodGet, "/api/ai/agent/runs/"+runID.String()+"/stream", owner)
	cStream.Set("requestUri", AgentRunIDRequest{ID: runID})
	h.AgentRunStream(cStream)

	if got := wStream.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}
	if got := wStream.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}

	frames := sseFrames(wStream.Body.String())
	if len(frames) < 2 {
		t.Fatalf("expected >=2 SSE frames (delta + done), got %d: %s", len(frames), wStream.Body.String())
	}
	firstEv := parseAgentSSEFrame(t, frames[0])
	lastEv := parseAgentSSEFrame(t, frames[len(frames)-1])
	if lastEv.Type != agent.EventDone {
		t.Fatalf("last event should be done, got %+v", lastEv)
	}

	// 4. Resume with ?after=<firstCursor> only returns events after the first frame.
	cResume, wResume := authedGinContext(
		http.MethodGet,
		"/api/ai/agent/runs/"+runID.String()+"/stream?after="+firstEv.Cursor,
		owner,
	)
	cResume.Set("requestUri", AgentRunIDRequest{ID: runID})
	h.AgentRunStream(cResume)

	resumedFrames := sseFrames(wResume.Body.String())
	if len(resumedFrames) != len(frames)-1 {
		t.Fatalf("resumed frames = %d, want %d", len(resumedFrames), len(frames)-1)
	}
}

func TestAgentHTTPCancelEndpoint(t *testing.T) {
	h := newAgentTestHandler(t, httpStubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		_ = emit.EmitDelta(ctx, "半句")
		<-ctx.Done()
		return ctx.Err()
	}))

	owner := ctype.NewID(303)
	cCreate, wCreate := authedGinContext(http.MethodPost, "/api/ai/agent/runs", owner)
	cCreate.Set("requestJson", AgentRunCreateRequest{
		Scope:    "global",
		Messages: []AgentMessage{{Role: "user", Content: "长回复"}},
	})
	h.AgentRunCreate(cCreate)

	var createEnv struct {
		Code int                    `json:"code"`
		Data AgentRunCreateResponse `json:"data"`
	}
	_ = json.Unmarshal(wCreate.Body.Bytes(), &createEnv)
	runID := createEnv.Data.RunID

	cCancel, wCancel := authedGinContext(http.MethodPost, "/api/ai/agent/runs/"+runID.String()+"/cancel", owner)
	cCancel.Set("requestUri", AgentRunIDRequest{ID: runID})
	h.AgentRunCancel(cCancel)

	var cancelEnv struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(wCancel.Body.Bytes(), &cancelEnv); err != nil || cancelEnv.Code != 0 || cancelEnv.Msg != "已停止生成" {
		t.Fatalf("cancel failed: err=%v body=%s", err, wCancel.Body.String())
	}

	// Replaying after cancel ends with canceled terminal event.
	cStream, wStream := authedGinContext(http.MethodGet, "/api/ai/agent/runs/"+runID.String()+"/stream", owner)
	cStream.Set("requestUri", AgentRunIDRequest{ID: runID})
	h.AgentRunStream(cStream)

	frames := sseFrames(wStream.Body.String())
	if len(frames) == 0 {
		t.Fatalf("expected canceled frame in stream, got empty body")
	}
	last := parseAgentSSEFrame(t, frames[len(frames)-1])
	if last.Type != agent.EventCanceled {
		t.Fatalf("expected last event canceled, got %+v", last)
	}
}

func TestAgentHTTPStreamUIActionFrame(t *testing.T) {
	h := newAgentTestHandler(t, httpStubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		if err := emit.EmitEvent(ctx, agent.EventUIAction, agent.UIActionPayload{
			ActionID: "act_http_1",
			Action:   agent.ClientActionNavigatePage,
			Confirm:  false,
			Label:    "跳转到站内页面：/search?keyword=Go",
			Params:   map[string]any{"path": "/search?keyword=Go"},
		}); err != nil {
			return err
		}
		return emit.EmitDelta(ctx, "已为你跳转到搜索页。")
	}))

	owner := ctype.NewID(404)
	cCreate, wCreate := authedGinContext(http.MethodPost, "/api/ai/agent/runs", owner)
	cCreate.Set("requestJson", AgentRunCreateRequest{
		Scope:    "global",
		Messages: []AgentMessage{{Role: "user", Content: "带我搜 Go"}},
	})
	h.AgentRunCreate(cCreate)

	var createEnv struct {
		Code int                    `json:"code"`
		Data AgentRunCreateResponse `json:"data"`
	}
	if err := json.Unmarshal(wCreate.Body.Bytes(), &createEnv); err != nil || createEnv.Code != 0 {
		t.Fatalf("create run failed: err=%v body=%s", err, wCreate.Body.String())
	}

	cStream, wStream := authedGinContext(http.MethodGet, "/api/ai/agent/runs/"+createEnv.Data.RunID.String()+"/stream", owner)
	cStream.Set("requestUri", AgentRunIDRequest{ID: createEnv.Data.RunID})
	h.AgentRunStream(cStream)

	frames := sseFrames(wStream.Body.String())
	var gotAction *agent.UIActionPayload
	for _, f := range frames {
		ev := parseAgentSSEFrame(t, f)
		if ev.Type == agent.EventUIAction {
			if !strings.Contains(f, "event: ui_action") {
				t.Fatalf("SSE frame missing event: ui_action header: %q", f)
			}
			var payload agent.UIActionPayload
			if err := json.Unmarshal(ev.Data, &payload); err != nil {
				t.Fatalf("unmarshal ui_action payload: %v", err)
			}
			gotAction = &payload
		}
	}
	if gotAction == nil {
		t.Fatalf("expected ui_action SSE frame, body=%s", wStream.Body.String())
	}
	if gotAction.ActionID != "act_http_1" || gotAction.Action != agent.ClientActionNavigatePage || gotAction.Confirm {
		t.Fatalf("unexpected ui_action payload: %+v", gotAction)
	}
}

func authedGinContextWithRole(method, target string, userID ctype.ID, role enum.RoleType) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, nil)
	c.Set("claims", &jwts.MyClaims{
		Claims: jwts.Claims{
			UserID: userID,
			Role:   role,
		},
	})
	return c, w
}

func TestAgentHTTPCapabilitiesAndToolResult(t *testing.T) {
	var seq atomic.Uint64
	aiConf := conf.AI{
		Enable:            true,
		AssistantEnabled:  true,
		MaxConcurrentRuns: 10,
		Active: &conf.AIProvider{
			ID:     "1001",
			Vendor: "openai",
			Model:  "gpt-4o-mini",
			Fields: map[string]string{"api_key": "k"},
		},
		Agent: conf.AIAgentConfig{
			ExploreEnabled:       true,
			ClientActionsEnabled: true,
			MaxToolSteps:         3,
			DOMAgentScope:        conf.DOMAgentScopeAdminOnly,
			DOMMaxConcurrentRuns: 5,
			DOMAdminMaxSteps:     8,
			DOMUserMaxSteps:      4,
			DOMDailyUserLimit:    5,
		},
	}

	mgr := agent.NewRunManager(agent.ManagerOptions{
		Store: agent.NewMemoryRunStore(),
		Runner: httpStubRunner(func(ctx context.Context, _ conf.AI, req agent.RunRequest, emit agent.Emitter) error {
			if !req.DOMMode {
				return emit.EmitDelta(ctx, "normal")
			}
			// 发出一次 dom_tool_call 并通过 /tool-result 唤醒
			return emit.EmitEvent(ctx, agent.EventDOMToolCall, agent.DOMToolCallPayload{
				CallID: "call_http_1",
				Tool:   agent.DOMToolObserve,
				Label:  "观察当前页面元素",
			})
		}),
		AIConfig:       func() conf.AI { return aiConf },
		MaxConcurrent:  func() int { return 10 },
		NextID:         func() (ctype.ID, error) { return ctype.NewID(600000 + seq.Add(1)), nil },
		RunTimeout:     5 * time.Second,
		BatchWindow:    5 * time.Millisecond,
		DOMAutoTimeout: 2 * time.Second,
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = mgr.Shutdown(ctx)
	})
	svc := aiapp.New(nil, nil, nil, nil, func() conf.AI { return aiConf }, nil)
	h := NewHandler(svc, nil, nil).WithRunManager(mgr)

	adminID := ctype.NewID(1)
	userID := ctype.NewID(2)

	// 1. admin_only 下：站长 allowed=true, mode=full；普通用户 allowed=false, mode=none
	cAdminCap, wAdminCap := authedGinContextWithRole(http.MethodGet, "/api/ai/agent/capabilities", adminID, enum.RoleAdmin)
	h.AgentCapabilities(cAdminCap)
	var capEnv struct {
		Code int                       `json:"code"`
		Data AgentCapabilitiesResponse `json:"data"`
	}
	if err := json.Unmarshal(wAdminCap.Body.Bytes(), &capEnv); err != nil || !capEnv.Data.DOMAgentAllowed || capEnv.Data.DOMAgentMode != "full" || len(capEnv.Data.DOMAllowedActions) != len(conf.DefaultDOMAgentActions()) {
		t.Fatalf("admin capabilities = %s (err=%v)", wAdminCap.Body.String(), err)
	}

	cUserCap, wUserCap := authedGinContextWithRole(http.MethodGet, "/api/ai/agent/capabilities", userID, enum.RoleUser)
	h.AgentCapabilities(cUserCap)
	var userCapEnv struct {
		Code int                       `json:"code"`
		Data AgentCapabilitiesResponse `json:"data"`
	}
	if err := json.Unmarshal(wUserCap.Body.Bytes(), &userCapEnv); err != nil || userCapEnv.Data.DOMAgentAllowed || userCapEnv.Data.DOMAgentMode != "none" || len(userCapEnv.Data.DOMAllowedActions) != 0 {
		t.Fatalf("user capabilities in admin_only = %s (err=%v)", wUserCap.Body.String(), err)
	}

	// 2. 禁区快照（/admin）在 POST /runs 时被拒绝
	cBadSnap, wBadSnap := authedGinContextWithRole(http.MethodPost, "/api/ai/agent/runs", adminID, enum.RoleAdmin)
	cBadSnap.Set("requestJson", AgentRunCreateRequest{
		Scope:    "global",
		Messages: []AgentMessage{{Role: "user", Content: "帮我点开后台"}},
		DOMMode:  true,
		DOMSnapshot: &AgentDOMSnapshot{
			SnapshotID: "snap_forbidden",
			URL:        "/admin/site/ai",
			Summary:    "admin",
		},
	})
	h.AgentRunCreate(cBadSnap)
	if got := wBadSnap.Header().Get("X-Error-Code"); got != "ai.dom_forbidden_route" {
		t.Fatalf("forbidden route expected ai.dom_forbidden_route, got %q (body=%s)", got, wBadSnap.Body.String())
	}

	// 3. 普通用户在 admin_only 调 /tool-result 被硬拒绝
	cToolDenied, wToolDenied := authedGinContextWithRole(http.MethodPost, "/api/ai/agent/runs/123/tool-result", userID, enum.RoleUser)
	cToolDenied.Set("requestUri", AgentRunIDRequest{ID: ctype.NewID(123)})
	cToolDenied.Set("requestJson", AgentRunToolResultRequest{CallID: "call_1", OK: true})
	h.AgentRunToolResult(cToolDenied)
	if wToolDenied.Header().Get("X-Error-Code") == "" {
		t.Fatalf("expected error header for unauthorized tool-result, body=%s", wToolDenied.Body.String())
	}
}

func parseAgentSSEFrame(t *testing.T, frame string) agent.Event {
	t.Helper()
	idx := strings.Index(frame, "data:")
	if idx < 0 {
		t.Fatalf("frame missing data:: %q", frame)
	}
	raw := strings.TrimSpace(frame[idx+len("data:"):])
	var ev agent.Event
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatalf("unmarshal agent event: %v (raw=%q)", err, raw)
	}
	return ev
}
