package app_test

import (
	"context"
	"testing"

	"myblogx/internal/apperr"
	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum/article_review_enum"
)

// E1 回归：Update 提交 + 命中词处置 HitDraft 必须保留配额，不得归还（ADR-0037 §2）。
func TestSubmitPipeline_E1_UpdateSubmitHitDraftKeepsQuota(t *testing.T) {
	t.Parallel()

	filter := &fakeTextFilter{words: []string{"加微信"}, maskedBlockTier: true}
	quota := apptest.NewSubmitQuota(5)
	repos := apptest.NewRepos()
	svc := app.New(
		apptest.NewTx(repos),
		apptest.NewClock(apptest.DefaultTime),
		apptest.NewIDGen(1),
		quota,
		nil,
		nil,
	).
		WithContentFilter(fakeArticleTextFilter{inner: filter}).
		WithFilterDisposition(func() app.FilterDisposition {
			return app.FilterDisposition{Block: app.HitDraft, Watch: app.HitRelease}
		}).
		WithPublishPolicy(app.PublishPolicyFunc(func() app.PublishPolicy {
			return app.PublishPolicy{
				WritePolicy:         domain.OpenWritePolicy(),
				ScoreEnabled:        true,
				AIComplianceEnabled: true,
			}
		}))

	seedArticle(t, repos, ctype.NewID(10), author, domain.StatusDraft)
	text := "欢迎加微信交流"
	submit := domain.StatusExamining

	res, err := svc.Update(context.Background(), app.UpdateArticleCmd{
		Actor:        authorViewer(),
		ArticleID:    ctype.NewID(10),
		Content:      &text,
		TargetStatus: &submit,
	})
	if err != nil {
		t.Fatalf("HitDraft 更新提交不应报错: %v", err)
	}
	if res.Article.Status() != domain.StatusDraft {
		t.Fatalf("HitDraft 应落草稿，实际 %s", res.Article.Status())
	}
	if used := quota.Used(author); used != 1 {
		t.Fatalf("E1 回归：Update 提交命中 HitDraft 必须保留 1 次配额，实际已用 %d", used)
	}
	names := repos.FakeOutbox().Names()
	if len(names) != 1 || names[0] != app.EventArticleFilterDrafted {
		t.Fatalf("提交命中 HitDraft 应发 EventArticleFilterDrafted，实际 %v", names)
	}
}

// E2 回归：Update 必须先校验归属权，再执行内容过滤（非作者不得触发过滤与命中记录，同时防探测）。
func TestSubmitPipeline_E2_UpdateOwnershipBeforeFilter(t *testing.T) {
	t.Parallel()

	filter := &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true}
	svc, repos := newFilteredService(t, filter)
	seedArticle(t, repos, ctype.NewID(20), stranger, domain.StatusDraft)

	blocked := "代开发票找我"
	_, err := svc.Update(context.Background(), app.UpdateArticleCmd{
		Actor:     authorViewer(),
		ArticleID: ctype.NewID(20),
		Content:   &blocked,
		Policy:    domain.OpenWritePolicy(),
	})
	if err != domain.ErrArticleNotFound {
		t.Fatalf("非作者更新应返回 ErrArticleNotFound（防探测），实际 %v", err)
	}
	if len(filter.calls) != 0 {
		t.Fatalf("E2 回归：非作者更新绝不能在归属校验前调用过滤，实际调用 %d 次", len(filter.calls))
	}
}

