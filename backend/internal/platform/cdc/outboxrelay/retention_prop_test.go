package outboxrelay

import (
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

// TestOutboxRetentionDefaultsProperty verifies BUG-075:
// for any combination of zero, negative, or positive Options values,
// withDefaults() always guarantees strictly positive retention windows
// (defaulting RetentionDone to 7d and RetentionDead to 30d when <= 0),
// strictly positive CleanupInterval/CleanupLimit, and preserves explicit
// positive overrides verbatim so Cleanup can never wipe unexpired rows.
func TestOutboxRetentionDefaultsProperty(t *testing.T) {
	const (
		defaultDone = 7 * 24 * time.Hour
		defaultDead = 30 * 24 * time.Hour
	)
	proptest.Check(t, func(rt *rapid.T) {
		doneHrs := rapid.IntRange(-240, 2400).Draw(rt, "doneHrs")
		deadHrs := rapid.IntRange(-240, 2400).Draw(rt, "deadHrs")
		intervalMin := rapid.IntRange(-60, 1440).Draw(rt, "intervalMin")
		limit := rapid.IntRange(-500, 5000).Draw(rt, "limit")
		maxAttempts := rapid.IntRange(-10, 20).Draw(rt, "maxAttempts")

		raw := Options{
			RetentionDone:   time.Duration(doneHrs) * time.Hour,
			RetentionDead:   time.Duration(deadHrs) * time.Hour,
			CleanupInterval: time.Duration(intervalMin) * time.Minute,
			CleanupLimit:    limit,
			MaxAttempts:     maxAttempts,
		}
		got := raw.withDefaults()

		if doneHrs <= 0 {
			if got.RetentionDone != defaultDone {
				rt.Fatalf("RetentionDone(%d h) = %v, want default %v", doneHrs, got.RetentionDone, defaultDone)
			}
		} else if got.RetentionDone != raw.RetentionDone {
			rt.Fatalf("positive RetentionDone altered: got=%v want=%v", got.RetentionDone, raw.RetentionDone)
		}

		if deadHrs <= 0 {
			if got.RetentionDead != defaultDead {
				rt.Fatalf("RetentionDead(%d h) = %v, want default %v", deadHrs, got.RetentionDead, defaultDead)
			}
		} else if got.RetentionDead != raw.RetentionDead {
			rt.Fatalf("positive RetentionDead altered: got=%v want=%v", got.RetentionDead, raw.RetentionDead)
		}

		if got.CleanupInterval <= 0 || got.CleanupLimit <= 0 || got.MaxAttempts <= 0 {
			rt.Fatalf("non-positive defaulted option: %+v", got)
		}
		if again := got.withDefaults(); !reflect.DeepEqual(again, got) {
			rt.Fatalf("withDefaults not idempotent: %+v vs %+v", got, again)
		}
	})
}
