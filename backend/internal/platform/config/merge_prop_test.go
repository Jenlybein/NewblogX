package config

import (
	"encoding/json"
	"reflect"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

var mergeKeyPool = []string{"a", "b", "c", "sub", "nested", "list", "secret", "flag"}

func genJSONScalar() *rapid.Generator[any] {
	return rapid.OneOf(
		rapid.Just[any](nil),
		rapid.Map(rapid.Bool(), func(v bool) any { return v }),
		rapid.Map(rapid.IntRange(-1000, 1000), func(v int) any { return float64(v) }),
		rapid.Map(rapid.SampledFrom([]string{"", "info", "warn", "secret", "中文", "x"}), func(v string) any { return v }),
	)
}

func genJSONSlice() *rapid.Generator[any] {
	return rapid.Map(rapid.SliceOfN(genJSONScalar(), 0, 5), func(xs []any) any {
		if xs == nil {
			return []any{}
		}
		return xs
	})
}

func genJSONValue(depth int, allowNil bool) *rapid.Generator[any] {
	choices := []*rapid.Generator[any]{
		rapid.Map(rapid.Bool(), func(v bool) any { return v }),
		rapid.Map(rapid.IntRange(-1000, 1000), func(v int) any { return float64(v) }),
		rapid.Map(rapid.SampledFrom([]string{"", "default", "override", "中文", "0"}), func(v string) any { return v }),
		genJSONSlice(),
	}
	if allowNil {
		choices = append(choices, rapid.Just[any](nil))
	}
	if depth > 0 {
		choices = append(choices, rapid.Map(genJSONMap(depth-1, allowNil), func(m map[string]any) any { return m }))
	}
	return rapid.OneOf(choices...)
}

func genJSONMap(depth int, allowNil bool) *rapid.Generator[map[string]any] {
	return rapid.MapOfN(rapid.SampledFrom(mergeKeyPool), genJSONValue(depth, allowNil), 0, 6)
}

func mustMarshalJSON(t *rapid.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	return string(raw)
}

// assertMergeSpec independently checks the recursive merge rules without calling mergeMaps:
//  1. nil values in override never overwrite base (nor insert absent keys).
//  2. object + object recurses key-by-key.
//  3. arrays, scalars (including "", false, 0), and type mismatches replace wholesale.
func assertMergeSpec(t *rapid.T, path string, base, override, got map[string]any) {
	t.Helper()
	expectedKeys := make(map[string]struct{}, len(base)+len(override))
	for k := range base {
		expectedKeys[k] = struct{}{}
	}
	for k, ov := range override {
		if ov != nil {
			expectedKeys[k] = struct{}{}
		}
	}
	if len(got) != len(expectedKeys) {
		t.Fatalf("%s: key count mismatch: got=%v expectedKeys=%v", path, got, expectedKeys)
	}

	for k := range expectedKeys {
		subPath := path + "." + k
		bv, inBase := base[k]
		ov, inOverride := override[k]
		gv, inGot := got[k]
		if !inGot {
			t.Fatalf("%s: missing key in merged output", subPath)
		}
		if !inOverride || ov == nil {
			if !inBase || !reflect.DeepEqual(gv, bv) {
				t.Fatalf("%s: expected base value %#v preserved, got %#v", subPath, bv, gv)
			}
			continue
		}
		bm, bIsMap := bv.(map[string]any)
		om, oIsMap := ov.(map[string]any)
		if inBase && bIsMap && oIsMap {
			gm, gIsMap := gv.(map[string]any)
			if !gIsMap {
				t.Fatalf("%s: expected merged map, got %T (%#v)", subPath, gv, gv)
			}
			assertMergeSpec(t, subPath, bm, om, gm)
			continue
		}
		// Arrays, scalars, and type mismatches must replace wholesale.
		if !reflect.DeepEqual(gv, ov) {
			t.Fatalf("%s: expected override value %#v to replace %#v, got %#v", subPath, ov, bv, gv)
		}
	}
}

// TestMergeMapsSpecificationProperty verifies BUG-094 (runtime config deep-merge baseline):
// null preservation, recursive object merge, whole-array replacement, and type-mismatch precedence.
func TestMergeMapsSpecificationProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		base := genJSONMap(3, true).Draw(rt, "base")
		override := genJSONMap(3, true).Draw(rt, "override")

		baseBefore := mustMarshalJSON(rt, base)
		overrideBefore := mustMarshalJSON(rt, override)

		got := mergeMaps(base, override)
		assertMergeSpec(rt, "$", base, override, got)

		// Neither input may be mutated by mergeMaps.
		if baseAfter := mustMarshalJSON(rt, base); baseAfter != baseBefore {
			rt.Fatalf("base mutated: before=%s after=%s", baseBefore, baseAfter)
		}
		if overrideAfter := mustMarshalJSON(rt, override); overrideAfter != overrideBefore {
			rt.Fatalf("override mutated: before=%s after=%s", overrideBefore, overrideAfter)
		}
	})
}

