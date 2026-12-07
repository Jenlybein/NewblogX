package proptest_test

import (
	"flag"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

func mapLookup(vals map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := vals[k]
		return v, ok
	}
}

func TestResolveConfigDefaults(t *testing.T) {
	cfg, err := proptest.ResolveConfig(mapLookup(nil), false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.ApplySeed || cfg.Seed != proptest.DefaultSeed {
		t.Fatalf("expected default seed %d, got apply=%v seed=%d", proptest.DefaultSeed, cfg.ApplySeed, cfg.Seed)
	}
	if !cfg.ApplyRuns || cfg.Runs != proptest.DefaultRuns {
		t.Fatalf("expected default runs %d, got apply=%v runs=%d", proptest.DefaultRuns, cfg.ApplyRuns, cfg.Runs)
	}
}

func TestResolveConfigBlogxEnvOverrides(t *testing.T) {
	cfg, err := proptest.ResolveConfig(mapLookup(map[string]string{
		"BLOGX_PROP_SEED": "20261207",
		"BLOGX_PROP_RUNS": "1000",
	}), false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.ApplySeed || cfg.Seed != 20261207 {
		t.Fatalf("expected seed 20261207, got apply=%v seed=%d", cfg.ApplySeed, cfg.Seed)
	}
	if !cfg.ApplyRuns || cfg.Runs != 1000 {
		t.Fatalf("expected runs 1000, got apply=%v runs=%d", cfg.ApplyRuns, cfg.Runs)
	}

	randCfg, err := proptest.ResolveConfig(mapLookup(map[string]string{
		"BLOGX_PROP_SEED": "random",
	}), false, false)
	if err != nil {
		t.Fatalf("unexpected error for random seed: %v", err)
	}
	if !randCfg.ApplySeed || randCfg.Seed != 0 {
		t.Fatalf("expected random seed to map to 0, got apply=%v seed=%d", randCfg.ApplySeed, randCfg.Seed)
	}
}

func TestResolveConfigPrecedence(t *testing.T) {
	cfg, err := proptest.ResolveConfig(mapLookup(map[string]string{
		"RAPID_SEED":      "99",
		"RAPID_CHECKS":    "50",
		"BLOGX_PROP_SEED": "123",
		"BLOGX_PROP_RUNS": "999",
	}), false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ApplySeed || cfg.ApplyRuns {
		t.Fatalf("RAPID_* env vars must take precedence over BLOGX_PROP_*, got %+v", cfg)
	}

	cliCfg, err := proptest.ResolveConfig(mapLookup(map[string]string{
		"BLOGX_PROP_SEED": "123",
		"BLOGX_PROP_RUNS": "999",
	}), true, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cliCfg.ApplySeed || cliCfg.ApplyRuns {
		t.Fatalf("CLI flags must take precedence over env vars, got %+v", cliCfg)
	}
}

func TestResolveConfigRejectsInvalidEnv(t *testing.T) {
	if _, err := proptest.ResolveConfig(mapLookup(map[string]string{"BLOGX_PROP_SEED": "abc"}), false, false); err == nil {
		t.Fatal("expected error for non-numeric BLOGX_PROP_SEED")
	}
	if _, err := proptest.ResolveConfig(mapLookup(map[string]string{"BLOGX_PROP_SEED": "-1"}), false, false); err == nil {
		t.Fatal("expected error for negative BLOGX_PROP_SEED")
	}
	if _, err := proptest.ResolveConfig(mapLookup(map[string]string{"BLOGX_PROP_RUNS": "0"}), false, false); err == nil {
		t.Fatal("expected error for zero BLOGX_PROP_RUNS")
	}
	if _, err := proptest.ResolveConfig(mapLookup(map[string]string{"BLOGX_PROP_RUNS": "NaN"}), false, false); err == nil {
		t.Fatal("expected error for non-numeric BLOGX_PROP_RUNS")
	}
}

func TestCheckRunsDeterministicSequence(t *testing.T) {
	var first, second []int
	proptest.Check(t, func(rt *rapid.T) {
		first = append(first, rapid.IntRange(-1000, 1000).Draw(rt, "x"))
	})
	proptest.Check(t, func(rt *rapid.T) {
		second = append(second, rapid.IntRange(-1000, 1000).Draw(rt, "x"))
	})
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("unexpected sample counts: first=%d second=%d", len(first), len(second))
	}
	if f := flag.Lookup("rapid.seed"); f != nil && f.Value.String() == "0" {
		// Nightly randomized mode explicitly opts into non-deterministic seeds.
		return
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("expected deterministic sequence with fixed seed at index %d: %d != %d", i, first[i], second[i])
		}
	}
}

func TestCheckBoundedLimitsDefaultPRRuns(t *testing.T) {
	runs := 0
	proptest.CheckBounded(t, 7, func(rt *rapid.T) {
		_ = rapid.IntRange(0, 10).Draw(rt, "v")
		runs++
	})
	if f := flag.Lookup("rapid.checks"); f != nil && f.Value.String() == "100" && runs != 7 {
		t.Fatalf("CheckBounded(7) executed %d runs, want 7", runs)
	}
}
