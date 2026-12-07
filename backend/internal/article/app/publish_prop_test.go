package app_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	siteconf "myblogx/conf/site"
	"myblogx/internal/apperr"
	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/moderation"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/article/domain/risk"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum/article_review_enum"
	"myblogx/internal/testkit/proptest"
)

// TestSubmitQuotaConsumeAndRefundProperty verifies BUG-021:
// across random sequences of drafts, normal submits, admin submits, and injected system failures:
// - Drafts and admin submits NEVER consume quota.
// - Normal submits succeed strictly while used < dailyMax and return CodeArticleSubmitQuotaExceeded once exhausted.
// - Transaction/system failures refund the consumed quota slot immediately so used stays exact.
func TestSubmitQuotaConsumeAndRefundProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		dailyMax := rapid.IntRange(1, 6).Draw(rt, "dailyMax")
		svc, repos, tx, quota := newQuotaService(t, dailyMax)
		repos.FakeUsers().Seed(app.AuthorView{ID: admin, Nickname: "管理员", Username: "admin"})
		ctx := context.Background()

		usedModel := 0
		steps := rapid.IntRange(3, 14).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			kind := rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("kind_%d", i)) // 0=draft, 1=submit, 2=submit+txFail, 3=adminSubmit
			cmd := app.CreateArticleCmd{
				ScoreEnabled:        true,
				AIComplianceEnabled: true,
				Actor:               authorViewer(),
				Policy:              domain.OpenWritePolicy(),
				Title:               fmt.Sprintf("稿_%d", i),
				Content:             "正文内容",
				TargetStatus:        domain.StatusExamining,
			}
			switch kind {
			case 0:
				cmd.TargetStatus = domain.StatusDraft
				if _, err := svc.Create(ctx, cmd); err != nil {
					rt.Fatalf("step %d draft failed: %v", i, err)
				}
			case 1:
				_, err := svc.Create(ctx, cmd)
				if usedModel >= dailyMax {
					if !apperr.IsCode(err, apperr.CodeArticleSubmitQuotaExceeded) {
						rt.Fatalf("step %d expected quota exceeded (used=%d max=%d), got %v", i, usedModel, dailyMax, err)
					}
				} else {
					if err != nil {
						rt.Fatalf("step %d submit failed (used=%d max=%d): %v", i, usedModel, dailyMax, err)
					}
					usedModel++
				}
			case 2:
				if usedModel < dailyMax {
					tx.FailNext(errors.New("db outage"))
				}
				_, err := svc.Create(ctx, cmd)
				if err == nil {
					rt.Fatalf("step %d expected failure", i)
				}
				// Neither quota exceeded nor system failure may leak quota.
			case 3:
				cmd.Actor = adminViewer()
				if _, err := svc.Create(ctx, cmd); err != nil {
					rt.Fatalf("step %d admin submit failed: %v", i, err)
				}
			}

			if got := quota.Used(author); got != usedModel {
				rt.Fatalf("step %d quota drift: want=%d got=%d (max=%d kind=%d)", i, usedModel, got, dailyMax, kind)
			}
		}
	})
}

