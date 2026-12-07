package outboxrelay_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/cdc/outboxrelay"
	"myblogx/internal/platform/idgen"
	"myblogx/internal/testkit/schema"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openOutboxBenchDB(b *testing.B, queryCounter *atomic.Int64, counting *atomic.Bool) *gorm.DB {
	b.Helper()
	if !idgen.MustReady() {
		if err := idgen.Init(1); err != nil {
			b.Fatalf("init idgen: %v", err)
		}
	}
	dsn := fmt.Sprintf("file:outbox_bench_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		b.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		b.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	b.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&schema.OutboxRow{}, &deadletter.Record{}); err != nil {
		b.Fatalf("automigrate: %v", err)
	}

	if queryCounter != nil {
		inc := func(*gorm.DB) {
			if counting == nil || counting.Load() {
				queryCounter.Add(1)
			}
		}
		_ = db.Callback().Query().After("gorm:query").Register("bench:count_q", inc)
		_ = db.Callback().Create().After("gorm:create").Register("bench:count_c", inc)
		_ = db.Callback().Delete().After("gorm:delete").Register("bench:count_d", inc)
		_ = db.Callback().Update().After("gorm:update").Register("bench:count_u", inc)
	}
	return db
}

func seedOutboxBenchRows(b *testing.B, db *gorm.DB, count int, eventName, status string) []ctype.ID {
	b.Helper()
	now := time.Now().Add(-time.Second)
	ids := make([]ctype.ID, 0, count)
	for i := 0; i < count; i++ {
		row := schema.OutboxRow{
			EventName:     eventName,
			AggregateType: "article",
			AggregateID:   uint64(5000 + i),
			Payload:       `{"article_id":"301900000000000001"}`,
			Status:        status,
			AvailableAt:   now,
		}
		row.CreatedAt = now
		row.UpdatedAt = now
		if err := db.Create(&row).Error; err != nil {
			b.Fatalf("seed outbox row: %v", err)
		}
		ids = append(ids, row.ID)
	}
	return ids
}

func BenchmarkRelayDispatch_SingleEvent(b *testing.B) {
	var sqlQueries atomic.Int64
	var counting atomic.Bool
	db := openOutboxBenchDB(b, &sqlQueries, &counting)
	ids := seedOutboxBenchRows(b, db, 1, "article.published", outboxrelay.OutboxStatusPending)
	id := ids[0]

	relay := outboxrelay.New(db, nil, outboxrelay.Options{MaxAttempts: 5})
	relay.On("article.published", func(context.Context, outboxrelay.Event) error { return nil })

	ctx := context.Background()
	past := time.Now().Add(-time.Second)

	sqlQueries.Store(0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		counting.Store(false)
		if err := db.Exec("UPDATE outbox_event_models SET status = ?, attempts = 0, available_at = ?, updated_at = ? WHERE id = ?",
			outboxrelay.OutboxStatusPending, past, past, id).Error; err != nil {
			b.Fatal(err)
		}
		counting.Store(true)
		b.StartTimer()

		if err := relay.Dispatch(ctx, id); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	counting.Store(false)
	b.ReportMetric(float64(sqlQueries.Load())/float64(b.N), "sql_queries/op")
}

func BenchmarkRelayDispatch_AlreadyDone(b *testing.B) {
	var sqlQueries atomic.Int64
	var counting atomic.Bool
	db := openOutboxBenchDB(b, &sqlQueries, &counting)
	ids := seedOutboxBenchRows(b, db, 1, "article.published", outboxrelay.OutboxStatusDone)
	id := ids[0]

	relay := outboxrelay.New(db, nil, outboxrelay.Options{MaxAttempts: 5})
	relay.On("article.published", func(context.Context, outboxrelay.Event) error { return nil })

	ctx := context.Background()
	sqlQueries.Store(0)
	counting.Store(true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := relay.Dispatch(ctx, id); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	counting.Store(false)
	b.ReportMetric(float64(sqlQueries.Load())/float64(b.N), "sql_queries/op")
}

func BenchmarkRelayDispatch_SkippedEvent(b *testing.B) {
	var sqlQueries atomic.Int64
	var counting atomic.Bool
	db := openOutboxBenchDB(b, &sqlQueries, &counting)
	ids := seedOutboxBenchRows(b, db, 1, "chat.message.sent", outboxrelay.OutboxStatusPending)
	id := ids[0]

	relay := outboxrelay.New(db, nil, outboxrelay.Options{
		MaxAttempts:    5,
		SkipEventNames: []string{"chat.message.sent"},
	})

	ctx := context.Background()
	sqlQueries.Store(0)
	counting.Store(true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := relay.Dispatch(ctx, id); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	counting.Store(false)
	b.ReportMetric(float64(sqlQueries.Load())/float64(b.N), "sql_queries/op")
}

func BenchmarkRelaySweepAndDispatch_50Events(b *testing.B) {
	const batchN = 50
	var sqlQueries atomic.Int64
	var counting atomic.Bool
	db := openOutboxBenchDB(b, &sqlQueries, &counting)
	seedOutboxBenchRows(b, db, batchN, "article.published", outboxrelay.OutboxStatusPending)

	ctx := context.Background()
	past := time.Now().Add(-time.Second)

	var handled atomic.Int64
	doneCh := make(chan struct{}, 1)

	relay := outboxrelay.New(db, nil, outboxrelay.Options{
		Workers:         1,
		QueueSize:       256,
		SweepLimit:      100,
		SweepInterval:   time.Hour,
		CleanupInterval: time.Hour,
	})
	relay.On("article.published", func(context.Context, outboxrelay.Event) error {
		if handled.Add(1) == batchN {
			select {
			case doneCh <- struct{}{}:
			default:
			}
		}
		return nil
	})
	relay.Run()
	b.Cleanup(relay.Close)

	sqlQueries.Store(0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		counting.Store(false)
		handled.Store(0)
		select {
		case <-doneCh:
		default:
		}
		if err := db.Exec("UPDATE outbox_event_models SET status = ?, attempts = 0, available_at = ?, updated_at = ?",
			outboxrelay.OutboxStatusPending, past, past).Error; err != nil {
			b.Fatal(err)
		}
		counting.Store(true)
		b.StartTimer()

		n, err := relay.Sweep(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if n != batchN {
			b.Fatalf("expected sweep=%d, got %d", batchN, n)
		}
		<-doneCh
		for {
			counting.Store(false)
			var remain int64
			_ = db.Model(&schema.OutboxRow{}).Where("status <> ?", outboxrelay.OutboxStatusDone).Count(&remain).Error
			counting.Store(true)
			if remain == 0 {
				break
			}
			time.Sleep(50 * time.Microsecond)
		}
	}
	b.StopTimer()
	counting.Store(false)
	b.ReportMetric(float64(sqlQueries.Load())/float64(b.N), "sql_queries/op")
}
