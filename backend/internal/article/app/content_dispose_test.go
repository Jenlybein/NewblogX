package app_test

import (
	"context"
	"strings"
	"testing"

	"myblogx/internal/apperr"
	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/kernel/ctype"
)

func assertLandingRejected(t *testing.T, repos *apptest.Repos) *domain.Article {
	t.Helper()
	ids := repos.FakeArticles().IDs()
	if len(ids) != 1 {
		t.Fatalf("命中 reject 的文章应当落库，实际 %d 篇", len(ids))
	}
	stored, err := repos.FakeArticles().Find(context.Background(), ids[0])
	if err != nil {
		t.Fatalf("读文章失败: %v", err)
	}
	if stored.Status() != domain.StatusRejected {
		t.Fatalf("应落 StatusRejected，实际 %s", stored.Status())
	}
	return stored
}

func assertNoPublishEvent(t *testing.T, repos *apptest.Repos) {
	t.Helper()
	if names := repos.FakeOutbox().Names(); len(names) != 0 && (len(names) != 1 || names[0] == app.EventArticlePublished) {
		t.Fatalf("被拒文章不应发发布类事件，实际 %v", names)
	}
}

func TestCreateRejectsMaskedBlockTier(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		word          string
		title         string
		content       string
		status        domain.Status
		skipExamining bool
	}{
		{"submit", "代开发票", "关于代开发票的科普", "代开发票是违法行为，请勿尝试", domain.StatusExamining, false},
		{"draft", "冰毒", "冰毒科普", "本文讨论冰毒", domain.StatusDraft, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filter := &fakeTextFilter{words: []string{tc.word}, maskedBlockTier: true}
			svc, repos := newFilteredService(t, filter)
			created, err := svc.Create(context.Background(), newFilteredCreateCmd(tc.title, tc.content, tc.status, tc.skipExamining))
			if !apperr.IsCode(err, apperr.CodeArticleRiskRejected) {
				t.Fatalf("命中 reject 必须报内容检查未通过，实际 %v", err)
			}
			if created != nil {
				t.Fatalf("被拒提交不应返回创建结果: %+v", created)
			}
			assertLandingRejected(t, repos)
			assertNoPublishEvent(t, repos)
			if len(filter.calls) == 0 {
				t.Fatal("过滤端口应被调用过")
			}
		})
	}
}

func TestUpdateRejectsMaskedBlockTier(t *testing.T) {
	t.Parallel()
	filter := &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true}
	svc, repos := newFilteredService(t, filter)
	seedArticle(t, repos, ctype.NewID(1), author, domain.StatusDraft)

	blockedText := "代开发票找我"
	_, err := svc.Update(context.Background(), app.UpdateArticleCmd{
		ScoreEnabled: true, AIComplianceEnabled: true,
		Actor: authorViewer(), Policy: domain.OpenWritePolicy(),
		ArticleID: ctype.NewID(1), Content: &blockedText,
	})
	if !apperr.IsCode(err, apperr.CodeArticleRiskRejected) {
		t.Fatalf("命中 reject 的更新必须报错，实际 %v", err)
	}
	stored := assertLandingRejected(t, repos)
	if strings.Contains(stored.Content(), "代开发票") {
		t.Fatalf("入库正文不应含命中词原文: %q", stored.Content())
	}
	assertNoPublishEvent(t, repos)
	if len(filter.calls) == 0 {
		t.Fatal("过滤端口应被调用过")
	}
}

func TestUpdateWatchOnlyAndForeignArticle(t *testing.T) {
	t.Parallel()
	t.Run("watch_only_still_saves", func(t *testing.T) {
		svc, repos := newFilteredService(t, &fakeTextFilter{words: []string{"加微信"}})
		seedArticle(t, repos, ctype.NewID(1), author, domain.StatusDraft)
		promoted := "想合作请加微信"
		res, err := svc.Update(context.Background(), app.UpdateArticleCmd{
			ScoreEnabled: true, AIComplianceEnabled: true,
			Actor: authorViewer(), Policy: domain.OpenWritePolicy(),
			ArticleID: ctype.NewID(1), Content: &promoted,
		})
		if err != nil || res.FilteredCount != 1 {
			t.Fatalf("watch 命中应照常保存且 filtered_count=1: err=%v res=%+v", err, res)
		}
		if stored, err := repos.FakeArticles().Find(context.Background(), ctype.NewID(1)); err != nil || stored.Content() != "想合作请***" {
			t.Fatalf("watch 命中应打星入库: err=%v stored=%v", err, stored)
		}
	})
	t.Run("foreign_article_does_not_leak_word_table", func(t *testing.T) {
		svc, repos := newFilteredService(t, &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true})
		seedArticle(t, repos, ctype.NewID(1), stranger, domain.StatusDraft)
		blockedText := "代开发票找我"
		_, err := svc.Update(context.Background(), app.UpdateArticleCmd{
			ScoreEnabled: true, AIComplianceEnabled: true,
			Actor: authorViewer(), Policy: domain.OpenWritePolicy(),
			ArticleID: ctype.NewID(1), Content: &blockedText,
		})
		if !apperr.IsCode(err, apperr.CodeArticleNotFound) || repos.FakeArticles().Calls("Update") != 0 {
			t.Fatalf("他人文章应报 not_found 且不触发 Update: err=%v calls=%d", err, repos.FakeArticles().Calls("Update"))
		}
	})
}

func TestCreateRejectsMaskedBlockTierWithoutRefundingQuota(t *testing.T) {
	t.Parallel()
	filter := &fakeTextFilter{words: []string{"代开发票"}, maskedBlockTier: true}
	repos := apptest.NewRepos()
	quota := apptest.NewSubmitQuota(15)
	svc := app.New(apptest.NewTx(repos), apptest.NewClock(apptest.DefaultTime), apptest.NewIDGen(1000), quota, nil, nil).
		WithFilterDisposition(func() app.FilterDisposition {
			return app.FilterDisposition{Block: app.HitReject, Watch: app.HitRelease}
		}).
		WithContentFilter(fakeArticleTextFilter{inner: filter}).
		WithCollectionContentFilter(fakeCollectionTextFilter{inner: filter})
	repos.FakeUsers().Seed(app.AuthorView{ID: author, Nickname: "作者", Username: "u100"})
	repos.FakeCategories().Seed()

	_, err := svc.Create(context.Background(), newFilteredCreateCmd("关于代开发票的科普", "代开发票是违法行为", domain.StatusExamining, false))
	if !apperr.IsCode(err, apperr.CodeArticleRiskRejected) {
		t.Fatalf("命中 reject 必须报错，实际 %v", err)
	}
	if got := quota.Used(author); got != 1 {
		t.Fatalf("被拒提交不应归还配额，实际 Used=%d", got)
	}
	assertLandingRejected(t, repos)
}
