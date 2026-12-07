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
	Store             RunStore
	Runner            Runner
	ArticleReader     PublicArticleReader
	AIConfig          func() conf.AI
	MaxConcurrent     func() int
	NextID            func() (ctype.ID, error)
	Logger            Logger
	RunTimeout        time.Duration
	BatchWindow       time.Duration
	RunTTL            time.Duration
	UserLockTTL       time.Duration
	MaxEvents         int64
	DOMAutoTimeout    time.Duration
	DOMConfirmTimeout time.Duration
}

type pendingToolCall struct {
	ch                 chan ClientToolResult
	expectedSnapshotID string
}

type activeRun struct {
	runID             ctype.ID
	userID            ctype.ID
	isDOM             bool
	domMode           DOMAgentMode
	domAllowedActions []string
	isAdmin           bool
	cancel            context.CancelFunc
	canceledByUser    atomic.Bool
	done              chan struct{}

	domMu          sync.Mutex
	domClosed      bool
	pendingTools   map[string]pendingToolCall
	latestSnapshot *DOMSnapshot
}

func (a *activeRun) registerPendingTool(callID, expectedSnapshotID string) (chan ClientToolResult, error) {
	a.domMu.Lock()
	defer a.domMu.Unlock()
	if a.domClosed {
		return nil, errDOMRunClosed
	}
	if a.pendingTools == nil {
		a.pendingTools = make(map[string]pendingToolCall)
	}
	ch := make(chan ClientToolResult, 1)
	a.pendingTools[callID] = pendingToolCall{
		ch:                 ch,
		expectedSnapshotID: strings.TrimSpace(expectedSnapshotID),
	}
	return ch, nil
}

func (a *activeRun) unregisterPendingTool(callID string) {
	a.domMu.Lock()
	defer a.domMu.Unlock()
	if pending, ok := a.pendingTools[callID]; ok {
		delete(a.pendingTools, callID)
		close(pending.ch)
	}
}

func (a *activeRun) deliverToolResult(res ClientToolResult) error {
	a.domMu.Lock()
	defer a.domMu.Unlock()
	if a.domClosed {
		return apperr.New(apperr.CodeAIDOMToolCallNotFound)
	}
	pending, ok := a.pendingTools[res.CallID]
	if !ok {
		return apperr.New(apperr.CodeAIDOMToolCallNotFound)
	}
	if !res.Aborted && pending.expectedSnapshotID != "" && res.SnapshotID != pending.expectedSnapshotID {
		return apperr.New(apperr.CodeAIDOMSnapshotInvalid)
	}
	delete(a.pendingTools, res.CallID)
	if res.Snapshot != nil && !res.Aborted {
		a.cacheDOMSnapshotLocked(res.Snapshot)
	}
	pending.ch <- res
	close(pending.ch)
	return nil
}

func (a *activeRun) abortPendingTools() {
	a.domMu.Lock()
	defer a.domMu.Unlock()
	if a.domClosed {
		return
	}
	a.domClosed = true
	for id, pending := range a.pendingTools {
		delete(a.pendingTools, id)
		close(pending.ch)
	}
}

func (a *activeRun) cacheDOMSnapshot(snap *DOMSnapshot) {
	if snap == nil {
		return
	}
	a.domMu.Lock()
	defer a.domMu.Unlock()
	a.cacheDOMSnapshotLocked(snap)
}

func (a *activeRun) cacheDOMSnapshotLocked(snap *DOMSnapshot) {
	if snap == nil || snap.SnapshotID == "" {
		return
	}
	cp := *snap
	if len(snap.Elements) > 0 {
		cp.Elements = append([]DOMElementMeta(nil), snap.Elements...)
	}
	a.latestSnapshot = &cp
}

func (a *activeRun) latestDOMSnapshot() *DOMSnapshot {
	a.domMu.Lock()
	defer a.domMu.Unlock()
	if a.latestSnapshot == nil {
		return nil
	}
	cp := *a.latestSnapshot
	if len(a.latestSnapshot.Elements) > 0 {
		cp.Elements = append([]DOMElementMeta(nil), a.latestSnapshot.Elements...)
	}
	return &cp
}

