package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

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
)

// INV-PUB-004 回归：系统直接拒（risk_check / compliance 复盘任务待处理）是终局，
// 作者不得通过显式 TargetStatus=StatusDraft 或非提交编辑触发 HitDraft 来撤销复盘任务并绕道重投。
func TestSystemRejectedCannotEscapeViaExplicitDraftOrHitDraft(t *testing.T) {
	t.Parallel()

	sources := []article_review_enum.Source{
		article_review_enum.SourceRiskCheck,
		article_review_enum.SourceCompliance,
	}

	for _, src := range sources {
		t.Run("explicit_draft/"+string(src), func(t *testing.T) {
			svc, repos := newModerationService(t, nil)
			ctx := context.Background()
			id := ctype.NewID(301)
			a := apptest.NewArticle().ID(id).Author(author).
				Status(domain.StatusRejected).Visibility(domain.VisibilityVisible).Build()
			repos.FakeArticles().Seed(a)
			repos.FakeReviews().Seed(apptest.NewTaskWithSourceForTest(
				302, id, author, review.StatusPending, review.Source(src)))

			draft := domain.StatusDraft
			_, err := svc.Update(ctx, app.UpdateArticleCmd{
				ScoreEnabled:        true,
				AIComplianceEnabled: true,
				Actor:               authorViewer(),
				Policy:              domain.OpenWritePolicy(),
				ArticleID:           id,
				TargetStatus:        &draft,
			})
			if !apperr.IsCode(err, apperr.CodeArticleInvalidState) {
				t.Fatalf("显式退草稿应被拒并返回 article.invalid_state，实际 %v", err)
			}

			stored, err := repos.FakeArticles().Find(ctx, id)
			if err != nil {
				t.Fatalf("读文章失败: %v", err)
			}
			if stored.Status() != domain.StatusRejected {
				t.Fatalf("文章应保持 StatusRejected，实际 %s", stored.Status())
			}
			tasks, err := repos.FakeReviews().ListPendingByArticle(ctx, id)
			if err != nil {
				t.Fatalf("读待处理任务失败: %v", err)
			}
			if len(tasks) != 1 || tasks[0].Source() != review.Source(src) {
				t.Fatalf("待处理复盘任务 %s 不得被撤销，实际 %d 条", src, len(tasks))
			}
		})

		t.Run("hit_draft_edit/"+string(src), func(t *testing.T) {
			filter := &fakeTextFilter{words: []string{"加微信"}, maskedBlockTier: true}
			repos := apptest.NewRepos()
			svc := app.New(
				apptest.NewTx(repos),
				apptest.NewClock(apptest.DefaultTime),
				apptest.NewIDGen(1),
				nil, nil, nil,
			).
				WithContentFilter(fakeArticleTextFilter{inner: filter}).
				WithFilterDisposition(func() app.FilterDisposition {
					return app.FilterDisposition{Block: app.HitDraft, Watch: app.HitRelease}
				})

			ctx := context.Background()
			id := ctype.NewID(303)
			a := apptest.NewArticle().ID(id).Author(author).
				Status(domain.StatusRejected).Visibility(domain.VisibilityVisible).Build()
			repos.FakeArticles().Seed(a)
			repos.FakeReviews().Seed(apptest.NewTaskWithSourceForTest(
				304, id, author, review.StatusPending, review.Source(src)))

			edited := "欢迎加微信交流"
			_, err := svc.Update(ctx, app.UpdateArticleCmd{
				ScoreEnabled:        true,
				AIComplianceEnabled: true,
				Actor:               authorViewer(),
				Policy:              domain.OpenWritePolicy(),
				ArticleID:           id,
				Content:             &edited,
			})
			if !apperr.IsCode(err, apperr.CodeArticleInvalidState) {
				t.Fatalf("HitDraft 非提交编辑应被拒并返回 article.invalid_state，实际 %v", err)
			}

			stored, err := repos.FakeArticles().Find(ctx, id)
			if err != nil {
				t.Fatalf("读文章失败: %v", err)
			}
			if stored.Status() != domain.StatusRejected {
				t.Fatalf("文章应保持 StatusRejected，实际 %s", stored.Status())
			}
			tasks, err := repos.FakeReviews().ListPendingByArticle(ctx, id)
			if err != nil {
				t.Fatalf("读待处理任务失败: %v", err)
			}
			if len(tasks) != 1 || tasks[0].Source() != review.Source(src) {
				t.Fatalf("待处理复盘任务 %s 不得被撤销，实际 %d 条", src, len(tasks))
			}
		})
	}

	t.Run("human_rejected_can_still_back_to_draft", func(t *testing.T) {
		svc, repos := newModerationService(t, nil)
		ctx := context.Background()
		id := ctype.NewID(305)
		a := apptest.NewArticle().ID(id).Author(author).
			Status(domain.StatusRejected).Visibility(domain.VisibilityVisible).Build()
		repos.FakeArticles().Seed(a)

		draft := domain.StatusDraft
		res, err := svc.Update(ctx, app.UpdateArticleCmd{
			ScoreEnabled:        true,
			AIComplianceEnabled: true,
			Actor:               authorViewer(),
			Policy:              domain.OpenWritePolicy(),
			ArticleID:           id,
			TargetStatus:        &draft,
		})
		if err != nil {
			t.Fatalf("人工驳回的文章仍应允许退回草稿，实际 %v", err)
		}
		if res.Article.Status() != domain.StatusDraft {
			t.Fatalf("期望 StatusDraft，实际 %s", res.Article.Status())
		}
	})
}

