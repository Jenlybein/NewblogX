package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"myblogx/conf"
	"myblogx/internal/ai"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/config"
	"myblogx/internal/platform/idgen"
	"myblogx/internal/platform/safego"
)

// Logger 是运行态引擎依赖的窄日志接口。
type Logger interface {
	Errorf(format string, args ...any)
}

// ManagerOptions 构造 RunManager 所需的配置与注入端口。
type ManagerOptions struct {
	Store         RunStore
	Runner        Runner
	ArticleReader PublicArticleReader
	AIConfig      func() conf.AI
	MaxConcurrent func() int
	NextID        func() (ctype.ID, error)
	Logger        Logger
	RunTimeout    time.Duration
	BatchWindow   time.Duration
	RunTTL        time.Duration
	UserLockTTL   time.Duration
	MaxEvents     int64
}

type activeRun struct {
	runID          ctype.ID
	userID         ctype.ID
	cancel         context.CancelFunc
	canceledByUser atomic.Bool
	done           chan struct{}
}

// RunManager 统一编排智能体运行态：双层并发闸门、动作级额度预扣、safego 后台执行、
// 50ms delta 微批落流、RunHub 实时扇出、XRANGE 断点续传与优雅停机。
type RunManager struct {
	store         RunStore
	hub           *RunHub
	runner        Runner
	articleReader PublicArticleReader
	aiConf        func() conf.AI
	maxConcurrent func() int
	nextID        func() (ctype.ID, error)
	logger        Logger

	runTimeout  time.Duration
	batchWindow time.Duration
	runTTL      time.Duration
	userLockTTL time.Duration
	maxEvents   int64

	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc

	mu         sync.Mutex
	activeRuns map[ctype.ID]*activeRun
	wg         sync.WaitGroup
}

// NewRunManager 构造运行态管理器。
func NewRunManager(opts ManagerOptions) *RunManager {
	store := opts.Store
	if store == nil {
		store = NewMemoryRunStore()
	}
	nextID := opts.NextID
	if nextID == nil {
		nextID = idgen.Next
	}
	runTimeout := opts.RunTimeout
	if runTimeout <= 0 {
		runTimeout = DefaultRunTimeout
	}
	batchWindow := opts.BatchWindow
	if batchWindow <= 0 {
		batchWindow = DefaultBatchWindow
	}
	runTTL := opts.RunTTL
	if runTTL <= 0 {
		runTTL = DefaultRunTTL
	}
	userLockTTL := opts.UserLockTTL
	if userLockTTL <= 0 {
		userLockTTL = DefaultUserLockTTL
	}
	maxEvents := opts.MaxEvents
	if maxEvents <= 0 {
		maxEvents = DefaultMaxEvents
	}
	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	return &RunManager{
		store:          store,
		hub:            NewRunHub(),
		runner:         opts.Runner,
		articleReader:  opts.ArticleReader,
		aiConf:         opts.AIConfig,
		maxConcurrent:  opts.MaxConcurrent,
		nextID:         nextID,
		logger:         opts.Logger,
		runTimeout:     runTimeout,
		batchWindow:    batchWindow,
		runTTL:         runTTL,
		userLockTTL:    userLockTTL,
		maxEvents:      maxEvents,
		shutdownCtx:    shutdownCtx,
		shutdownCancel: shutdownCancel,
		activeRuns:     make(map[ctype.ID]*activeRun),
	}
}