// TestQualityGateBucketInvariantProperty cross-asserts INV-PURE-009 and BUG-023/BUG-027:
// synchronous quality gate satisfies the bucket rule:
//
//	Passed <=> (total >= PassScore + GrayBandWidth) && (for all dim d, d.Score >= PassScore)
//
// - Empty dimensions vacuously pass the per-dimension check (total-only fallback).
// - Scorer errors fail closed with CodeArticleScoreUnavailable and refund quota.
// - Below-line articles are demoted to Draft and never published.
func TestQualityGateBucketInvariantProperty(t *testing.T) {
	dimNames := []string{"clarity", "structure", "completeness", "readability", "persuasiveness", "language"}

	proptest.Check(t, func(rt *rapid.T) {
		passScore := rapid.IntRange(20, 80).Draw(rt, "passScore")
		grayBand := rapid.IntRange(0, 15).Draw(rt, "grayBand")
		total := rapid.IntRange(0, 100).Draw(rt, "total")
		hasDims := rapid.Bool().Draw(rt, "hasDims")
		scorerDown := rapid.IntRange(0, 6).Draw(rt, "scorerDown") == 0

		var dims []app.QualityDimension
		allDimsClear := true
		if hasDims {
			dims = make([]app.QualityDimension, len(dimNames))
			for i, name := range dimNames {
				sc := rapid.IntRange(0, 100).Draw(rt, "dim_"+name)
				dims[i] = app.QualityDimension{Name: name, Score: sc}
				if sc < passScore {
					allDimsClear = false
				}
			}
		}

		policy := app.QualityGatePolicy{
			Enabled:            true,
			PassScore:          passScore,
			GrayBandWidth:      grayBand,
			BandPoorMax:        30,
			BandUnqualifiedMax: 59,
			BandNormalMax:      80,
			BandGoodMax:        89,
		}
		fg := &fakeQualityGate{score: total, dimensions: dims}
		if scorerDown {
			fg.err = errors.New("llm unavailable")
		}
		svc, repos, quota := newGateService(t, fg)

		res, err := svc.Create(context.Background(), gateSubmitCmd(policy))
		if scorerDown {
			if !apperr.IsCode(err, apperr.CodeArticleScoreUnavailable) {
				rt.Fatalf("scorer failure expected CodeArticleScoreUnavailable, got %v", err)
			}
			if used := quota.Used(author); used != 0 {
				rt.Fatalf("scorer failure must refund quota, got used=%d", used)
			}
			return
		}

		publishLine := passScore + grayBand
		wantPass := total >= publishLine && allDimsClear
		if wantPass {
			if err != nil {
				rt.Fatalf("passing submit failed (total=%d line=%d allDims=%v): %v", total, publishLine, allDimsClear, err)
			}
			if res.Article.Status() != domain.StatusPublished {
				rt.Fatalf("expected StatusPublished (total=%d line=%d allDims=%v), got %s",
					total, publishLine, allDimsClear, res.Article.Status())
			}
			return
		}

		// INV-PURE-009: rejection returns QualityRejectionDetails with CodeArticleQualityRejected,
		// Gap = max(0, publishLine - total), and (Gap > 0 || len(WeakDimensions) >= 1),
		// while persisting the article safely as StatusDraft.
		var details *app.QualityRejectionDetails
		if !errors.As(err, &details) || !apperr.IsCode(err, apperr.CodeArticleQualityRejected) {
			rt.Fatalf("below-gate submit expected CodeArticleQualityRejected with details (total=%d line=%d allDims=%v), got %v",
				total, publishLine, allDimsClear, err)
		}
		wantGap := publishLine - total
		if wantGap < 0 {
			wantGap = 0
		}
		if details.Gap != wantGap || (details.Gap == 0 && len(details.WeakDimensions) == 0) {
			rt.Fatalf("INV-PURE-009 details violated: wantGap=%d got=%+v", wantGap, details)
		}
		ids := repos.FakeArticles().IDs()
		if len(ids) != 1 {
			rt.Fatalf("expected demoted draft persisted, got %d rows", len(ids))
		}
		stored, _ := repos.FakeArticles().Find(context.Background(), ids[0])
		if stored.Status() != domain.StatusDraft {
			rt.Fatalf("below-gate article leaked as %s", stored.Status())
		}
	})
}

