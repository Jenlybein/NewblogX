package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type stubRunner func(ctx context.Context, aiConf conf.AI, req agent.RunRequest, emit agent.Emitter) error

func (f stubRunner) Run(ctx context.Context, aiConf conf.AI, req agent.RunRequest, emit agent.Emitter) error {
	return f(ctx, aiConf, req, emit)
}

type fakeQuotaLease struct {
	released atomic.Int32
}

func (l *fakeQuotaLease) Release(_ context.Context) error {
	l.released.Add(1)
	return nil
}

type fakeQuotaGate struct {
	mu      sync.Mutex
	calls   int
	allowed bool
	err     error
	leases  []*fakeQuotaLease
}

func (g *fakeQuotaGate) Reserve(_ context.Context, _ string, _ ctype.ID, _ int) (ai.QuotaLease, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	if g.err != nil {
		return nil, false, g.err
	}
	if !g.allowed {
		return nil, false, nil
	}
	lease := &fakeQuotaLease{}
	g.leases = append(g.leases, lease)
	return lease, true, nil
}

func readyAIConfig() conf.AI {
	return conf.AI{
		Enable:            true,
		AssistantEnabled:  true,
		MaxInputChars:     8000,
		TimeoutSec:        30,
		MaxConcurrentRuns: 20,
		DailyLimits: conf.DailyLimits{
			AgentChat: 50,
		},
		Active: &conf.AIProvider{
			ID:     "1001",
			Name:   "test",
			Vendor: "openai",
			Model:  "gpt-4o-mini",
			Fields: map[string]string{"api_key": "test-key"},
		},
	}
}

func newTestManager(t *testing.T, runner agent.Runner, opts ...func(*agent.ManagerOptions)) (*agent.RunManager, *agent.MemoryRunStore) {
	t.Helper()
	store := agent.NewMemoryRunStore()
	var seq atomic.Uint64
	cfg := readyAIConfig()
	options := agent.ManagerOptions{
		Store:         store,
		Runner:        runner,
		AIConfig:      func() conf.AI { return cfg },
		MaxConcurrent: func() int { return cfg.MaxConcurrentRuns },
		NextID: func() (ctype.ID, error) {
			return ctype.NewID(100000 + seq.Add(1)), nil
		},
		RunTimeout:  5 * time.Second,
		BatchWindow: 10 * time.Millisecond,
		RunTTL:      5 * time.Minute,
		UserLockTTL: 130 * time.Second,
	}
	for _, fn := range opts {
		fn(&options)
	}
	mgr := agent.NewRunManager(options)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = mgr.Shutdown(ctx)
	})
	return mgr, store
}

func simpleReq(text string) agent.RunRequest {
	return agent.RunRequest{
		Scope:    "global",
		Messages: []agent.Message{{Role: "user", Content: text}},
	}
}

func collectEvents(t *testing.T, mgr *agent.RunManager, userID, runID ctype.ID, after string) []agent.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var events []agent.Event
	err := mgr.Subscribe(ctx, userID, runID, after, func(ev agent.Event) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}
	return events
}

func joinDeltas(t *testing.T, events []agent.Event) string {
	t.Helper()
	var sb strings.Builder
	for _, ev := range events {
		if ev.Type != agent.EventDelta {
			continue
		}
		var payload agent.DeltaPayload
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("unmarshal delta: %v", err)
		}
		sb.WriteString(payload.Content)
	}
	return sb.String()
}

func TestRunManagerHappyPathAndLockRelease(t *testing.T) {
	runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		if err := emit.EmitDelta(ctx, "你好"); err != nil {
			return err
		}
		if err := emit.EmitDelta(ctx, "，世界！"); err != nil {
			return err
		}
		return nil
	})
	mgr, _ := newTestManager(t, runner)
	userID := ctype.NewID(42)

	runID, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("打个招呼"))
	if err != nil {
		t.Fatalf("CreateRun failed: %v", err)
	}
	if runID.IsZero() {
		t.Fatal("expected non-zero runID")
	}

	events := collectEvents(t, mgr, userID, runID, "")
	if got := joinDeltas(t, events); got != "你好，世界！" {
		t.Fatalf("combined deltas = %q, want %q", got, "你好，世界！")
	}
	if len(events) == 0 || events[len(events)-1].Type != agent.EventDone {
		t.Fatalf("last event should be done, got %+v", events)
	}

	// After terminal state, same user can immediately create a second run.
	runID2, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("第二问"))
	if err != nil {
		t.Fatalf("second CreateRun after completion should succeed, got %v", err)
	}
	events2 := collectEvents(t, mgr, userID, runID2, "")
	if got := joinDeltas(t, events2); got != "你好，世界！" {
		t.Fatalf("second run deltas = %q", got)
	}
}