// CreateRun 校验开关/路由/并发闸门/单用户锁/日额度，经 safego.Go 启动后台运行并立即返回 run_id。
func (m *RunManager) CreateRun(ctx context.Context, userID ctype.ID, isAdmin bool, req RunRequest) (ctype.ID, error) {
	if userID.IsZero() {
		return "", apperr.New(apperr.CodeAuthRequired)
	}
	cleanedMessages := sanitizeMessages(req.Messages)
	if !hasUserMessage(cleanedMessages) {
		return "", apperr.New(apperr.CodeAIRunInvalidInput)
	}
	req.Messages = cleanedMessages
	if req.IsArticleContextKind() && (req.PageContext.ArticleID == nil || req.PageContext.ArticleID.IsZero()) {
		return "", apperr.New(apperr.CodeAIRunInvalidInput)
	}
	if strings.TrimSpace(req.Scope) == "" {
		if req.IsArticleCompanion() {
			req.Scope = "article:" + req.PageContext.ArticleID.String()
		} else {
			req.Scope = "global"
		}
	}

	if m.aiConf == nil || m.runner == nil {
		return "", apperr.New(apperr.CodeAIConfigMissing)
	}
	aiConf := m.aiConf()
	if !aiConf.Enable {
		return "", apperr.New(apperr.CodeAIServiceOff)
	}
	if !aiConf.AssistantEnabled {
		return "", apperr.New(apperr.CodeAIAgentDisabled)
	}
	scene := req.ResolveScene()
	if _, err := ai.ResolveRoute(aiConf, scene); err != nil {
		return "", err
	}
	// 阅读页伴读入口前置校验：仅允许「已发布且公开可见」文章进入后台运行态，
	// 拒绝草稿/待审/隐藏文章时不占并发槽位也不扣每日额度；正常公开文章经短缓存预热后 Runner 直接命中内存。
	if req.IsArticleCompanion() && m.articleReader != nil {
		if _, err := m.articleReader.ReadPublicArticle(ctx, *req.PageContext.ArticleID); err != nil {
			return "", err
		}
	}

	runID, err := m.nextID()
	if err != nil {
		return "", apperr.Wrap(apperr.CodeCommonServiceFailed, err)
	}

	// 1. 全站有界并发闸门（现读配置上限，管理员调整 max_concurrent_runs 立即生效）。
	if err := m.reserveGlobalSlot(runID, userID); err != nil {
		return "", err
	}
	releaseSlot := func() {
		m.mu.Lock()
		delete(m.activeRuns, runID)
		m.mu.Unlock()
	}

	// 2. 单用户并发锁（同一用户同一时间最多跑 1 个 run）。
	locked, err := m.store.AcquireUserLock(ctx, userID, runID, m.userLockTTL)
	if err != nil {
		releaseSlot()
		return "", apperr.Wrap(apperr.CodeCommonServiceFailed, err)
	}
	if !locked {
		releaseSlot()
		return "", apperr.New(apperr.CodeAIRunBusy)
	}
	releaseLock := func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = m.store.ReleaseUserLock(unlockCtx, userID, runID)
	}

	// 3. 动作级每日额度预扣（ADR-0028）：一次提问预扣 1 次，系统性失败幂等返还。
	lease, err := ai.BuyActionQuota(ctx, aiConf, ai.SceneAgentChat, userID, isAdmin)
	if err != nil {
		releaseLock()
		releaseSlot()
		return "", err
	}

	meta := RunMeta{
		RunID:     runID,
		UserID:    userID,
		Scope:     req.Scope,
		Status:    RunStatusRunning,
		CreatedAt: time.Now().UnixMilli(),
	}
	if err := m.store.CreateRun(ctx, meta, m.runTTL); err != nil {
		if lease != nil {
			_ = lease.Release(context.Background())
		}
		releaseLock()
		releaseSlot()
		return "", apperr.Wrap(apperr.CodeCommonServiceFailed, err)
	}

	runCtx, cancel := context.WithTimeout(m.shutdownCtx, m.runTimeout)
	reqMeta := ai.CallMetaFrom(ctx)
	runCtx = ai.WithCallMeta(runCtx, ai.CallMeta{
		Scene:     scene,
		UserID:    userID,
		IsAdmin:   isAdmin,
		RequestID: reqMeta.RequestID,
		TraceID:   reqMeta.TraceID,
		Billing:   ai.BillingPrecharged,
	})

	m.mu.Lock()
	active := m.activeRuns[runID]
	active.cancel = cancel
	m.mu.Unlock()

	m.hub.OpenRun(runID)
	m.wg.Add(1)
	safego.Go(m.panicHandler(), func() {
		defer m.wg.Done()
		m.executeRun(runCtx, active, aiConf, req, lease)
	})

	return runID, nil
}

