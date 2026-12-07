//go:build integration

package dlq_test

import (
	"context"
	"errors"
	"testing"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/cdc/dlq"
	"myblogx/internal/platform/log/writer"
	"myblogx/internal/testkit/mysqlcontainer"
	"myblogx/internal/testkit/schema"
)

type funcReplayer struct {
	stream string
	fn     func(ctx context.Context, rec deadletter.Record) error
}

func (r funcReplayer) Streams() []string { return []string{r.stream} }
func (r funcReplayer) Replay(ctx context.Context, rec deadletter.Record) error {
	return r.fn(ctx, rec)
}

// TestReplay_ConcurrentFailureCannotReopenResolved 对应 INV-OUTBOX-005（真 MySQL）：
// 两名操作员并发重投同一条 pending 死信，A 先成功 MarkResolved 后，
// B 失败调用 BumpRetry 绝不得把 resolved 翻回 pending 或抹掉原始错误码。
func TestReplay_ConcurrentFailureCannotReopenResolved(t *testing.T) {
	db := mysqlcontainer.DB(t, &schema.DeadLetterRow{})
	id := seed(t, db, "outbox_relay", "outbox:100", deadletter.StatusPending)

	var svcA, svcB *dlq.Service
	svcA = dlq.New(dlq.Options{
		DB:        db,
		Replayers: []dlq.Replayer{&fakeReplayer{streams: []string{"outbox_relay"}}},
	})
	svcB = dlq.New(dlq.Options{
		DB: db,
		Replayers: []dlq.Replayer{funcReplayer{
			stream: "outbox_relay",
			fn: func(ctx context.Context, rec deadletter.Record) error {
				// B 已读到 pending；在 B 返回失败之前，A 并发重投成功并标为 resolved。
				if _, err := svcA.Replay(ctx, []ctype.ID{rec.ID}); err != nil {
					t.Errorf("并发 A 重投失败: %v", err)
				}
				return errors.New("transient error")
			},
		}},
	})

	if _, err := svcB.Replay(context.Background(), []ctype.ID{id}); err != nil {
		t.Fatalf("B 重投返回整体错误: %v", err)
	}

	got := mustLoad(t, db, id)
	if got.Status != deadletter.StatusResolved {
		t.Fatalf("并发失败的 BumpRetry 把 resolved 翻回了 %s", got.Status)
	}
	if got.ErrorCode != "ES_400" {
		t.Fatalf("已 resolved 记录的原始 error_code 被覆写为 %q", got.ErrorCode)
	}
}

// TestReplay_SkippedAndUnsupportedDoNotInflateEmittedRetryCount 对应 INV-OUTBOX-002（真 MySQL）：
// skipped 与 unsupported 既不改库，回放审计日志也不应虚增 retry_count。
func TestReplay_SkippedAndUnsupportedDoNotInflateEmittedRetryCount(t *testing.T) {
	db := mysqlcontainer.DB(t, &schema.DeadLetterRow{})
	row := &schema.DeadLetterRow{
		Stream:      "image_ref_river",
		CdcJobID:    "img:retry-3",
		SourceTable: "article_models",
		Action:      "insert",
		PayloadJSON: `{"table":"article_models","row":[1]}`,
		RetryCount:  3,
		Status:      deadletter.StatusPending,
		ErrorCode:   "IMAGE_REF_RIVER_FAILED",
		ErrorMsg:    "orig",
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("插入死信失败: %v", err)
	}

	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{name: "unsupported", err: dlq.ErrUnsupported, want: dlq.ResultUnsupported},
		{name: "skipped", err: dlq.ErrSkipped, want: dlq.ResultSkipped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs []writer.ReplayEventInput
			svc := dlq.New(dlq.Options{
				DB:        db,
				Replayers: []dlq.Replayer{&fakeReplayer{streams: []string{"image_ref_river"}, err: tc.err}},
				Emit:      captureEmitter(&logs),
			})
			res, err := svc.Replay(context.Background(), []ctype.ID{row.ID})
			if err != nil || len(res) != 1 || res[0].Result != tc.want {
				t.Fatalf("期望 %s，实际 res=%+v err=%v", tc.want, res, err)
			}
			got := mustLoad(t, db, row.ID)
			if got.Status != deadletter.StatusPending || got.RetryCount != 3 {
				t.Fatalf("DB 不应被修改: %+v", got)
			}
			if len(logs) != 1 || logs[0].RetryCount != 3 {
				t.Fatalf("%s 回放日志 retry_count 应保持 3，实际 %+v", tc.name, logs)
			}
		})
	}
}
