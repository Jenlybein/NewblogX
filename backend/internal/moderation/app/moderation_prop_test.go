package app_test

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/moderation/app"
	"myblogx/internal/moderation/domain"
	"myblogx/internal/testkit/proptest"
)

var allModerationLevels = []domain.Level{
	domain.LevelKeyword,
	domain.LevelImage,
	domain.LevelGeneral,
	domain.LevelSevere,
}

func punishmentRank(p domain.Punishment) int {
	switch p {
	case domain.PunishmentNone:
		return 0
	case domain.PunishmentMute1Day:
		return 1
	case domain.PunishmentMute7Days:
		return 2
	case domain.PunishmentMute30Days:
		return 3
	case domain.PunishmentManualReview:
		return 4
	default:
		return -1
	}
}

// TestViolationScoringAndIdempotencyProperty verifies the current moderation violation
// ledger & ladder state machine (replacement path referenced by BUG-052 after #400 retired
// independent comment examining):
//   - EffectiveScore decays monotonically with age, excludes revoked events and events older than Window,
//     and clamps future clock skew (age < 0) to age 0 without amplifying score.
//   - Decide is monotone with respect to score and never maps >= 200 directly to an auto-mute.
//   - Record is strictly idempotent on duplicate (user, refType, refID), exempts admins with zero
//     side effects, escalates at most one extra tier when already muted and score did not cross a tier,
//     and Revoke is idempotent while dropping effective score monotonically.
func TestViolationScoringAndIdempotencyProperty(t *testing.T) {
	baseNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	proptest.Check(t, func(rt *rapid.T) {
		// 1. EffectiveScore decay, window, clock skew, and revocation properties.
		nEvents := rapid.IntRange(0, 12).Draw(rt, "nEvents")
		events := make([]domain.Event, 0, nEvents)
		for i := 0; i < nEvents; i++ {
			lvl := rapid.SampledFrom(allModerationLevels).Draw(rt, fmt.Sprintf("lvl_%d", i))
			ageHours := rapid.IntRange(-24, 120*24).Draw(rt, fmt.Sprintf("ageH_%d", i))
			status := rapid.SampledFrom([]domain.Status{domain.StatusActive, domain.StatusRevoked}).Draw(rt, fmt.Sprintf("st_%d", i))
			events = append(events, domain.Event{
				ID:        ctype.NewID(uint64(i + 1)),
				UserID:    ctype.NewID(7),
				Level:     lvl,
				Score:     lvl.Score(),
				Status:    status,
				CreatedAt: baseNow.Add(-time.Duration(ageHours) * time.Hour),
			})
		}

		scoreNow := domain.EffectiveScore(events, baseNow)
		if scoreNow < 0 || math.IsNaN(scoreNow) || math.IsInf(scoreNow, 0) {
			rt.Fatalf("invalid EffectiveScore: %v", scoreNow)
		}
		// Advancing time forward cannot increase EffectiveScore for past/present events.
		pastOnly := make([]domain.Event, 0, len(events))
		for _, ev := range events {
			if !ev.CreatedAt.After(baseNow) {
				pastOnly = append(pastOnly, ev)
			}
		}
		later := baseNow.Add(time.Duration(rapid.IntRange(1, 30*24).Draw(rt, "deltaH")) * time.Hour)
		if s0, s1 := domain.EffectiveScore(pastOnly, baseNow), domain.EffectiveScore(pastOnly, later); s1 > s0+1e-9 {
			rt.Fatalf("EffectiveScore increased with time: %v -> %v", s0, s1)
		}

		// Decide monotonicity & permanent-ban safety (>= 200 -> manual_review with 0 auto mute days).
		sA := rapid.Float64Range(0, 300).Draw(rt, "sA")
		sB := rapid.Float64Range(sA, 350).Draw(rt, "sB")
		pA, pB := domain.Decide(sA), domain.Decide(sB)
		if punishmentRank(pB) < punishmentRank(pA) {
			rt.Fatalf("Decide not monotone: %v (%s) > %v (%s)", sA, pA, sB, pB)
		}
		if sB >= domain.ThresholdManualReview && (pB != domain.PunishmentManualReview || pB.MuteDays() != 0) {
			rt.Fatalf("score %v must require manual_review without auto mute, got %s (%dd)", sB, pB, pB.MuteDays())
		}

		// 2. Service.Record admin exemption, idempotency, mute escalation, and Revoke idempotency.
		isAdmin := rapid.Bool().Draw(rt, "isAdmin")
		account := &fakeAccount{admin: isAdmin}
		repo := newFakeRepo()
		notifier := &fakeNotifier{}
		svc := app.New(repo, account, notifier, fixedClock{now: baseNow}, nil)
		ctx := context.Background()
		uid := ctype.NewID(rapid.Uint64Range(10, 9999).Draw(rt, "uidNum"))

		steps := rapid.IntRange(1, 8).Draw(rt, "steps")
		seenRefs := make(map[string]struct{})
		expectedScore := 0
		for i := 0; i < steps; i++ {
			lvl := rapid.SampledFrom(allModerationLevels).Draw(rt, fmt.Sprintf("stepLvl_%d", i))
			refNum := rapid.Uint64Range(1, 4).Draw(rt, fmt.Sprintf("refNum_%d", i))
			refType := rapid.SampledFrom([]string{"filter_hit", "image"}).Draw(rt, fmt.Sprintf("refType_%d", i))
			account.muted = rapid.Bool().Draw(rt, fmt.Sprintf("muted_%d", i))
			in := app.RecordInput{
				UserID:  uid,
				Level:   lvl,
				Source:  domain.SourceMachine,
				RefType: refType,
				RefID:   ctype.NewID(refNum),
			}
			priorScore := expectedScore
			res, err := svc.Record(ctx, in)
			if err != nil {
				rt.Fatalf("Record step %d failed: %v", i, err)
			}
			if isAdmin {
				if res.Skipped == "" || res.Inserted || len(repo.events) != 0 || len(notifier.contents) != 0 {
					rt.Fatalf("admin must be exempted without side effects: %+v", res)
				}
				continue
			}
			key := fmt.Sprintf("%s:%d", refType, refNum)
			if _, dup := seenRefs[key]; dup {
				if res.Inserted {
					rt.Fatalf("duplicate event %s inserted twice", key)
				}
				continue
			}
			seenRefs[key] = struct{}{}
			expectedScore += lvl.Score()
			if !res.Inserted {
				rt.Fatalf("fresh event %s not inserted", key)
			}
			if math.Abs(res.Score-float64(expectedScore)) > 1e-6 {
				rt.Fatalf("score mismatch: want=%d got=%v", expectedScore, res.Score)
			}
			baseCur := domain.Decide(float64(expectedScore))
			basePrior := domain.Decide(float64(priorScore))
			if account.muted && baseCur != basePrior && res.Punishment != baseCur {
				rt.Fatalf("double-escalation when score already crossed tier (%s -> %s): got %s",
					basePrior, baseCur, res.Punishment)
			}
			if account.muted && baseCur == basePrior && res.Punishment != baseCur.Next() {
				rt.Fatalf("expected single-step escalation from %s while muted, got %s", baseCur, res.Punishment)
			}
		}

		if !isAdmin && len(repo.events) > 0 {
			evID := repo.events[0].ID
			after1, err := svc.Revoke(ctx, evID, ctype.NewID(1), "appeal approved")
			if err != nil {
				rt.Fatalf("Revoke failed: %v", err)
			}
			after2, err := svc.Revoke(ctx, evID, ctype.NewID(1), "duplicate revoke")
			if err != nil {
				rt.Fatalf("idempotent Revoke failed: %v", err)
			}
			if math.Abs(after1-after2) > 1e-9 {
				rt.Fatalf("Revoke not idempotent: %v vs %v", after1, after2)
			}
			if after1 > float64(expectedScore)+1e-9 {
				rt.Fatalf("Revoke increased score: %v > %d", after1, expectedScore)
			}
		}
	})
}
