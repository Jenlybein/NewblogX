package app_test

import (
	"context"
	"errors"
	"myblogx/internal/kernel/ctype"
	"testing"

	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/favorite"
	"myblogx/internal/article/domain/review"
)

const (
	author   = ctype.ID("100")
	stranger = ctype.ID("200")
	admin    = ctype.ID("900")
)

func newService(t *testing.T) (*app.Service, *apptest.Repos, *apptest.Tx) {
	t.Helper()
	repos := apptest.NewRepos()
	tx := apptest.NewTx(repos)
	svc := app.New(tx, apptest.NewClock(apptest.DefaultTime), apptest.NewIDGen(1000), nil, nil, nil)
	repos.FakeUsers().Seed(app.AuthorView{ID: author, Nickname: "作者", Username: "u100"})
	repos.FakeCategories().Seed()
	return svc, repos, tx
}

func seedArticle(t *testing.T, repos *apptest.Repos, id domain.ArticleID, authorID domain.UserID, status domain.Status) *domain.Article {
	t.Helper()
	a := apptest.NewArticle().ID(id).Author(authorID).Status(status).Build()
	repos.FakeArticles().Seed(a)
	return a
}

func authorViewer() domain.Viewer   { return domain.NormalUser(author) }
func strangerViewer() domain.Viewer { return domain.NormalUser(stranger) }
func adminViewer() domain.Viewer    { return domain.AdminUser(admin) }

func baseCreateCmd(title, content string, status domain.Status, skipExamining bool) app.CreateArticleCmd {
	return app.CreateArticleCmd{
		ScoreEnabled: true, AIComplianceEnabled: true,
		Actor: authorViewer(), Policy: domain.OpenWritePolicy(),
		Title: title, Content: content, TargetStatus: status, SkipExamining: skipExamining,
	}
}

// ── Create ──

func TestCreateCleanSubmitIsPublishedButPendingReview(t *testing.T) {
	t.Parallel()
	svc, repos, _ := newService(t)
	ctx := context.Background()

	res, err := svc.Create(ctx, baseCreateCmd("干净稿", "正文", domain.StatusExamining, false))
	if err != nil {
		t.Fatalf("提交失败: %v", err)
	}
	a := res.Article
	if a.Status() != domain.StatusPublished || a.Visibility() != domain.VisibilityPendingReview || a.IsPubliclyVisible() || a.SubmittedAt() == nil {
		t.Fatalf("干净提交状态异常: status=%s vis=%s pub=%v sub=%v", a.Status(), a.Visibility(), a.IsPubliclyVisible(), a.SubmittedAt())
	}
	if tasks, err := repos.FakeReviews().ListPendingByArticle(ctx, a.ID()); err != nil || len(tasks) != 0 {
		t.Fatalf("同步路径不应建人工任务: err=%v len=%d", err, len(tasks))
	}
	if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticlePublished {
		t.Fatalf("应发 published 事件，实际 %v", names)
	}
}

