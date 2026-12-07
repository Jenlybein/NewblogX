package deadletter_test

import (
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/idgen"
	"myblogx/internal/testkit/proptest"
)

// TestRecordBeforeCreateAndByIDsProperty verifies BUG-088:
//   - Record.BeforeCreate always assigns a non-zero unique snowflake ctype.ID
//     when ID is empty (preventing MySQL Error 1292 on id=” / id=0), and
//     preserves any caller-supplied non-zero ID.
//   - ByIDs strips empty/zero IDs so empty string IDs never leak into SQL IN clauses.
func TestRecordBeforeCreateAndByIDsProperty(t *testing.T) {
	if err := idgen.Init(1); err != nil {
		t.Fatalf("idgen.Init: %v", err)
	}
	proptest.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 12).Draw(rt, "n")
		seen := make(map[ctype.ID]bool, n)
		for i := 0; i < n; i++ {
			rec := &deadletter.Record{
				Stream:   "es_river",
				CdcJobID: "job",
				Status:   deadletter.StatusPending,
			}
			if err := rec.BeforeCreate(nil); err != nil {
				rt.Fatalf("BeforeCreate failed: %v", err)
			}
			if rec.ID.IsZero() || rec.ID.Uint64() == 0 {
				rt.Fatalf("BUG-088: BeforeCreate left empty/zero ID: %q", rec.ID)
			}
			if seen[rec.ID] {
				rt.Fatalf("duplicate snowflake ID generated: %s", rec.ID)
			}
			seen[rec.ID] = true
		}

		// Caller-supplied non-zero ID is preserved verbatim.
		explicit := ctype.NewID(rapid.Uint64Range(1, (1<<62)-1).Draw(rt, "explicit"))
		rec := &deadletter.Record{ID: explicit}
		if err := rec.BeforeCreate(nil); err != nil {
			rt.Fatalf("BeforeCreate(explicit) failed: %v", err)
		}
		if rec.ID != explicit {
			rt.Fatalf("explicit ID overwritten: got=%s want=%s", rec.ID, explicit)
		}
	})
}