// TestPublishJudgeUnifiedGateAndNoLeakProperty verifies BUG-027 (2026-11-27 incident #481):
// under the unified publishJudge, when quality gate is enabled, NO article with a missing score,
// scorer error, total < passScore + grayBand, weak dimension < passScore, or non-clean compliance
// verdict EVER transitions to VisibilityVisible.
func TestPublishJudgeUnifiedGateAndNoLeakProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		passScore := rapid.IntRange(30, 70).Draw(rt, "passScore")
		grayBand := rapid.IntRange(0, 10).Draw(rt, "grayBand")
		scoreMode := rapid.IntRange(0, 3).Draw(rt, "scoreMode") // 0=valid score, 1=scorer error, 2=missing row, 3=weak dim
		total := rapid.IntRange(0, 100).Draw(rt, "total")
		verdict := rapid.SampledFrom([]risk.Verdict{
			risk.VerdictClean, risk.VerdictSuspect, risk.VerdictViolation,
		}).Draw(rt, "verdict")

		env := newJudgeEnv(t, app.PublishPolicy{
			WritePolicy:         domain.OpenWritePolicy(),
			ScoreEnabled:        true,
			AIComplianceEnabled: true,
			AIFailureAction:     siteconf.AIFailureHold,
			QualityGate: app.QualityGatePolicy{
				Enabled:       true,
				Deferred:      true,
				PassScore:     passScore,
				GrayBandWidth: grayBand,
			},
		})
		ctx := context.Background()
		created, err := env.svc.Create(ctx, app.CreateArticleCmd{
			Actor:        authorViewer(),
			Title:        "统一判定测试",
			Content:      "正文内容",
			TargetStatus: domain.StatusExamining,
		})
		if err != nil {
			rt.Fatalf("Create failed: %v", err)
		}
		artID := created.Article.ID()

		riskLvl := 0
		if verdict == risk.VerdictSuspect {
			riskLvl = 1
		} else if verdict == risk.VerdictViolation {
			riskLvl = 2
		}
		env.compliance.results = []app.ComplianceResult{{Verdict: string(verdict), RiskLevel: riskLvl}}

		switch scoreMode {
		case 0:
			env.scores.byID[artID] = moderation.ScoreFacts{
				TotalScore:     total,
				DimensionsJSON: fmt.Sprintf(`[{"name":"clarity","score":%d},{"name":"structure","score":%d}]`, total, total),
			}
		case 1:
			env.ensurer.err = errors.New("scoring service timeout")
		case 2:
			// EnsureScore returns nil, but LatestScores has no row.
		case 3:
			// High total, one dimension strictly below passScore (bucket violation).
			highTotal := passScore + grayBand + 10
			if highTotal > 100 {
				highTotal = 100
			}
			env.scores.byID[artID] = moderation.ScoreFacts{
				TotalScore:     highTotal,
				DimensionsJSON: fmt.Sprintf(`[{"name":"clarity","score":%d},{"name":"completeness","score":%d}]`, highTotal, passScore-1),
			}
		}

		_, _ = env.svc.JudgePendingPublish(ctx, artID)

		stored, fErr := env.repos.FakeArticles().Find(ctx, artID)
		if fErr != nil {
			rt.Fatalf("Find failed: %v", fErr)
		}
		isPublic := stored.Status() == domain.StatusPublished && stored.Visibility() == domain.VisibilityVisible
		wantPublic := scoreMode == 0 && total >= passScore+grayBand && verdict == risk.VerdictClean
		if isPublic && !wantPublic {
			rt.Fatalf("SAFETY VIOLATION: article became publicly visible! mode=%d total=%d line=%d verdict=%s",
				scoreMode, total, passScore+grayBand, verdict)
		}
		if wantPublic && !isPublic {
			rt.Fatalf("clean passing article failed to become visible: status=%s vis=%s (total=%d line=%d)",
				stored.Status(), stored.Visibility(), total, passScore+grayBand)
		}
	})
}