func TestCreateFlowsAndRollback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("draft", func(t *testing.T) {
		svc, repos, tx := newService(t)
		res, err := svc.Create(ctx, baseCreateCmd("第一篇", "正文", domain.StatusDraft, false))
		if err != nil {
			t.Fatalf("创建草稿失败: %v", err)
		}
		if res.Article.Status() != domain.StatusDraft || res.Article.SubmittedAt() != nil || tx.Commits() != 1 {
			t.Fatalf("草稿状态或事务异常: status=%s sub=%v commits=%d", res.Article.Status(), res.Article.SubmittedAt(), tx.Commits())
		}
		if ad, _ := repos.FakeAuthorStats().Delta(author); ad != 1 {
			t.Fatalf("作者文章数应 +1，实际 %d", ad)
		}
		if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticleCreated {
			t.Fatalf("应发创建事件，实际 %v", names)
		}
	})

	t.Run("skip_examining_publishes", func(t *testing.T) {
		svc, repos, _ := newService(t)
		res, err := svc.Create(ctx, baseCreateCmd("直发", "正文", domain.StatusExamining, true))
		if err != nil || res.Article.Status() != domain.StatusPublished {
			t.Fatalf("跳过审核应直接发布: err=%v res=%+v", err, res)
		}
		if tasks, _ := repos.FakeReviews().ListPendingByArticle(ctx, res.Article.ID()); len(tasks) != 0 {
			t.Fatalf("直接发布不应建审核任务: %d", len(tasks))
		}
	})

	t.Run("rejects_foreign_category", func(t *testing.T) {
		svc, repos, _ := newService(t)
		cid := ctype.NewID(5)
		repos.FakeCategories().Seed(apptest.NewCategoryForTest(cid, ctype.NewID(777), "别人的分类"))
		cmd := baseCreateCmd("x", "y", domain.StatusDraft, false)
		cmd.CategoryID = &cid
		if _, err := svc.Create(ctx, cmd); err == nil {
			t.Fatal("用别人的分类应报错")
		}
	})

	t.Run("rejects_disabled_tag_and_rolls_back", func(t *testing.T) {
		svc, repos, tx := newService(t)
		repos.FakeTags().Seed(apptest.NewTagForTest(ctype.NewID(1), "废弃", false))
		cmd := baseCreateCmd("x", "y", domain.StatusDraft, false)
		cmd.TagIDs = []domain.TagID{ctype.NewID(1)}
		if _, err := svc.Create(ctx, cmd); err == nil || tx.Rollbacks() == 0 || len(repos.FakeArticles().IDs()) != 0 {
			t.Fatalf("停用标签应报错并回滚: err=%v rb=%d ids=%v", err, tx.Rollbacks(), repos.FakeArticles().IDs())
		}
	})

	t.Run("rolls_back_on_author_stats_failure", func(t *testing.T) {
		svc, repos, tx := newService(t)
		boom := errors.New("user 模块挂了")
		repos.FakeAuthorStats().FailNext("ApplyArticleDelta", boom)
		_, err := svc.Create(ctx, baseCreateCmd("x", "y", domain.StatusDraft, false))
		if !errors.Is(err, boom) || tx.Rollbacks() != 1 || len(repos.FakeArticles().IDs()) != 0 || len(repos.FakeOutbox().Names()) != 0 {
			t.Fatalf("应回滚并透出错误: err=%v rb=%d ids=%v outbox=%v", err, tx.Rollbacks(), repos.FakeArticles().IDs(), repos.FakeOutbox().Names())
		}
	})
}

// ── Update ──

func TestUpdatePublishedTriggersReReview(t *testing.T) {
	t.Parallel()
	svc, repos, _ := newService(t)
	ctx := context.Background()
	seedArticle(t, repos, ctype.NewID(1), author, domain.StatusPublished)

	content := "改过的正文"
	res, err := svc.Update(ctx, app.UpdateArticleCmd{
		ScoreEnabled: true, AIComplianceEnabled: true,
		Actor: authorViewer(), Policy: domain.OpenWritePolicy(), ArticleID: ctype.NewID(1), Content: &content,
	})
	if err != nil || !res.Resubmitted || res.Article.Status() != domain.StatusPublished || res.Article.Visibility() != domain.VisibilityPendingReview {
		t.Fatalf("改已发布文章应重新判定: err=%v res=%+v", err, res)
	}
	if tasks, _ := repos.FakeReviews().ListPendingByArticle(ctx, ctype.NewID(1)); len(tasks) != 0 {
		t.Fatalf("同步路径不应建人工任务: %d", len(tasks))
	}
}

