package app_test

import (
	"context"
	"errors"
	"strings"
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

// ── 发布判定测试替身 ──────────────────────────────────────────

type fakeScoreEnsurer struct {
	calls int
	err   error
	onRun func(articleID domain.ArticleID)
}

func (f *fakeScoreEnsurer) EnsureScore(_ context.Context, articleID domain.ArticleID) error {
	f.calls++
	if f.onRun != nil {
		f.onRun(articleID)
	}
	return f.err
}

type fakeComplianceChecker struct {
	calls   int
	results []app.ComplianceResult
	errs    []error
}

func (f *fakeComplianceChecker) CheckCompliance(_ context.Context, _ domain.ArticleID, _ domain.UserID) (app.ComplianceResult, error) {
	idx := f.calls
	f.calls++
	if idx < len(f.errs) && f.errs[idx] != nil {
		return app.ComplianceResult{}, f.errs[idx]
	}
	if idx < len(f.results) {
		return f.results[idx], nil
	}
	if len(f.results) > 0 {
		return f.results[len(f.results)-1], nil
	}
	return app.ComplianceResult{Verdict: string(risk.VerdictClean)}, nil
}

type fakeFailureCounter struct {
	counts  map[domain.ArticleID]int
	cleared []domain.ArticleID
}

func newFakeFailureCounter() *fakeFailureCounter {
	return &fakeFailureCounter{counts: map[domain.ArticleID]int{}}
}

func (f *fakeFailureCounter) Increment(_ context.Context, id domain.ArticleID) (int, error) {
	f.counts[id]++
	return f.counts[id], nil
}

func (f *fakeFailureCounter) Clear(_ context.Context, id domain.ArticleID) error {
	delete(f.counts, id)
	f.cleared = append(f.cleared, id)
	return nil
}

type fakePublishNotifier struct {
	notices []app.AuthorNotice
}

func (f *fakePublishNotifier) NotifyAuthor(_ context.Context, notice app.AuthorNotice) error {
	f.notices = append(f.notices, notice)
	return nil
}

type fakeJudgeLogger struct {
	warns []string
}

func (f *fakeJudgeLogger) Warnf(format string, _ ...any) {
	f.warns = append(f.warns, format)
}

type fakeJudgeScores struct {
	byID map[domain.ArticleID]moderation.ScoreFacts
}

func (f *fakeJudgeScores) LatestScores(_ context.Context, ids []domain.ArticleID) (map[domain.ArticleID]moderation.ScoreFacts, error) {
	out := make(map[domain.ArticleID]moderation.ScoreFacts, len(ids))
	for _, id := range ids {
		if v, ok := f.byID[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

type judgeEnv struct {
	svc        *app.Service
	repos      *apptest.Repos
	clock      *apptest.Clock
	scores     *fakeJudgeScores
	ensurer    *fakeScoreEnsurer
	compliance *fakeComplianceChecker
	failures   *fakeFailureCounter
	notifier   *fakePublishNotifier
	logger     *fakeJudgeLogger
	policy     app.PublishPolicy
}

func newJudgeEnv(t *testing.T, policy app.PublishPolicy) *judgeEnv {
	t.Helper()
	repos := apptest.NewRepos()
	clock := apptest.NewClock(apptest.DefaultTime)
	scores := &fakeJudgeScores{byID: map[domain.ArticleID]moderation.ScoreFacts{}}
	env := &judgeEnv{
		repos:      repos,
		clock:      clock,
		scores:     scores,
		ensurer:    &fakeScoreEnsurer{},
		compliance: &fakeComplianceChecker{},
		failures:   newFakeFailureCounter(),
		notifier:   &fakePublishNotifier{},
		logger:     &fakeJudgeLogger{},
		policy:     policy,
	}
	env.svc = app.New(
		apptest.NewTx(repos),
		clock,
		apptest.NewIDGen(100),
		nil,
		scores,
		nil,
	).
		WithPublishPolicy(app.PublishPolicyFunc(func() app.PublishPolicy { return env.policy })).
		WithScoreEnsurer(env.ensurer).
		WithComplianceChecker(env.compliance).
		WithQualityFailureCounter(env.failures).
		WithPublishNotifier(env.notifier).
		WithJudgeLogger(env.logger)
	return env
}

// submitAndDeliver 模拟真实全链路：Create 提交 → 读 outbox 事件 → JudgePendingPublish 消费。
func (e *judgeEnv) submitAndDeliver(t *testing.T) (*domain.Article, app.PublishJudgeOutcome, error) {
	t.Helper()
	ctx := context.Background()
	created, err := e.svc.Create(ctx, app.CreateArticleCmd{
		Actor:        authorViewer(),
		Title:        "发布链路集成测试文章",
		Content:      "这是一段足够长的测试正文内容。",
		TargetStatus: domain.StatusExamining,
	})
	if err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	events := e.repos.FakeOutbox().Events()
	if len(events) == 0 {
		t.Fatal("Create 后应产生 outbox 事件")
	}
	last := events[len(events)-1]
	if last.Name != app.EventArticlePublished {
		t.Fatalf("提交事件应为 article.published，实际 %s", last.Name)
	}
	outcome, err := e.svc.JudgePendingPublish(ctx, last.AggregateID)
	stored, findErr := e.repos.FakeArticles().Find(ctx, created.Article.ID())
	if findErr != nil {
		t.Fatalf("回查文章失败: %v", findErr)
	}
	return stored, outcome, err
}

// ── 1. 策略矩阵端到端（Create → outbox → JudgePendingPublish）──

func TestPublishChain_PolicyMatrixEndToEnd(t *testing.T) {
	t.Parallel()

	deferredGate := app.QualityGatePolicy{Enabled: true, Deferred: true, PassScore: 50, GrayBandWidth: 2}
	openWrite := domain.OpenWritePolicy()

	cases := []struct {
		name           string
		policy         app.PublishPolicy
		score          int
		wantSyncVis    domain.Visibility
		wantFinalStat  domain.Status
		wantFinalVis   domain.Visibility
		wantScoreCalls int
		wantAICalls    int
	}{
		{
			name: "免审核开 + 闸门开 + AI 开 → 同步直接可见，异步不再调评分与 AI",
			policy: app.PublishPolicy{
				SkipExamining: true, WritePolicy: openWrite,
				ScoreEnabled: true, QualityGate: deferredGate, AIComplianceEnabled: true,
			},
			wantSyncVis:    domain.VisibilityVisible,
			wantFinalStat:  domain.StatusPublished,
			wantFinalVis:   domain.VisibilityVisible,
			wantScoreCalls: 0,
			wantAICalls:    0,
		},
		{
			name: "回归 Bug B1：异步闸门开 + AI 关 + 低分 → 同步落 pending_review，异步退回草稿",
			policy: app.PublishPolicy{
				WritePolicy: openWrite,
				ScoreEnabled: true, QualityGate: deferredGate, AIComplianceEnabled: false,
			},
			score:          20,
			wantSyncVis:    domain.VisibilityPendingReview,
			wantFinalStat:  domain.StatusDraft,
			wantFinalVis:   domain.VisibilityVisible,
			wantScoreCalls: 1,
			wantAICalls:    0,
		},
		{
			name: "回归 Bug B1：异步闸门开 + AI 关 + 高分 → 同步落 pending_review，异步放开可见且不调 AI",
			policy: app.PublishPolicy{
				WritePolicy: openWrite,
				ScoreEnabled: true, QualityGate: deferredGate, AIComplianceEnabled: false,
			},
			score:          80,
			wantSyncVis:    domain.VisibilityPendingReview,
			wantFinalStat:  domain.StatusPublished,
			wantFinalVis:   domain.VisibilityVisible,
			wantScoreCalls: 1,
			wantAICalls:    0,
		},
		{
			name: "回归 Bug B2：评分关 + AI 开 → 同步落 pending_review，异步跳过评分直接跑 AI 合规",
			policy: app.PublishPolicy{
				WritePolicy: openWrite,
				ScoreEnabled: false, QualityGate: deferredGate, AIComplianceEnabled: true,
			},
			wantSyncVis:    domain.VisibilityPendingReview,
			wantFinalStat:  domain.StatusPublished,
			wantFinalVis:   domain.VisibilityVisible,
			wantScoreCalls: 0,
			wantAICalls:    1,
		},
		{
			name: "闸门关 + AI 开 → 同步落 pending_review，异步补分后跑 AI 合规",
			policy: app.PublishPolicy{
				WritePolicy: openWrite,
				ScoreEnabled: true, QualityGate: app.QualityGatePolicy{Enabled: false, Deferred: true}, AIComplianceEnabled: true,
			},
			score:          80,
			wantSyncVis:    domain.VisibilityPendingReview,
			wantFinalStat:  domain.StatusPublished,
			wantFinalVis:   domain.VisibilityVisible,
			wantScoreCalls: 1,
			wantAICalls:    1,
		},
		{
			name: "闸门关 + AI 关 → 同步直接可见，异步空操作",
			policy: app.PublishPolicy{
				WritePolicy: openWrite,
				ScoreEnabled: true, QualityGate: app.QualityGatePolicy{Enabled: false, Deferred: true}, AIComplianceEnabled: false,
			},
			wantSyncVis:    domain.VisibilityVisible,
			wantFinalStat:  domain.StatusPublished,
			wantFinalVis:   domain.VisibilityVisible,
			wantScoreCalls: 0,
			wantAICalls:    0,
		},
		{
			name: "全开 + 高分 + AI clean → 同步落 pending_review，异步串联评分/闸门/AI 后公开",
			policy: app.PublishPolicy{
				WritePolicy: openWrite,
				ScoreEnabled: true, QualityGate: deferredGate, AIComplianceEnabled: true,
			},
			score:          85,
			wantSyncVis:    domain.VisibilityPendingReview,
			wantFinalStat:  domain.StatusPublished,
			wantFinalVis:   domain.VisibilityVisible,
			wantScoreCalls: 1,
			wantAICalls:    1,
		},
		{
			name: "全开 + 低分 → 异步质量闸门短路，退回草稿且不调 AI",
			policy: app.PublishPolicy{
				WritePolicy: openWrite,
				ScoreEnabled: true, QualityGate: deferredGate, AIComplianceEnabled: true,
			},
			score:          12,
			wantSyncVis:    domain.VisibilityPendingReview,
			wantFinalStat:  domain.StatusDraft,
			wantFinalVis:   domain.VisibilityVisible,
			wantScoreCalls: 1,
			wantAICalls:    0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newJudgeEnv(t, tc.policy)
			if tc.score > 0 {
				env.ensurer.onRun = func(id domain.ArticleID) {
					env.scores.byID[id] = moderation.ScoreFacts{TotalScore: tc.score}
				}
			}

			ctx := context.Background()
			created, err := env.svc.Create(ctx, app.CreateArticleCmd{
				Actor:        authorViewer(),
				Title:        "策略矩阵测试",
				Content:      "正文内容",
				TargetStatus: domain.StatusExamining,
			})
			if err != nil {
				t.Fatalf("Create 失败: %v", err)
			}
			if created.Article.Visibility() != tc.wantSyncVis {
				t.Fatalf("同步可见性期望 %s，实际 %s", tc.wantSyncVis, created.Article.Visibility())
			}

			if _, err := env.svc.JudgePendingPublish(ctx, created.Article.ID()); err != nil {
				t.Fatalf("JudgePendingPublish 失败: %v", err)
			}

			stored, _ := env.repos.FakeArticles().Find(ctx, created.Article.ID())
			if stored.Status() != tc.wantFinalStat || stored.Visibility() != tc.wantFinalVis {
				t.Fatalf("最终状态期望 %s/%s，实际 %s/%s",
					tc.wantFinalStat, tc.wantFinalVis, stored.Status(), stored.Visibility())
			}
			if env.ensurer.calls != tc.wantScoreCalls {
				t.Fatalf("补评分调用次数期望 %d，实际 %d", tc.wantScoreCalls, env.ensurer.calls)
			}
			if env.compliance.calls != tc.wantAICalls {
				t.Fatalf("AI 合规调用次数期望 %d，实际 %d", tc.wantAICalls, env.compliance.calls)
			}
			if tc.wantFinalStat == domain.StatusDraft && len(env.notifier.notices) != 1 {
				t.Fatalf("质量未达标退回草稿应发 1 条作者通知，实际 %d", len(env.notifier.notices))
			}
		})
	}
}

// ── 2. AI 合规判定失败落点（manual / hold / draft / release / 未知）──

func TestPublishJudge_AIFailureActions(t *testing.T) {
	t.Parallel()

	aiDown := errors.New("upstream 503")
	cases := []struct {
		name           string
		action         string
		wantStatus     domain.Status
		wantVis        domain.Visibility
		wantTaskSource review.Source
		wantReschedule bool
		wantNotices    int
		wantWarns      int
	}{
		{
			name:           "manual → 转人工 + 建 model_failure 任务",
			action:         siteconf.AIFailureManual,
			wantStatus:     domain.StatusExamining,
			wantVis:        domain.VisibilityVisible,
			wantTaskSource: review.Source(article_review_enum.SourceModelFailure),
		},
		{
			name:           "hold → 审核中无任务 + 次日重调度",
			action:         siteconf.AIFailureHold,
			wantStatus:     domain.StatusExamining,
			wantVis:        domain.VisibilityVisible,
			wantReschedule: true,
		},
		{
			name:        "draft → 退回草稿 + 通知服务不可用",
			action:      siteconf.AIFailureDraft,
			wantStatus:  domain.StatusDraft,
			wantVis:     domain.VisibilityVisible,
			wantNotices: 1,
		},
		{
			name:       "release → 直接放行 + 警告日志 + 不留合规结论",
			action:     siteconf.AIFailureRelease,
			wantStatus: domain.StatusPublished,
			wantVis:    domain.VisibilityVisible,
			wantWarns:  1,
		},
		{
			name:           "未知取值 → 失败关闭回落 manual（绝不放行）",
			action:         "RELEASE_NOW",
			wantStatus:     domain.StatusExamining,
			wantVis:        domain.VisibilityVisible,
			wantTaskSource: review.Source(article_review_enum.SourceModelFailure),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newJudgeEnv(t, app.PublishPolicy{
				WritePolicy:         domain.OpenWritePolicy(),
				ScoreEnabled:        false,
				AIComplianceEnabled: true,
				AIFailureAction:     tc.action,
			})
			env.compliance.errs = []error{aiDown, aiDown}

			stored, outcome, err := env.submitAndDeliver(t)
			if err != nil {
				t.Fatalf("AI 失败收尾不该继续报错: %v", err)
			}
			// 失败时严格重试一次（共调用 2 次）。
			if env.compliance.calls != 2 {
				t.Fatalf("AI 失败应在内部严格重试一次（共 2 次），实际 %d 次", env.compliance.calls)
			}
			if stored.Status() != tc.wantStatus || stored.Visibility() != tc.wantVis {
				t.Fatalf("落点期望 %s/%s，实际 %s/%s", tc.wantStatus, tc.wantVis, stored.Status(), stored.Visibility())
			}
			if (outcome.RescheduleAt != nil) != tc.wantReschedule {
				t.Fatalf("RescheduleAt 期望=%v，实际=%v", tc.wantReschedule, outcome.RescheduleAt)
			}
			tasks, _ := env.repos.FakeReviews().ListPendingByArticle(context.Background(), stored.ID())
			if tc.wantTaskSource != "" {
				if len(tasks) != 1 || tasks[0].Source() != tc.wantTaskSource {
					t.Fatalf("期望 1 条 %s 任务，实际 %d 条", tc.wantTaskSource, len(tasks))
				}
			} else if len(tasks) != 0 {
				t.Fatalf("不该建人工任务，实际 %d 条", len(tasks))
			}
			if len(env.notifier.notices) != tc.wantNotices {
				t.Fatalf("通知数期望 %d，实际 %d", tc.wantNotices, len(env.notifier.notices))
			}
			if len(env.logger.warns) != tc.wantWarns {
				t.Fatalf("警告日志数期望 %d，实际 %d", tc.wantWarns, len(env.logger.warns))
			}
			if tc.action == siteconf.AIFailureRelease {
				rec, _ := env.svc.ComplianceOf(context.Background(), stored.ID())
				if rec != nil {
					t.Fatalf("release 兜底不应写入合规结论，实际 %+v", rec)
				}
			}
		})
	}
}

// ── 3. AI 一次重试成功 ────────────────────────────────────────

func TestPublishJudge_ComplianceRetriesOnceAndSucceeds(t *testing.T) {
	t.Parallel()

	env := newJudgeEnv(t, app.PublishPolicy{
		WritePolicy:         domain.OpenWritePolicy(),
		ScoreEnabled:        false,
		AIComplianceEnabled: true,
	})
	env.compliance.errs = []error{errors.New("transient timeout"), nil}
	env.compliance.results = []app.ComplianceResult{{}, {Verdict: string(risk.VerdictClean)}}

	stored, outcome, err := env.submitAndDeliver(t)
	if err != nil {
		t.Fatalf("重试成功后不应报错: %v", err)
	}
	if outcome.RescheduleAt != nil {
		t.Fatalf("成功后不该重调度: %+v", outcome)
	}
	if env.compliance.calls != 2 {
		t.Fatalf("应调用 2 次（首调失败 + 重试一次成功），实际 %d", env.compliance.calls)
	}
	if stored.Status() != domain.StatusPublished || stored.Visibility() != domain.VisibilityVisible {
		t.Fatalf("重试成功后应放开可见，实际 %s/%s", stored.Status(), stored.Visibility())
	}
}

// ── 4. 额度用尽 → 延迟重审（不重试、不受 ai_failure_action=release 支配）──

func TestPublishJudge_QuotaExceededDefersWithoutRetry(t *testing.T) {
	t.Parallel()

	env := newJudgeEnv(t, app.PublishPolicy{
		WritePolicy:         domain.OpenWritePolicy(),
		ScoreEnabled:        false,
		AIComplianceEnabled: true,
		AIFailureAction:     siteconf.AIFailureRelease, // 额度用尽绝不能走 release！
	})
	env.compliance.errs = []error{apperr.New(apperr.CodeAIDailyLimitExceeded)}

	stored, outcome, err := env.submitAndDeliver(t)
	if err != nil {
		t.Fatalf("额度用尽应返回重调度意图而不是 error: %v", err)
	}
	if env.compliance.calls != 1 {
		t.Fatalf("额度用尽不应重试（否则白扣一次），实际调用 %d 次", env.compliance.calls)
	}
	if stored.Status() != domain.StatusExamining {
		t.Fatalf("额度用尽应改回审核中，实际 %s", stored.Status())
	}
	tasks, _ := env.repos.FakeReviews().ListPendingByArticle(context.Background(), stored.ID())
	if len(tasks) != 0 {
		t.Fatalf("额度延迟重审不该建人工任务，实际 %d 条", len(tasks))
	}
	if outcome.RescheduleAt == nil || !outcome.RescheduleAt.After(env.clock.Now()) {
		t.Fatalf("额度用尽必须返回次日重调度时间，实际 %+v", outcome)
	}
	if len(env.notifier.notices) != 1 || !strings.Contains(env.notifier.notices[0].Content, "明日额度恢复后自动重审") {
		t.Fatalf("应发一条额度延迟重审通知，实际 %+v", env.notifier.notices)
	}
}

// ── 5. 合规结论分流（clean / suspect / violation 1 vs violation >= 2）──

func TestPublishJudge_ComplianceVerdicts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		result         app.ComplianceResult
		wantStatus     domain.Status
		wantVis        domain.Visibility
		wantTaskSource review.Source
		wantRejectEvt  bool
	}{
		{
			name:       "clean → 放开可见",
			result:     app.ComplianceResult{Verdict: string(risk.VerdictClean), RiskLevel: 0},
			wantStatus: domain.StatusPublished,
			wantVis:    domain.VisibilityVisible,
		},
		{
			name:           "suspect → 改回审核中 + model_suspect 任务",
			result:         app.ComplianceResult{Verdict: string(risk.VerdictSuspect), RiskLevel: 2},
			wantStatus:     domain.StatusExamining,
			wantVis:        domain.VisibilityVisible,
			wantTaskSource: review.Source(article_review_enum.SourceModelSuspect),
		},
		{
			name:           "violation + risk_level=1 → 不自动拒，转人工 model_suspect",
			result:         app.ComplianceResult{Verdict: string(risk.VerdictViolation), RiskLevel: 1},
			wantStatus:     domain.StatusExamining,
			wantVis:        domain.VisibilityVisible,
			wantTaskSource: review.Source(article_review_enum.SourceModelSuspect),
		},
		{
			name:           "violation + risk_level=2 → 高置信自动拒 + compliance 任务 + rejected 事件",
			result:         app.ComplianceResult{Verdict: string(risk.VerdictViolation), RiskLevel: 2},
			wantStatus:     domain.StatusRejected,
			wantVis:        domain.VisibilityVisible,
			wantTaskSource: review.Source(article_review_enum.SourceCompliance),
			wantRejectEvt:  true,
		},
		{
			name:           "未知档位 → 失败关闭转人工 model_suspect",
			result:         app.ComplianceResult{Verdict: "weird", RiskLevel: 0},
			wantStatus:     domain.StatusExamining,
			wantVis:        domain.VisibilityVisible,
			wantTaskSource: review.Source(article_review_enum.SourceModelSuspect),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newJudgeEnv(t, app.PublishPolicy{
				WritePolicy:         domain.OpenWritePolicy(),
				ScoreEnabled:        false,
				AIComplianceEnabled: true,
				AIFailureAction:     siteconf.AIFailureRelease, // 结论不受 ai_failure_action 支配
			})
			env.compliance.results = []app.ComplianceResult{tc.result}

			stored, _, err := env.submitAndDeliver(t)
			if err != nil {
				t.Fatalf("JudgePendingPublish 失败: %v", err)
			}
			if stored.Status() != tc.wantStatus || stored.Visibility() != tc.wantVis {
				t.Fatalf("状态期望 %s/%s，实际 %s/%s", tc.wantStatus, tc.wantVis, stored.Status(), stored.Visibility())
			}
			tasks, _ := env.repos.FakeReviews().ListPendingByArticle(context.Background(), stored.ID())
			if tc.wantTaskSource != "" {
				if len(tasks) != 1 || tasks[0].Source() != tc.wantTaskSource {
					t.Fatalf("期望 1 条 %s 任务，实际 %d 条", tc.wantTaskSource, len(tasks))
				}
			} else if len(tasks) != 0 {
				t.Fatalf("clean 不该建任务，实际 %d 条", len(tasks))
			}
			rec, _ := env.svc.ComplianceOf(context.Background(), stored.ID())
			if rec == nil {
				t.Fatal("合规结论必须写入 risk 表")
			}
			if tc.wantRejectEvt {
				names := env.repos.FakeOutbox().Names()
				if len(names) == 0 || names[len(names)-1] != app.EventArticleRejected {
					t.Fatalf("自动拒应发 article.rejected，实际 %v", names)
				}
			}
		})
	}
}

