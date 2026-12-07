package mysql

import (
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

// TestNormalizeDayKeyProperty verifies BUG-129 (MySQL signup trend key shape):
// across arbitrary valid calendar dates formatted as plain date, RFC3339 (with
// Z / timezone offset / fractional seconds), or MySQL datetime string (with
// optional surrounding whitespace), normalizeDayKey always collapses to canonical
// "YYYY-MM-DD", is idempotent, and rejects malformed inputs with "".
func TestNormalizeDayKeyProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		year := rapid.IntRange(2000, 2099).Draw(rt, "year")
		month := rapid.IntRange(1, 12).Draw(rt, "month")
		day := rapid.IntRange(1, 28).Draw(rt, "day")
		canonical := fmt.Sprintf("%04d-%02d-%02d", year, month, day)

		suffix := rapid.SampledFrom([]string{
			"",
			"T00:00:00Z",
			"T00:00:00+08:00",
			"T15:04:05.123+08:00",
			" 00:00:00",
			" 23:59:59",
		}).Draw(rt, "suffix")
		pad := rapid.SampledFrom([]string{"", " ", "\t"}).Draw(rt, "pad")

		got := normalizeDayKey(pad + canonical + suffix + pad)
		if got != canonical {
			rt.Fatalf("normalizeDayKey(%q) = %q, want %q", pad+canonical+suffix+pad, got, canonical)
		}
		if again := normalizeDayKey(got); again != got {
			rt.Fatalf("normalizeDayKey not idempotent: %q -> %q", got, again)
		}

		garbage := rapid.SampledFrom([]string{
			"", "   ", "not-a-date", "2026/11/11", "2026-1-1", "abcd-ef-gh", "20261111", "2026_11_11",
		}).Draw(rt, "garbage")
		if bad := normalizeDayKey(garbage); bad != "" {
			rt.Fatalf("normalizeDayKey(%q) = %q, want empty string", garbage, bad)
		}
	})
}