func TestUpdateFlows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("forbidden_for_stranger", func(t *testing.T) {
		svc, repos, _ := newService(t)
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusDraft)
		title := "改标题"
		_, err := svc.Update(ctx, app.UpdateArticleCmd{
			ScoreEnabled: true, AIComplianceEnabled: true,
			Actor: strangerViewer(), Policy: domain.OpenWritePolicy(), ArticleID: ctype.NewID(1), Title: &title,
		})
		if !errors.Is(err, domain.ErrArticleNotFound) {
			t.Fatalf("期望 ErrArticleNotFound，实际 %v", err)
		}
	})

	t.Run("noop_does_not_write", func(t *testing.T) {
		svc, repos, _ := newService(t)
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusDraft)
		same := "测试文章"
		res, err := svc.Update(ctx, app.UpdateArticleCmd{
			ScoreEnabled: true, AIComplianceEnabled: true,
			Actor: authorViewer(), Policy: domain.OpenWritePolicy(), ArticleID: ctype.NewID(1), Title: &same,
		})
		if err != nil || res.Changed || repos.FakeArticles().Calls("Update") != 0 {
			t.Fatalf("空操作不应写库: err=%v changed=%v calls=%d", err, res.Changed, repos.FakeArticles().Calls("Update"))
		}
	})

	t.Run("published_skip_examining_keeps_published", func(t *testing.T) {
		svc, repos, _ := newService(t)
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusPublished)
		content := "跳过审核站点上的正文改动"
		target := domain.StatusExamining
		res, err := svc.Update(ctx, app.UpdateArticleCmd{
			ScoreEnabled: true, AIComplianceEnabled: true,
			Actor: authorViewer(), Policy: domain.OpenWritePolicy(), ArticleID: ctype.NewID(1),
			Content: &content, TargetStatus: &target, SkipExamining: true,
		})
		if err != nil || !res.Changed || res.Article.Status() != domain.StatusPublished || res.Resubmitted {
			t.Fatalf("跳过审核更新异常: err=%v res=%+v", err, res)
		}
		if got, err := repos.FakeArticles().Find(ctx, ctype.NewID(1)); err != nil || got.Content() != content {
			t.Fatalf("正文未落库: err=%v got=%v", err, got)
		}
	})

	t.Run("visibility_only_no_rereview", func(t *testing.T) {
		svc, repos, _ := newService(t)
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusPublished)
		hidden := domain.VisibilityUserHidden
		res, err := svc.Update(ctx, app.UpdateArticleCmd{
			ScoreEnabled: true, AIComplianceEnabled: true,
			Actor: authorViewer(), Policy: domain.OpenWritePolicy(), ArticleID: ctype.NewID(1), Visibility: &hidden,
		})
		if err != nil || res.Resubmitted || res.Article.Status() != domain.StatusPublished {
			t.Fatalf("只改可见性不应重审: err=%v res=%+v", err, res)
		}
	})

	t.Run("back_to_draft_cancels_task", func(t *testing.T) {
		svc, repos, _ := newService(t)
		a := seedArticle(t, repos, ctype.NewID(1), author, domain.StatusExamining)
		repos.FakeReviews().Seed(apptest.NewTaskForTest(1, a.ID(), author, review.StatusPending))
		draft := domain.StatusDraft
		res, err := svc.Update(ctx, app.UpdateArticleCmd{
			ScoreEnabled: true, AIComplianceEnabled: true,
			Actor: authorViewer(), Policy: domain.OpenWritePolicy(), ArticleID: ctype.NewID(1), TargetStatus: &draft,
		})
		if err != nil || res.Article.Status() != domain.StatusDraft {
			t.Fatalf("退回草稿异常: err=%v res=%+v", err, res)
		}
		if pending, _ := repos.FakeReviews().ListPendingByArticle(ctx, ctype.NewID(1)); len(pending) != 0 {
			t.Fatalf("退回草稿应撤销待审任务: %d", len(pending))
		}
	})
}

// ── Examine ──

