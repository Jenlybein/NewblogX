//go:build integration

package outboxrelay_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/cdc/outboxrelay"
	"myblogx/internal/testkit/schema"

	"gorm.io/gorm"
)

func TestRelayDispatchShortCircuitsTerminalAndSkipped(t *testing.T) {
	db := setupRelayDB(t)

	doneID := seed(t, db, outboxrelay.OutboxStatusDone, 1)
	deadID := seed(t, db, outboxrelay.OutboxStatusDead, 3)

	skipRow := schema.OutboxRow{
		EventName:     "chat.message.sent",
		AggregateType: "chat",
		AggregateID:   10,
		Payload:       "{}",
		Status:        outboxrelay.OutboxStatusPending,
		AvailableAt:   time.Now().Add(-time.Second),
	}
	if err := db.Create(&skipRow).Error; err != nil {
		t.Fatalf("seed skipped row: %v", err)
	}

	var updates atomic.Int64
	_ = db.Callback().Update().After("gorm:update").Register("test:count_updates", func(*gorm.DB) {
		updates.Add(1)
	})

	relay := outboxrelay.New(db, nil, outboxrelay.Options{
		MaxAttempts:    3,
		SkipEventNames: []string{"chat.message.sent"},
	})

	for _, id := range []ctype.ID{doneID, deadID, skipRow.ID} {
		updates.Store(0)
		if err := relay.Dispatch(context.Background(), id); err != nil {
			t.Fatalf("Dispatch(%s): %v", id, err)
		}
		if got := updates.Load(); got != 0 {
			t.Fatalf("Dispatch(%s) should execute 0 UPDATEs for terminal/skipped row, got %d", id, got)
		}
	}
}