func TestRunManagerReconnectCatchUpZeroDupZeroLoss(t *testing.T) {
	gate1 := make(chan struct{})
	gate2 := make(chan struct{})
	runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		_ = emit.EmitDelta(ctx, "A1")
		<-gate1
		_ = emit.EmitDelta(ctx, "B2")
		<-gate2
		_ = emit.EmitDelta(ctx, "C3")
		return nil
	})
	mgr, _ := newTestManager(t, runner, func(o *agent.ManagerOptions) {
		o.BatchWindow = 5 * time.Millisecond
	})
	userID := ctype.NewID(101)

	runID, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("续传测试"))
	if err != nil {
		t.Fatalf("CreateRun failed: %v", err)
	}

	// Client 1 connects, gets first delta, then disconnects.
	ctx1, cancel1 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel1()
	var part1 []agent.Event
	_ = mgr.Subscribe(ctx1, userID, runID, "", func(ev agent.Event) error {
		part1 = append(part1, ev)
		cancel1() // simulate page refresh right after receiving first delta
		return nil
	})
	if len(part1) == 0 {
		t.Fatal("expected at least 1 event before disconnect")
	}
	cursor := part1[len(part1)-1].Cursor

	// While disconnected, runner produces B2.
	close(gate1)
	time.Sleep(40 * time.Millisecond)

	// Reconnect from cursor while C3 is still pending in-flight.
	go func() {
		time.Sleep(30 * time.Millisecond)
		close(gate2)
	}()

	part2 := collectEvents(t, mgr, userID, runID, cursor)
	all := append(part1, part2...)
	if got := joinDeltas(t, all); got != "A1B2C3" {
		t.Fatalf("reconstructed text = %q, want %q (part1=%d part2=%d)", got, "A1B2C3", len(part1), len(part2))
	}
	// Verify strictly increasing cursors (no duplicates).
	for i := 1; i < len(all); i++ {
		if agent.CompareStreamCursor(all[i-1].Cursor, all[i].Cursor) >= 0 {
			t.Fatalf("non-monotonic cursor at %d: %q >= %q", i, all[i-1].Cursor, all[i].Cursor)
		}
	}
	if all[len(all)-1].Type != agent.EventDone {
		t.Fatalf("last event should be done, got %s", all[len(all)-1].Type)
	}
}

func TestRunManagerCrossUserAccessForbidden(t *testing.T) {
	runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		_ = emit.EmitDelta(ctx, "secret")
		return nil
	})
	mgr, _ := newTestManager(t, runner)
	userA := ctype.NewID(10)
	userB := ctype.NewID(20)

	runID, err := mgr.CreateRun(context.Background(), userA, false, simpleReq("hello"))
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	if err := mgr.Subscribe(context.Background(), userB, runID, "", func(agent.Event) error { return nil }); !apperr.IsCode(err, apperr.CodeAIRunForbidden) {
		t.Fatalf("expected CodeAIRunForbidden on Subscribe, got %v", err)
	}
	if err := mgr.CancelRun(context.Background(), userB, runID); !apperr.IsCode(err, apperr.CodeAIRunForbidden) {
		t.Fatalf("expected CodeAIRunForbidden on CancelRun, got %v", err)
	}
	if _, err := mgr.VerifyAccess(context.Background(), userB, runID); !apperr.IsCode(err, apperr.CodeAIRunForbidden) {
		t.Fatalf("expected CodeAIRunForbidden on VerifyAccess, got %v", err)
	}
	if err := mgr.Subscribe(context.Background(), userA, ctype.NewID(999999), "", func(agent.Event) error { return nil }); !apperr.IsCode(err, apperr.CodeAIRunNotFound) {
		t.Fatalf("expected CodeAIRunNotFound for missing run, got %v", err)
	}
}