// TestSubmitPipelineThreeGateMatrixProperty verifies BUG-028 (#506), BUG-029 (#513), and BUG-051 (#493):
// across Create and Update, Draft vs Submit, Block disposition (HitRelease / HitDraft / HitReject),
// and block-tier masked vs clean:
//   - HitReject + blockTierMasked ALWAYS returns CodeArticleRiskRejected with nil result, persists
//     StatusRejected, creates a SourceRiskCheck task, emits EventArticleRejected (never EventArticlePublished),
//     and blocks subsequent clean resubmits with CodeArticleInvalidState.
//   - HitDraft + blockTierMasked lands StatusDraft and emits EventArticleFilterDrafted on Submit
//     (never on plain Draft save).
//   - Watch-only / clean inputs never get rejected or demoted by block_action.
func TestSubmitPipelineThreeGateMatrixProperty(t *testing.T) {
	dispositions := []app.FilterDisposition{
		{Block: app.HitRelease, Watch: app.HitRelease},
		{Block: app.HitDraft, Watch: app.HitRelease},
		{Block: app.HitReject, Watch: app.HitRelease},
	}

	proptest.Check(t, func(rt *rapid.T) {
		isCreate := rapid.Bool().Draw(rt, "isCreate")
		isSubmit := rapid.Bool().Draw(rt, "isSubmit")
		disp := rapid.SampledFrom(dispositions).Draw(rt, "disp")
		blockAction := disp.Block
		blockHit := rapid.Bool().Draw(rt, "blockHit")

		filter := &fakeTextFilter{words: []string{"违禁词"}, maskedBlockTier: blockHit}
		repos := apptest.NewRepos()
		svc := app.New(
			apptest.NewTx(repos),
			apptest.NewClock(apptest.DefaultTime),
			apptest.NewIDGen(100),
			apptest.NewSubmitQuota(10),
			nil,
			nil,
		).
			WithContentFilter(fakeArticleTextFilter{inner: filter}).
			WithFilterDisposition(func() app.FilterDisposition {
				return app.FilterDisposition{Block: blockAction, Watch: app.HitRelease}
			}).
			WithPublishPolicy(app.PublishPolicyFunc(func() app.PublishPolicy {
				return app.PublishPolicy{
					WritePolicy:         domain.OpenWritePolicy(),
					ScoreEnabled:        true,
					AIComplianceEnabled: true,
				}
			}))
		ctx := context.Background()

		body := "正常正文"
		if blockHit {
			body = "包含违禁词的正文"
		}
		target := domain.StatusDraft
		if isSubmit {
			target = domain.StatusExamining
		}

		var artID domain.ArticleID
		var gotNil bool
		var gotStatus domain.Status
		var opErr error
		if isCreate {
			res, err := svc.Create(ctx, app.CreateArticleCmd{
				Actor:        authorViewer(),
				Title:        "标题",
				Content:      body,
				TargetStatus: target,
			})
			opErr = err
			gotNil = res == nil
			if res != nil {
				artID = res.Article.ID()
				gotStatus = res.Article.Status()
			} else if ids := repos.FakeArticles().IDs(); len(ids) > 0 {
				artID = ids[0]
			}
		} else {
			artID = ctype.NewID(55)
			seedArticle(t, repos, artID, author, domain.StatusDraft)
			res, err := svc.Update(ctx, app.UpdateArticleCmd{
				Actor:        authorViewer(),
				ArticleID:    artID,
				Content:      &body,
				TargetStatus: &target,
			})
			opErr = err
			gotNil = res == nil
			if res != nil {
				gotStatus = res.Article.Status()
			}
		}

		names := repos.FakeOutbox().Names()
		if blockHit && blockAction == app.HitReject {
			if !apperr.IsCode(opErr, apperr.CodeArticleRiskRejected) || !gotNil {
				rt.Fatalf("HitReject must return (nil, CodeArticleRiskRejected), got nil=%v err=%v", gotNil, opErr)
			}
			stored, fErr := repos.FakeArticles().Find(ctx, artID)
			if fErr != nil || stored.Status() != domain.StatusRejected {
				rt.Fatalf("HitReject must persist StatusRejected, got err=%v status=%v", fErr, stored)
			}
			for _, n := range names {
				if n == app.EventArticlePublished {
					rt.Fatalf("HitReject must never emit EventArticlePublished: %v", names)
				}
			}
			if len(names) != 1 || names[0] != app.EventArticleRejected {
				rt.Fatalf("HitReject expected [EventArticleRejected], got %v", names)
			}
			tasks, _ := repos.FakeReviews().ListPendingByArticle(ctx, artID)
			if len(tasks) != 1 || tasks[0].Source() != review.Source(article_review_enum.SourceRiskCheck) {
				rt.Fatalf("HitReject expected 1 SourceRiskCheck task, got %d", len(tasks))
			}
			// Clean resubmit must stay blocked.
			filter.maskedBlockTier = false
			clean := "已改干净"
			sub := domain.StatusExamining
			if _, rErr := svc.Update(ctx, app.UpdateArticleCmd{
				Actor: authorViewer(), ArticleID: artID, Content: &clean, TargetStatus: &sub,
			}); !apperr.IsCode(rErr, apperr.CodeArticleInvalidState) {
				rt.Fatalf("rejected article allowed resubmit! err=%v", rErr)
			}
			return
		}

		if opErr != nil {
			rt.Fatalf("unexpected error (create=%v submit=%v action=%s hit=%v): %v",
				isCreate, isSubmit, blockAction, blockHit, opErr)
		}
		if blockHit && blockAction == app.HitDraft {
			if gotStatus != domain.StatusDraft {
				rt.Fatalf("HitDraft expected StatusDraft, got %s", gotStatus)
			}
			hasDraftedEvt := false
			for _, n := range names {
				if n == app.EventArticleFilterDrafted {
					hasDraftedEvt = true
				}
			}
			if hasDraftedEvt != isSubmit {
				rt.Fatalf("EventArticleFilterDrafted presence=%v != isSubmit=%v (events=%v)", hasDraftedEvt, isSubmit, names)
			}
			return
		}
		// Clean or HitRelease: draft stays draft, submit publishes pending_review.
		if isSubmit && gotStatus != domain.StatusPublished {
			rt.Fatalf("expected StatusPublished on submit, got %s", gotStatus)
		}
		if !isSubmit && gotStatus != domain.StatusDraft {
			rt.Fatalf("expected StatusDraft on draft save, got %s", gotStatus)
		}
	})
}