// VerifyAccess 校验运行态存在性与跨用户归属（供 SSE handler 在切换流头前早退）。
func (m *RunManager) VerifyAccess(ctx context.Context, userID, runID ctype.ID) (*RunMeta, error) {
	if userID.IsZero() {
		return nil, apperr.New(apperr.CodeAuthRequired)
	}
	if runID.IsZero() {
		return nil, apperr.New(apperr.CodeAIRunNotFound)
	}
	meta, err := m.store.GetRunMeta(ctx, runID)
	if err != nil {
		return nil, apperr.Wrap(apperr.CodeCommonServiceFailed, err)
	}
	if meta == nil {
		return nil, apperr.New(apperr.CodeAIRunNotFound)
	}
	if meta.UserID != userID {
		return nil, apperr.New(apperr.CodeAIRunForbidden)
	}
	return meta, nil
}

// Subscribe 先订阅内存 RunHub、再用非阻塞 XRANGE 补齐 afterCursor 之后的事件，再实时扇出至终态。
func (m *RunManager) Subscribe(
	ctx context.Context,
	userID ctype.ID,
	runID ctype.ID,
	afterCursor string,
	onEvent func(Event) error,
) error {
	meta, err := m.VerifyAccess(ctx, userID, runID)
	if err != nil {
		return err
	}

	// 先挂 RunHub 再读 XRANGE，配合游标去重保证「零漏帧、零重复帧、零阻塞 Redis 连接」。
	sub, unsubscribe := m.hub.Subscribe(runID)
	defer unsubscribe()

	lastCursor := strings.TrimSpace(afterCursor)
	isResume := lastCursor != ""
	seenTerminal, err := m.replayMissed(ctx, runID, &lastCursor, isResume, onEvent)
	if err != nil || seenTerminal {
		return err
	}

	// 若任务在订阅前就已结束且历史已全部追完，直接干净退出。
	if meta.Status.IsTerminal() && !m.hub.IsActive(runID) {
		return nil
	}
	latestMeta, err := m.store.GetRunMeta(ctx, runID)
	if err == nil && latestMeta != nil && latestMeta.Status.IsTerminal() && !m.hub.IsActive(runID) {
		_, replayErr := m.replayMissed(ctx, runID, &lastCursor, isResume, onEvent)
		return replayErr
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-sub.Overflowed():
			// 消费过慢触发溢出：用非阻塞 XRANGE 追齐后结束本轮，由客户端决定是否重连。
			_, replayErr := m.replayMissed(ctx, runID, &lastCursor, false, onEvent)
			return replayErr
		case ev, ok := <-sub.Events():
			if !ok {
				// 通道关闭说明运行已结束，做一次收尾 XRANGE 确保终态帧未漏。
				_, replayErr := m.replayMissed(ctx, runID, &lastCursor, false, onEvent)
				return replayErr
			}
			if lastCursor != "" && CompareStreamCursor(ev.Cursor, lastCursor) <= 0 {
				continue
			}
			if err := onEvent(ev); err != nil {
				return err
			}
			lastCursor = ev.Cursor
			if ev.Type.IsTerminal() {
				return nil
			}
		}
	}
}

// CancelRun 校验归属并立即取消后台运行态的 ctx（立刻中止上游 LLM 计费）、发射 canceled 终态并释放锁。
func (m *RunManager) CancelRun(ctx context.Context, userID, runID ctype.ID) error {
	meta, err := m.VerifyAccess(ctx, userID, runID)
	if err != nil {
		return err
	}

	m.mu.Lock()
	active := m.activeRuns[runID]
	m.mu.Unlock()

	if active != nil {
		active.canceledByUser.Store(true)
		if active.cancel != nil {
			active.cancel()
		}
		select {
		case <-active.done:
		case <-ctx.Done():
		case <-time.After(1 * time.Second):
		}
		return nil
	}

	// 已经处于终态时幂等成功，并兜底释放可能残留的用户锁。
	if meta.Status.IsTerminal() {
		_ = m.store.ReleaseUserLock(ctx, userID, runID)
		return nil
	}

	// 进程重启后遗留的孤立 running 元数据：直接标记为 canceled 并释放用户锁。
	_ = m.appendAndPublish(ctx, runID, EventCanceled, CanceledPayload{Reason: "user_canceled"})
	_ = m.store.UpdateRunStatus(ctx, runID, RunStatusCanceled, m.runTTL)
	_ = m.store.ReleaseUserLock(ctx, userID, runID)
	m.hub.CloseRun(runID)
	return nil
}

