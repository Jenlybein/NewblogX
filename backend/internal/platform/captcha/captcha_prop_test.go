package captcha

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/platform/safego"
	"myblogx/internal/testkit/proptest"
)

// TestCaptchaDefaultSourceUniqueAndTTLProperty verifies BUG-089:
//   - Default captcha source charset contains zero duplicate characters (fixing
//     the old duplicate H/I/J/K/L charset).
//   - currentTTL falls back to 10m for nil/zero/negative callbacks and passes
//     through any positive duration verbatim.
//   - BuildDriver succeeds across arbitrary valid string/math/digit configs.
func TestCaptchaDefaultSourceUniqueAndTTLProperty(t *testing.T) {
	// Verify the shipped default captcha source in config/site_default_settings.yaml has zero duplicate runes.
	yamlPath := filepath.Join("..", "..", "..", "config", "site_default_settings.yaml")
	rawYAML, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("read %s: %v", yamlPath, err)
	}
	re := regexp.MustCompile(`(?m)^\s*source:\s*"([^"]+)"`)
	match := re.FindSubmatch(rawYAML)
	if len(match) < 2 {
		t.Fatalf("captcha source not found in %s", yamlPath)
	}
	src := string(match[1])
	seen := make(map[rune]bool, len(src))
	for _, r := range src {
		if seen[r] {
			t.Fatalf("BUG-089: default captcha source %q contains duplicate rune %q", src, r)
		}
		seen[r] = true
	}

	proptest.Check(t, func(rt *rapid.T) {
		ttlSec := rapid.IntRange(-600, 3600).Draw(rt, "ttlSec")
		rawDur := time.Duration(ttlSec) * time.Second
		s := &RedisStore{ttl: func() time.Duration { return rawDur }}
		got := s.currentTTL()
		if ttlSec <= 0 {
			if got != 10*time.Minute {
				rt.Fatalf("non-positive ttl %v must fall back to 10m, got %v", rawDur, got)
			}
		} else if got != rawDur {
			rt.Fatalf("positive ttl %v got %v", rawDur, got)
		}

		drvName := rapid.SampledFrom([]string{DriverString, DriverMath, DriverDigit}).Draw(rt, "driver")
		w := rapid.IntRange(80, 400).Draw(rt, "width")
		h := rapid.IntRange(30, 120).Draw(rt, "height")
		l := rapid.IntRange(4, 8).Draw(rt, "length")
		drv, err := BuildDriver(conf.Captcha{
			Driver:        drvName,
			Width:         w,
			Height:        h,
			Length:        l,
			Source:        src,
			NoiseCount:    rapid.IntRange(0, 10).Draw(rt, "noise"),
			BgColor:       "#0A1432FF",
			ExpireSeconds: 300,
			MaxSkew:       0.5,
		})
		if err != nil || drv == nil {
			rt.Fatalf("BuildDriver(%s, %dx%d, len=%d) failed: %v", drvName, w, h, l, err)
		}
	})
}

// TestCaptchaGetDelSingleUseRaceProperty cross-checks captcha_getdel.tla under -race
// (BUG-089): when N goroutines concurrently invoke Verify(id, answer, true) on
// the same captcha ID (with arbitrary ASCII case variations), AT MOST ONE succeeds
// (exact single-use linearizability via atomic GetDel), and subsequent replays fail.
func TestCaptchaGetDelSingleUseRaceProperty(t *testing.T) {
	store, _ := newTestRedisStore(t, func() time.Duration { return 5 * time.Minute })

	var seq atomic.Uint64
	proptest.Check(t, func(rt *rapid.T) {
		id := fmt.Sprintf("cap-%d", seq.Add(1))
		answer := rapid.StringMatching(`[A-Z2-9]{4,6}`).Draw(rt, "answer")
		if err := store.Set(id, answer); err != nil {
			rt.Fatalf("Set(%q) failed: %v", id, err)
		}

		useLower := rapid.Bool().Draw(rt, "useLower")
		guess := answer
		if useLower {
			guess = strings.ToLower(answer)
		}
		wrongAttempt := rapid.Bool().Draw(rt, "wrongAttempt")
		if wrongAttempt {
			// A wrong Verify with clear=true must still burn the captcha (one-shot defense against brute force).
			if store.Verify(id, "WRONG!", true) {
				rt.Fatal("wrong answer must not verify")
			}
			if store.Verify(id, answer, true) {
				rt.Fatal("burned captcha remained valid after failed Verify(clear=true)")
			}
			return
		}

		workers := rapid.IntRange(2, 8).Draw(rt, "workers")
		var (
			wg   sync.WaitGroup
			wins atomic.Int64
		)
		start := make(chan struct{})
		for i := 0; i < workers; i++ {
			wg.Add(1)
			safego.Go(nil, func() {
				defer wg.Done()
				<-start
				if store.Verify(id, guess, true) {
					wins.Add(1)
				}
			})
		}
		close(start)
		wg.Wait()

		if got := wins.Load(); got != 1 {
			rt.Fatalf("captcha_getdel.tla violated: expected exact 1 winner among %d racers, got %d", workers, got)
		}
		if store.Verify(id, answer, true) {
			rt.Fatal("replay after successful Verify unexpectedly succeeded")
		}
	})
}
