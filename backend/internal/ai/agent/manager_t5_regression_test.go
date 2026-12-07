package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/ai/agent"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/safego"
)

type hookedRunStore struct {
	*agent.MemoryRunStore

	onCreateRun   func(runID ctype.ID)
	onReleaseLock func(userID, runID ctype.ID)
	onGetRunMeta  func(runID ctype.ID, meta *agent.RunMeta)
	onAppendEvent func(runID ctype.ID, eventType agent.EventType)
}

func (s *hookedRunStore) CreateRun(ctx context.Context, meta agent.RunMeta, ttl time.Duration) error {
	if err := s.MemoryRunStore.CreateRun(ctx, meta, ttl); err != nil {
		return err
	}
	if s.onCreateRun != nil {
		s.onCreateRun(meta.RunID)
	}
	return nil
}

func (s *hookedRunStore) ReleaseUserLock(ctx context.Context, userID, runID ctype.ID) error {
	err := s.MemoryRunStore.ReleaseUserLock(ctx, userID, runID)
	if s.onReleaseLock != nil {
		s.onReleaseLock(userID, runID)
	}
	return err
}

func (s *hookedRunStore) GetRunMeta(ctx context.Context, runID ctype.ID) (*agent.RunMeta, error) {
	meta, err := s.MemoryRunStore.GetRunMeta(ctx, runID)
	if err == nil && s.onGetRunMeta != nil {
		s.onGetRunMeta(runID, meta)
	}
	return meta, err
}

func (s *hookedRunStore) AppendEvent(
	ctx context.Context,
	runID ctype.ID,
	eventType agent.EventType,
	data json.RawMessage,
	ttl time.Duration,
	maxEvents int64,
) (agent.Event, error) {
	if s.onAppendEvent != nil {
		s.onAppendEvent(runID, eventType)
	}
	return s.MemoryRunStore.AppendEvent(ctx, runID, eventType, data, ttl, maxEvents)
}

func countTerminalEvents(events []agent.Event) int {
	n := 0
	for _, ev := range events {
		if ev.Type.IsTerminal() {
			n++
		}
	}
	return n
}

// TestRunManagerCancelDuringCreateRunNoRaceAndCancelsCtx 覆盖 INV-RUNHUB-007：
// CancelRun 在 store.CreateRun 已落盘但 active.cancel 尚未装配的窗口内并发到达时，
// 不得触发 active.cancel 数据竞争，且装配完成后必须立即取消 runCtx（绝不放任上游继续推理）。
func TestRunManagerCancelDuringCreateRunNoRaceAndCancelsCtx(t *testing.T) {
	userID := ctype.NewID(56501)
	store := &hookedRunStore{MemoryRunStore: agent.NewMemoryRunStore()}
	var mgr *agent.RunManager

	cancelEntered := make(chan struct{})
	cancelDone := make(chan error, 1)
	ctxAlreadyCanceled := make(chan bool, 1)

	runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, _ agent.Emitter) error {
		select {
		case <-ctx.Done():
			ctxAlreadyCanceled <- true
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
			ctxAlreadyCanceled <- false
			return nil
		}
	})

	store.onCreateRun = func(runID ctype.ID) {
		safego.Go(nil, func() {
			close(cancelEntered)
			cancelDone <- mgr.CancelRun(context.Background(), userID, runID)
		})
		<-cancelEntered
		time.Sleep(15 * time.Millisecond)
	}

	mgr, _ = newTestManager(t, runner, func(o *agent.ManagerOptions) {
		o.Store = store
	})

	runID, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("early cancel"))
	if err != nil {
		t.Fatalf("CreateRun failed: %v", err)
	}
	if err := <-cancelDone; err != nil {
		t.Fatalf("CancelRun failed: %v", err)
	}
	if canceled := <-ctxAlreadyCanceled; !canceled {
		t.Fatal("expected runCtx to be canceled immediately after early CancelRun before active.cancel wiring")
	}

	events, err := store.ReadEventsAfter(context.Background(), runID, "")
	if err != nil {
		t.Fatalf("ReadEventsAfter: %v", err)
	}
	if got := countTerminalEvents(events); got != 1 {
		t.Fatalf("expected exactly 1 terminal event, got %d: %+v", got, events)
	}
	if events[len(events)-1].Type != agent.EventCanceled {
		t.Fatalf("expected canceled terminal event, got %s", events[len(events)-1].Type)
	}
}