// Shutdown 优雅停机：取消全部后台运行态并在 ctx 截止前等待其收口。
func (m *RunManager) Shutdown(ctx context.Context) error {
	m.shutdownCancel()
	done := make(chan struct{})
	safego.Go(m.panicHandler(), func() {
		m.wg.Wait()
		close(done)
	})
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *RunManager) reserveGlobalSlot(runID, userID ctype.ID) error {
	limit := config.DefaultAIMaxConcurrentRuns
	if m.maxConcurrent != nil {
		limit = config.NormalizeAIMaxConcurrentRuns(m.maxConcurrent())
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.activeRuns) >= limit {
		return apperr.New(apperr.CodeAIRunCapacityFull)
	}
	m.activeRuns[runID] = &activeRun{
		runID:  runID,
		userID: userID,
		done:   make(chan struct{}),
	}
	return nil
}

func (m *RunManager) executeRun(
	runCtx context.Context,
	active *activeRun,
	aiConf conf.AI,
	req RunRequest,
	lease ai.QuotaLease,
) {
	cleanupCtx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 5*time.Second)
	}

	defer func() {
		if active.cancel != nil {
			active.cancel()
		}
		cCtx, cCancel := cleanupCtx()
		_ = m.store.ReleaseUserLock(cCtx, active.userID, active.runID)
		cCancel()

		m.mu.Lock()
		delete(m.activeRuns, active.runID)
		m.mu.Unlock()

		m.hub.CloseRun(active.runID)
		close(active.done)
	}()

	emitter := newBatchingEmitter(m, active.runID, m.batchWindow)
	var runErr error
	var panicked bool

	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked = true
				if m.logger != nil {
					m.logger.Errorf("agent runner panic (run=%s): %v", active.runID.String(), r)
				}
				runErr = apperr.New(apperr.CodeCommonServiceFailed)
			}
		}()
		runErr = m.runner.Run(runCtx, aiConf, req, emitter)
	}()

	flushCtx, flushCancel := cleanupCtx()
	defer flushCancel()
	emitter.Flush(flushCtx)

	switch {
	case active.canceledByUser.Load():
		_ = m.appendAndPublish(flushCtx, active.runID, EventCanceled, CanceledPayload{Reason: "user_canceled"})
		_ = m.store.UpdateRunStatus(flushCtx, active.runID, RunStatusCanceled, m.runTTL)

	case runErr != nil || panicked:
		// 系统性失败（含超时 / 上游故障 / panic / 服务优雅停机）：幂等返还预扣额度。
		if lease != nil {
			_ = lease.Release(flushCtx)
		}
		payload := buildErrorPayload(runErr)
		_ = m.appendAndPublish(flushCtx, active.runID, EventError, payload)
		_ = m.store.UpdateRunStatus(flushCtx, active.runID, RunStatusError, m.runTTL)

	default:
		_ = m.appendAndPublish(flushCtx, active.runID, EventDone, DonePayload{FinishedAt: time.Now().UnixMilli()})
		_ = m.store.UpdateRunStatus(flushCtx, active.runID, RunStatusDone, m.runTTL)
	}
}

func (m *RunManager) replayMissed(
	ctx context.Context,
	runID ctype.ID,
	lastCursor *string,
	markReplay bool,
	onEvent func(Event) error,
) (bool, error) {
	missed, err := m.store.ReadEventsAfter(ctx, runID, *lastCursor)
	if err != nil {
		return false, apperr.Wrap(apperr.CodeCommonServiceFailed, err)
	}
	for _, ev := range missed {
		if *lastCursor != "" && CompareStreamCursor(ev.Cursor, *lastCursor) <= 0 {
			continue
		}
		if markReplay {
			ev.Replay = true
		}
		if err := onEvent(ev); err != nil {
			return false, err
		}
		*lastCursor = ev.Cursor
		if ev.Type.IsTerminal() {
			return true, nil
		}
	}
	return false, nil
}