// TestPublishJudgeDeferredRedeliveryProperty verifies BUG-030 (#521):
//   - Deferred StatusExamining articles WITHOUT any pending manual review task MUST be rejudged
//     on next-day redelivery and land according to the new compliance verdict.
//   - StatusExamining articles WITH a pending manual review task MUST be silently skipped with 0 calls.
func TestPublishJudgeDeferredRedeliveryProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		hasPendingTask := rapid.Bool().Draw(rt, "hasPendingTask")
		deferAction := rapid.SampledFrom([]string{siteconf.AIFailureHold}).Draw(rt, "deferAction")
		nextVerdict := rapid.SampledFrom([]risk.Verdict{
			risk.VerdictClean, risk.VerdictSuspect, risk.VerdictViolation,
		}).Draw(rt, "nextVerdict")
		advanceHours := rapid.IntRange(1, 48).Draw(rt, "advanceHours")

		env := newJudgeEnv(t, app.PublishPolicy{
			WritePolicy:         domain.OpenWritePolicy(),
			ScoreEnabled:        false,
			AIComplianceEnabled: true,
			AIFailureAction:     deferAction,
		})
		ctx := context.Background()

		if hasPendingTask {
			now := env.clock.Now()
			artID := ctype.NewID(777)
			env.repos.FakeArticles().Seed(domain.Restore(domain.RestoreParams{
				ID: artID, AuthorID: author, Title: "人工审核中", Content: "正文",
				Status: domain.StatusExamining, Visibility: domain.VisibilityVisible,
				CreatedAt: now, UpdatedAt: now,
			}))
			_ = env.repos.FakeReviews().Save(ctx, review.NewTask(review.NewTaskParams{
				ID: ctype.NewID(888), ArticleID: artID, AuthorID: author, ArticleTitle: "人工审核中",
				PublishStatus: domain.StatusExamining,
				Source:        review.Source(article_review_enum.SourceModelSuspect),
				Now:           now,
			}))
			out, err := env.svc.JudgePendingPublish(ctx, artID)
			if err != nil || out.RescheduleAt != nil || env.compliance.calls != 0 {
				rt.Fatalf("manual-task article was not skipped: calls=%d out=%+v err=%v", env.compliance.calls, out, err)
			}
			return
		}

		// First delivery fails AI -> enters deferred StatusExamining without pending task.
		env.compliance.errs = []error{errors.New("quota exceeded"), errors.New("quota exceeded")}
		deferred, firstOut, err := env.submitAndDeliver(t)
		if err != nil || deferred.Status() != domain.StatusExamining || firstOut.RescheduleAt == nil {
			rt.Fatalf("expected deferred examining with RescheduleAt, got status=%s out=%+v err=%v",
				deferred.Status(), firstOut, err)
		}

		env.clock.Advance(time.Duration(advanceHours) * time.Hour)
		env.compliance.calls = 0
		env.compliance.errs = nil
		lvl := 0
		wantStatus := domain.StatusPublished
		if nextVerdict == risk.VerdictSuspect {
			lvl = 1
			wantStatus = domain.StatusExamining
		} else if nextVerdict == risk.VerdictViolation {
			lvl = 2
			wantStatus = domain.StatusRejected
		}
		env.compliance.results = []app.ComplianceResult{{Verdict: string(nextVerdict), RiskLevel: lvl}}

		secondOut, err := env.svc.JudgePendingPublish(ctx, deferred.ID())
		if err != nil || secondOut.RescheduleAt != nil || env.compliance.calls != 1 {
			rt.Fatalf("deferred article was not rejudged on redelivery: calls=%d out=%+v err=%v",
				env.compliance.calls, secondOut, err)
		}
		stored, _ := env.repos.FakeArticles().Find(ctx, deferred.ID())
		if stored.Status() != wantStatus {
			rt.Fatalf("redelivery verdict=%s want status=%s got=%s", nextVerdict, wantStatus, stored.Status())
		}
	})
}