type hookComplianceChecker struct {
	fn func(ctx context.Context, articleID domain.ArticleID, authorID domain.UserID) (app.ComplianceResult, error)
}

func (h hookComplianceChecker) CheckCompliance(ctx context.Context, articleID domain.ArticleID, authorID domain.UserID) (app.ComplianceResult, error) {
	return h.fn(ctx, articleID, authorID)
}

// INV-PUB-005 回归：异步合规判定在外部 AI 调用期间，若作者已编辑并重投 v2，
// v1 的陈旧结论（clean / suspect / violation / quota / draft）绝不得放行或误改未审的 v2。
func TestPublishJudge_StaleVerdictDoesNotMutateEditedRevision(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		failureAction  string
		v1Result       app.ComplianceResult
		v1Err          error
		advanceClock   time.Duration
		wantRecNil     bool
	}{
		{
			name:       "stale_clean_same_ms_does_not_promote_v2",
			v1Result:   app.ComplianceResult{Verdict: string(risk.VerdictClean), RiskLevel: 0},
			wantRecNil: true,
		},
		{
			name:         "stale_clean_later_ts_does_not_promote_v2",
			v1Result:     app.ComplianceResult{Verdict: string(risk.VerdictClean), RiskLevel: 0},
			advanceClock: 2 * time.Second,
			wantRecNil:   true,
		},
		{
			name:       "stale_suspect_does_not_escalate_v2",
			v1Result:   app.ComplianceResult{Verdict: string(risk.VerdictSuspect), RiskLevel: 1},
			wantRecNil: true,
		},
		{
			name:       "stale_violation_does_not_reject_v2",
			v1Result:   app.ComplianceResult{Verdict: string(risk.VerdictViolation), RiskLevel: 2},
			wantRecNil: true,
		},
		{
			name:       "stale_quota_does_not_defer_or_notify_v2",
			v1Err:      apperr.New(apperr.CodeAIDailyLimitExceeded),
			wantRecNil: true,
		},
		{
			name:          "stale_failure_draft_does_not_demote_v2",
			failureAction: siteconf.AIFailureDraft,
			v1Err:         errors.New("upstream 503"),
			wantRecNil:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action := tc.failureAction
			if action == "" {
				action = siteconf.AIFailureManual
			}
			env := newJudgeEnv(t, app.PublishPolicy{
				WritePolicy:         domain.OpenWritePolicy(),
				ScoreEnabled:        false,
				AIComplianceEnabled: true,
				AIFailureAction:     action,
			})
			ctx := context.Background()
			created, err := env.svc.Create(ctx, app.CreateArticleCmd{
				Actor:        authorViewer(),
				Title:        "干净版本 v1",
				Content:      "正常合规的正文 v1",
				TargetStatus: domain.StatusExamining,
			})
			if err != nil {
				t.Fatalf("Create v1 失败: %v", err)
			}
			id := created.Article.ID()

			editedOnce := false
			env.svc.WithComplianceChecker(hookComplianceChecker{
				fn: func(cbCtx context.Context, articleID domain.ArticleID, _ domain.UserID) (app.ComplianceResult, error) {
					if !editedOnce {
						editedOnce = true
						if tc.advanceClock > 0 {
							env.clock.Advance(tc.advanceClock)
						}
						v2Content := "恶意篡改后的正文 v2"
						if _, uErr := env.svc.Update(cbCtx, app.UpdateArticleCmd{
							Actor:     authorViewer(),
							ArticleID: articleID,
							Content:   &v2Content,
						}); uErr != nil {
							t.Fatalf("并发 Update v2 失败: %v", uErr)
						}
					}
					return tc.v1Result, tc.v1Err
				},
			})

			outcome, err := env.svc.JudgePendingPublish(ctx, id)
			if err != nil {
				t.Fatalf("v1 陈旧判定应安静跳过，实际报错: %v", err)
			}
			if outcome.RescheduleAt != nil {
				t.Fatalf("v1 陈旧判定不应返回重调度时间: %+v", outcome)
			}

			stored, err := env.repos.FakeArticles().Find(ctx, id)
			if err != nil {
				t.Fatalf("回查文章失败: %v", err)
			}
			if stored.Status() != domain.StatusPublished || stored.Visibility() != domain.VisibilityPendingReview {
				t.Fatalf("v2 必须保持 Published + pending_review 等待自身重判，实际 %s / %s",
					stored.Status(), stored.Visibility())
			}
			if stored.IsPubliclyVisible() {
				t.Fatal("未经过审的 v2 绝不得对读者公开可见")
			}
			tasks, _ := env.repos.FakeReviews().ListPendingByArticle(ctx, id)
			if len(tasks) != 0 {
				t.Fatalf("v1 陈旧判定不应给 v2 建审核任务，实际 %d 条", len(tasks))
			}
			if len(env.notifier.notices) != 0 {
				t.Fatalf("v1 陈旧判定不应发送陈旧作者通知，实际 %d 条", len(env.notifier.notices))
			}
			if tc.wantRecNil {
				rec, _ := env.svc.ComplianceOf(ctx, id)
				if rec != nil {
					t.Fatalf("v1 陈旧合规结论不应污染 risk 表，实际 %+v", rec)
				}
			}
		})
	}
}