// TestRunManagerCancelVsCompleteSingleTerminalEvent 覆盖 INV-RUNHUB-002：
// 无论 CancelRun 命中的是 releaseCapacity→UpdateRunStatus 窗口、VerifyAccess 陈旧 meta 窗口，
// 还是重启后孤立 running 的双并发取消，同一 run 的事件流最多只允许写入 1 条终态事件。
func TestRunManagerCancelVsCompleteSingleTerminalEvent(t *testing.T) {
	t.Run("cancel_during_finalize_window", func(t *testing.T) {
		userID := ctype.NewID(56502)
		store := &hookedRunStore{MemoryRunStore: agent.NewMemoryRunStore()}
		var mgr *agent.RunManager
		var fired atomic.Bool
		cancelDone := make(chan error, 1)
		doneEntered := make(chan struct{})
		doneExited := make(chan struct{})

		store.onAppendEvent = func(runID ctype.ID, eventType agent.EventType) {
			if eventType != agent.EventDone || !fired.CompareAndSwap(false, true) {
				return
			}
			close(doneEntered)
			// 此时 executeRun 已释放用户锁与并发槽位，正准备写 EventDone。
			// 并发 CancelRun 必须等待本次收口，绝不能再补发一条 EventCanceled。
			safego.Go(nil, func() {
				cancelDone <- mgr.CancelRun(context.Background(), userID, runID)
			})
			time.Sleep(30 * time.Millisecond)
			close(doneExited)
		}

		runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
			return emit.EmitDelta(ctx, "hello")
		})
		mgr, _ = newTestManager(t, runner, func(o *agent.ManagerOptions) {
			o.Store = store
		})

		runID, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("finish race"))
		if err != nil {
			t.Fatalf("CreateRun: %v", err)
		}
		<-doneEntered
		<-doneExited
		if err := <-cancelDone; err != nil {
			t.Fatalf("CancelRun: %v", err)
		}
		_ = collectEvents(t, mgr, userID, runID, "")

		events, err := store.ReadEventsAfter(context.Background(), runID, "")
		if err != nil {
			t.Fatalf("ReadEventsAfter: %v", err)
		}
		if got := countTerminalEvents(events); got != 1 {
			t.Fatalf("duplicate terminal events emitted during finalize window: count=%d events=%+v", got, events)
		}
	})

	t.Run("cancel_with_stale_verify_access_meta", func(t *testing.T) {
		userID := ctype.NewID(56503)
		store := &hookedRunStore{MemoryRunStore: agent.NewMemoryRunStore()}
		var mgr *agent.RunManager
		runnerHold := make(chan struct{})
		runFinished := make(chan struct{})
		var hookedFirstGet atomic.Bool

		store.onGetRunMeta = func(_ ctype.ID, meta *agent.RunMeta) {
			if meta != nil && meta.Status == agent.RunStatusRunning && hookedFirstGet.CompareAndSwap(false, true) {
				// 放行 runner 跑完全程并退出 activeRuns/finishingRuns，再让 CancelRun 往下执行。
				close(runnerHold)
				<-runFinished
			}
		}

		runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
			<-runnerHold
			return emit.EmitDelta(ctx, "done-body")
		})
		mgr, _ = newTestManager(t, runner, func(o *agent.ManagerOptions) {
			o.Store = store
		})

		runID, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("stale meta"))
		if err != nil {
			t.Fatalf("CreateRun: %v", err)
		}

		cancelDone := make(chan error, 1)
		safego.Go(nil, func() {
			cancelDone <- mgr.CancelRun(context.Background(), userID, runID)
		})

		<-runnerHold
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			m, _ := store.MemoryRunStore.GetRunMeta(context.Background(), runID)
			if m != nil && m.Status.IsTerminal() {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(20 * time.Millisecond)
		close(runFinished)

		if err := <-cancelDone; err != nil {
			t.Fatalf("CancelRun: %v", err)
		}
		events, err := store.ReadEventsAfter(context.Background(), runID, "")
		if err != nil {
			t.Fatalf("ReadEventsAfter: %v", err)
		}
		if got := countTerminalEvents(events); got != 1 {
			t.Fatalf("stale VerifyAccess meta caused duplicate terminal events: count=%d events=%+v", got, events)
		}
	})

	t.Run("concurrent_cancel_on_orphan_running_meta", func(t *testing.T) {
		userID := ctype.NewID(56504)
		orphanID := ctype.NewID(9956504)
		store := &hookedRunStore{MemoryRunStore: agent.NewMemoryRunStore()}
		store.onAppendEvent = func(_ ctype.ID, eventType agent.EventType) {
			if eventType == agent.EventCanceled {
				time.Sleep(20 * time.Millisecond)
			}
		}
		if err := store.MemoryRunStore.CreateRun(context.Background(), agent.RunMeta{
			RunID:     orphanID,
			UserID:    userID,
			Scope:     "global",
			Status:    agent.RunStatusRunning,
			CreatedAt: time.Now().UnixMilli(),
		}, 5*time.Minute); err != nil {
			t.Fatalf("seed orphan meta: %v", err)
		}

		mgr, _ := newTestManager(t, stubRunner(func(context.Context, conf.AI, agent.RunRequest, agent.Emitter) error {
			return nil
		}), func(o *agent.ManagerOptions) {
			o.Store = store
		})

		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			safego.Go(nil, func() {
				defer wg.Done()
				if err := mgr.CancelRun(context.Background(), userID, orphanID); err != nil {
					t.Errorf("CancelRun orphan: %v", err)
				}
			})
		}
		wg.Wait()

		events, err := store.ReadEventsAfter(context.Background(), orphanID, "")
		if err != nil {
			t.Fatalf("ReadEventsAfter: %v", err)
		}
		if got := countTerminalEvents(events); got != 1 {
			t.Fatalf("concurrent orphan CancelRun emitted duplicate terminal events: count=%d events=%+v", got, events)
		}
	})
}

