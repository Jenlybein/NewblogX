package conf_test

import (
	"testing"

	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/testkit/proptest"
)

// TestSystemIsProductionProperty verifies BUG-085:
// System.IsProduction() returns true strictly for canonical "production" and
// legacy migration alias "prod" (so refresh cookies get Secure), and false for
// every other environment string (dev, test, staging, empty, padded, uppercase).
func TestSystemIsProductionProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		env := rapid.OneOf(
			rapid.Just("production"),
			rapid.Just("prod"),
			rapid.SampledFrom([]string{"", "dev", "development", "test", "staging", "local", "PROD", "Production", " prod ", "prod2"}),
			rapid.StringMatching(`[a-zA-Z0-9_-]{0,16}`),
		).Draw(rt, "env")

		want := env == conf.EnvProduction || env == conf.EnvProductionLegacy
		if got := (conf.System{Env: env}).IsProduction(); got != want {
			rt.Fatalf("System{Env: %q}.IsProduction() = %v, want %v", env, got, want)
		}
	})
}