func TestRunManagerSameUserLockAndGlobalConcurrencyCap(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		started <- struct{}{}
		select {
		case <-release:
			_ = emit.EmitDelta(ctx, "ok")
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	mgr, _ := newTestManager(t, runner, func(o *agent.ManagerOptions) {
		o.MaxConcurrent = func() int { return 2 }
	})

	u1, u2, u3 := ctype.NewID(1), ctype.NewID(2), ctype.NewID(3)
	run1, err := mgr.CreateRun(context.Background(), u1, false, simpleReq("q1"))
	if err != nil {
		t.Fatalf("u1 run1 failed: %v", err)
	}
	<-started

	// Same user u1 cannot start another run concurrently.
	if _, err := mgr.CreateRun(context.Background(), u1, false, simpleReq("q1-dup")); !apperr.IsCode(err, apperr.CodeAIRunBusy) {
		t.Fatalf("expected CodeAIRunBusy for same user, got %v", err)
	}

	// User u2 fills global cap (2/2).
	run2, err := mgr.CreateRun(context.Background(), u2, false, simpleReq("q2"))
	if err != nil {
		t.Fatalf("u2 run2 failed: %v", err)
	}
	<-started

	// User u3 hits global concurrency limit.
	if _, err := mgr.CreateRun(context.Background(), u3, false, simpleReq("q3")); !apperr.IsCode(err, apperr.CodeAIRunCapacityFull) {
		t.Fatalf("expected CodeAIRunCapacityFull, got %v", err)
	}

	close(release)
	_ = collectEvents(t, mgr, u1, run1, "")
	_ = collectEvents(t, mgr, u2, run2, "")

	// Capacity & locks released: u3 can now run.
	run3, err := mgr.CreateRun(context.Background(), u3, false, simpleReq("q3-retry"))
	if err != nil {
		t.Fatalf("u3 retry failed: %v", err)
	}
	events3 := collectEvents(t, mgr, u3, run3, "")
	if got := joinDeltas(t, events3); got != "ok" {
		t.Fatalf("u3 output = %q", got)
	}
}

func TestRunManagerCancelStopsUpstreamAndEmitsCanceled(t *testing.T) {
	ctxCanceled := make(chan struct{})
	runner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, emit agent.Emitter) error {
		_ = emit.EmitDelta(ctx, "partial")
		<-ctx.Done()
		close(ctxCanceled)
		return ctx.Err()
	})
	mgr, _ := newTestManager(t, runner, func(o *agent.ManagerOptions) {
		o.BatchWindow = 5 * time.Millisecond
	})
	userID := ctype.NewID(77)

	runID, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("cancel me"))
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	var gotEvents []agent.Event
	subDone := make(chan error, 1)
	go func() {
		subDone <- mgr.Subscribe(context.Background(), userID, runID, "", func(ev agent.Event) error {
			gotEvents = append(gotEvents, ev)
			return nil
		})
	}()

	time.Sleep(30 * time.Millisecond)
	if err := mgr.CancelRun(context.Background(), userID, runID); err != nil {
		t.Fatalf("CancelRun: %v", err)
	}

	select {
	case <-ctxCanceled:
	case <-time.After(1 * time.Second):
		t.Fatal("upstream runner ctx was not canceled promptly")
	}

	if err := <-subDone; err != nil {
		t.Fatalf("Subscribe returned err: %v", err)
	}
	if len(gotEvents) == 0 || gotEvents[len(gotEvents)-1].Type != agent.EventCanceled {
		t.Fatalf("expected last event canceled, got %+v", gotEvents)
	}

	// Lock released after cancel.
	if _, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("after cancel")); err != nil {
		t.Fatalf("CreateRun after cancel should succeed: %v", err)
	}
}