// ── 6. 评分连续不可用 ×3 → 前两次报错重试，第三次转人工 ──────

func TestPublishJudge_ScoreUnavailableEscalatesOnThirdFailure(t *testing.T) {
	t.Parallel()

	env := newJudgeEnv(t, app.PublishPolicy{
		WritePolicy:         domain.OpenWritePolicy(),
		ScoreEnabled:        true,
		QualityGate:         app.QualityGatePolicy{Enabled: true, Deferred: true, PassScore: 50, GrayBandWidth: 2},
		AIComplianceEnabled: true,
	})
	env.ensurer.err = apperr.New(apperr.CodeArticleScoreUnavailable)

	ctx := context.Background()
	created, err := env.svc.Create(ctx, app.CreateArticleCmd{
		Actor:        authorViewer(),
		Title:        "评分不可用测试",
		Content:      "正文",
		TargetStatus: domain.StatusExamining,
	})
	if err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	id := created.Article.ID()

	// 第 1、2 次：必须报错让 outbox 重试，可见性保持 pending_review，且绝不调 AI 合规。
	for i := 1; i <= 2; i++ {
		if _, err := env.svc.JudgePendingPublish(ctx, id); err == nil {
			t.Fatalf("第 %d 次评分不可用必须返回错误", i)
		}
		stored, _ := env.repos.FakeArticles().Find(ctx, id)
		if stored.Visibility() != domain.VisibilityPendingReview {
			t.Fatalf("第 %d 次失败后可见性应保持 pending_review，实际 %s", i, stored.Visibility())
		}
	}
	if env.compliance.calls != 0 {
		t.Fatalf("评分不可用时绝不能走到合规判定，实际调用 %d 次", env.compliance.calls)
	}

	// 第 3 次：达到上限，转人工审核并清零计数。
	if _, err := env.svc.JudgePendingPublish(ctx, id); err != nil {
		t.Fatalf("第 3 次失败应转人工并收尾事件，实际报错: %v", err)
	}
	stored, _ := env.repos.FakeArticles().Find(ctx, id)
	if stored.Status() != domain.StatusExamining {
		t.Fatalf("转人工后应为审核中，实际 %s", stored.Status())
	}
	tasks, _ := env.repos.FakeReviews().ListPendingByArticle(ctx, id)
	if len(tasks) != 1 || tasks[0].Source() != review.Source(article_review_enum.SourceModelFailure) {
		t.Fatalf("应建 1 条 model_failure 任务，实际 %d 条", len(tasks))
	}
	if len(env.failures.cleared) != 1 || env.failures.cleared[0] != id {
		t.Fatalf("转人工后应清零失败计数，实际 %v", env.failures.cleared)
	}
}

