// Package proptest wires deterministic dual-tier defaults for pgregory.net/rapid
// (ADR-0040): fixed seed and bounded iteration count in PR runs, overridable via
// CLI flags (-rapid.seed / -rapid.checks) or environment variables
// (RAPID_SEED / RAPID_CHECKS / BLOGX_PROP_SEED / BLOGX_PROP_RUNS) for nightly runs.
package proptest

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"pgregory.net/rapid"
)

const (
	// DefaultSeed pins PR property tests to a deterministic PRNG sequence.
	DefaultSeed uint64 = 1
	// DefaultRuns bounds PR property tests to keep incremental CI under budget.
	DefaultRuns = 100
)

// Config holds the resolved rapid seed and check count overrides.
// ApplySeed / ApplyRuns are false when caller-supplied CLI flags or RAPID_*
// environment variables already own the setting.
type Config struct {
	Seed      uint64
	ApplySeed bool
	Runs      int
	ApplyRuns bool
}

// ResolveConfig computes effective rapid overrides with strict precedence:
// explicit CLI flag > RAPID_* env > BLOGX_PROP_* env > deterministic PR default.
func ResolveConfig(lookup func(string) (string, bool), cliSeedSet, cliRunsSet bool) (Config, error) {
	var cfg Config

	if !cliSeedSet {
		if _, ok := lookup("RAPID_SEED"); !ok {
			cfg.ApplySeed = true
			cfg.Seed = DefaultSeed
			if raw, has := lookup("BLOGX_PROP_SEED"); has {
				trimmed := strings.TrimSpace(raw)
				if trimmed != "" {
					if strings.EqualFold(trimmed, "random") {
						cfg.Seed = 0
					} else {
						v, err := strconv.ParseUint(trimmed, 10, 64)
						if err != nil {
							return Config{}, fmt.Errorf("invalid BLOGX_PROP_SEED %q: %w", raw, err)
						}
						cfg.Seed = v
					}
				}
			}
		}
	}

	if !cliRunsSet {
		if _, ok := lookup("RAPID_CHECKS"); !ok {
			cfg.ApplyRuns = true
			cfg.Runs = DefaultRuns
			if raw, has := lookup("BLOGX_PROP_RUNS"); has {
				trimmed := strings.TrimSpace(raw)
				if trimmed != "" {
					n, err := strconv.Atoi(trimmed)
					if err != nil || n < 1 {
						return Config{}, errors.New("invalid BLOGX_PROP_RUNS: must be a positive integer")
					}
					cfg.Runs = n
				}
			}
		}
	}

	return cfg, nil
}

var (
	configureOnce  sync.Once
	configureErr   error
	runsOverridden bool
	checkMu        sync.RWMutex
)

func ensureConfigured(tb testing.TB) {
	tb.Helper()
	configureOnce.Do(func() {
		var cliSeedSet, cliRunsSet bool
		if flag.Parsed() {
			flag.Visit(func(f *flag.Flag) {
				switch f.Name {
				case "rapid.seed":
					cliSeedSet = true
				case "rapid.checks":
					cliRunsSet = true
				}
			})
		}
		if cliRunsSet {
			runsOverridden = true
		} else if _, ok := os.LookupEnv("RAPID_CHECKS"); ok {
			runsOverridden = true
		} else if raw, ok := os.LookupEnv("BLOGX_PROP_RUNS"); ok && strings.TrimSpace(raw) != "" {
			runsOverridden = true
		}
		cfg, err := ResolveConfig(os.LookupEnv, cliSeedSet, cliRunsSet)
		if err != nil {
			configureErr = err
			return
		}
		if cfg.ApplySeed {
			if err := flag.Set("rapid.seed", strconv.FormatUint(cfg.Seed, 10)); err != nil {
				configureErr = fmt.Errorf("set rapid.seed: %w", err)
				return
			}
		}
		if cfg.ApplyRuns {
			if err := flag.Set("rapid.checks", strconv.Itoa(cfg.Runs)); err != nil {
				configureErr = fmt.Errorf("set rapid.checks: %w", err)
				return
			}
		}
	})
	if configureErr != nil {
		tb.Fatalf("proptest configuration failed: %v", configureErr)
	}
}

// Check runs rapid.Check after applying the deterministic dual-tier defaults
// exactly once per test binary (safe under t.Parallel and -race).
func Check(t testing.TB, prop func(*rapid.T)) {
	t.Helper()
	ensureConfigured(t)
	checkMu.RLock()
	defer checkMu.RUnlock()
	rapid.Check(t, prop)
}

// CheckBounded caps PR-mode rapid checks to prRuns when neither CLI flags nor
// RAPID_CHECKS / BLOGX_PROP_RUNS explicitly overrode the run budget (useful for
// real-MySQL integration property tests so CI shards stay fast while nightly runs
// still scale up automatically).
func CheckBounded(t testing.TB, prRuns int, prop func(*rapid.T)) {
	t.Helper()
	ensureConfigured(t)
	if runsOverridden || prRuns <= 0 {
		checkMu.RLock()
		defer checkMu.RUnlock()
		rapid.Check(t, prop)
		return
	}
	checkMu.Lock()
	defer checkMu.Unlock()
	prev := ""
	if f := flag.Lookup("rapid.checks"); f != nil {
		prev = f.Value.String()
	}
	if err := flag.Set("rapid.checks", strconv.Itoa(prRuns)); err != nil {
		t.Fatalf("proptest set bounded rapid.checks: %v", err)
	}
	defer func() {
		if prev != "" {
			_ = flag.Set("rapid.checks", prev)
		}
	}()
	rapid.Check(t, prop)
}

// MakeCheck returns a subtest runner backed by Check.
func MakeCheck(prop func(*rapid.T)) func(*testing.T) {
	return func(t *testing.T) {
		t.Helper()
		Check(t, prop)
	}
}
