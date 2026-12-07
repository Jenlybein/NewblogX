package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"myblogx/internal/apperr"
	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/article/domain/taxonomy"
	"myblogx/internal/kernel/ctype"
)

func newAuthorCategory(id domain.CategoryID, userID domain.UserID, title string) *taxonomy.Category {
	return taxonomy.RestoreCategory(id, userID, title)
}

func seedCategorizedArticle(t *testing.T, repos *apptest.Repos, id uint64, categoryID domain.CategoryID) *domain.Article {
	t.Helper()
	a := apptest.NewArticle().ID(ctype.NewID(id)).Author(author).Status(domain.StatusPublished).Category(categoryID).Build()
	repos.FakeArticles().Seed(a)
	return a
}

func TestCategoryCRUDAndOwnership(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("trim_attach_and_create_article", func(t *testing.T) {
		svc, repos, tx := newService(t)
		saved, err := svc.SaveCategory(ctx, authorViewer(), "", "  前端  ")
		if err != nil || saved.Title() != "前端" || saved.UserID() != author || tx.Commits() != 1 {
			t.Fatalf("新建分类异常: err=%v saved=%+v commits=%d", err, saved, tx.Commits())
		}
		list, err := svc.ListCategories(ctx, authorViewer(), "")
		if err != nil || len(list) != 1 || list[0].ID() != saved.ID() || repos.FakeCategories().Calls("Save") != 1 {
			t.Fatalf("分类列表异常: err=%v list=%v", err, list)
		}
		cid := saved.ID()
		cmd := baseCreateCmd("用新分类的文章", "正文", domain.StatusDraft, false)
		cmd.CategoryID = &cid
		res, err := svc.Create(ctx, cmd)
		if err != nil || res.Article.CategoryID() == nil || *res.Article.CategoryID() != cid {
			t.Fatalf("用新建分类建文章异常: err=%v res=%+v", err, res)
		}
	})

	t.Run("duplicate_blank_login_and_per_author_unique", func(t *testing.T) {
		svc, repos, tx := newService(t)
		repos.FakeCategories().Seed(newAuthorCategory(domain.CategoryID(ctype.NewID(1)), author, "前端"))

		_, err := svc.SaveCategory(ctx, authorViewer(), "", "前端")
		if !errors.Is(err, taxonomy.ErrTitleDuplicated) || !apperr.IsCode(err, apperr.CodeTaxonomyTitleExists) ||
			err.Error() != "名称重复" || repos.FakeCategories().Calls("Save") != 0 || tx.Rollbacks() != 1 {
			t.Fatalf("重名分类错误或回滚异常: err=%v calls=%d rb=%d", err, repos.FakeCategories().Calls("Save"), tx.Rollbacks())
		}
		for _, blank := range []string{"", "   ", "\t\n"} {
			if _, err := svc.SaveCategory(ctx, authorViewer(), "", blank); !errors.Is(err, taxonomy.ErrTitleRequired) {
				t.Fatalf("空标题 %q 期望 ErrTitleRequired，实际 %v", blank, err)
			}
		}
		if _, err := svc.SaveCategory(ctx, domain.Anonymous(), "", "前端"); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("匿名用户期望 ErrForbidden，实际 %v", err)
		}
		if saved, err := svc.SaveCategory(ctx, strangerViewer(), "", "前端"); err != nil || saved.UserID() != stranger {
			t.Fatalf("另一作者同名分类应成功: err=%v saved=%+v", err, saved)
		}
	})

	t.Run("delete_detaches_articles_and_rejects_foreign", func(t *testing.T) {
		svc, repos, tx := newService(t)
		doomed := newAuthorCategory(domain.CategoryID(ctype.NewID(7)), author, "要删掉的分类")
		kept := newAuthorCategory(domain.CategoryID(ctype.NewID(8)), author, "留着的分类")
		foreign := newAuthorCategory(domain.CategoryID(ctype.NewID(9)), stranger, "别人的分类")
		repos.FakeCategories().Seed(doomed, kept, foreign)
		first := seedCategorizedArticle(t, repos, 11, doomed.ID())
		second := seedCategorizedArticle(t, repos, 12, doomed.ID())
		untouched := seedCategorizedArticle(t, repos, 13, kept.ID())
		foreignArt := seedCategorizedArticle(t, repos, 14, foreign.ID())

		deleted, err := svc.DeleteCategories(ctx, authorViewer(), []domain.CategoryID{doomed.ID()})
		if err != nil || deleted != 1 || tx.Commits() != 1 {
			t.Fatalf("删除自己分类异常: err=%v deleted=%d commits=%d", err, deleted, tx.Commits())
		}
		for _, a := range []*domain.Article{first, second} {
			if s, err := repos.FakeArticles().Find(ctx, a.ID()); err != nil || s.CategoryID() != nil {
				t.Fatalf("文章 %s 应变为未分类: err=%v cat=%v", a.ID(), err, s.CategoryID())
			}
		}
		if s, err := repos.FakeArticles().Find(ctx, untouched.ID()); err != nil || s.CategoryID() == nil || *s.CategoryID() != kept.ID() {
			t.Fatalf("其他分类文章不应受影响: err=%v cat=%v", err, s.CategoryID())
		}
		if _, err := repos.FakeCategories().Find(ctx, doomed.ID()); !errors.Is(err, taxonomy.ErrCategoryNotFound) {
			t.Fatalf("删除后应查不到分类: %v", err)
		}

		if del, err := svc.DeleteCategories(ctx, authorViewer(), []domain.CategoryID{foreign.ID()}); !errors.Is(err, taxonomy.ErrCategoryNotFound) || del != 0 || tx.Rollbacks() != 1 {
			t.Fatalf("删他人分类应拒绝并回滚: del=%d err=%v rb=%d", del, err, tx.Rollbacks())
		}
		if s, err := repos.FakeArticles().Find(ctx, foreignArt.ID()); err != nil || s.CategoryID() == nil || *s.CategoryID() != foreign.ID() {
			t.Fatalf("被拒删除不应动他人文章归属")
		}
		if _, err := svc.SaveCategory(ctx, authorViewer(), foreign.ID(), "改个名字"); !errors.Is(err, taxonomy.ErrCategoryNotFound) {
			t.Fatalf("改他人分类应拒绝: %v", err)
		}
		if c, err := repos.FakeCategories().Find(ctx, foreign.ID()); err != nil || c.Title() != "别人的分类" {
			t.Fatalf("他人分类标题不应被修改")
		}
	})
}