func TestExamineFlows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("requires_admin", func(t *testing.T) {
		svc, repos, _ := newService(t)
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusExamining)
		if _, err := svc.Examine(ctx, app.ExamineCmd{Actor: authorViewer(), ArticleID: ctype.NewID(1), Approve: true}); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("期望 ErrForbidden，实际 %v", err)
		}
	})

	t.Run("requires_examining_status", func(t *testing.T) {
		svc, repos, _ := newService(t)
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusDraft)
		if _, err := svc.Examine(ctx, app.ExamineCmd{Actor: adminViewer(), ArticleID: ctype.NewID(1), Approve: true}); !errors.Is(err, domain.ErrInvalidTransition) {
			t.Fatalf("期望 ErrInvalidTransition，实际 %v", err)
		}
	})

	t.Run("approve", func(t *testing.T) {
		svc, repos, _ := newService(t)
		a := seedArticle(t, repos, ctype.NewID(1), author, domain.StatusExamining)
		repos.FakeReviews().Seed(apptest.NewTaskForTest(1, a.ID(), author, review.StatusPending))
		got, err := svc.Examine(ctx, app.ExamineCmd{Actor: adminViewer(), ArticleID: ctype.NewID(1), Approve: true})
		if err != nil || got.Status() != domain.StatusPublished || got.ReviewedBy() == nil || *got.ReviewedBy() != admin {
			t.Fatalf("审核通过异常: err=%v got=%+v", err, got)
		}
		if task, err := repos.FakeReviews().Find(ctx, 1); err != nil || task.Status() != review.StatusApproved {
			t.Fatalf("任务应为 approved: err=%v task=%+v", err, task)
		}
		if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticlePublished {
			t.Fatalf("应发发布事件: %v", names)
		}
	})

	t.Run("reject", func(t *testing.T) {
		svc, repos, _ := newService(t)
		a := seedArticle(t, repos, ctype.NewID(1), author, domain.StatusExamining)
		repos.FakeReviews().Seed(apptest.NewTaskForTest(1, a.ID(), author, review.StatusPending))
		got, err := svc.Examine(ctx, app.ExamineCmd{
			Actor: adminViewer(), ArticleID: ctype.NewID(1), Approve: false,
			ReasonCode: review.ReasonIncomplete, ReasonNote: "缺示例代码",
		})
		if err != nil || got.Status() != domain.StatusRejected {
			t.Fatalf("审核拒绝异常: err=%v got=%+v", err, got)
		}
		if task, _ := repos.FakeReviews().Find(ctx, 1); task.ReasonCode() != review.ReasonIncomplete || task.ReasonNote() != "缺示例代码" {
			t.Fatalf("拒绝原因未记录: %q / %q", task.ReasonCode(), task.ReasonNote())
		}
	})
}

// ── Delete ──

