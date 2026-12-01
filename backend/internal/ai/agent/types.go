// Package agent 实现全站智能体的后台运行态引擎（RunManager + 进程内 RunHub + RunStore 端口 + 直答 Runner）。
//
// 架构边界：
//   - HTTP 请求与模型生成彻底解耦：POST /runs 只启动 safego 后台任务并立即返回 run_id；
//   - 在线 SSE 订阅走进程内 RunHub 内存扇出，断线重连仅用非阻塞 XRANGE 补漏，绝不占每连接 Redis 阻塞连接；
//   - Runner 端口独立抽象，T2 先提供三层路由直答闭环，T3/T4 直接接入伴读与 eino Graph 而无需改动运行态引擎。
package agent

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"myblogx/conf"
	"myblogx/internal/ai"
	"myblogx/internal/kernel/ctype"
)

const (
	// DefaultRunTTL 是单次运行态元数据与事件流的 Redis 过期时间（5 分钟断点续传窗口）。
	DefaultRunTTL = 5 * time.Minute
	// DefaultUserLockTTL 是单用户并发锁的兜底 TTL（略长于 120s 单次硬超时，防崩溃死锁）。
	DefaultUserLockTTL = 130 * time.Second
	// DefaultRunTimeout 是单次智能体运行的硬超时上限（防止长流式任务拖垮 3.6G 单机）。
	DefaultRunTimeout = 120 * time.Second
	// DefaultMaxEvents 是单次运行态事件流的最大保留条目数（XADD MAXLEN 上限）。
	DefaultMaxEvents int64 = 500
	// DefaultBatchWindow 是流式 delta 微批合并窗口（降低高频 token 对 Redis 的 RTT 压力）。
	DefaultBatchWindow = 50 * time.Millisecond
	// DefaultBatchMaxBytes 是 delta 微批的字节上限，超过即提前刷出避免首字/长块卡顿。
	DefaultBatchMaxBytes = 512
)

// RunStatus 描述一次运行态的生命周期状态。
type RunStatus string

const (
	RunStatusRunning  RunStatus = "running"
	RunStatusDone     RunStatus = "done"
	RunStatusError    RunStatus = "error"
	RunStatusCanceled RunStatus = "canceled"
)

// IsTerminal 报告该运行状态是否已进入不可逆终态。
func (s RunStatus) IsTerminal() bool {
	return s == RunStatusDone || s == RunStatusError || s == RunStatusCanceled
}

// EventType 描述运行态事件流中的事件类型。
type EventType string

const (
	EventDelta       EventType = "delta"
	EventStatus      EventType = "status"
	EventUIAction    EventType = "ui_action"
	EventDOMToolCall EventType = "dom_tool_call"
	EventDone        EventType = "done"
	EventError       EventType = "error"
	EventCanceled    EventType = "canceled"
)

// IsTerminal 报告该事件类型是否为流终止帧。
func (t EventType) IsTerminal() bool {
	return t == EventDone || t == EventError || t == EventCanceled
}

// Event 是事件流中的单条有序事件（Cursor 与 Redis Stream ID 语义一致）。
type Event struct {
	Cursor string          `json:"id"`
	Type   EventType       `json:"type"`
	Data   json.RawMessage `json:"data,omitempty"`
	// Replay 标记该帧来自断线重连后的历史补发（XRANGE），用于前端区分历史回放与重连后的新实时事件。
	Replay bool `json:"replay,omitempty"`
}

// DeltaPayload 是 delta 事件的数据载荷。
type DeltaPayload struct {
	Content string `json:"content"`
}

// DonePayload 是 done 终态事件的数据载荷。
type DonePayload struct {
	FinishedAt int64 `json:"finished_at"`
}

// ErrorPayload 是 error 终态事件的数据载荷。
type ErrorPayload struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

// CanceledPayload 是 canceled 终态事件的数据载荷。
type CanceledPayload struct {
	Reason string `json:"reason"`
}

// RunMeta 是单次运行态的归属与状态元数据（存 Redis Hash，5 分钟过期）。
type RunMeta struct {
	RunID     ctype.ID  `json:"run_id"`
	UserID    ctype.ID  `json:"user_id"`
	Scope     string    `json:"scope"`
	Status    RunStatus `json:"status"`
	CreatedAt int64     `json:"created_at"`
}