// INV-PUB-008 边界记录：连续两日额度用尽（或 AIFailureHold）时，次日 deferForCompliance 因文章已在
// StatusExamining 而跳过 BackToReview、不刷新 updated_at；因此次日 05:10 的 24h 兜底扫描会将其转人工。
func TestDeferredCompliance_ConsecutiveDayDeferralLeavesUpdatedAtStaleBoundary(t *testing.T) {
	t.Parallel()

	env := newJudgeEnv(t, app.PublishPolicy{
		WritePolicy:         domain.OpenWritePolicy(),
		ScoreEnabled:        false,
		AIComplianceEnabled: true,
		AIFailureAction:     siteconf.AIFailureManual,
	})
	env.compliance.errs = []error{apperr.New(apperr.CodeAIDailyLimitExceeded)}

	// Day 1：首次延迟重审，updated_at 停在 Day 1。
	deferred, outcome1, err := env.submitAndDeliver(t)
	if err != nil || outcome1.RescheduleAt == nil {
		t.Fatalf("Day 1 应进入延迟重审: outcome=%+v err=%v", outcome1, err)
	}
	day1UpdatedAt := deferred.UpdatedAt()

	// Day 2（+24h）：再次额度耗尽，仍返回 RescheduleAt（健康重调度），但 updated_at 未刷新。
	env.clock.Advance(24 * time.Hour)
	env.compliance.calls = 0
	env.compliance.errs = []error{apperr.New(apperr.CodeAIDailyLimitExceeded)}
	outcome2, err := env.svc.JudgePendingPublish(context.Background(), deferred.ID())
	if err != nil || outcome2.RescheduleAt == nil {
		t.Fatalf("Day 2 连续耗尽仍应返回次日重调度: outcome=%+v err=%v", outcome2, err)
	}
	afterDay2, _ := env.repos.FakeArticles().Find(context.Background(), deferred.ID())
	if !afterDay2.UpdatedAt().Equal(day1UpdatedAt) {
		t.Fatalf("边界记录：updated_at 已被刷新为 %v（若已修复，请同步更新 INV-PUB-008）", afterDay2.UpdatedAt())
	}

	// Day 2 05:10（距 Day 1 已满 25h > 24h）：兜底扫描会提前转人工。
	env.clock.Advance(1 * time.Hour)
	escalated, err := env.svc.SweepDeferredCompliance(context.Background(), env.clock.Now(), 24*time.Hour, 100)
	if err != nil {
		t.Fatalf("SweepDeferredCompliance 失败: %v", err)
	}
	if escalated != 1 {
		t.Fatalf("边界记录：期望兜底扫描转人工 1 篇（INV-PUB-008），实际 %d", escalated)
	}
	tasks, _ := env.repos.FakeReviews().ListPendingByArticle(context.Background(), deferred.ID())
	if len(tasks) != 1 || tasks[0].Source() != review.Source(article_review_enum.SourceQuotaDeferred) {
		t.Fatalf("期望 1 条 quota_deferred 任务，实际 %d 条", len(tasks))
	}
}