// RunManager 统一编排智能体运行态：双层并发闸门、独立 DOM 并发子池、动作级额度预扣、
// safego 后台执行、50ms delta 微批落流、RunHub 实时扇出、XRANGE 断点续传与优雅停机。
type RunManager struct {
	store         RunStore
	hub           *RunHub
	runner        Runner
	articleReader PublicArticleReader
	aiConf        func() conf.AI
	maxConcurrent func() int
	nextID        func() (ctype.ID, error)
	logger        Logger

	runTimeout        time.Duration
	batchWindow       time.Duration
	runTTL            time.Duration
	userLockTTL       time.Duration
	maxEvents         int64
	domAutoTimeout    time.Duration
	domConfirmTimeout time.Duration

	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc

	mu            sync.Mutex
	activeRuns    map[ctype.ID]*activeRun
	finishingRuns map[ctype.ID]chan struct{}
	domActiveRuns map[ctype.ID]struct{}
	wg            sync.WaitGroup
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
	domAutoTimeout := opts.DOMAutoTimeout
	if domAutoTimeout <= 0 {
		domAutoTimeout = DefaultDOMAutoTimeout
	}
	domConfirmTimeout := opts.DOMConfirmTimeout
	if domConfirmTimeout <= 0 {
		domConfirmTimeout = DefaultDOMConfirmTimeout
	}
	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	return &RunManager{
		store:             store,
		hub:               NewRunHub(),
		runner:            opts.Runner,
		articleReader:     opts.ArticleReader,
		aiConf:            opts.AIConfig,
		maxConcurrent:     opts.MaxConcurrent,
		nextID:            nextID,
		logger:            opts.Logger,
		runTimeout:        runTimeout,
		batchWindow:       batchWindow,
		runTTL:            runTTL,
		userLockTTL:       userLockTTL,
		maxEvents:         maxEvents,
		domAutoTimeout:    domAutoTimeout,
		domConfirmTimeout: domConfirmTimeout,
		shutdownCtx:       shutdownCtx,
		shutdownCancel:    shutdownCancel,
		activeRuns:        make(map[ctype.ID]*activeRun),
		finishingRuns:     make(map[ctype.ID]chan struct{}),
		domActiveRuns:     make(map[ctype.ID]struct{}),
	}
}

// ResolveDOMCapability 按当前实时站点配置与登录角色返回是否允许使用页面 DOM 操控及对应权限档位。
func (m *RunManager) ResolveDOMCapability(userID ctype.ID, isAdmin bool) (bool, DOMAgentMode) {
	if m == nil || m.aiConf == nil {
		return false, DOMAgentModeNone
	}
	return ResolveDOMAgentCapability(m.aiConf(), userID, isAdmin)
}