// TestMergeMapsAlgebraicLawsProperty checks idempotency, right/left identities,
// and top-level null-only right identity on mergeMaps (BUG-094).
func TestMergeMapsAlgebraicLawsProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		base := genJSONMap(3, true).Draw(rt, "base")
		override := genJSONMap(3, true).Draw(rt, "override")

		// Idempotency: applying the same override twice yields the same map.
		once := mergeMaps(base, override)
		twice := mergeMaps(once, override)
		if !reflect.DeepEqual(once, twice) {
			rt.Fatalf("mergeMaps not idempotent:\n once=%#v\ntwice=%#v", once, twice)
		}

		// Right identity with empty map.
		if got := mergeMaps(base, map[string]any{}); !reflect.DeepEqual(got, base) {
			rt.Fatalf("empty override altered base: base=%#v got=%#v", base, got)
		}

		// Right identity with map containing only null values.
		nullKeys := rapid.SliceOfN(rapid.SampledFrom(mergeKeyPool), 0, 6).Draw(rt, "nullKeys")
		nullOnly := make(map[string]any, len(nullKeys))
		for _, k := range nullKeys {
			nullOnly[k] = nil
		}
		if got := mergeMaps(base, nullOnly); !reflect.DeepEqual(got, base) {
			rt.Fatalf("null-only override altered base: base=%#v nulls=%#v got=%#v", base, nullOnly, got)
		}

		// Left identity for nil-free override.
		nonNil := genJSONMap(3, false).Draw(rt, "nonNil")
		if got := mergeMaps(map[string]any{}, nonNil); !reflect.DeepEqual(got, nonNil) {
			rt.Fatalf("empty base altered non-nil override: want=%#v got=%#v", nonNil, got)
		}
	})
}

// TestMergeJSONRoundTripProperty checks mergeJSON matches mergeMaps over serialized JSON
// and preserves defaults for empty, whitespace, or "null" payloads (BUG-094).
func TestMergeJSONRoundTripProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		base := genJSONMap(2, true).Draw(rt, "base")
		override := genJSONMap(2, true).Draw(rt, "override")

		payload := mustMarshalJSON(rt, override)
		got, err := mergeJSON(base, payload)
		if err != nil {
			rt.Fatalf("mergeJSON(%s) failed: %v", payload, err)
		}
		want := mergeMaps(base, override)
		if !reflect.DeepEqual(got, want) {
			rt.Fatalf("mergeJSON mismatch:\n got=%#v\nwant=%#v", got, want)
		}

		blank := rapid.SampledFrom([]string{"", " ", "\t\n ", "null", "  null\n"}).Draw(rt, "blank")
		unchanged, err := mergeJSON(base, blank)
		if err != nil {
			rt.Fatalf("mergeJSON(%q) failed: %v", blank, err)
		}
		if !reflect.DeepEqual(unchanged, base) {
			rt.Fatalf("mergeJSON(%q) altered base: want=%#v got=%#v", blank, base, unchanged)
		}
	})
}