// INV-PUB-009 回归：ModerationScorePort 透传 content_hash，
// 作者把低分退稿重写为高质量草稿 v2 后重投，scanSubmitRisk 忽略 v1 的陈旧低分并放行进入 pending_review；
// 若作者原封不动提交 v1，则匹配的陈旧低分仍被同步拒绝。
func TestScanSubmitRisk_FreshnessByContentHash(t *testing.T) {
	t.Parallel()

	t.Run("rewritten_draft_ignores_stale_low_score", func(t *testing.T) {
		t.Parallel()
		articleID := ctype.NewID(309)
		scores := newFakeScores().Seed(articleID, moderation.ScoreFacts{
			TotalScore:    35,
			ContentLength: 800,
			ContentHash:   moderation.ContentHash("旧低质正文"),
		})
		svc, repos := newModerationService(t, scores)
		ctx := context.Background()
		a := apptest.NewArticle().
			ID(articleID).Author(author).
			Status(domain.StatusDraft).
			Title("旧草稿 v1").Content("旧低质正文").
			Build()
		repos.FakeArticles().Seed(a)

		rewrittenTitle := "重写后的高质量技术长文 v2"
		rewrittenBody := "完整、清晰、结构严谨的重写正文 v2"
		submit := domain.StatusExamining
		res, err := svc.Update(ctx, app.UpdateArticleCmd{
			ScoreEnabled:        true,
			AIComplianceEnabled: true,
			Actor:               authorViewer(),
			Policy:              domain.OpenWritePolicy(),
			ArticleID:           articleID,
			Title:               &rewrittenTitle,
			Content:             &rewrittenBody,
			TargetStatus:        &submit,
		})
		if err != nil {
			t.Fatalf("重写后的 v2 不应被 v1 的陈旧低分拒稿: %v", err)
		}
		if res.Article.Status() != domain.StatusPublished || res.Article.Visibility() != domain.VisibilityPendingReview {
			t.Fatalf("v2 应进入 Published + pending_review 等待新鲜重评，实际 %s / %s",
				res.Article.Status(), res.Article.Visibility())
		}
	})

	t.Run("unchanged_low_score_still_rejected", func(t *testing.T) {
		t.Parallel()
		articleID := ctype.NewID(310)
		scores := newFakeScores().Seed(articleID, moderation.ScoreFacts{
			TotalScore:    35,
			ContentLength: 800,
			ContentHash:   moderation.ContentHash("旧低质正文"),
		})
		svc, repos := newModerationService(t, scores)
		ctx := context.Background()
		a := apptest.NewArticle().
			ID(articleID).Author(author).
			Status(domain.StatusDraft).
			Title("旧草稿 v1").Content("旧低质正文").
			Build()
		repos.FakeArticles().Seed(a)

		submit := domain.StatusExamining
		_, err := svc.Update(ctx, app.UpdateArticleCmd{
			ScoreEnabled:        true,
			AIComplianceEnabled: true,
			Actor:               authorViewer(),
			Policy:              domain.OpenWritePolicy(),
			ArticleID:           articleID,
			TargetStatus:        &submit,
		})
		if !apperr.IsCode(err, apperr.CodeArticleRiskRejected) {
			t.Fatalf("未改写正文的同版本低分仍应被拒绝，实际 %v", err)
		}
	})
}

