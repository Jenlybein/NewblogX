package ai

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/llm"
	"myblogx/internal/platform/safego"
	"myblogx/internal/testkit/proptest"
)

type atomicQuotaLease struct {
	mu       sync.Mutex
	released bool
	onRel    func()
}

func (l *atomicQuotaLease) Release(_ context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return nil
	}
	l.released = true
	l.onRel()
	return nil
}

type statefulQuotaGate struct {
	mu   sync.Mutex
	used map[string]int
}

func newStatefulQuotaGate() *statefulQuotaGate {
	return &statefulQuotaGate{used: make(map[string]int)}
}

func (g *statefulQuotaGate) Reserve(_ context.Context, scene string, userID ctype.ID, limit int) (QuotaLease, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := scene + ":" + userID.String()
	if g.used[key] >= limit {
		return nil, false, nil
	}
	g.used[key]++
	return &atomicQuotaLease{
		onRel: func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.used[key] > 0 {
				g.used[key]--
			}
		},
	}, true, nil
}

func (g *statefulQuotaGate) count(scene string, userID ctype.ID) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.used[scene+":"+userID.String()]
}

// TestDailyQuotaStateMachineAndConservationProperty cross-checks ai_daily_quota.tla
// under -race (BUG-062):
//   - Used quota never exceeds configured per-scene daily limit and never goes negative.
//   - Admin, anonymous (zero UserID), BillingPrecharged, BillingUnmetered, and
//     unlimited (limit==0) calls never consume quota.
//   - Concurrent Reserve + Release (idempotent double-release safe) conserves exact
//     count: used == accepted - released.
//   - SceneAgentDOM normalizes negative DOMDailyUserLimit to default 5 while keeping 0 unlimited.
func TestDailyQuotaStateMachineAndConservationProperty(t *testing.T) {
	allScenes := []string{
		SceneScoring, SceneMetainfo, SceneOverwrite, SceneDiagnose,
		SceneSearchRewrite, SceneSearchAnswer, SceneModeration,
		SceneAgentChat, SceneArticleCompanion, SceneAgentDOM,
	}

	proptest.Check(t, func(rt *rapid.T) {
		gate := newStatefulQuotaGate()
		SetQuotaGate(gate)
		defer SetQuotaGate(nil)

		limit := rapid.IntRange(0, 6).Draw(rt, "limit")
		domRaw := rapid.IntRange(-5, 10).Draw(rt, "domRaw")
		cfg := conf.AI{
			DailyLimits: limitsAll(limit),
			Agent:       conf.AIAgentConfig{DOMDailyUserLimit: domRaw},
		}

		// Verify SceneAgentDOM normalization invariant.
		gotDom := SceneDailyLimit(cfg, SceneAgentDOM)
		if domRaw == 0 && gotDom != 0 {
			rt.Fatalf("DOMDailyUserLimit=0 must remain unlimited (0), got %d", gotDom)
		}
		if domRaw < 0 && gotDom != 5 {
			rt.Fatalf("negative DOMDailyUserLimit=%d must fall back to 5, got %d", domRaw, gotDom)
		}

		scene := rapid.SampledFrom(allScenes).Draw(rt, "scene")
		effLimit := SceneDailyLimit(cfg, scene)
		uid := ctype.NewID(rapid.Uint64Range(1, 50).Draw(rt, "uid"))

		// Exempt calls must never touch quota.
		for _, exempt := range []CallMeta{
			{Scene: scene, UserID: uid, IsAdmin: true},
			{Scene: scene},
			{Scene: scene, UserID: uid, Billing: BillingPrecharged},
			{Scene: scene, UserID: uid, Billing: BillingUnmetered},
		} {
			lease, err := chargeCall(WithCallMeta(context.Background(), exempt), cfg)
			if err != nil || lease != nil {
				rt.Fatalf("exempt meta %+v consumed quota: lease=%v err=%v", exempt, lease, err)
			}
		}
		bucket := quotaBucketScene(scene)
		if scene == SceneArticleCompanion && bucket != SceneAgentChat {
			rt.Fatalf("INV-QUOTA-004: article_companion must share agent_chat bucket, got %q", bucket)
		}
		if gate.count(bucket, uid) != 0 {
			rt.Fatalf("exempt calls incremented usage to %d", gate.count(bucket, uid))
		}

		// Concurrent burst of billable calls with partial rollbacks (double-release tested).
		workers := rapid.IntRange(2, 10).Draw(rt, "workers")
		releaseFlags := make([]bool, workers)
		for i := range releaseFlags {
			releaseFlags[i] = rapid.Bool().Draw(rt, fmt.Sprintf("rel_%d", i))
		}

		var (
			wg       sync.WaitGroup
			mu       sync.Mutex
			accepted int
			released int
		)
		for i := 0; i < workers; i++ {
			shouldRelease := releaseFlags[i]
			wg.Add(1)
			safego.Go(nil, func() {
				defer wg.Done()
				lease, err := chargeCall(WithCallMeta(context.Background(), CallMeta{
					Scene:  scene,
					UserID: uid,
				}), cfg)
				if effLimit == 0 {
					if err != nil || lease != nil {
						t.Errorf("unlimited scene %q failed or leased: lease=%v err=%v", scene, lease, err)
					}
					return
				}
				if err != nil {
					if !apperr.IsCode(err, apperr.CodeAIDailyLimitExceeded) {
						t.Errorf("expected CodeAIDailyLimitExceeded, got %v", err)
					}
					return
				}
				mu.Lock()
				accepted++
				mu.Unlock()
				if shouldRelease && lease != nil {
					_ = lease.Release(context.Background())
					_ = lease.Release(context.Background()) // idempotent double release
					mu.Lock()
					released++
					mu.Unlock()
				}
			})
		}
		wg.Wait()

		finalUsed := gate.count(bucket, uid)
		if effLimit == 0 {
			if finalUsed != 0 {
				rt.Fatalf("unlimited scene left used=%d", finalUsed)
			}
			return
		}
		if finalUsed < 0 || finalUsed > effLimit {
			rt.Fatalf("quota bound violated: used=%d limit=%d", finalUsed, effLimit)
		}
		if finalUsed != accepted-released {
			rt.Fatalf("quota conservation violated: used=%d accepted=%d released=%d", finalUsed, accepted, released)
		}
	})
}