func TestHandleReviewTaskRejectRequiresEnum(t *testing.T) {
	t.Parallel()
	svc, repos, _ := newService(t)
	ctx := context.Background()
	a := seedArticle(t, repos, ctype.NewID(1), author, domain.StatusExamining)
	repos.FakeReviews().Seed(apptest.NewTaskForTest(1, a.ID(), author, review.StatusPending))

	cases := []struct {
		name     string
		code     review.ReasonCode
		note     string
		wantCode apperr.Code
	}{
		{"没选枚举", "", "内容不完整", apperr.CodeArticleReviewReasonInvalid},
		{"词表之外的值", "too_short", "", apperr.CodeArticleReviewReasonInvalid},
		{"其他原因不补说明", review.ReasonOther, "   ", apperr.CodeArticleReviewReasonRequired},
		{"说明超长", review.ReasonQuality, strings.Repeat("长", review.ReasonNoteMaxLen+1), apperr.CodeArticleReviewReasonTooLong},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := svc.HandleReviewTask(ctx, adminViewer(), ctype.NewID(1), false, c.code, c.note, testQualityGate())
			if !apperr.IsCode(err, c.wantCode) {
				t.Fatalf("期望 %s，实际 %v", c.wantCode, err)
			}
		})
	}
	if got, _ := repos.FakeArticles().Find(ctx, ctype.NewID(1)); got.Status() != domain.StatusExamining {
		t.Fatalf("被拒驳回不应改文章状态: %s", got.Status())
	}
	if task, _ := repos.FakeReviews().Find(ctx, 1); task.Status() != review.StatusPending || len(repos.FakeOutbox().Names()) != 0 {
		t.Fatalf("被拒驳回不应动任务状态或发事件")
	}
}

func TestReviewTaskHandleContentAndQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("reject_stores_enum_and_trimmed_note", func(t *testing.T) {
		svc, repos, _ := newService(t)
		a := seedArticle(t, repos, ctype.NewID(1), author, domain.StatusExamining)
		repos.FakeReviews().Seed(apptest.NewTaskForTest(1, a.ID(), author, review.StatusPending))
		if _, err := svc.HandleReviewTask(ctx, adminViewer(), ctype.NewID(1), false, review.ReasonIncomplete, "  缺少示例代码\n", testQualityGate()); err != nil {
			t.Fatalf("驳回失败: %v", err)
		}
		task, _ := repos.FakeReviews().Find(ctx, 1)
		if task.ReasonCode() != review.ReasonIncomplete || task.ReasonNote() != "缺少示例代码" || task.Status() != review.StatusRejected {
			t.Fatalf("驳回任务记录异常: %+v", task)
		}
		if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticleRejected {
			t.Fatalf("应发驳回事件: %v", names)
		}
	})

	t.Run("reject_only_enum_and_approve_clears_reason", func(t *testing.T) {
		svc, repos, _ := newService(t)
		a := seedArticle(t, repos, ctype.NewID(1), author, domain.StatusExamining)
		repos.FakeReviews().Seed(apptest.NewTaskForTest(1, a.ID(), author, review.StatusPending))
		if _, err := svc.HandleReviewTask(ctx, adminViewer(), ctype.NewID(1), false, review.ReasonQuality, "", testQualityGate()); err != nil {
			t.Fatalf("仅枚举驳回失败: %v", err)
		}
		if task, _ := repos.FakeReviews().Find(ctx, 1); task.ReasonCode() != review.ReasonQuality || task.ReasonNote() != "" {
			t.Fatalf("仅枚举驳回记录异常: %q / %q", task.ReasonCode(), task.ReasonNote())
		}

		svc2, repos2, _ := newService(t)
		a2 := seedArticle(t, repos2, ctype.NewID(1), author, domain.StatusExamining)
		repos2.FakeReviews().Seed(apptest.NewTaskForTest(1, a2.ID(), author, review.StatusPending))
		if _, err := svc2.HandleReviewTask(ctx, adminViewer(), ctype.NewID(1), true, review.ReasonOther, "不该被记录", testQualityGate()); err != nil {
			t.Fatalf("通过不应要求原因: %v", err)
		}
		if got, _ := repos2.FakeArticles().Find(ctx, ctype.NewID(1)); got.Status() != domain.StatusPublished {
			t.Fatalf("通过后应已发布: %s", got.Status())
		}
		if task, _ := repos2.FakeReviews().Find(ctx, 1); task.Status() != review.StatusApproved || task.Reason() != "" {
			t.Fatalf("通过后任务状态或原因异常: status=%s reason=%q", task.Status(), task.Reason())
		}
	})

	t.Run("review_content_and_queue_edge_cases", func(t *testing.T) {
		svc, repos, _ := newService(t)
		if views, total, err := svc.ListReviewTasks(ctx, adminViewer(), nil, app.ReviewSortCreatedAt, testQualityGate(), domain.Page{}); err != nil || total != 0 || len(views) != 0 {
			t.Fatalf("空队列异常: err=%v total=%d len=%d", err, total, len(views))
		}
		a := apptest.NewArticle().ID(ctype.NewID(1)).Author(author).Status(domain.StatusExamining).Title("待审稿").Content("<p>第一段</p><p>第二段</p>").Build()
		repos.FakeArticles().Seed(a)
		repos.FakeReviews().Seed(apptest.NewTaskForTest(1, a.ID(), author, review.StatusPending))
		repos.FakeReviews().Seed(apptest.NewTaskForTest(2, ctype.NewID(404), author, review.StatusPending))

		if body, err := svc.ReviewTaskContent(ctx, adminViewer(), ctype.NewID(1)); err != nil || body != a.Content() {
			t.Fatalf("读审核正文异常: err=%v body=%q", err, body)
		}
		if body, err := svc.ReviewTaskContent(ctx, adminViewer(), ctype.NewID(2)); err != nil || body != "" {
			t.Fatalf("已删文章正文应为空串: err=%v body=%q", err, body)
		}
		if _, err := svc.ReviewTaskContent(ctx, domain.NormalUser(author), ctype.NewID(1)); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("非管理员读正文应报 ErrForbidden: %v", err)
		}
		views, total, err := svc.ListReviewTasks(ctx, adminViewer(), nil, app.ReviewSortCreatedAt, testQualityGate(), domain.Page{Limit: 10})
		if err != nil || total != 2 || len(views) != 2 {
			t.Fatalf("含已删文章队列应容错返回: err=%v total=%d len=%d", err, total, len(views))
		}
	})
}