// ResolveDOMAllowedActions 返回当前实时站点配置下已开启的 PageAgent 可配置能力列表（已归一化）。
func (m *RunManager) ResolveDOMAllowedActions() []string {
	if m == nil || m.aiConf == nil {
		return conf.DefaultDOMAgentActions()
	}
	norm := config.NormalizeAIAgentConfig(m.aiConf().Agent)
	return append([]string(nil), norm.DOMAllowedActions...)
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
	aiConf.Agent = config.NormalizeAIAgentConfig(aiConf.Agent)

	domMode := DOMAgentModeNone
	if req.DOMMode {
		allowed, mode := ResolveDOMAgentCapability(aiConf, userID, isAdmin)
		if !allowed {
			return "", apperr.New(apperr.CodeAIDOMForbidden)
		}
		if req.DOMSnapshot != nil {
			if err := ValidateDOMSnapshot(req.DOMSnapshot); err != nil {
				return "", err
			}
		}
		domMode = mode
	} else {
		req.DOMSnapshot = nil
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

	// 1. 全站有界并发闸门（DOM 操控走独立并发子池，慢 DOM 任务绝不拖垮常规对话）。
	domLimit := config.NormalizeDOMMaxConcurrentRuns(aiConf.Agent.DOMMaxConcurrentRuns)
	if err := m.reserveGlobalSlot(runID, userID, req.DOMMode, domMode, aiConf.Agent.DOMAllowedActions, isAdmin, domLimit); err != nil {
		return "", err
	}
	releaseSlot := func() {
		m.mu.Lock()
		delete(m.activeRuns, runID)
		delete(m.domActiveRuns, runID)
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

	// 3. 动作级每日额度预扣（ADR-0028）：一次提问预扣 1 次，系统性失败幂等返还；
	//    DOM 模式对非管理员另行预扣独立的每日 DOM 操控额度（管理员豁免，0 = 不限）。
	lease, err := ai.BuyActionQuota(ctx, aiConf, ai.SceneAgentChat, userID, isAdmin)
	if err != nil {
		releaseLock()
		releaseSlot()
		return "", err
	}
	var domLease ai.QuotaLease
	if req.DOMMode {
		domLease, err = ai.BuyActionQuota(ctx, aiConf, ai.SceneAgentDOM, userID, isAdmin)
		if err != nil {
			if lease != nil {
				_ = lease.Release(context.Background())
			}
			releaseLock()
			releaseSlot()
			return "", err
		}
	}

	meta := RunMeta{
		RunID:     runID,
		UserID:    userID,
		Scope:     req.Scope,
		Status:    RunStatusRunning,
		CreatedAt: time.Now().UnixMilli(),
	}
	if err := m.store.CreateRun(ctx, meta, m.runTTL); err != nil {
		if domLease != nil {
			_ = domLease.Release(context.Background())
		}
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
	earlyCanceled := active.canceledByUser.Load()
	if req.DOMMode && req.DOMSnapshot != nil {
		active.cacheDOMSnapshot(req.DOMSnapshot)
	}
	m.mu.Unlock()
	if earlyCanceled {
		cancel()
	}

	m.hub.OpenRun(runID)
	m.wg.Add(1)
	safego.Go(m.panicHandler(), func() {
		defer m.wg.Done()
		m.executeRun(runCtx, active, aiConf, req, lease, domLease)
	})

	return runID, nil
}

// SubmitToolResult 接收前端上报的 DOM 工具执行回执，校验归属/权限/快照体积后唤醒挂起协程。
func (m *RunManager) SubmitToolResult(
	ctx context.Context,
	userID ctype.ID,
	isAdmin bool,
	runID ctype.ID,
	result ClientToolResult,
) error {
	if userID.IsZero() {
		return apperr.New(apperr.CodeAuthRequired)
	}
	if _, err := m.VerifyAccess(ctx, userID, runID); err != nil {
		return err
	}
	if allowed, _ := m.ResolveDOMCapability(userID, isAdmin); !allowed {
		return apperr.New(apperr.CodeAIDOMForbidden)
	}
	result.CallID = strings.TrimSpace(result.CallID)
	if result.CallID == "" {
		return apperr.New(apperr.CodeAIRunInvalidInput)
	}
	result.SnapshotID = sanitizeSingleLineText(result.SnapshotID, 64)
	result.Message = sanitizeSingleLineText(result.Message, 500)
	if !result.Aborted && result.Snapshot != nil {
		if err := ValidateDOMSnapshot(result.Snapshot); err != nil {
			return err
		}
	}

	m.mu.Lock()
	active := m.activeRuns[runID]
	m.mu.Unlock()
	if active == nil || !active.isDOM {
		return apperr.New(apperr.CodeAIRunNotFound)
	}
	if err := active.deliverToolResult(result); err != nil {
		return err
	}
	return nil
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
	defer func() { unsubscribe() }()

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

	resubscribeAfterOverflow := func() (bool, error) {
		// 消费过慢触发溢出：先重新挂上 RunHub 再非阻塞 XRANGE 补齐，继续推流直到真实终态，
		// 避免运行态仍活跃时静默关闭 SSE 导致前端把截断回答误判为 done。
		unsubscribe()
		sub, unsubscribe = m.hub.Subscribe(runID)
		seen, replayErr := m.replayMissed(ctx, runID, &lastCursor, false, onEvent)
		if replayErr != nil || seen {
			return true, replayErr
		}
		latest, metaErr := m.store.GetRunMeta(ctx, runID)
		if metaErr == nil && latest != nil && latest.Status.IsTerminal() && !m.hub.IsActive(runID) {
			_, finalErr := m.replayMissed(ctx, runID, &lastCursor, false, onEvent)
			return true, finalErr
		}
		return false, nil
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-sub.Overflowed():
			done, replayErr := resubscribeAfterOverflow()
			if done {
				return replayErr
			}
		case ev, ok := <-sub.Events():
			if !ok {
				// Publish 溢出时会同时关闭 overflow 与 ch；若 select 先命中 ch 关闭，按溢出路径重挂补齐。
				select {
				case <-sub.Overflowed():
					done, replayErr := resubscribeAfterOverflow()
					if done {
						return replayErr
					}
					continue
				default:
				}
				// 通道正常关闭说明运行已结束，做一次收尾 XRANGE 确保终态帧未漏。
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
	if _, err := m.VerifyAccess(ctx, userID, runID); err != nil {
		return err
	}

	waitDone := func(ch <-chan struct{}) {
		select {
		case <-ch:
		case <-ctx.Done():
		case <-time.After(1 * time.Second):
		}
	}

	m.mu.Lock()
	active := m.activeRuns[runID]
	if active != nil {
		active.canceledByUser.Store(true)
		cancelFn := active.cancel
		m.mu.Unlock()
		if cancelFn != nil {
			cancelFn()
		}
		waitDone(active.done)
		return nil
	}
	if finishingDone, ok := m.finishingRuns[runID]; ok {
		m.mu.Unlock()
		waitDone(finishingDone)
		return nil
	}
	orphanDone := make(chan struct{})
	m.finishingRuns[runID] = orphanDone
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		delete(m.finishingRuns, runID)
		m.mu.Unlock()
		close(orphanDone)
	}()

	// 重新读取最新元数据：防止 VerifyAccess 后 executeRun 刚好落完终态，基于陈旧 running 重复发射 canceled。
	latestMeta, err := m.store.GetRunMeta(ctx, runID)
	if err != nil {
		return apperr.Wrap(apperr.CodeCommonServiceFailed, err)
	}
	if latestMeta == nil {
		return nil
	}
	// 已经处于终态时幂等成功，并兜底释放可能残留的用户锁。
	if latestMeta.Status.IsTerminal() {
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

func (m *RunManager) reserveGlobalSlot(
	runID, userID ctype.ID,
	isDOM bool,
	domMode DOMAgentMode,
	domAllowedActions []string,
	isAdmin bool,
	domLimit int,
) error {
	limit := config.DefaultAIMaxConcurrentRuns
	if m.maxConcurrent != nil {
		limit = config.NormalizeAIMaxConcurrentRuns(m.maxConcurrent())
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if isDOM {
		if len(m.domActiveRuns) >= domLimit {
			return apperr.New(apperr.CodeAIRunCapacityFull)
		}
		m.domActiveRuns[runID] = struct{}{}
	} else {
		normalRunning := len(m.activeRuns) - len(m.domActiveRuns)
		if normalRunning >= limit {
			return apperr.New(apperr.CodeAIRunCapacityFull)
		}
	}

	m.activeRuns[runID] = &activeRun{
		runID:             runID,
		userID:            userID,
		isDOM:             isDOM,
		domMode:           domMode,
		domAllowedActions: append([]string(nil), domAllowedActions...),
		isAdmin:           isAdmin,
		done:              make(chan struct{}),
	}
	return nil
}

func (m *RunManager) executeRun(
	runCtx context.Context,
	active *activeRun,
	aiConf conf.AI,
	req RunRequest,
	lease ai.QuotaLease,
	domLease ai.QuotaLease,
) {
	cleanupCtx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 5*time.Second)
	}

	var slotsReleased atomic.Bool
	releaseRunResources := func() {
		if !slotsReleased.CompareAndSwap(false, true) {
			return
		}
		active.abortPendingTools()

		m.mu.Lock()
		cancelFn := active.cancel
		delete(m.activeRuns, active.runID)
		delete(m.domActiveRuns, active.runID)
		// 释放并发槽位的同时转入 finishingRuns，直到终态帧与 RunMeta 落盘完毕再移除，
		// 既避免客户端收到 done 后立刻重发撞槽位/用户锁，又阻止并发 CancelRun 误判为孤立运行并双发终态。
		m.finishingRuns[active.runID] = active.done
		m.mu.Unlock()

		if cancelFn != nil {
			cancelFn()
		}
		cCtx, cCancel := cleanupCtx()
		_ = m.store.ReleaseUserLock(cCtx, active.userID, active.runID)
		cCancel()
	}

	defer func() {
		releaseRunResources()
		m.hub.CloseRun(active.runID)
		m.mu.Lock()
		delete(m.finishingRuns, active.runID)
		m.mu.Unlock()
		close(active.done)
	}()

	emitter := newBatchingEmitter(m, active.runID, m.batchWindow)
	if active.isDOM {
		runCtx = withDOMBridge(runCtx, &runDOMBridge{
			active:         active,
			emit:           emitter,
			autoTimeout:    m.domAutoTimeout,
			confirmTimeout: m.domConfirmTimeout,
		})
	}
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

	// 在发布终态帧之前释放用户锁与并发槽位，避免客户端收到 done/error/canceled 后立即重发请求命中短暂竞态。
	releaseRunResources()

	switch {
	case active.canceledByUser.Load():
		_ = m.appendAndPublish(flushCtx, active.runID, EventCanceled, CanceledPayload{Reason: "user_canceled"})
		_ = m.store.UpdateRunStatus(flushCtx, active.runID, RunStatusCanceled, m.runTTL)

	case runErr != nil || panicked:
		// 系统性失败（含超时 / 上游故障 / panic / 服务优雅停机）：幂等返还预扣额度。
		if domLease != nil {
			_ = domLease.Release(flushCtx)
		}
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
