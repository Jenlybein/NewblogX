package redis_ai_run_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"

	"myblogx/internal/kernel/ctype"
	redis_service "myblogx/internal/platform/redis"
	"myblogx/internal/platform/redis/redis_ai_run"
	"myblogx/test/testutil"
)

func testOptions() redis_service.Options {
	return redis_service.Options{Client: testutil.Redis(), Logger: testutil.Logger()}
}

func TestUserLockAcquireAndCompareDelete(t *testing.T) {
	_ = testutil.SetupMiniRedis(t)
	deps := testOptions()
	ctx := context.Background()

	uid := ctype.NewID(100)
	run1 := ctype.NewID(1001)
	run2 := ctype.NewID(1002)

	ok, err := redis_ai_run.AcquireUserLock(deps, ctx, uid, run1, 130*time.Second)
	if err != nil || !ok {
		t.Fatalf("first lock should succeed: ok=%v err=%v", ok, err)
	}
	ok2, err := redis_ai_run.AcquireUserLock(deps, ctx, uid, run2, 130*time.Second)
	if err != nil || ok2 {
		t.Fatalf("second concurrent lock should fail: ok=%v err=%v", ok2, err)
	}
	// Mismatched runID must NOT release run1's lock.
	if err := redis_ai_run.ReleaseUserLock(deps, ctx, uid, run2); err != nil {
		t.Fatalf("release mismatched lock: %v", err)
	}
	ok3, err := redis_ai_run.AcquireUserLock(deps, ctx, uid, run2, 130*time.Second)
	if err != nil || ok3 {
		t.Fatalf("lock should still be held by run1: ok=%v err=%v", ok3, err)
	}
	// Matching runID releases lock cleanly.
	if err := redis_ai_run.ReleaseUserLock(deps, ctx, uid, run1); err != nil {
		t.Fatalf("release matching lock: %v", err)
	}
	ok4, err := redis_ai_run.AcquireUserLock(deps, ctx, uid, run2, 130*time.Second)
	if err != nil || !ok4 {
		t.Fatalf("lock after release should succeed: ok=%v err=%v", ok4, err)
	}
}

func TestRunMetaAndStreamXRANGECatchUpAndTTL(t *testing.T) {
	mr := testutil.SetupMiniRedis(t)
	deps := testOptions()
	ctx := context.Background()

	uid := ctype.NewID(200)
	runID := ctype.NewID(2001)
	ttl := 5 * time.Minute

	err := redis_ai_run.CreateRunMeta(deps, ctx, redis_ai_run.Meta{
		RunID:     runID,
		UserID:    uid,
		Scope:     "global",
		Status:    "running",
		CreatedAt: 1700000000000,
	}, ttl)
	if err != nil {
		t.Fatalf("CreateRunMeta: %v", err)
	}

	got, err := redis_ai_run.GetRunMeta(deps, ctx, runID)
	if err != nil || got == nil {
		t.Fatalf("GetRunMeta: got=%+v err=%v", got, err)
	}
	if got.UserID != uid || got.Status != "running" || got.Scope != "global" {
		t.Fatalf("unexpected meta: %+v", got)
	}

	ev1, err := redis_ai_run.AppendEvent(deps, ctx, runID, "delta", json.RawMessage(`{"content":"A"}`), ttl, 500)
	if err != nil {
		t.Fatalf("AppendEvent 1: %v", err)
	}
	ev2, err := redis_ai_run.AppendEvent(deps, ctx, runID, "delta", json.RawMessage(`{"content":"B"}`), ttl, 500)
	if err != nil {
		t.Fatalf("AppendEvent 2: %v", err)
	}
	ev3, err := redis_ai_run.AppendEvent(deps, ctx, runID, "done", json.RawMessage(`{"finished_at":1}`), ttl, 500)
	if err != nil {
		t.Fatalf("AppendEvent 3: %v", err)
	}

	all, err := redis_ai_run.ReadEventsAfter(deps, ctx, runID, "")
	if err != nil || len(all) != 3 {
		t.Fatalf("ReadEventsAfter('') = %d, err=%v", len(all), err)
	}

	afterFirst, err := redis_ai_run.ReadEventsAfter(deps, ctx, runID, ev1.Cursor)
	if err != nil || len(afterFirst) != 2 {
		t.Fatalf("ReadEventsAfter(ev1) = %+v, err=%v", afterFirst, err)
	}
	if afterFirst[0].Cursor != ev2.Cursor || afterFirst[1].Cursor != ev3.Cursor {
		t.Fatalf("unexpected catch-up cursors: %+v", afterFirst)
	}

	if err := redis_ai_run.UpdateRunStatus(deps, ctx, runID, "done", ttl); err != nil {
		t.Fatalf("UpdateRunStatus: %v", err)
	}
	updated, err := redis_ai_run.GetRunMeta(deps, ctx, runID)
	if err != nil || updated == nil || updated.Status != "done" {
		t.Fatalf("expected status done, got %+v err=%v", updated, err)
	}

	// Verify 5-minute expiration cleans up both meta and stream.
	mr.FastForward(5*time.Minute + time.Second)
	expiredMeta, err := redis_ai_run.GetRunMeta(deps, ctx, runID)
	if err != nil || expiredMeta != nil {
		t.Fatalf("meta should expire after 5m, got %+v err=%v", expiredMeta, err)
	}
	expiredEvents, err := redis_ai_run.ReadEventsAfter(deps, ctx, runID, "")
	if err != nil || len(expiredEvents) != 0 {
		t.Fatalf("events should expire after 5m, got %+v err=%v", expiredEvents, err)
	}
}