func (m *RunManager) appendAndPublish(ctx context.Context, runID ctype.ID, eventType EventType, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ev, err := m.store.AppendEvent(ctx, runID, eventType, raw, m.runTTL, m.maxEvents)
	if err != nil {
		if m.logger != nil {
			m.logger.Errorf("append agent run event failed (run=%s type=%s): %v", runID.String(), eventType, err)
		}
		return err
	}
	m.hub.Publish(runID, ev)
	return nil
}

func (m *RunManager) panicHandler() safego.PanicHandler {
	return func(recovered any, stack []byte) {
		if m.logger != nil {
			m.logger.Errorf("agent run goroutine panic: %v\n%s", recovered, string(stack))
		}
	}
}

// batchingEmitter 把高频 token delta 按 ~50ms（或 512B）微批合并后写入 RunStore 并扇出到 RunHub。
type batchingEmitter struct {
	mgr         *RunManager
	runID       ctype.ID
	batchWindow time.Duration

	mu        sync.Mutex
	buf       strings.Builder
	lastFlush time.Time
}

func newBatchingEmitter(mgr *RunManager, runID ctype.ID, window time.Duration) *batchingEmitter {
	return &batchingEmitter{
		mgr:         mgr,
		runID:       runID,
		batchWindow: window,
	}
}

func (e *batchingEmitter) EmitDelta(ctx context.Context, chunk string) error {
	if chunk == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	var toFlush string
	e.mu.Lock()
	now := time.Now()
	e.buf.WriteString(chunk)
	shouldFlush := e.lastFlush.IsZero() ||
		e.buf.Len() >= DefaultBatchMaxBytes ||
		now.Sub(e.lastFlush) >= e.batchWindow
	if shouldFlush {
		toFlush = e.buf.String()
		e.buf.Reset()
		e.lastFlush = now
	}
	e.mu.Unlock()

	if toFlush == "" {
		return nil
	}
	return e.mgr.appendAndPublish(ctx, e.runID, EventDelta, DeltaPayload{Content: toFlush})
}

func (e *batchingEmitter) EmitEvent(ctx context.Context, eventType EventType, payload any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.Flush(ctx)
	return e.mgr.appendAndPublish(ctx, e.runID, eventType, payload)
}

func (e *batchingEmitter) Flush(ctx context.Context) {
	e.mu.Lock()
	pending := e.buf.String()
	e.buf.Reset()
	e.lastFlush = time.Now()
	e.mu.Unlock()

	if pending == "" {
		return
	}
	_ = e.mgr.appendAndPublish(ctx, e.runID, EventDelta, DeltaPayload{Content: pending})
}

func buildErrorPayload(err error) ErrorPayload {
	if err == nil {
		return ErrorPayload{
			Code:    string(apperr.CodeCommonServiceFailed),
			Message: apperr.Message(apperr.CodeCommonServiceFailed),
		}
	}
	if code, ok := apperr.CodeOf(err); ok {
		return ErrorPayload{
			Code:    string(code),
			Message: apperr.Message(code),
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		timeoutErr := apperr.New(apperr.CodeAITimeout)
		code, _ := apperr.CodeOf(timeoutErr)
		return ErrorPayload{
			Code:    string(code),
			Message: apperr.Message(code),
		}
	}
	return ErrorPayload{
		Code:    string(apperr.CodeAIRequestFailed),
		Message: apperr.Message(apperr.CodeAIRequestFailed),
	}
}

func sanitizeMessages(in []Message) []Message {
	out := make([]Message, 0, len(in))
	for _, msg := range in {
		content := strings.TrimSpace(msg.Content)
		if content == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if role != "assistant" {
			role = "user"
		}
		out = append(out, Message{Role: role, Content: content})
	}
	return out
}

func hasUserMessage(msgs []Message) bool {
	for _, msg := range msgs {
		if msg.Role == "user" && strings.TrimSpace(msg.Content) != "" {
			return true
		}
	}
	return false
}
