package health_test

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/platform/health"
	"myblogx/internal/platform/safego"
	"myblogx/internal/testkit/proptest"
)

// TestHealthRegistryStateMachineProperty verifies BUG-084 under -race:
//   - Healthy() is false if and only if at least one registered component's
//     current state is StateFailed (so /health/ready returns 503 whenever a
//     background worker like cdc_river or image_ref fails).
//   - Snapshot() is always strictly sorted lexicographically by component name
//     and matches every component's latest state and error reason.
//   - Repeating the same state preserves Since without resetting fault duration.
func TestHealthRegistryStateMachineProperty(t *testing.T) {
	names := []string{"cdc_river", "image_ref_river", "outbox_relay", "log_writer", "cron"}
	states := []health.State{
		health.StateStarting,
		health.StateRunning,
		health.StateStopped,
		health.StateDisabled,
		health.StateFailed,
	}

	proptest.Check(t, func(rt *rapid.T) {
		reg := health.New()
		modelState := make(map[string]health.State)
		modelErr := make(map[string]string)

		steps := rapid.IntRange(1, 20).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			name := rapid.SampledFrom(names).Draw(rt, fmt.Sprintf("name_%d", i))
			st := rapid.SampledFrom(states).Draw(rt, fmt.Sprintf("st_%d", i))
			var err error
			errMsg := ""
			if st == health.StateFailed {
				errMsg = fmt.Sprintf("boom-%d", i)
				err = errors.New(errMsg)
			}

			var prevSince int64
			prevSt, hadPrev := modelState[name]
			prevErr := modelErr[name]
			if hadPrev {
				for _, snap := range reg.Snapshot() {
					if snap.Name == name {
						prevSince = snap.Since.UnixNano()
					}
				}
			}

			reg.Set(name, st, err)
			modelState[name] = st
			modelErr[name] = errMsg

			wantHealthy := true
			for _, ms := range modelState {
				if ms == health.StateFailed {
					wantHealthy = false
					break
				}
			}
			if reg.Healthy() != wantHealthy {
				rt.Fatalf("step %d Healthy()=%v want=%v (states=%v)", i, reg.Healthy(), wantHealthy, modelState)
			}

			snaps := reg.Snapshot()
			if len(snaps) != len(modelState) {
				rt.Fatalf("step %d snapshot len=%d want=%d", i, len(snaps), len(modelState))
			}
			gotNames := make([]string, len(snaps))
			for idx, s := range snaps {
				gotNames[idx] = s.Name
				if s.State != modelState[s.Name] {
					rt.Fatalf("component %s state=%s want=%s", s.Name, s.State, modelState[s.Name])
				}
				if s.Error != modelErr[s.Name] {
					rt.Fatalf("component %s err=%q want=%q", s.Name, s.Error, modelErr[s.Name])
				}
				if hadPrev && s.Name == name && prevSt == st && prevErr == errMsg && s.Since.UnixNano() != prevSince {
					rt.Fatalf("identical (state, error) update refreshed Since for %s", name)
				}
			}
			if !slices.IsSorted(gotNames) {
				rt.Fatalf("snapshot not sorted: %v", gotNames)
			}
		}

		// Concurrent Set + Snapshot + Healthy race check.
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			n := names[i]
			wg.Add(1)
			safego.Go(nil, func() {
				defer wg.Done()
				reg.Set(n, health.StateRunning, nil)
				_ = reg.Healthy()
				_ = reg.Snapshot()
			})
		}
		wg.Wait()
	})
}