// TestRunManagerSubscribeRecoversFromOverflowUntilTerminal 覆盖 INV-RUNHUB-001：
// 慢消费者撑爆 RunHub 128 缓冲后，Subscribe 必须先重新订阅 RunHub 再 XRANGE 补齐，
// 持续推流直到收到真实终态帧，绝不在运行态仍活跃时静默返回 nil 截断回答。
func TestRunManagerSubscribeRecoversFromOverflowUntilTerminal(t *testing.T) {
	userID := ctype.NewID(56505)
	firstReceived := make(chan struct{})
	burstSent := make(chan struct{})
	releaseTail := make(chan struct{})

	runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		if err := emit.EmitEvent(ctx, agent.EventDelta, agent.DeltaPayload{Content: "HEAD|"}); err != nil {
			return err
		}
		<-firstReceived
		// 发送 150 条独立事件（超过 subscriberBufferSize = 128）必定触发 RunHub 溢出。
		for i := 0; i < 150; i++ {
			if err := emit.EmitEvent(ctx, agent.EventDelta, agent.DeltaPayload{Content: fmt.Sprintf("m%d|", i)}); err != nil {
				return err
			}
		}
		close(burstSent)
		<-releaseTail
		return emit.EmitEvent(ctx, agent.EventDelta, agent.DeltaPayload{Content: "TAIL"})
	})

	mgr, _ := newTestManager(t, runner, func(o *agent.ManagerOptions) {
		o.MaxEvents = 500
	})

	runID, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("overflow recovery"))
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	var got []agent.Event
	var blockedOnce atomic.Bool
	var tailReleased atomic.Bool
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = mgr.Subscribe(ctx, userID, runID, "", func(ev agent.Event) error {
		got = append(got, ev)
		if blockedOnce.CompareAndSwap(false, true) {
			close(firstReceived)
			<-burstSent
			// 稍后放行尾部 delta + done，模拟溢出发生时 run 仍在持续生成。
			safego.Go(nil, func() {
				time.Sleep(30 * time.Millisecond)
				if tailReleased.CompareAndSwap(false, true) {
					close(releaseTail)
				}
			})
		}
		return nil
	})
	if tailReleased.CompareAndSwap(false, true) {
		close(releaseTail)
	}
	if err != nil {
		t.Fatalf("Subscribe returned error: %v", err)
	}
	if len(got) == 0 || got[len(got)-1].Type != agent.EventDone {
		lastType := agent.EventType("none")
		if len(got) > 0 {
			lastType = got[len(got)-1].Type
		}
		t.Fatalf("expected Subscribe to continue after overflow until EventDone, got %d events ending with %s", len(got), lastType)
	}
	// 验证游标严格单调递增（零重复、零乱序）且尾部 "TAIL" 未丢失。
	for i := 1; i < len(got); i++ {
		if agent.CompareStreamCursor(got[i-1].Cursor, got[i].Cursor) >= 0 {
			t.Fatalf("non-monotonic cursor at %d: %q >= %q", i, got[i-1].Cursor, got[i].Cursor)
		}
	}
	combined := joinDeltas(t, got)
	if len(got) != 153 || combined[len(combined)-4:] != "TAIL" {
		t.Fatalf("expected all 152 deltas + done ending in TAIL, got count=%d tail=%q", len(got), combined[max(0, len(combined)-16):])
	}
}