// E3 回归：filterReject 在 Create 和 Update 都必须落复盘任务、发 EventArticleRejected、返回 (nil, err)，
// 且后续重投会被 rejectSystemRejectedResubmit 拦住。
func TestSubmitPipeline_E3_FilterRejectUnifiedAndBlocksResubmit(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"create", "update"} {
		t.Run(mode, func(t *testing.T) {
			filter := &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true}
			svc, repos := newFilteredService(t, filter)
			ctx := context.Background()

			var articleID domain.ArticleID
			if mode == "create" {
				created, err := svc.Create(ctx, app.CreateArticleCmd{
					Actor:        authorViewer(),
					Policy:       domain.OpenWritePolicy(),
					Title:        "正常标题",
					Content:      "代开发票找我",
					TargetStatus: domain.StatusExamining,
				})
				if !apperr.IsCode(err, apperr.CodeArticleRiskRejected) {
					t.Fatalf("Create filterReject 应报 CodeArticleRiskRejected，实际 %v", err)
				}
				if created != nil {
					t.Fatalf("Create filterReject 应返回 nil 结果，实际 %+v", created)
				}
				articleID = repos.FakeArticles().IDs()[0]
			} else {
				articleID = ctype.NewID(30)
				seedArticle(t, repos, articleID, author, domain.StatusDraft)
				blocked := "代开发票找我"
				submit := domain.StatusExamining
				updated, err := svc.Update(ctx, app.UpdateArticleCmd{
					Actor:        authorViewer(),
					Policy:       domain.OpenWritePolicy(),
					ArticleID:    articleID,
					Content:      &blocked,
					TargetStatus: &submit,
				})
				if !apperr.IsCode(err, apperr.CodeArticleRiskRejected) {
					t.Fatalf("Update filterReject 应报 CodeArticleRiskRejected，实际 %v", err)
				}
				if updated != nil {
					t.Fatalf("E3 回归：Update filterReject 必须返回 nil 结果，实际 %+v", updated)
				}
			}

			// 1. 发 EventArticleRejected 事件。
			names := repos.FakeOutbox().Names()
			if len(names) != 1 || names[0] != app.EventArticleRejected {
				t.Fatalf("E3 回归：filterReject 应发 EventArticleRejected，实际 %v", names)
			}
			// 2. 留一条 SourceRiskCheck 复盘任务。
			tasks, _ := repos.FakeReviews().ListPendingByArticle(ctx, articleID)
			if len(tasks) != 1 || tasks[0].Source() != review.Source(article_review_enum.SourceRiskCheck) {
				t.Fatalf("E3 回归：filterReject 必须留 SourceRiskCheck 复盘任务，实际 %d 条", len(tasks))
			}
			// 3. 尝试改干净后重投必须被 rejectSystemRejectedResubmit 拦住。
			filter.maskedBlockTier = false
			clean := "已经改成干净的正文"
			submit := domain.StatusExamining
			_, err := svc.Update(ctx, app.UpdateArticleCmd{
				Actor:        authorViewer(),
				Policy:       domain.OpenWritePolicy(),
				ArticleID:    articleID,
				Content:      &clean,
				TargetStatus: &submit,
			})
			if !apperr.IsCode(err, apperr.CodeArticleInvalidState) {
				t.Fatalf("E3 回归：filterReject 后的文章绝不允许作者重投，实际 %v", err)
			}
		})
	}
}

// E4 回归：普通存草稿（非提交）命中 HitDraft 不得发 EventArticleFilterDrafted（该通知文案说“本次提交照常计入当日配额”）。
func TestSubmitPipeline_E4_PlainDraftHitDraftDoesNotEmitFilterDrafted(t *testing.T) {
	t.Parallel()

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
		}).
		WithPublishPolicy(app.PublishPolicyFunc(func() app.PublishPolicy {
			return app.PublishPolicy{WritePolicy: domain.OpenWritePolicy()}
		}))

	ctx := context.Background()
	created, err := svc.Create(ctx, app.CreateArticleCmd{
		Actor:        authorViewer(),
		Title:        "草稿标题",
		Content:      "欢迎加微信",
		TargetStatus: domain.StatusDraft,
	})
	if err != nil {
		t.Fatalf("Create 草稿失败: %v", err)
	}
	if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticleCreated {
		t.Fatalf("E4 回归：Create 存草稿命中 HitDraft 应发 EventArticleCreated，不该发 EventArticleFilterDrafted，实际 %v", names)
	}

	edited := "继续加微信"
	if _, err := svc.Update(ctx, app.UpdateArticleCmd{
		Actor:     authorViewer(),
		ArticleID: created.Article.ID(),
		Content:   &edited,
	}); err != nil {
		t.Fatalf("Update 草稿失败: %v", err)
	}
	names := repos.FakeOutbox().Names()
	if len(names) != 2 || names[1] != app.EventArticleUpdated {
		t.Fatalf("E4 回归：Update 存草稿命中 HitDraft 应发 EventArticleUpdated，不该发 EventArticleFilterDrafted，实际 %v", names)
	}
}