// ── 7. SweepDeferredCompliance & RejectionReason ──────────────

func TestSweepDeferredCompliance_EscalatesOnlyStaleWithoutPendingTask(t *testing.T) {
	t.Parallel()

	env := newJudgeEnv(t, app.PublishPolicy{WritePolicy: domain.OpenWritePolicy()})
	now := env.clock.Now()
	staleAt := now.Add(-25 * time.Hour)
	freshAt := now.Add(-2 * time.Hour)

	// 1. 超过 24h 且无待处理任务 → 应转人工
	staleNoTask := domain.Restore(domain.RestoreParams{
		ID: ctype.NewID(1), AuthorID: author, Title: "悬挂文章", Content: "正文",
		Status: domain.StatusExamining, Visibility: domain.VisibilityVisible,
		CreatedAt: staleAt, UpdatedAt: staleAt,
	})
	// 2. 超过 24h 但已有待处理任务 → 跳过
	staleWithTask := domain.Restore(domain.RestoreParams{
		ID: ctype.NewID(2), AuthorID: author, Title: "已有任务", Content: "正文",
		Status: domain.StatusExamining, Visibility: domain.VisibilityVisible,
		CreatedAt: staleAt, UpdatedAt: staleAt,
	})
	// 3. 未满 24h → 跳过
	freshNoTask := domain.Restore(domain.RestoreParams{
		ID: ctype.NewID(3), AuthorID: author, Title: "刚提交", Content: "正文",
		Status: domain.StatusExamining, Visibility: domain.VisibilityVisible,
		CreatedAt: freshAt, UpdatedAt: freshAt,
	})

	env.repos.FakeArticles().Seed(staleNoTask)
	env.repos.FakeArticles().Seed(staleWithTask)
	env.repos.FakeArticles().Seed(freshNoTask)
	_ = env.repos.FakeReviews().Save(context.Background(), review.NewTask(review.NewTaskParams{
		ID:            ctype.NewID(500),
		ArticleID:     staleWithTask.ID(),
		AuthorID:      author,
		ArticleTitle:  "已有任务",
		PublishStatus: domain.StatusExamining,
		Source:        review.Source(article_review_enum.SourceModelSuspect),
		Now:           staleAt,
	}))

	n, err := env.svc.SweepDeferredCompliance(context.Background(), now, 24*time.Hour, 100)
	if err != nil {
		t.Fatalf("SweepDeferredCompliance 失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("应仅转人工 1 篇，实际 %d", n)
	}
	tasks, _ := env.repos.FakeReviews().ListPendingByArticle(context.Background(), staleNoTask.ID())
	if len(tasks) != 1 || tasks[0].Source() != review.Source(article_review_enum.SourceQuotaDeferred) {
		t.Fatalf("staleNoTask 应建 quota_deferred 任务，实际 %d 条", len(tasks))
	}
}

// ── 8. 延迟重审回归：额度用尽 / AIFailureHold 次日重投必须真的重判 ──

func TestPublishJudge_DeferredComplianceRejudgesOnRescheduledDelivery(t *testing.T) {
	t.Parallel()

	aiDown := errors.New("upstream 503")
	deferModes := []struct {
		name      string
		action    string
		firstErrs []error
	}{
		{
			name:      "额度用尽延迟重审",
			action:    siteconf.AIFailureManual,
			firstErrs: []error{apperr.New(apperr.CodeAIDailyLimitExceeded)},
		},
		{
			name:      "AIFailureHold延迟重审",
			action:    siteconf.AIFailureHold,
			firstErrs: []error{aiDown, aiDown},
		},
	}

	nextDayVerdicts := []struct {
		name           string
		result         app.ComplianceResult
		wantStatus     domain.Status
		wantVis        domain.Visibility
		wantTaskSource review.Source
		wantRejectEvt  bool
	}{
		{
			name:       "次日 clean → 放开为 Published + visible",
			result:     app.ComplianceResult{Verdict: string(risk.VerdictClean), RiskLevel: 0},
			wantStatus: domain.StatusPublished,
			wantVis:    domain.VisibilityVisible,
		},
		{
			name:           "次日 suspect → 保持审核中并建 model_suspect 人工任务",
			result:         app.ComplianceResult{Verdict: string(risk.VerdictSuspect), RiskLevel: 1},
			wantStatus:     domain.StatusExamining,
			wantVis:        domain.VisibilityVisible,
			wantTaskSource: review.Source(article_review_enum.SourceModelSuspect),
		},
		{
			name:           "次日高置信 violation → 自动拒 + compliance 任务 + rejected 事件",
			result:         app.ComplianceResult{Verdict: string(risk.VerdictViolation), RiskLevel: 2},
			wantStatus:     domain.StatusRejected,
			wantVis:        domain.VisibilityVisible,
			wantTaskSource: review.Source(article_review_enum.SourceCompliance),
			wantRejectEvt:  true,
		},
	}

	for _, mode := range deferModes {
		for _, tc := range nextDayVerdicts {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				env := newJudgeEnv(t, app.PublishPolicy{
					WritePolicy:         domain.OpenWritePolicy(),
					ScoreEnabled:        false,
					AIComplianceEnabled: true,
					AIFailureAction:     mode.action,
				})
				env.compliance.errs = mode.firstErrs

				// 第 1 次投递：进入延迟重审（StatusExamining + 无人工任务 + 返回次日重调度时间）。
				deferred, outcome, err := env.submitAndDeliver(t)
				if err != nil {
					t.Fatalf("首次投递失败: %v", err)
				}
				if deferred.Status() != domain.StatusExamining {
					t.Fatalf("延迟后状态应为 examining，实际 %s", deferred.Status())
				}
				if outcome.RescheduleAt == nil {
					t.Fatal("延迟后必须返回 RescheduleAt")
				}
				tasks, _ := env.repos.FakeReviews().ListPendingByArticle(context.Background(), deferred.ID())
				if len(tasks) != 0 {
					t.Fatalf("延迟态不应有待处理人工任务，实际 %d 条", len(tasks))
				}

				// 模拟次日重投：重置合规替身返回新结论，再次调 JudgePendingPublish。
				env.clock.Advance(24 * time.Hour)
				env.compliance.calls = 0
				env.compliance.errs = nil
				env.compliance.results = []app.ComplianceResult{tc.result}

				secondOutcome, err := env.svc.JudgePendingPublish(context.Background(), deferred.ID())
				if err != nil {
					t.Fatalf("次日重判失败: %v", err)
				}
				if secondOutcome.RescheduleAt != nil {
					t.Fatalf("次日拿到结论后不应再重调度: %+v", secondOutcome)
				}
				if env.compliance.calls != 1 {
					t.Fatalf("次日重判必须真正调用合规判定 1 次，实际 %d 次", env.compliance.calls)
				}

				stored, _ := env.repos.FakeArticles().Find(context.Background(), deferred.ID())
				if stored.Status() != tc.wantStatus || stored.Visibility() != tc.wantVis {
					t.Fatalf("次日落点期望 %s/%s，实际 %s/%s", tc.wantStatus, tc.wantVis, stored.Status(), stored.Visibility())
				}
				tasks, _ = env.repos.FakeReviews().ListPendingByArticle(context.Background(), deferred.ID())
				if tc.wantTaskSource != "" {
					if len(tasks) != 1 || tasks[0].Source() != tc.wantTaskSource {
						t.Fatalf("期望 1 条 %s 任务，实际 %d 条", tc.wantTaskSource, len(tasks))
					}
				} else if len(tasks) != 0 {
					t.Fatalf("clean 不应建人工任务，实际 %d 条", len(tasks))
				}
				if tc.wantRejectEvt {
					names := env.repos.FakeOutbox().Names()
					if len(names) == 0 || names[len(names)-1] != app.EventArticleRejected {
						t.Fatalf("自动拒应发 article.rejected，实际 %v", names)
					}
				}
			})
		}
	}
}