// TestUpdateOwnershipAndPublishGateBeforeFilterProperty verifies BUG-031 (#521):
// on Update, ownership checks AND EnsureCanPublish (for submits) execute strictly BEFORE
// content filtering so strangers and muted/banned authors never trigger content_filter_hit writes.
func TestUpdateOwnershipAndPublishGateBeforeFilterProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		isOwner := rapid.Bool().Draw(rt, "isOwner")
		isMuted := rapid.Bool().Draw(rt, "isMuted")
		isSubmit := rapid.Bool().Draw(rt, "isSubmit")
		muteDays := rapid.IntRange(1, 30).Draw(rt, "muteDays")

		filter := &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true}
		gate := &fakePublishGate{}
		if isMuted {
			gate.err = newMuteError(muteDays)
		}
		svc, repos := newFilteredService(t, filter)
		svc = svc.WithPublishGate(gate)

		artID := ctype.NewID(66)
		seedArticle(t, repos, artID, author, domain.StatusDraft)

		actor := strangerViewer()
		if isOwner {
			actor = authorViewer()
		}
		body := "代开发票_" + rapid.StringMatching(`[a-z0-9]{2,8}`).Draw(rt, "sfx")
		target := domain.StatusDraft
		if isSubmit {
			target = domain.StatusExamining
		}

		_, err := svc.Update(context.Background(), app.UpdateArticleCmd{
			Actor:        actor,
			Policy:       domain.OpenWritePolicy(),
			ArticleID:    artID,
			Content:      &body,
			TargetStatus: &target,
		})

		if !isOwner {
			if !errors.Is(err, domain.ErrArticleNotFound) {
				rt.Fatalf("stranger expected ErrArticleNotFound, got %v", err)
			}
			if len(filter.calls) != 0 {
				rt.Fatalf("stranger update called content filter %d times", len(filter.calls))
			}
			return
		}
		if isMuted && isSubmit {
			if !apperr.IsCode(err, apperr.CodeUserMuted) {
				rt.Fatalf("muted submit expected CodeUserMuted, got %v", err)
			}
			if len(filter.calls) != 0 {
				rt.Fatalf("muted submit called content filter %d times before publish gate!", len(filter.calls))
			}
			return
		}
		// Owner saving draft or unmuted owner submitting: filter executes.
		if len(filter.calls) == 0 {
			rt.Fatalf("expected filter to run when ownership & publish gate pass (muted=%v submit=%v)", isMuted, isSubmit)
		}
	})
}

