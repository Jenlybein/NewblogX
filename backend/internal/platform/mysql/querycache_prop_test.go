package mysql

import (
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

type shapeAlpha struct {
	ID   string
	Name string
}

type shapeBeta struct {
	ID    string
	Name  string
	Extra int
}

// TestQueryCacheKeyShapeIsolationProperty verifies BUG-086:
// for any SQL string, QueryCacheKey:
//   - separates distinct destination struct shapes (preventing silent zeroed fields);
//   - separates single-row vs slice destinations for the same struct;
//   - is invariant to field values inside identical destination shapes;
//   - returns the raw SQL unchanged when dest is nil.
func TestQueryCacheKeyShapeIsolationProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		sqlText := rapid.StringMatching(`SELECT [a-z_,* ]{1,24} FROM [a-z_]{3,16} WHERE id = \?`).Draw(rt, "sql")
		v1 := rapid.StringMatching(`[a-z0-9]{0,12}`).Draw(rt, "v1")
		v2 := rapid.StringMatching(`[a-z0-9]{0,12}`).Draw(rt, "v2")

		kWide1 := QueryCacheKey(sqlText, &wideRow{ID: v1, TokenVersion: 1})
		kWide2 := QueryCacheKey(sqlText, &wideRow{ID: v2, TokenVersion: 99})
		kNarrow := QueryCacheKey(sqlText, &narrowRow{ID: v1})
		kAlpha := QueryCacheKey(sqlText, &shapeAlpha{ID: v1, Name: v2})
		kBeta := QueryCacheKey(sqlText, &shapeBeta{ID: v1, Name: v2, Extra: 7})
		kSlice := QueryCacheKey(sqlText, &[]wideRow{})

		if kWide1 != kWide2 {
			rt.Fatalf("same shape different values produced distinct keys: %q vs %q", kWide1, kWide2)
		}
		distinct := []string{sqlText, kWide1, kNarrow, kAlpha, kBeta, kSlice}
		seen := make(map[string]struct{}, len(distinct))
		for _, k := range distinct {
			if _, dup := seen[k]; dup {
				rt.Fatalf("cache key collision across distinct shapes for sql=%q: %v", sqlText, distinct)
			}
			seen[k] = struct{}{}
		}
		if got := QueryCacheKey(sqlText, nil); got != sqlText {
			rt.Fatalf("nil dest altered key: got=%q want=%q", got, sqlText)
		}
	})
}