func TestDeleteFlows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("cascade", func(t *testing.T) {
		svc, repos, _ := newService(t)
		a := seedArticle(t, repos, ctype.NewID(1), author, domain.StatusPublished)
		repos.FakeComments().Seed(a.ID(), 3)
		repos.FakeDiggs().Add(ctx, a.ID(), stranger)
		repos.FakeFavorites().SeedFolder(favorite.RestoreFolder(favorite.RestoreFolderParams{ID: ctype.NewID(1), UserID: stranger, Title: "默认", IsDefault: true}))
		repos.FakeTags().Seed(apptest.NewTagForTest(ctype.NewID(7), "Go", true))
		repos.FakeTags().SeedArticleTags(a.ID(), ctype.NewID(7))
		repos.FakeTops().Save(ctx, apptest.NewTopEntryForTest(stranger, a.ID()))

		res, err := svc.Delete(ctx, app.DeleteCmd{Actor: authorViewer(), ArticleID: ctype.NewID(1)})
		if err != nil || res.Comments != 3 || res.Diggs != 1 || res.ArticleTags != 1 {
			t.Fatalf("级联删除异常: err=%v res=%+v", err, res)
		}
		if _, err := repos.FakeArticles().Find(ctx, ctype.NewID(1)); !errors.Is(err, domain.ErrArticleNotFound) {
			t.Fatalf("删除后应查不到: %v", err)
		}
		if ad, _ := repos.FakeAuthorStats().Delta(author); ad != -1 {
			t.Fatalf("作者文章数应 -1: %d", ad)
		}
		if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticleDeleted {
			t.Fatalf("应发删除事件: %v", names)
		}
	})

	t.Run("stranger_forbidden_and_admin_allowed", func(t *testing.T) {
		svc, repos, _ := newService(t)
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusPublished)
		if _, err := svc.Delete(ctx, app.DeleteCmd{Actor: strangerViewer(), ArticleID: ctype.NewID(1)}); !errors.Is(err, domain.ErrArticleNotFound) {
			t.Fatalf("他人不能删: %v", err)
		}
		if _, err := repos.FakeArticles().Find(ctx, ctype.NewID(1)); err != nil {
			t.Fatalf("文章应仍存在: %v", err)
		}
		if _, err := svc.Delete(ctx, app.DeleteCmd{Actor: adminViewer(), ArticleID: ctype.NewID(1)}); err != nil {
			t.Fatalf("管理员应能删他人文章: %v", err)
		}
	})

	t.Run("rolls_back_on_comment_failure", func(t *testing.T) {
		svc, repos, tx := newService(t)
		a := seedArticle(t, repos, ctype.NewID(1), author, domain.StatusPublished)
		repos.FakeComments().Seed(a.ID(), 2)
		repos.FakeDiggs().Add(ctx, a.ID(), stranger)
		boom := errors.New("comment 模块挂了")
		repos.FakeComments().FailNext("DeleteByArticle", boom)
		if _, err := svc.Delete(ctx, app.DeleteCmd{Actor: authorViewer(), ArticleID: ctype.NewID(1)}); !errors.Is(err, boom) || tx.Rollbacks() != 1 {
			t.Fatalf("应回滚并透出错误: err=%v rb=%d", err, tx.Rollbacks())
		}
		if _, err := repos.FakeArticles().Find(ctx, ctype.NewID(1)); err != nil || repos.FakeDiggs().Count(ctype.NewID(1)) != 1 {
			t.Fatalf("回滚后文章和点赞应完整保留")
		}
		if ad, _ := repos.FakeAuthorStats().Delta(author); ad != 0 {
			t.Fatalf("回滚后作者统计不应变化: %d", ad)
		}
	})
}

// ── Detail / List / Interaction ──