// TestArticleTagLimitAppBoundaryProperty verifies BUG-034 (#485) at the app.Service boundary:
// both Create and Update deduplicate and drop zero tag IDs before enforcing the configured limit,
// falling back to domain.MaxArticleTags when configured limit is out of range.
func TestArticleTagLimitAppBoundaryProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		isCreate := rapid.Bool().Draw(rt, "isCreate")
		cfgLimit := rapid.SampledFrom([]int{-1, 0, 2, 3, 5, 8, 99}).Draw(rt, "cfgLimit")
		eff := domain.NormalizeTagLimit(cfgLimit)

		svc, repos, _ := newService(t)
		pool := seedUsableTags(t, repos, 10)
		idxs := rapid.SliceOfN(rapid.IntRange(-1, len(pool)-1), 0, 14).Draw(rt, "idxs")
		raw := make([]domain.TagID, len(idxs))
		seen := make(map[domain.TagID]struct{})
		for i, idx := range idxs {
			if idx < 0 {
				raw[i] = ctype.ID("")
				continue
			}
			raw[i] = pool[idx]
			seen[pool[idx]] = struct{}{}
		}
		wantUnique := len(seen)
		ctx := context.Background()

		var gotTags []domain.TagID
		var err error
		if isCreate {
			res, cErr := svc.Create(ctx, app.CreateArticleCmd{
				Actor:        authorViewer(),
				Policy:       domain.OpenWritePolicy(),
				Title:        "标签上限属性测试",
				Content:      "正文",
				TagIDs:       raw,
				TagLimit:     cfgLimit,
				TargetStatus: domain.StatusDraft,
			})
			err = cErr
			if res != nil {
				gotTags = res.Article.Tags()
			}
		} else {
			artID := ctype.NewID(88)
			seedArticle(t, repos, artID, author, domain.StatusDraft)
			res, uErr := svc.Update(ctx, app.UpdateArticleCmd{
				Actor:     authorViewer(),
				Policy:    domain.OpenWritePolicy(),
				ArticleID: artID,
				TagIDs:    &raw,
				TagLimit:  cfgLimit,
			})
			err = uErr
			if res != nil {
				gotTags = res.Article.Tags()
			}
		}

		if wantUnique > eff {
			if !apperr.IsCode(err, apperr.CodeArticleTagLimitExceeded) {
				rt.Fatalf("expected CodeArticleTagLimitExceeded (unique=%d > eff=%d cfg=%d), got %v",
					wantUnique, eff, cfgLimit, err)
			}
			return
		}
		if err != nil {
			rt.Fatalf("unexpected error (unique=%d <= eff=%d cfg=%d): %v", wantUnique, eff, cfgLimit, err)
		}
		if len(gotTags) != wantUnique {
			rt.Fatalf("stored tag count want=%d got=%d", wantUnique, len(gotTags))
		}
	})
}
