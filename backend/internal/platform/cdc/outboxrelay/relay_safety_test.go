package outboxrelay_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/cdc/outboxrelay"
	"myblogx/internal/platform/idgen"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"

	"gorm.io/gorm"
)

func setupRelayDB(t *testing.T) *gorm.DB {
	t.Helper()
	if !idgen.MustReady() {
		if err := idgen.Init(1); err != nil {
			t.Fatalf("初始化 idgen 失败: %v", err)
		}
	}
	return testutil.SetupSQLite(t, &schema.OutboxRow{}, &deadletter.Record{})
}

func countOutboxDLQ(t *testing.T, db *gorm.DB, id ctype.ID) (int64, deadletter.Record) {
	t.Helper()
	jobID := fmt.Sprintf("outbox:%s", id.String())
	var cnt int64
	if err := db.Model(&deadletter.Record{}).
		Where("stream = ? AND cdc_job_id = ?", outboxrelay.ReplayStream, jobID).
		Count(&cnt).Error; err != nil {
		t.Fatalf("统计死信失败: %v", err)
	}
	var rec deadletter.Record
	if cnt > 0 {
		if err := db.Where("stream = ? AND cdc_job_id = ?", outboxrelay.ReplayStream, jobID).
			Take(&rec).Error; err != nil {
			t.Fatalf("读取死信失败: %v", err)
		}
	}
	return cnt, rec
}

// TestRelay_FinalAttemptCrashReapedToDeadAndDLQ 对应 INV-OUTBOX-003：
// 末次尝试（attempts == MaxAttempts）worker 崩溃后，租约过期的 processing 行
// 必须被 Sweep 原子收割为 dead 并写入 pending cdc_dead_letter，不得永久悬挂。
func TestRelay_FinalAttemptCrashReapedToDeadAndDLQ(t *testing.T) {
	db := setupRelayDB(t)
	id := seed(t, db, outboxrelay.OutboxStatusProcessing, 2)
	stale := time.Now().Add(-5 * time.Minute)
	if err := db.Exec("UPDATE outbox_event_models SET updated_at = ? WHERE id = ?", stale, id).Error; err != nil {
		t.Fatalf("回填陈旧 updated_at 失败: %v", err)
	}

	relay := outboxrelay.New(db, nil, outboxrelay.Options{
		MaxAttempts:   2,
		LeaseDuration: time.Minute,
	})
	if _, err := relay.Sweep(context.Background()); err != nil {
		t.Fatalf("Sweep 失败: %v", err)
	}

	got := load(t, db, id)
	if got.Status != outboxrelay.OutboxStatusDead {
		t.Fatalf("末次尝试租约过期后应转 dead，实际 %s", got.Status)
	}
	cnt, rec := countOutboxDLQ(t, db, id)
	if cnt != 1 || rec.Status != deadletter.StatusPending || rec.RetryCount != 2 {
		t.Fatalf("应写入 1 条 pending 死信 (retry_count=2)，实际 cnt=%d rec=%+v", cnt, rec)
	}
}

// TestRelay_ExhaustedFailedRowReapedToDeadAndDLQ 对应 INV-OUTBOX-003：
// 历史遗留或并发导致的 status=failed 且 attempts>=MaxAttempts 行也必须收割进 dead + DLQ。
func TestRelay_ExhaustedFailedRowReapedToDeadAndDLQ(t *testing.T) {
	db := setupRelayDB(t)
	id := seed(t, db, outboxrelay.OutboxStatusFailed, 2)

	relay := outboxrelay.New(db, nil, outboxrelay.Options{MaxAttempts: 2})
	if _, err := relay.Sweep(context.Background()); err != nil {
		t.Fatalf("Sweep 失败: %v", err)
	}

	if got := load(t, db, id); got.Status != outboxrelay.OutboxStatusDead {
		t.Fatalf("耗尽重试的 failed 行应转 dead，实际 %s", got.Status)
	}
	cnt, rec := countOutboxDLQ(t, db, id)
	if cnt != 1 || rec.Status != deadletter.StatusPending {
		t.Fatalf("应写入 pending 死信，实际 cnt=%d rec=%+v", cnt, rec)
	}
}