// Message 是前端提交的单条对话消息。
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// PageContext 是前端提交的当前页面上下文（供 T3 阅读页伴读与 T4 导览使用）。
type PageContext struct {
	Kind         string    `json:"kind,omitempty"`
	ArticleID    *ctype.ID `json:"article_id,omitempty"`
	SelectedText string    `json:"selected_text,omitempty"`
}

// RunRequest 是创建智能体运行态的领域入参。
type RunRequest struct {
	Scope       string       `json:"scope"`
	Messages    []Message    `json:"messages"`
	PageContext PageContext  `json:"page_context"`
	IntentHint  string       `json:"intent_hint,omitempty"`
	DOMMode     bool         `json:"dom_mode,omitempty"`
	DOMSnapshot *DOMSnapshot `json:"dom_snapshot,omitempty"`
}

// IsArticleContextKind 报告本次请求是否声明处于文章阅读页上下文。
func (r RunRequest) IsArticleContextKind() bool {
	return strings.EqualFold(strings.TrimSpace(r.PageContext.Kind), "article")
}

// IsArticleCompanion 报告本次请求是否为携带有效 article_id 的阅读页伴读请求。
func (r RunRequest) IsArticleCompanion() bool {
	return r.IsArticleContextKind() && r.PageContext.ArticleID != nil && !r.PageContext.ArticleID.IsZero()
}

// ResolveScene 返回本次运行在三层模型路由与日志上报中使用的业务场景名。
func (r RunRequest) ResolveScene() string {
	if r.IsArticleCompanion() {
		return ai.SceneArticleCompanion
	}
	return ai.SceneAgentChat
}

// Emitter 是 Runner 向运行态流输出事件的端口（内部自动处理 delta 微批与终态有序性）。
type Emitter interface {
	EmitDelta(ctx context.Context, chunk string) error
	EmitEvent(ctx context.Context, eventType EventType, payload any) error
}

// Runner 是智能体执行引擎端口：T2 提供直答实现，T3/T4 替换为伴读与 eino Graph。
type Runner interface {
	Run(ctx context.Context, aiConf conf.AI, req RunRequest, emit Emitter) error
}

// RunStore 是运行态持久化与单用户并发锁端口（生产走 Redis Stream，测试/无 Redis 退回内存实现）。
type RunStore interface {
	AcquireUserLock(ctx context.Context, userID ctype.ID, runID ctype.ID, ttl time.Duration) (bool, error)
	ReleaseUserLock(ctx context.Context, userID ctype.ID, runID ctype.ID) error
	CreateRun(ctx context.Context, meta RunMeta, ttl time.Duration) error
	GetRunMeta(ctx context.Context, runID ctype.ID) (*RunMeta, error)
	UpdateRunStatus(ctx context.Context, runID ctype.ID, status RunStatus, ttl time.Duration) error
	AppendEvent(ctx context.Context, runID ctype.ID, eventType EventType, data json.RawMessage, ttl time.Duration, maxLen int64) (Event, error)
	ReadEventsAfter(ctx context.Context, runID ctype.ID, afterCursor string) ([]Event, error)
}

// CompareStreamCursor 按 Redis Stream ID（"<ms>-<seq>"）的数值序比较两条游标。
// 返回 -1 表示 a < b，0 表示相等，1 表示 a > b；空游标小于任意非空游标。
func CompareStreamCursor(a, b string) int {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	aMs, aSeq, aOK := parseStreamID(a)
	bMs, bSeq, bOK := parseStreamID(b)
	if aOK && bOK {
		if aMs != bMs {
			if aMs < bMs {
				return -1
			}
			return 1
		}
		if aSeq != bSeq {
			if aSeq < bSeq {
				return -1
			}
			return 1
		}
		return 0
	}
	if a < b {
		return -1
	}
	return 1
}

func parseStreamID(raw string) (int64, int64, bool) {
	parts := strings.SplitN(raw, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	ms, err1 := strconv.ParseInt(parts[0], 10, 64)
	seq, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return ms, seq, true
}