type failStandaloneExpireHook struct {
	sawTxPipeline bool
}

func (h *failStandaloneExpireHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	if strings.EqualFold(cmd.Name(), "expire") {
		return ctx, errors.New("injected standalone expire failure")
	}
	return ctx, nil
}

func (h *failStandaloneExpireHook) AfterProcess(context.Context, redis.Cmder) error { return nil }

func (h *failStandaloneExpireHook) BeforeProcessPipeline(ctx context.Context, cmds []redis.Cmder) (context.Context, error) {
	var hasMulti, hasXAdd, hasExpire bool
	for _, cmd := range cmds {
		switch strings.ToLower(cmd.Name()) {
		case "multi":
			hasMulti = true
		case "xadd":
			hasXAdd = true
		case "expire":
			hasExpire = true
		}
	}
	if hasMulti && hasXAdd && hasExpire {
		h.sawTxPipeline = true
	}
	return ctx, nil
}

func (h *failStandaloneExpireHook) AfterProcessPipeline(context.Context, []redis.Cmder) error {
	return nil
}

// TestAppendEventSetsTTLAtomicallyInTxPipeline 覆盖 INV-RUNHUB-004（ADR-0038 约束 4）：
// AppendEvent 必须在同一 TxPipeline 内原子执行 XADD 与 EXPIRE，禁止吞掉 EXPIRE 错误导致无 TTL 永久泄漏。
func TestAppendEventSetsTTLAtomicallyInTxPipeline(t *testing.T) {
	mr := testutil.SetupMiniRedis(t)
	deps := testOptions()
	hook := &failStandaloneExpireHook{}
	deps.Client.AddHook(hook)

	runID := ctype.NewID(56520)
	_, _, eventsKey := redis_ai_run.KeyNames(ctype.NewID(200), runID)
	ev, err := redis_ai_run.AppendEvent(deps, context.Background(), runID, "done", json.RawMessage(`{"finished_at":1}`), 5*time.Minute, 500)
	if err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}
	if ev.Cursor == "" {
		t.Fatal("expected non-empty stream cursor")
	}
	if !hook.sawTxPipeline {
		t.Fatal("expected AppendEvent to run XADD and EXPIRE inside an atomic TxPipeline")
	}
	if ttl := mr.TTL(eventsKey); ttl <= 0 {
		t.Fatalf("expected positive TTL on %s, got %v (unbounded stream key leak)", eventsKey, ttl)
	}
}
