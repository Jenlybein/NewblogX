package http

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

// TestWindowOfRollingBoundsAndBindQueryProperty verifies BUG-130:
//   - For any instant (including CST midnight boundaries, Mondays, leap years,
//     and year rollovers), rolling windows always emit exact bucket counts
//     (today=1, week=7, month=30, year=12), strictly ascending contiguous buckets,
//     and invalid range strings fall back to "week".
//   - bindQuery[SumRequest] never panics when BindQuery middleware is absent or
//     when another request type is stored under "requestQuery".
func TestWindowOfRollingBoundsAndBindQueryProperty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	proptest.Check(t, func(rt *rapid.T) {
		sec := rapid.Int64Range(
			time.Date(2020, 1, 1, 0, 0, 0, 0, statsTimezone).Unix(),
			time.Date(2035, 12, 31, 23, 59, 59, 0, statsTimezone).Unix(),
		).Draw(rt, "sec")
		now := time.Unix(sec, 0).In(statsTimezone)

		raw := rapid.SampledFrom([]string{"today", "week", "month", "year", "", "bad", "YESTERDAY", "30d"}).Draw(rt, "range")
		w := windowOf(raw, now)

		switch raw {
		case "today":
			if w.Range != "today" || w.Buckets != 1 || w.SpanDays() != 1 {
				rt.Fatalf("today window wrong at %s: %+v", now, w)
			}
		case "week":
			if w.Range != "week" || w.Buckets != 7 || w.SpanDays() != 7 {
				rt.Fatalf("week window wrong at %s: %+v", now, w)
			}
		case "month":
			if w.Range != "month" || w.Buckets != 30 || w.SpanDays() != 30 {
				rt.Fatalf("month window wrong at %s: %+v", now, w)
			}
		case "year":
			if w.Range != "year" || w.Buckets != 12 {
				rt.Fatalf("year window wrong at %s: %+v", now, w)
			}
			if span := w.SpanDays(); span < 365 || span > 366 {
				rt.Fatalf("year span %d outside [365,366] at %s", span, now)
			}
			if got := w.BucketLabel(w.Buckets - 1); got != now.Format("2006-01") {
				rt.Fatalf("year last bucket %q != current month %q", got, now.Format("2006-01"))
			}
		default:
			if w.Range != "week" || w.Buckets != 7 || w.SpanDays() != 7 {
				rt.Fatalf("invalid range %q must fall back to week(7), got %+v", raw, w)
			}
		}

		// All buckets must be contiguous and strictly non-empty.
		for i := 0; i < w.Buckets; i++ {
			if !w.BucketEnd(i).After(w.BucketStart(i)) {
				rt.Fatalf("bucket %d non-positive interval at %s", i, now)
			}
			if i > 0 && !w.BucketStart(i).Equal(w.BucketEnd(i-1)) {
				rt.Fatalf("gap between bucket %d and %d at %s", i-1, i, now)
			}
		}
		if w.Range != "year" {
			wantLast := now.Format("2006-01-02")
			if got := w.BucketLabel(w.Buckets - 1); got != wantLast {
				rt.Fatalf("last daily bucket %q != today %q", got, wantLast)
			}
		}

		// bindQuery safety against missing or mismatched context entries.
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		switch rapid.IntRange(0, 2).Draw(rt, "ctxMode") {
		case 0:
			if got := bindQuery[SumRequest](c); got.Range != "" {
				rt.Fatalf("missing binding expected zero, got %+v", got)
			}
		case 1:
			c.Set("requestQuery", GrowthDataRequest{Type: 1})
			if got := bindQuery[SumRequest](c); got.Range != "" {
				rt.Fatalf("wrong type binding expected zero, got %+v", got)
			}
		case 2:
			c.Set("requestQuery", SumRequest{Range: raw})
			if got := bindQuery[SumRequest](c); got.Range != raw {
				rt.Fatalf("valid binding mismatch: got=%q want=%q", got.Range, raw)
			}
		}
	})
}
