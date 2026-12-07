//go:build integration

package dlq_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/cdc/dlq"
	"myblogx/internal/platform/log/writer"
	"myblogx/internal/testkit/mysqlcontainer"
	"myblogx/internal/testkit/proptest"
	"myblogx/internal/testkit/schema"
)

// TestDLQReplayStateMachineProperty cross-checks outbox_dlq.tla (BUG-077, BUG-078)
// against real MySQL 8:
// over arbitrary sequences of replay outcomes (success, transient failure,
// ErrUnsupported, ErrSkipped, unregistered stream) across pending/resolved
// dead-letter records:
//   - ErrUnsupported, ErrSkipped, and unregistered streams NEVER increment retry_count
//     or change DB status (and emitted replay audit logs report exact unchanged retry_count);
//   - Transient failure increments retry_count by exactly 1 on pending rows only;
//   - StatusResolved is strictly absorbing: subsequent replays are skipped without
//     re-running the replayer, mutating status, or incrementing retry_count.
func TestDLQReplayStateMachineProperty(t *testing.T) {
	db := mysqlcontainer.DB(t, &schema.DeadLetterRow{})
	var seq int

	proptest.CheckBounded(t, 15, func(rt *rapid.T) {
		if err := db.Exec("DELETE FROM " + (deadletter.Record{}).TableName()).Error; err != nil {
			rt.Fatalf("clear dead letter table: %v", err)
		}
		seq++
		initRetry := rapid.IntRange(0, 5).Draw(rt, "initRetry")
		initResolved := rapid.Bool().Draw(rt, "initResolved")
		knownStream := rapid.Bool().Draw(rt, "knownStream")

		stream := "es_river"
		if !knownStream {
			stream = "unregistered_stream"
		}
		status := deadletter.StatusPending
		if initResolved {
			status = deadletter.StatusResolved
		}
		row := &schema.DeadLetterRow{
			Stream:      stream,
			CdcJobID:    fmt.Sprintf("prop-job-%d", seq),
			SourceTable: "article_models",
			Action:      rapid.SampledFrom([]string{"insert", "update", "delete"}).Draw(rt, "action"),
			TargetKey:   fmt.Sprintf("doc_id=%d", seq),
			PayloadJSON: `{"action":"delete","id":"1"}`,
			RetryCount:  initRetry,
			Status:      status,
			ErrorCode:   "ORIG_ERR",
			ErrorMsg:    "orig",
		}
		if err := db.Create(row).Error; err != nil {
			rt.Fatalf("seed row: %v", err)
		}

		modelStatus := status
		modelRetry := initRetry
		steps := rapid.IntRange(1, 8).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			outcome := rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("out_%d", i)) // 0=ok, 1=fail, 2=unsupported, 3=skipped
			var repErr error
			switch outcome {
			case 1:
				repErr = errors.New("transient boom")
			case 2:
				repErr = dlq.ErrUnsupported
			case 3:
				repErr = dlq.ErrSkipped
			}

			var (
				mu   sync.Mutex
				logs []writer.ReplayEventInput
			)
			rep := &fakeReplayer{streams: []string{"es_river"}, err: repErr}
			svc := dlq.New(dlq.Options{
				DB:        db,
				Replayers: []dlq.Replayer{rep},
				Emit: func(in writer.ReplayEventInput) {
					mu.Lock()
					logs = append(logs, in)
					mu.Unlock()
				},
			})

			results, err := svc.Replay(context.Background(), []ctype.ID{row.ID})
			if err != nil || len(results) != 1 {
				rt.Fatalf("step %d Replay unexpected err=%v results=%+v", i, err, results)
			}
			gotRes := results[0]

			if modelStatus == deadletter.StatusResolved {
				if len(rep.calls) != 0 {
					rt.Fatalf("step %d resolved record re-executed replayer", i)
				}
				if gotRes.Result != dlq.ResultSkipped {
					rt.Fatalf("step %d resolved record got result %q want skipped", i, gotRes.Result)
				}
			} else if !knownStream {
				if gotRes.Result != dlq.ResultUnsupported {
					rt.Fatalf("step %d unknown stream got %q want unsupported", i, gotRes.Result)
				}
			} else {
				switch outcome {
				case 0:
					if gotRes.Result != dlq.ResultSuccess {
						rt.Fatalf("step %d expected success, got %q", i, gotRes.Result)
					}
					modelStatus = deadletter.StatusResolved
					modelRetry++
				case 1:
					if gotRes.Result != dlq.ResultFailed {
						rt.Fatalf("step %d expected failed, got %q", i, gotRes.Result)
					}
					modelRetry++
				case 2:
					if gotRes.Result != dlq.ResultUnsupported {
						rt.Fatalf("step %d expected unsupported, got %q", i, gotRes.Result)
					}
				case 3:
					if gotRes.Result != dlq.ResultSkipped {
						rt.Fatalf("step %d expected skipped, got %q", i, gotRes.Result)
					}
				}
			}

			stored := mustLoad(t, db, row.ID)
			if stored.Status != modelStatus || stored.RetryCount != modelRetry {
				rt.Fatalf("step %d DB drift: got=(%s,%d) want=(%s,%d)",
					i, stored.Status, stored.RetryCount, modelStatus, modelRetry)
			}
			mu.Lock()
			for _, l := range logs {
				if (gotRes.Result == dlq.ResultUnsupported || gotRes.Result == dlq.ResultSkipped) && l.RetryCount != modelRetry {
					mu.Unlock()
					rt.Fatalf("step %d emitted log inflated retry_count=%d want=%d for %s",
						i, l.RetryCount, modelRetry, gotRes.Result)
				}
			}
			mu.Unlock()
		}
	})
}