func TestDetailListAndInteractions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("detail_and_list_visibility", func(t *testing.T) {
		svc, repos, _ := newService(t)
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusPublished)
		seedArticle(t, repos, ctype.NewID(2), author, domain.StatusDraft)
		if _, err := svc.Detail(ctx, ctype.NewID(2), domain.Anonymous(), false); !errors.Is(err, domain.ErrArticleNotFound) {
			t.Fatalf("匿名看草稿应报不存在: %v", err)
		}
		if _, err := svc.Detail(ctx, ctype.NewID(2), authorViewer(), false); err != nil {
			t.Fatalf("作者应能看自己草稿: %v", err)
		}
		repos.FakeCounters().Add(ctx, ctype.NewID(1), domain.Counters{View: 5, Digg: 2})
		repos.FakeDiggs().Add(ctx, ctype.NewID(1), stranger)
		view, err := svc.Detail(ctx, ctype.NewID(1), strangerViewer(), false)
		if err != nil || view.Article.Counters().View != 5 || !view.Digg || view.Author.Nickname != "作者" {
			t.Fatalf("详情合并计数/标记/作者异常: err=%v view=%+v", err, view)
		}
		views, total, err := svc.List(ctx, domain.Filter{}, domain.Page{Limit: 10}, domain.Anonymous())
		if err != nil || total != 1 || len(views) != 1 || views[0].Article.ID().Uint64() != 1 {
			t.Fatalf("匿名列表应仅见已发布 1 篇: err=%v total=%d", err, total)
		}
	})

	t.Run("favorite_unfavorite_and_self_reject", func(t *testing.T) {
		svc, repos, _ := newService(t)
		id := ctype.NewID(1)
		seedArticle(t, repos, id, author, domain.StatusPublished)

		if _, err := svc.Favorite(ctx, app.FavoriteCmd{Actor: authorViewer(), ArticleID: id}); !errors.Is(err, favorite.ErrSelfFavorite) {
			t.Fatalf("不能收藏自己文章: %v", err)
		}
		res, err := svc.Favorite(ctx, app.FavoriteCmd{Actor: strangerViewer(), ArticleID: id})
		if err != nil || !res.IsFavor || res.FavorCount != 1 || repos.FakeCounters().Get(id).Favor != 1 {
			t.Fatalf("收藏返回或计数异常: err=%v res=%+v", err, res)
		}
		if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticleFavorited {
			t.Fatalf("应发收藏事件: %v", names)
		}
		if _, err := svc.Favorite(ctx, app.FavoriteCmd{Actor: strangerViewer(), ArticleID: id}); !errors.Is(err, favorite.ErrItemExists) {
			t.Fatalf("重复收藏应报 ErrItemExists: %v", err)
		}
		res, err = svc.Unfavorite(ctx, app.FavoriteCmd{Actor: strangerViewer(), ArticleID: id})
		if err != nil || res.IsFavor || res.FavorCount != 0 || repos.FakeCounters().Get(id).Favor != 0 {
			t.Fatalf("取消收藏返回或计数异常: err=%v res=%+v", err, res)
		}
	})

	t.Run("digg_toggle", func(t *testing.T) {
		svc, repos, _ := newService(t)
		id := ctype.NewID(1)
		seedArticle(t, repos, id, author, domain.StatusPublished)
		liked, err := svc.Digg(ctx, app.DiggCmd{Actor: strangerViewer(), ArticleID: id, Liked: true})
		if err != nil || !liked.IsDigg || liked.DiggCount != 1 || repos.FakeCounters().Get(id).Digg != 1 {
			t.Fatalf("点赞异常: err=%v res=%+v", err, liked)
		}
		if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticleDigg {
			t.Fatalf("应发点赞事件: %v", names)
		}
		liked, err = svc.Digg(ctx, app.DiggCmd{Actor: strangerViewer(), ArticleID: id, Liked: false})
		if err != nil || liked.IsDigg || repos.FakeCounters().Get(id).Digg != 0 || len(repos.FakeOutbox().Names()) != 1 {
			t.Fatalf("取消点赞异常: err=%v res=%+v outbox=%v", err, liked, repos.FakeOutbox().Names())
		}
	})

	t.Run("record_view_history_logged_in_only", func(t *testing.T) {
		svc, repos, _ := newService(t)
		id := ctype.NewID(1)
		seedArticle(t, repos, id, author, domain.StatusPublished)
		if err := svc.RecordView(ctx, id, domain.Anonymous()); err != nil || repos.FakeCounters().Get(id).View != 1 {
			t.Fatalf("匿名浏览异常: err=%v view=%d", err, repos.FakeCounters().Get(id).View)
		}
		if recs, err := svc.ListViewHistory(ctx, strangerViewer(), app.ViewHistoryQuery{Limit: 10}, false); err != nil || len(recs.Records) != 0 {
			t.Fatalf("匿名浏览不应写历史: err=%v len=%d", err, len(recs.Records))
		}
		if err := svc.RecordView(ctx, id, strangerViewer()); err != nil {
			t.Fatalf("登录浏览失败: %v", err)
		}
		if recs, err := svc.ListViewHistory(ctx, strangerViewer(), app.ViewHistoryQuery{Limit: 10}, false); err != nil || len(recs.Records) != 1 || recs.Records[0].ArticleID().Uint64() != 1 {
			t.Fatalf("登录浏览应写历史: err=%v recs=%+v", err, recs)
		}
	})
}