// TestResolveRouteThreeTierProperty verifies BUG-066 (model routing & fallback):
//   - Bound scene routes pick their profile's primary/fallback providers and
//     inherit profile Temperature and Effort on both primary and fallback.
//   - Unbound scenes fall back to the "default" profile.
//   - When default explicitly binds a missing/stale provider_id, HasDefaultProvider
//     is false and ResolveRoute fails closed instead of silently switching to an unrelated Active.
func TestResolveRouteThreeTierProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		pDef := testProvider("p-def", llm.VendorOpenAI, "gpt-4.1", "https://def.example/v1")
		pCustom := testProvider("p-cus", llm.VendorDeepSeek, "deepseek-chat", "https://cus.example/v1")
		pFall := testProvider("p-fb", llm.VendorQwen, "qwen-plus", "https://fb.example/v1")

		scene := rapid.SampledFrom([]string{
			SceneScoring, SceneOverwrite, SceneDiagnose, SceneAgentChat, SceneArticleCompanion,
		}).Draw(rt, "scene")
		bindScene := rapid.Bool().Draw(rt, "bindScene")
		hasFallback := rapid.Bool().Draw(rt, "hasFallback")
		staleDefault := rapid.Bool().Draw(rt, "staleDefault")
		temp := rapid.Float64Range(0.0, 1.5).Draw(rt, "temp")
		effort := rapid.SampledFrom([]string{conf.AIEffortOff, conf.AIEffortLow, conf.AIEffortMedium, conf.AIEffortHigh}).Draw(rt, "effort")

		defProvID := "p-def"
		if staleDefault {
			defProvID = "p-missing"
		}
		customProfile := conf.AIProfile{
			ProviderID:  "p-cus",
			Temperature: temp,
			Effort:      effort,
		}
		if hasFallback {
			customProfile.FallbackProviderID = "p-fb"
		}
		routes := map[string]string{}
		if bindScene {
			routes[scene] = "custom"
		}

		cfg := conf.AI{
			Enable:      true,
			Temperature: 0.7,
			TimeoutSec:  30,
			Active:      pDef,
			Providers: map[string]*conf.AIProvider{
				"p-def": pDef,
				"p-cus": pCustom,
				"p-fb":  pFall,
			},
			Profiles: map[string]conf.AIProfile{
				conf.AIProfileDefaultKey: {ProviderID: defProvID, Temperature: 0.7},
				"custom":                 customProfile,
			},
			SceneRoutes: routes,
		}

		if HasDefaultProvider(cfg) == staleDefault {
			rt.Fatalf("HasDefaultProvider=%v want=%v (staleDefault=%v)", HasDefaultProvider(cfg), !staleDefault, staleDefault)
		}

		route, err := ResolveRoute(cfg, scene)
		if bindScene {
			if err != nil {
				rt.Fatalf("bound scene %q failed: %v", scene, err)
			}
			if route.Profile != "custom" || route.Primary.Model != "deepseek-chat" {
				rt.Fatalf("bound scene picked wrong primary: %+v", route)
			}
			wantTemp := cfg.Temperature
			if temp > 0 {
				wantTemp = temp
			}
			if route.Primary.Temperature != wantTemp || route.Primary.Effort != effort {
				rt.Fatalf("primary did not inherit profile params: got temp=%v effort=%q want %v/%q",
					route.Primary.Temperature, route.Primary.Effort, wantTemp, effort)
			}
			if hasFallback {
				if route.Fallback == nil || route.Fallback.Model != "qwen-plus" ||
					route.Fallback.Temperature != wantTemp || route.Fallback.Effort != effort {
					rt.Fatalf("fallback did not inherit profile params: %+v", route.Fallback)
				}
			} else if route.Fallback != nil {
				rt.Fatalf("unexpected fallback: %+v", route.Fallback)
			}
			return
		}

		if staleDefault {
			if err == nil {
				rt.Fatalf("stale explicit default provider_id must fail closed, got %+v", route)
			}
			return
		}
		if err != nil || route.Profile != conf.AIProfileDefaultKey || route.Primary.Model != "gpt-4.1" {
			rt.Fatalf("unbound scene should resolve to default: route=%+v err=%v", route, err)
		}
	})
}