// TestPublishJudge_StaleHighScoreAfterEditDoesNotPassDeferredQualityGate 对应 INV-PUB-009 对偶迹：
// 文章正文已改版为 v2 但评分表里仍是 v1 的高分记录（content_hash 不匹配）时，
// assessDeferredQuality 绝不可用陈旧高分放行可见。
func TestPublishJudge_StaleHighScoreAfterEditDoesNotPassDeferredQualityGate(t *testing.T) {
	t.Parallel()

	env := newJudgeEnv(t, app.PublishPolicy{
		WritePolicy:         domain.OpenWritePolicy(),
		ScoreEnabled:        true,
		AIComplianceEnabled: true,
		QualityGate: app.QualityGatePolicy{
			Enabled:   true,
			Deferred:  true,
			PassScore: 60,
		},
	})
	// 模拟评分表里仅存 v1 的高分记录，而文章实际正文已是 v2（content_hash 失配）。
	res, err := env.svc.Create(context.Background(), app.CreateArticleCmd{
		Actor:               authorViewer(),
		Policy:              env.policy.WritePolicy,
		Title:               "改版灌水文 v2",
		Content:             "低质灌水内容 v2",
		TargetStatus:        domain.StatusExamining,
		ScoreEnabled:        true,
		AIComplianceEnabled: true,
		QualityGate:         env.policy.QualityGate,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	env.scores.byID[res.Article.ID()] = moderation.ScoreFacts{
		TotalScore:  92,
		ContentHash: moderation.ContentHash("高质量旧正文 v1"),
	}

	_, err = env.svc.JudgePendingPublish(context.Background(), res.Article.ID())
	if !apperr.IsCode(err, apperr.CodeArticleScoreUnavailable) {
		t.Fatalf("陈旧高分不得放行 v2，应返回 article.score_unavailable，实际 %v", err)
	}
	stored, _ := env.repos.FakeArticles().Find(context.Background(), res.Article.ID())
	if stored.IsPubliclyVisible() {
		t.Fatal("v2 不得凭 v1 的陈旧高分对读者公开可见")
	}
}

type failingQualityCounter struct {
	err error
}

func (f failingQualityCounter) Increment(_ context.Context, _ domain.ArticleID) (int, error) {
	return 0, f.err
}

func (f failingQualityCounter) Clear(_ context.Context, _ domain.ArticleID) error {
	return nil
}

// TestPublishJudge_QualityFailureCounterDegradedEscalatesToManual 对应 INV-PUB-011：
// 质量评分不可用且 Redis 失败计数端口缺失或报错时，必须立即转人工审核（StatusExamining + pending task），
// 绝不可误当失败次数为 0 反复报错进 DLQ 导致文章永久滞留 pending_review。
func TestPublishJudge_QualityFailureCounterDegradedEscalatesToManual(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		counter app.QualityFailureCounter
	}{
		{name: "nil_counter", counter: nil},
		{name: "redis_error", counter: failingQualityCounter{err: errors.New("redis connection refused")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := newJudgeEnv(t, app.PublishPolicy{
				WritePolicy:         domain.OpenWritePolicy(),
				ScoreEnabled:        true,
				AIComplianceEnabled: true,
				QualityGate: app.QualityGatePolicy{
					Enabled:   true,
					Deferred:  true,
					PassScore: 60,
				},
			})
			env.svc.WithQualityFailureCounter(tc.counter)
			env.ensurer.err = apperr.New(apperr.CodeArticleScoreUnavailable)

			stored, outcome, err := env.submitAndDeliver(t)
			if err != nil {
				t.Fatalf("计数端口降级时应直接转人工成功收尾，不应返回重试错误: %v", err)
			}
			if outcome.RescheduleAt != nil {
				t.Fatalf("计数端口降级时不应返回重调度: %+v", outcome)
			}
			if stored.Status() != domain.StatusExamining {
				t.Fatalf("应转入 StatusExamining，实际 %s / %s", stored.Status(), stored.Visibility())
			}
			tasks, _ := env.repos.FakeReviews().ListPendingByArticle(context.Background(), stored.ID())
			if len(tasks) != 1 || tasks[0].Source() != review.Source(article_review_enum.SourceModelFailure) {
				t.Fatalf("应创建 1 条 model_failure 人工审核任务，实际 %d 条", len(tasks))
			}
		})
	}
}

// TestComplianceTransitionsAndSweepUseLockingReads 验证 INV-PUB-007 端口契约：
// 延迟重审转人工（backToReviewForCompliance / deferForCompliance）与 05:10 兜底扫描（EscalateForReview）
// 都通过 FindForUpdate + ListPendingByArticleForUpdate 执行加锁读取。
func TestComplianceTransitionsAndSweepUseLockingReads(t *testing.T) {
	t.Parallel()

	env := newJudgeEnv(t, app.PublishPolicy{
		WritePolicy:         domain.OpenWritePolicy(),
		ScoreEnabled:        false,
		AIComplianceEnabled: true,
		AIFailureAction:     siteconf.AIFailureManual,
	})
	env.compliance.errs = []error{apperr.New(apperr.CodeAIDailyLimitExceeded)}

	deferred, outcome, err := env.submitAndDeliver(t)
	if err != nil || outcome.RescheduleAt == nil {
		t.Fatalf("defer failed: outcome=%+v err=%v", outcome, err)
	}
	if got := env.repos.FakeArticles().Calls("FindForUpdate"); got == 0 {
		t.Fatalf("deferForCompliance 必须调用 FindForUpdate，实际 %d 次", got)
	}

	beforeArticleLocks := env.repos.FakeArticles().Calls("FindForUpdate")
	beforeReviewLocks := env.repos.FakeReviews().Calls("ListPendingByArticleForUpdate")
	if err := env.svc.EscalateForReview(context.Background(), deferred.ID(), article_review_enum.SourceQuotaDeferred); err != nil {
		t.Fatalf("EscalateForReview failed: %v", err)
	}
	if env.repos.FakeArticles().Calls("FindForUpdate") <= beforeArticleLocks {
		t.Fatal("EscalateForReview 必须调用 FindForUpdate 锁文章行")
	}
	if env.repos.FakeReviews().Calls("ListPendingByArticleForUpdate") <= beforeReviewLocks {
		t.Fatal("EscalateForReview 必须调用 ListPendingByArticleForUpdate 加锁读待审任务")
	}
}