// TestRelay_LeaseFencingPreventsStaleWorkerOverwrite 对应 INV-OUTBOX-004：
// Worker A 租约过期并被 Worker B 接管后，A 迟到的 markFailed / markDone 不得覆盖 B 的状态。
func TestRelay_LeaseFencingPreventsStaleWorkerOverwrite(t *testing.T) {
	db := setupRelayDB(t)
	id := seed(t, db, outboxrelay.OutboxStatusPending, 0)

	relay := outboxrelay.New(db, nil, outboxrelay.Options{
		MaxAttempts:   3,
		BackoffMS:     1,
		LeaseDuration: 50 * time.Millisecond,
	})

	var turn int32
	relay.On("article.published", func(ctx context.Context, e outboxrelay.Event) error {
		cur := atomic.AddInt32(&turn, 1)
		if cur == 1 {
			// 模拟 Worker A 执行缓慢导致租约过期，Worker B 接管并成功完成。
			stale := time.Now().Add(-time.Minute)
			if err := db.Exec("UPDATE outbox_event_models SET updated_at = ? WHERE id = ?", stale, id).Error; err != nil {
				t.Errorf("模拟租约过期失败: %v", err)
			}
			if err := relay.Dispatch(ctx, id); err != nil {
				t.Errorf("Worker B 接管失败: %v", err)
			}
			// Worker A 迟到返回失败，绝不能把 Worker B 写好的 done 覆盖成 failed。
			return errors.New("stale worker A failure")
		}
		return nil
	})

	if err := relay.Dispatch(context.Background(), id); err != nil {
		t.Fatalf("Dispatch 失败: %v", err)
	}
	if got := load(t, db, id); got.Status != outboxrelay.OutboxStatusDone {
		t.Fatalf("陈旧 Worker A 覆盖了 Worker B 的 done 状态: got=%s", got.Status)
	}
}

// TestRelay_LeaseFencingBlocksReplayABA 对应 INV-OUTBOX-004：
// Worker A 持有 attempts=1 租约卡住 -> B 接管 attempts=2 失败入 dead -> 人工重投重置 attempts=0
// -> C 领取 attempts=1（updated_at 更新）-> A 迟到 markDone 必须因 updated_at 围栏失效而不覆盖 C。
func TestRelay_LeaseFencingBlocksReplayABA(t *testing.T) {
	db := setupRelayDB(t)
	id := seed(t, db, outboxrelay.OutboxStatusPending, 0)

	relay := outboxrelay.New(db, nil, outboxrelay.Options{
		MaxAttempts:   2,
		BackoffMS:     1,
		LeaseDuration: 50 * time.Millisecond,
	})
	replayer := outboxrelay.NewReplayer(db)

	var callNum int32
	relay.On("article.published", func(ctx context.Context, e outboxrelay.Event) error {
		n := atomic.AddInt32(&callNum, 1)
		switch n {
		case 1:
			// A 持有 attempts=1；模拟租约过期，B 接管 attempts=2 并失败进 dead。
			stale := time.Now().Add(-time.Minute)
			_ = db.Exec("UPDATE outbox_event_models SET updated_at = ? WHERE id = ?", stale, id).Error
			if err := relay.Dispatch(ctx, id); err != nil {
				t.Errorf("B 接管失败: %v", err)
			}
			if st := load(t, db, id).Status; st != outboxrelay.OutboxStatusDead {
				t.Errorf("前置条件：B 失败后应为 dead，实际 %s", st)
			}
			// 人工重投重置 dead -> pending (attempts=0)。
			if err := replayer.Replay(ctx, deadletter.Record{
				Stream:   outboxrelay.ReplayStream,
				CdcJobID: fmt.Sprintf("outbox:%s", id.String()),
			}); err != nil {
				t.Errorf("人工重投失败: %v", err)
			}
			// 确保 C 领取的毫秒时间戳严格晚于 A。
			time.Sleep(5 * time.Millisecond)
			cLease := time.Now().Truncate(time.Millisecond)
			_ = db.Exec(
				"UPDATE outbox_event_models SET status = ?, attempts = 1, updated_at = ? WHERE id = ?",
				outboxrelay.OutboxStatusProcessing, cLease, id,
			).Error
			// A 此时返回 nil，尝试 markDone(attempts=1, leaseAt=tA)。
			return nil
		case 2:
			return errors.New("worker B final fail")
		default:
			return nil
		}
	})

	if err := relay.Dispatch(context.Background(), id); err != nil {
		t.Fatalf("Dispatch 失败: %v", err)
	}
	got := load(t, db, id)
	if got.Status != outboxrelay.OutboxStatusProcessing {
		t.Fatalf("Replay ABA 绕过了租约围栏：僵尸 Worker A 将 C 的 processing 改成了 %s", got.Status)
	}
}

