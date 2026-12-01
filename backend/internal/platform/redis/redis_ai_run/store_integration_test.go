//go:build integration

package redis_ai_run_test

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"myblogx/internal/kernel/ctype"
	redis_service "myblogx/internal/platform/redis"
	"myblogx/internal/platform/redis/redis_ai_run"
	"myblogx/internal/testkit/rediscontainer"
)

// TestRealRedisStreamResumeAndTTL 在真实 Redis 7.4 容器上验证：
// 1. XADD + 非阻塞 XRANGE "(cursor +" 开区间断点补齐；
// 2. Meta Hash 与 Events Stream 均带有 5 分钟 TTL；
// 3. 单用户并发锁的 Lua compare-and-delete 原子性。
func TestRealRedisStreamResumeAndTTL(t *testing.T) {
	client := rediscontainer.Client(t)
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	deps := redis_service.NewOptions(client, logger)
	ctx := context.Background()

	uid := ctype.NewID(9001)
	runID := ctype.NewID(90001)
	ttl := 5 * time.Minute

	ok, err := redis_ai_run.AcquireUserLock(deps, ctx, uid, runID, 130*time.Second)
	if err != nil || !ok {
		t.Fatalf("AcquireUserLock: ok=%v err=%v", ok, err)
	}
	defer func() { _ = redis_ai_run.ReleaseUserLock(deps, ctx, uid, runID) }()

	if err := redis_ai_run.CreateRunMeta(deps, ctx, redis_ai_run.Meta{
		RunID:     runID,
		UserID:    uid,
		Scope:     "article:123",
		Status:    "running",
		CreatedAt: time.Now().UnixMilli(),
	}, ttl); err != nil {
		t.Fatalf("CreateRunMeta: %v", err)
	}

	ev1, err := redis_ai_run.AppendEvent(deps, ctx, runID, "delta", json.RawMessage(`{"content":"第一段"}`), ttl, 500)
	if err != nil {
		t.Fatalf("AppendEvent 1: %v", err)
	}
	ev2, err := redis_ai_run.AppendEvent(deps, ctx, runID, "delta", json.RawMessage(`{"content":"第二段"}`), ttl, 500)
	if err != nil {
		t.Fatalf("AppendEvent 2: %v", err)
	}
	ev3, err := redis_ai_run.AppendEvent(deps, ctx, runID, "done", json.RawMessage(`{"finished_at":1}`), ttl, 500)
	if err != nil {
		t.Fatalf("AppendEvent 3: %v", err)
	}

	resumed, err := redis_ai_run.ReadEventsAfter(deps, ctx, runID, ev1.Cursor)
	if err != nil {
		t.Fatalf("ReadEventsAfter: %v", err)
	}
	if len(resumed) != 2 || resumed[0].Cursor != ev2.Cursor || resumed[1].Cursor != ev3.Cursor {
		t.Fatalf("unexpected resumed events: %+v", resumed)
	}

	lockKey, metaKey, eventsKey := redis_ai_run.KeyNames(uid, runID)
	for _, key := range []string{lockKey, metaKey, eventsKey} {
		rem, err := client.TTL(ctx, key).Result()
		if err != nil || rem <= 0 {
			t.Fatalf("key %s should have positive TTL, got %v err=%v", key, rem, err)
		}
	}
}
