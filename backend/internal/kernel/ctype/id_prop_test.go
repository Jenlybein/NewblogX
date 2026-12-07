package ctype_test

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
)

const jsMaxSafeInteger uint64 = (1 << 53) - 1

func genUint64FullAndSnowflake() *rapid.Generator[uint64] {
	return rapid.OneOf(
		rapid.Just(uint64(0)),
		rapid.Just(uint64(1)),
		rapid.Just(jsMaxSafeInteger),
		rapid.Just(jsMaxSafeInteger+1),
		rapid.Just(jsMaxSafeInteger+2),
		rapid.Just(uint64(math.MaxInt64)),
		rapid.Just(uint64(math.MaxUint64)),
		rapid.Uint64Range(1, 10000),
		rapid.Uint64Range(jsMaxSafeInteger+1, math.MaxInt64),
		rapid.Uint64(),
	)
}

// TestIDJSONPrecisionRoundTripProperty verifies BUG-133:
// ctype.ID always serializes as a JSON string (never a bare JS number that loses
// precision above 2^53-1), round-trips any uint64 losslessly via both JSON string
// and legacy JSON number forms, and keeps zero value canonical ("" / IsZero).
func TestIDJSONPrecisionRoundTripProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		raw := genUint64FullAndSnowflake().Draw(rt, "raw")
		id := ctype.NewID(raw)

		if (raw == 0) != id.IsZero() {
			rt.Fatalf("raw=%d id=%q IsZero=%v mismatch", raw, id, id.IsZero())
		}
		if got := id.Uint64(); got != raw {
			rt.Fatalf("Uint64 mismatch: raw=%d id=%q got=%d", raw, id, got)
		}

		// JSON encoding MUST be a quoted string so JS consumers never lose >2^53 precision.
		encoded, err := json.Marshal(id)
		if err != nil {
			rt.Fatalf("Marshal(%q) failed: %v", id, err)
		}
		if len(encoded) < 2 || encoded[0] != '"' || encoded[len(encoded)-1] != '"' {
			rt.Fatalf("ctype.ID must marshal as JSON string, got %s for raw=%d", encoded, raw)
		}
		if raw == 0 && string(encoded) != `""` {
			rt.Fatalf("zero ID must marshal as empty string, got %s", encoded)
		}
		if raw > 0 && string(encoded) != `"`+strconv.FormatUint(raw, 10)+`"` {
			rt.Fatalf("encoded ID %s does not preserve decimal %d", encoded, raw)
		}

		// Round-trip from canonical JSON string.
		var fromStr ctype.ID
		if err := json.Unmarshal(encoded, &fromStr); err != nil {
			rt.Fatalf("Unmarshal string %s failed: %v", encoded, err)
		}
		if fromStr != id || fromStr.Uint64() != raw {
			rt.Fatalf("string round-trip mismatch: want=%q(%d) got=%q(%d)", id, raw, fromStr, fromStr.Uint64())
		}

		// Backward-compatible unmarshal from JSON integer literal.
		numJSON := []byte(strconv.FormatUint(raw, 10))
		var fromNum ctype.ID
		if err := json.Unmarshal(numJSON, &fromNum); err != nil {
			rt.Fatalf("Unmarshal number %s failed: %v", numJSON, err)
		}
		if fromNum != id || fromNum.Uint64() != raw {
			rt.Fatalf("number round-trip mismatch: want=%q(%d) got=%q(%d)", id, raw, fromNum, fromNum.Uint64())
		}

		// Text codec round-trip (used by query/path/bulk adapters).
		txt, err := id.MarshalText()
		if err != nil {
			rt.Fatalf("MarshalText failed: %v", err)
		}
		var fromText ctype.ID
		if err := fromText.UnmarshalText(txt); err != nil {
			rt.Fatalf("UnmarshalText(%q) failed: %v", txt, err)
		}
		if fromText != id {
			rt.Fatalf("text round-trip mismatch: want=%q got=%q", id, fromText)
		}
	})
}

// TestIDSQLValueScanAndParseProperty verifies Value/Scan compatibility across
// database driver representations and strict rejection of non-uint64 strings.
func TestIDSQLValueScanAndParseProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		raw := genUint64FullAndSnowflake().Draw(rt, "raw")
		id := ctype.NewID(raw)

		val, err := id.Value()
		if err != nil {
			rt.Fatalf("Value() failed: %v", err)
		}
		i64, ok := val.(int64)
		if !ok {
			rt.Fatalf("Value() expected int64, got %T", val)
		}

		var scanned ctype.ID
		if err := scanned.Scan(i64); err != nil {
			rt.Fatalf("Scan(int64) failed: %v", err)
		}
		if scanned != id || scanned.Uint64() != raw {
			rt.Fatalf("Scan(int64) mismatch: want=%q(%d) got=%q(%d)", id, raw, scanned, scanned.Uint64())
		}

		var scannedU64 ctype.ID
		if err := scannedU64.Scan(raw); err != nil {
			rt.Fatalf("Scan(uint64) failed: %v", err)
		}
		if scannedU64 != id {
			rt.Fatalf("Scan(uint64) mismatch: want=%q got=%q", id, scannedU64)
		}

		// Leading zeros and surrounding whitespace canonicalize identically.
		padZeros := strings.Repeat("0", rapid.IntRange(0, 4).Draw(rt, "zeros"))
		padSpace := rapid.SampledFrom([]string{"", " ", "\t"}).Draw(rt, "space")
		formatted := padSpace + padZeros + strconv.FormatUint(raw, 10) + padSpace
		parsed, err := ctype.ParseID(formatted)
		if err != nil {
			rt.Fatalf("ParseID(%q) failed: %v", formatted, err)
		}
		if parsed != id {
			rt.Fatalf("ParseID(%q) = %q, want canonical %q", formatted, parsed, id)
		}

		// Invalid inputs must return error rather than silently parsing garbage.
		bad := rapid.SampledFrom([]string{
			"-1", "abc", "12.34", "18446744073709551616", "123a", "+1", "1_000", "NaN",
		}).Draw(rt, "bad")
		if _, err := ctype.ParseID(bad); err == nil {
			rt.Fatalf("ParseID(%q) expected error, got nil", bad)
		}
		var nullID ctype.ID = ctype.NewID(42)
		if err := json.Unmarshal([]byte("null"), &nullID); err != nil || !nullID.IsZero() {
			rt.Fatalf("Unmarshal(null) expected zero ID, got id=%q err=%v", nullID, err)
		}
		var nilScan ctype.ID = ctype.NewID(42)
		if err := nilScan.Scan(nil); err != nil || !nilScan.IsZero() {
			rt.Fatalf("Scan(nil) expected zero ID, got id=%q err=%v", nilScan, err)
		}
		var sliceScan ctype.ID
		if err := sliceScan.Scan(bytes.TrimSpace([]byte(formatted))); err != nil || sliceScan != id {
			rt.Fatalf("Scan([]byte) mismatch: got=%q err=%v want=%q", sliceScan, err, id)
		}
	})
}