// TestRelay_RescheduleShortCircuitsFollowingSubscribers 对应 INV-OUTBOX-004：
// 前置订阅者返回 RescheduleError 时立即短路后续订阅者，且不消耗重试预算。
func TestRelay_RescheduleShortCircuitsFollowingSubscribers(t *testing.T) {
	db := setupRelayDB(t)
	id := seed(t, db, outboxrelay.OutboxStatusPending, 0)

	relay := outboxrelay.New(db, nil, outboxrelay.Options{MaxAttempts: 3})
	var secondCalls int32
	relay.On("article.published", func(_ context.Context, _ outboxrelay.Event) error {
		return &outboxrelay.RescheduleError{
			At:     time.Now().Add(time.Hour),
			Reason: "quota deferred",
		}
	})
	relay.On("article.published", func(_ context.Context, _ outboxrelay.Event) error {
		atomic.AddInt32(&secondCalls, 1)
		return nil
	})

	if err := relay.Dispatch(context.Background(), id); err != nil {
		t.Fatalf("Dispatch 失败: %v", err)
	}
	if got := atomic.LoadInt32(&secondCalls); got != 0 {
		t.Fatalf("RescheduleError 应短路后续订阅者，实际被调用 %d 次", got)
	}
	row := load(t, db, id)
	if row.Status != outboxrelay.OutboxStatusPending || row.Attempts != 0 {
		t.Fatalf("推迟后应保持 pending 且 attempts=0，实际 status=%s attempts=%d", row.Status, row.Attempts)
	}
}

// TestRelay_TruncatePreservesValidUTF8 验证超长中文错误截断不会劈开多字节 UTF-8 序列。
func TestRelay_TruncatePreservesValidUTF8(t *testing.T) {
	db := setupRelayDB(t)
	id := seed(t, db, outboxrelay.OutboxStatusPending, 0)

	relay := outboxrelay.New(db, nil, outboxrelay.Options{MaxAttempts: 3, BackoffMS: 1})
	longChinese := strings.Repeat("中", 250) // 750 bytes > 500
	relay.On("article.published", func(_ context.Context, _ outboxrelay.Event) error {
		return errors.New(longChinese)
	})

	if err := relay.Dispatch(context.Background(), id); err != nil {
		t.Fatalf("Dispatch 失败: %v", err)
	}
	got := load(t, db, id)
	if len(got.LastError) > 500 {
		t.Fatalf("last_error 超过 500 字节上限: len=%d", len(got.LastError))
	}
	if !utf8.ValidString(got.LastError) {
		t.Fatalf("last_error 截断破坏了 UTF-8 编码完整性")
	}
}

// TestRelay_BoundaryPurgedDeadRowReplayReturnsSkipped 钉住已证伪不变量 INV-OUTBOX-006 现状边界：
// RetentionDead 物理清理 dead outbox 行后，Replayer.Replay 返回 ErrSkipped（而非区分行已清理）。
func TestRelay_BoundaryPurgedDeadRowReplayReturnsSkipped(t *testing.T) {
	db := setupRelayDB(t)
	r := outboxrelay.NewReplayer(db)
	missingID := ctype.NewID(999999)
	err := r.Replay(context.Background(), deadletter.Record{
		Stream:   outboxrelay.ReplayStream,
		CdcJobID: fmt.Sprintf("outbox:%s", missingID.String()),
	})
	if !errors.Is(err, deadletter.ErrSkipped) {
		t.Fatalf("记录 INV-OUTBOX-006 现状边界：已清理行重投返回 ErrSkipped，实际 %v", err)
	}
}