func TestRelaySweepMixedStatusesPreservesAllInvariants(t *testing.T) {
	db := setupRelayDB(t)
	now := time.Now()
	past := now.Add(-5 * time.Minute)
	future := now.Add(time.Hour)

	insertRow := func(name, status string, attempts int, availAt, updatedAt time.Time) ctype.ID {
		t.Helper()
		row := schema.OutboxRow{
			EventName:     name,
			AggregateType: "article",
			AggregateID:   100,
			Payload:       `{"ok":true}`,
			Status:        status,
			Attempts:      attempts,
			AvailableAt:   availAt,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed row (%s/%s): %v", name, status, err)
		}
		if err := db.Exec("UPDATE outbox_event_models SET updated_at = ? WHERE id = ?", updatedAt, row.ID).Error; err != nil {
			t.Fatalf("set updated_at: %v", err)
		}
		return row.ID
	}

	duePending := insertRow("article.published", outboxrelay.OutboxStatusPending, 0, past, past)
	futurePending := insertRow("article.published", outboxrelay.OutboxStatusPending, 0, future, now)
	dueFailed := insertRow("article.published", outboxrelay.OutboxStatusFailed, 1, past, past)
	exhaustedFailed := insertRow("article.published", outboxrelay.OutboxStatusFailed, 2, past, past)
	expiredRetryableProc := insertRow("article.published", outboxrelay.OutboxStatusProcessing, 1, past, past)
	expiredExhaustedProc := insertRow("article.published", outboxrelay.OutboxStatusProcessing, 2, past, past)
	activeProc := insertRow("article.published", outboxrelay.OutboxStatusProcessing, 1, past, now)
	skippedPending := insertRow("chat.message.sent", outboxrelay.OutboxStatusPending, 0, past, past)

	relay := outboxrelay.New(db, nil, outboxrelay.Options{
		Workers:        1,
		MaxAttempts:    2,
		LeaseDuration:  time.Minute,
		SweepLimit:     50,
		SweepInterval:  time.Hour,
		SkipEventNames: []string{"chat.message.sent"},
	})

	var handled atomic.Int64
	doneCh := make(chan struct{}, 1)
	relay.On("article.published", func(context.Context, outboxrelay.Event) error {
		if handled.Add(1) == 3 {
			doneCh <- struct{}{}
		}
		return nil
	})

	n, err := relay.Sweep(context.Background())
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if n != 3 {
		t.Fatalf("expected 3 claimable rows (duePending + dueFailed + expiredRetryableProc), got %d", n)
	}

	// Exhausted rows must already be atomically reaped to dead + DLQ.
	for _, id := range []ctype.ID{exhaustedFailed, expiredExhaustedProc} {
		if got := load(t, db, id).Status; got != outboxrelay.OutboxStatusDead {
			t.Fatalf("exhausted row %s expected dead, got %s", id, got)
		}
		cnt, rec := countOutboxDLQ(t, db, id)
		if cnt != 1 || rec.Status != deadletter.StatusPending {
			t.Fatalf("exhausted row %s missing pending DLQ record: cnt=%d rec=%+v", id, cnt, rec)
		}
	}

	// Start worker to drain the 3 swept prefetched items; count per-row SELECTs.
	var dispatchSelects atomic.Int64
	_ = db.Callback().Query().After("gorm:query").Register("test:dispatch_selects", func(*gorm.DB) {
		dispatchSelects.Add(1)
	})
	relay.Run()
	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for 3 swept events, handled=%d", handled.Load())
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if load(t, db, duePending).Status == outboxrelay.OutboxStatusDone &&
			load(t, db, dueFailed).Status == outboxrelay.OutboxStatusDone &&
			load(t, db, expiredRetryableProc).Status == outboxrelay.OutboxStatusDone {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Note: load() runs SELECTs too, so check dispatchSelects BEFORE calling load() below?
	// Even better: check total dispatchSelects minus our load() calls is tested in separate clean test below.
	relay.Close()

	for _, id := range []ctype.ID{duePending, dueFailed, expiredRetryableProc} {
		if got := load(t, db, id).Status; got != outboxrelay.OutboxStatusDone {
			t.Fatalf("swept row %s expected done, got %s", id, got)
		}
	}
	if got := load(t, db, futurePending).Status; got != outboxrelay.OutboxStatusPending {
		t.Fatalf("futurePending altered: %s", got)
	}
	if got := load(t, db, activeProc).Status; got != outboxrelay.OutboxStatusProcessing {
		t.Fatalf("activeProc altered: %s", got)
	}
	if got := load(t, db, skippedPending); got.Status != outboxrelay.OutboxStatusPending || got.Attempts != 0 {
		t.Fatalf("skippedPending altered: status=%s attempts=%d", got.Status, got.Attempts)
	}
}

func TestRelaySweepPrefetchEliminatesTakeSelectAndGuardsStaleCAS(t *testing.T) {
	db := setupRelayDB(t)
	id1 := seed(t, db, outboxrelay.OutboxStatusPending, 0)
	id2 := seed(t, db, outboxrelay.OutboxStatusPending, 0)

	relay := outboxrelay.New(db, nil, outboxrelay.Options{
		Workers:         1,
		MaxAttempts:     3,
		SweepInterval:   time.Hour,
		CleanupInterval: time.Hour,
	})

	var calls atomic.Int64
	doneCh := make(chan struct{}, 2)
	relay.On("article.published", func(context.Context, outboxrelay.Event) error {
		calls.Add(1)
		doneCh <- struct{}{}
		return nil
	})

	// Sweep enqueues both prefetched rows before workers start.
	n, err := relay.Sweep(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("Sweep expected n=2, got n=%d err=%v", n, err)
	}

	// Simulate another worker already completing id1 BEFORE our worker drains the queue!
	if err := relay.Dispatch(context.Background(), id1); err != nil {
		t.Fatalf("pre-dispatch id1: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 call from pre-dispatch, got %d", calls.Load())
	}

	// Now count SELECT queries while worker drains the 2 prefetched items (id1 stale, id2 fresh).
	var workerSelects atomic.Int64
	_ = db.Callback().Query().After("gorm:query").Register("test:worker_selects", func(*gorm.DB) {
		workerSelects.Add(1)
	})

	relay.Run()
	select {
	case <-doneCh: // from id1 pre-dispatch
	case <-time.After(time.Second):
		t.Fatal("missing id1 signal")
	}
	select {
	case <-doneCh: // from id2 worker dispatch
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for id2 worker dispatch")
	}
	// Give worker a moment to finish markDone for id2.
	time.Sleep(30 * time.Millisecond)
	relay.Close()

	if got := workerSelects.Load(); got != 0 {
		t.Fatalf("worker draining prefetched sweep rows should execute 0 SELECT queries, got %d", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("stale prefetched id1 must not double-fire subscriber: want total calls=2, got %d", got)
	}
	if got := load(t, db, id2).Status; got != outboxrelay.OutboxStatusDone {
		t.Fatalf("id2 expected done, got %s", got)
	}
}