func TestRunManagerQuotaPrechargeAndRefundOnSystemicFailure(t *testing.T) {
	gate := &fakeQuotaGate{allowed: true}
	ai.SetQuotaGate(gate)
	t.Cleanup(func() { ai.SetQuotaGate(nil) })

	var sawBilling atomic.Int32
	failRunner := stubRunner(func(ctx context.Context, _ conf.AI, _ agent.RunRequest, _ agent.Emitter) error {
		meta := ai.CallMetaFrom(ctx)
		sawBilling.Store(int32(meta.Billing))
		return errors.New("upstream 502")
	})

	mgr, _ := newTestManager(t, failRunner)
	userID := ctype.NewID(88)

	runID, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("trigger failure"))
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	events := collectEvents(t, mgr, userID, runID, "")
	if len(events) == 0 || events[len(events)-1].Type != agent.EventError {
		t.Fatalf("expected terminal error event, got %+v", events)
	}
	if ai.Billing(sawBilling.Load()) != ai.BillingPrecharged {
		t.Fatalf("runner ctx should carry BillingPrecharged, got %v", sawBilling.Load())
	}
	gate.mu.Lock()
	calls := gate.calls
	var released int32
	if len(gate.leases) == 1 {
		released = gate.leases[0].released.Load()
	}
	gate.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected 1 quota reservation, got %d", calls)
	}
	if released != 1 {
		t.Fatalf("expected quota refunded once on systemic failure, got %d", released)
	}

	// When quota exhausted, CreateRun rejects immediately with CodeAIDailyLimitExceeded.
	gate.mu.Lock()
	gate.allowed = false
	gate.mu.Unlock()
	if _, err := mgr.CreateRun(context.Background(), userID, false, simpleReq("over limit")); !apperr.IsCode(err, apperr.CodeAIDailyLimitExceeded) {
		t.Fatalf("expected CodeAIDailyLimitExceeded, got %v", err)
	}

	// Admin bypasses quota even when gate denies.
	if _, err := mgr.CreateRun(context.Background(), userID, true, simpleReq("admin bypass")); err != nil {
		t.Fatalf("admin should bypass daily limit, got %v", err)
	}
}

func TestRunManagerConcurrentMultiUserRace(t *testing.T) {
	runner := stubRunner(func(ctx context.Context, _ conf.AI, req agent.RunRequest, emit agent.Emitter) error {
		for i := 0; i < 5; i++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Millisecond):
			}
			_ = emit.EmitDelta(ctx, fmt.Sprintf("%s-%d|", req.Messages[0].Content, i))
		}
		return nil
	})
	mgr, _ := newTestManager(t, runner, func(o *agent.ManagerOptions) {
		o.BatchWindow = 4 * time.Millisecond
		o.MaxConcurrent = func() int { return 20 }
	})

	const users = 10
	var wg sync.WaitGroup
	errs := make(chan error, users)

	for i := 0; i < users; i++ {
		uid := ctype.NewID(uint64(1000 + i))
		label := fmt.Sprintf("u%d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			runID, err := mgr.CreateRun(context.Background(), uid, false, simpleReq(label))
			if err != nil {
				errs <- fmt.Errorf("%s create: %w", label, err)
				return
			}
			// Concurrent subscriber 1 + subscriber 2 on the same run.
			var subWG sync.WaitGroup
			for s := 0; s < 2; s++ {
				subWG.Add(1)
				go func() {
					defer subWG.Done()
					var sb strings.Builder
					if err := mgr.Subscribe(context.Background(), uid, runID, "", func(ev agent.Event) error {
						if ev.Type == agent.EventDelta {
							var d agent.DeltaPayload
							if uerr := json.Unmarshal(ev.Data, &d); uerr != nil {
								return uerr
							}
							sb.WriteString(d.Content)
						}
						return nil
					}); err != nil {
						errs <- fmt.Errorf("%s sub: %w", label, err)
						return
					}
					want := fmt.Sprintf("%s-0|%s-1|%s-2|%s-3|%s-4|", label, label, label, label, label)
					if sb.String() != want {
						errs <- fmt.Errorf("%s text = %q, want %q", label, sb.String(), want)
					}
				}()
			}
			subWG.Wait()
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