type stubPublishGate struct {
	err   error
	calls int
}

func (g *stubPublishGate) EnsureCanPublish(_ context.Context, _ domain.UserID) error {
	g.calls++
	return g.err
}

// 回归：禁言/封禁作者提交自己的文章更新时，EnsureCanPublish 必须在 filterArticleText 之前执行，
// 不得触发内容过滤与 content_filter_hit 落库 / 违规计分；非作者仍先因归属校验返回 ErrArticleNotFound。
func TestSubmitPipeline_UpdatePublishGateBeforeFilter(t *testing.T) {
	t.Parallel()

	mutedErr := apperr.New(apperr.CodeUserMuted)

	t.Run("禁言作者显式提交草稿：拦截且不调用过滤", func(t *testing.T) {
		filter := &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true}
		gate := &stubPublishGate{err: mutedErr}
		svc, repos := newFilteredService(t, filter)
		svc.WithPublishGate(gate)

		articleID := ctype.NewID(41)
		seedArticle(t, repos, articleID, author, domain.StatusDraft)
		blocked := "代开发票找我"
		submit := domain.StatusExamining

		_, err := svc.Update(context.Background(), app.UpdateArticleCmd{
			Actor:        authorViewer(),
			ArticleID:    articleID,
			Content:      &blocked,
			TargetStatus: &submit,
			Policy:       domain.OpenWritePolicy(),
		})
		if !apperr.IsCode(err, apperr.CodeUserMuted) {
			t.Fatalf("禁言作者提交应返回 CodeUserMuted，实际 %v", err)
		}
		if gate.calls != 1 {
			t.Fatalf("EnsureCanPublish 应调用 1 次，实际 %d 次", gate.calls)
		}
		if len(filter.calls) != 0 {
			t.Fatalf("被账号闸门拦截的更新绝不能调用过滤，实际调用 %d 次", len(filter.calls))
		}
	})

	t.Run("禁言作者编辑已发布文章触发重审：拦截且不调用过滤", func(t *testing.T) {
		filter := &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true}
		gate := &stubPublishGate{err: mutedErr}
		svc, repos := newFilteredService(t, filter)
		svc.WithPublishGate(gate)

		articleID := ctype.NewID(42)
		seedArticle(t, repos, articleID, author, domain.StatusPublished)
		blocked := "修改后的代开发票正文"

		_, err := svc.Update(context.Background(), app.UpdateArticleCmd{
			Actor:     authorViewer(),
			ArticleID: articleID,
			Content:   &blocked,
			Policy:    domain.OpenWritePolicy(),
		})
		if !apperr.IsCode(err, apperr.CodeUserMuted) {
			t.Fatalf("禁言作者编辑已发布文章应返回 CodeUserMuted，实际 %v", err)
		}
		if gate.calls != 1 {
			t.Fatalf("EnsureCanPublish 应调用 1 次，实际 %d 次", gate.calls)
		}
		if len(filter.calls) != 0 {
			t.Fatalf("被账号闸门拦截的重审编辑绝不能调用过滤，实际调用 %d 次", len(filter.calls))
		}
	})

	t.Run("非作者且被禁言：仍先校验归属返回 ErrArticleNotFound（防探测）", func(t *testing.T) {
		filter := &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true}
		gate := &stubPublishGate{err: mutedErr}
		svc, repos := newFilteredService(t, filter)
		svc.WithPublishGate(gate)

		articleID := ctype.NewID(43)
		seedArticle(t, repos, articleID, stranger, domain.StatusDraft)
		blocked := "代开发票找我"
		submit := domain.StatusExamining

		_, err := svc.Update(context.Background(), app.UpdateArticleCmd{
			Actor:        authorViewer(),
			ArticleID:    articleID,
			Content:      &blocked,
			TargetStatus: &submit,
			Policy:       domain.OpenWritePolicy(),
		})
		if err != domain.ErrArticleNotFound {
			t.Fatalf("非作者应返回 ErrArticleNotFound，实际 %v", err)
		}
		if gate.calls != 0 || len(filter.calls) != 0 {
			t.Fatalf("非作者不应触发账号闸门或过滤，gate=%d filter=%d", gate.calls, len(filter.calls))
		}
	})
}