func TestPublishJudge_SkipsExaminingArticleWithPendingReviewTask(t *testing.T) {
	t.Parallel()

	env := newJudgeEnv(t, app.PublishPolicy{
		WritePolicy:         domain.OpenWritePolicy(),
		ScoreEnabled:        false,
		AIComplianceEnabled: true,
	})
	now := env.clock.Now()
	humanArticle := domain.Restore(domain.RestoreParams{
		ID:         ctype.NewID(777),
		AuthorID:   author,
		Title:      "人工审核中的文章",
		Content:    "正文",
		Status:     domain.StatusExamining,
		Visibility: domain.VisibilityVisible,
		CreatedAt:  now,
		UpdatedAt:  now,
	})
	env.repos.FakeArticles().Seed(humanArticle)
	_ = env.repos.FakeReviews().Save(context.Background(), review.NewTask(review.NewTaskParams{
		ID:            ctype.NewID(888),
		ArticleID:     humanArticle.ID(),
		AuthorID:      author,
		ArticleTitle:  "人工审核中的文章",
		PublishStatus: domain.StatusExamining,
		Source:        review.Source(article_review_enum.SourceModelSuspect),
		Now:           now,
	}))

	outcome, err := env.svc.JudgePendingPublish(context.Background(), humanArticle.ID())
	if err != nil {
		t.Fatalf("人工审核中的文章应安静跳过，实际报错: %v", err)
	}
	if outcome.RescheduleAt != nil {
		t.Fatalf("不应重调度: %+v", outcome)
	}
	if env.compliance.calls != 0 {
		t.Fatalf("已有待处理人工任务时绝不能重跑合规判定，实际调用 %d 次", env.compliance.calls)
	}
	stored, _ := env.repos.FakeArticles().Find(context.Background(), humanArticle.ID())
	if stored.Status() != domain.StatusExamining {
		t.Fatalf("状态不应改变，实际 %s", stored.Status())
	}
}
