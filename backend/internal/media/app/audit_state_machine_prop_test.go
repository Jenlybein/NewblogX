package app_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/media/domain"
	"myblogx/internal/platform/safego"
	"myblogx/internal/testkit/proptest"
)

// TestAuditSevenStateLatticeProperty cross-checks media_audit_imageref.tla on
// all 7 image audit states and all 5 audit sources (BUG-115, BUG-116):
//   - No self-transition; StatusBlocked is strictly absorbing; cannot transition to StatusUnknown.
//   - Auto sources (callback / callback-pending / api) obey monotone lattice block > review > pass
//     and never overwrite deleted / orphaned.
//   - Timeout only transitions pending -> review.
//   - Manual approve only transitions pending/review -> pass; manual reject moves any non-block -> block.
func TestAuditSevenStateLatticeProperty(t *testing.T) {
	allStatuses := []domain.Status{
		domain.StatusUnknown,
		domain.StatusPending,
		domain.StatusPass,
		domain.StatusReviewing,
		domain.StatusBlocked,
		domain.StatusDeleted,
		domain.StatusOrphaned,
	}
	allSources := []domain.AuditSource{
		domain.AuditSourceCallback,
		domain.AuditSourcePendingCallback,
		domain.AuditSourceActive,
		domain.AuditSourceTimeout,
		domain.AuditSourceManual,
		domain.AuditSource("unknown"),
	}
	rank := map[domain.Status]int{
		domain.StatusPass:      1,
		domain.StatusReviewing: 2,
		domain.StatusBlocked:   3,
	}

	proptest.Check(t, func(rt *rapid.T) {
		cur := rapid.SampledFrom(allStatuses).Draw(rt, "cur")
		next := rapid.SampledFrom(allStatuses).Draw(rt, "next")
		src := rapid.SampledFrom(allSources).Draw(rt, "src")

		got := cur.CanTransition(next, src)

		var want bool
		if cur != next && cur != domain.StatusBlocked && next != domain.StatusUnknown {
			switch src {
			case domain.AuditSourceCallback, domain.AuditSourcePendingCallback, domain.AuditSourceActive:
				nr, okNext := rank[next]
				if okNext {
					if cur == domain.StatusPending || cur == domain.StatusUnknown {
						want = true
					} else if cr, okCur := rank[cur]; okCur {
						want = nr > cr
					}
				}
			case domain.AuditSourceTimeout:
				want = cur == domain.StatusPending && next == domain.StatusReviewing
			case domain.AuditSourceManual:
				switch next {
				case domain.StatusPass:
					want = cur == domain.StatusPending || cur == domain.StatusReviewing
				case domain.StatusBlocked:
					want = true
				}
			}
		}

		if got != want {
			rt.Fatalf("CanTransition(%s -> %s, %q) = %v, want %v", cur, next, src, got, want)
		}
	})
}

// TestAuditServiceStateMachineAndGetStatusRaceProperty runs a rapid sequence of
// audit callbacks, timeout sweeps, manual approve/reject, and concurrent -race
// callbacks against media/app.Service, verifying BUG-116 (GetStatus always returns
// live image audit status, never a stale task snapshot) and CAS absorption of block.
func TestAuditServiceStateMachineAndGetStatusRaceProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		ctx := context.Background()
		initSug := rapid.SampledFrom([]string{"pass", "review", "block", "timeout"}).Draw(rt, "initSug")
		storage := &censorStorage{}
		if initSug == "timeout" {
			storage.err = context.DeadlineExceeded
		} else {
			storage.suggestion = initSug
		}

		svc, repo := newCensoredService(storage)
		created, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
		if err != nil {
			rt.Fatalf("CreateTask: %v", err)
		}
		confirmed, err := svc.ConfirmByUser(ctx, created.Task.ID.Uint64(), 1, created.Task.ObjectKey)
		if err != nil {
			rt.Fatalf("ConfirmByUser: %v", err)
		}
		imgID := confirmed.Image.ID
		objKey := confirmed.Image.ObjectKey

		wasBlocked := confirmed.Image.Status == domain.StatusBlocked
		steps := rapid.IntRange(1, 10).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			op := rapid.IntRange(0, 5).Draw(rt, fmt.Sprintf("op_%d", i))
			switch op {
			case 0:
				_ = svc.HandleAuditCallback(ctx, auditBody(objKey, "pass"))
			case 1:
				_ = svc.HandleAuditCallback(ctx, auditBody(objKey, "review"))
			case 2:
				_ = svc.HandleAuditCallback(ctx, auditBody(objKey, "block"))
			case 3:
				_, _ = svc.SweepAuditTimeout(ctx, futureUnix())
			case 4:
				_, _ = svc.ApproveAudit(ctx, imgID)
			case 5:
				_, _ = svc.RejectAudit(ctx, imgID)
			}

			live, err := repo.FindByID(ctx, imgID)
			if err != nil {
				rt.Fatalf("step %d FindByID: %v", i, err)
			}
			if wasBlocked && live.Status != domain.StatusBlocked {
				rt.Fatalf("step %d StatusBlocked violated absorption: moved to %s", i, live.Status)
			}
			if live.Status == domain.StatusBlocked {
				wasBlocked = true
			}

			polled, err := svc.GetStatus(ctx, created.Task.ID.Uint64(), 1)
			if err != nil {
				rt.Fatalf("step %d GetStatus: %v", i, err)
			}
			if polled.Image == nil || polled.Image.Status != live.Status {
				rt.Fatalf("step %d GetStatus returned stale snapshot %v, live repo status is %s",
					i, polled.Image, live.Status)
			}
		}

		// Concurrent callback burst under -race must keep block absorbing & live status coherent.
		var wg sync.WaitGroup
		for _, sug := range []string{"pass", "review", "block"} {
			s := sug
			wg.Add(1)
			safego.Go(nil, func() {
				defer wg.Done()
				_ = svc.HandleAuditCallback(ctx, auditBody(objKey, s))
			})
		}
		wg.Wait()

		live, err := repo.FindByID(ctx, imgID)
		if err != nil {
			rt.Fatalf("final FindByID: %v", err)
		}
		if live.Status != domain.StatusBlocked {
			rt.Fatalf("after concurrent block callback, final status must be block, got %s", live.Status)
		}
	})
}
