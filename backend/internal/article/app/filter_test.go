package app_test

import (
	"context"
	"errors"
	"testing"

	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
)

type fakeTextFilter struct {
	words           []string
	calls           []string
	broken          bool
	maskedBlockTier bool
}

func (f *fakeTextFilter) apply(text string) (app.FilteredText, error) {
	f.calls = append(f.calls, text)
	if f.broken {
		return app.FilteredText{}, errors.New("filter broken")
	}
	out := []rune(text)
	count := 0
	for _, w := range f.words {
		word := []rune(w)
		for i := 0; i+len(word) <= len(out); i++ {
			if string(out[i:i+len(word)]) != w {
				continue
			}
			for j := range word {
				out[i+j] = '*'
			}
			count++
		}
	}
	return app.FilteredText{Masked: string(out), FilteredCount: count, BlockTierMasked: f.maskedBlockTier}, nil
}

type fakeArticleTextFilter struct{ inner *fakeTextFilter }

func (f fakeArticleTextFilter) FilterArticleText(_ context.Context, in app.FilterText) (app.FilteredText, error) {
	return f.inner.apply(in.Text)
}

type fakeCollectionTextFilter struct{ inner *fakeTextFilter }

func (f fakeCollectionTextFilter) FilterCollectionText(_ context.Context, in app.FilterText) (app.FilteredText, error) {
	return f.inner.apply(in.Text)
}

func newFilteredService(t *testing.T, filter *fakeTextFilter) (*app.Service, *apptest.Repos) {
	t.Helper()
	svc, repos := newModerationService(t, nil)
	block := app.HitRelease
	if filter.maskedBlockTier {
		block = app.HitReject
	}
	svc.WithFilterDisposition(func() app.FilterDisposition {
		return app.FilterDisposition{Block: block, Watch: app.HitRelease}
	}).
		WithContentFilter(fakeArticleTextFilter{inner: filter}).
		WithCollectionContentFilter(fakeCollectionTextFilter{inner: filter})
	return svc, repos
}

func newFilteredCreateCmd(title, content string, status domain.Status, skipExamining bool) app.CreateArticleCmd {
	return app.CreateArticleCmd{
		ScoreEnabled: true, AIComplianceEnabled: true,
		Actor: authorViewer(), Policy: domain.OpenWritePolicy(),
		Title: title, Content: content, TargetStatus: status, SkipExamining: skipExamining,
	}
}

func TestCreateContentFilterBehavior(t *testing.T) {
	t.Parallel()
	t.Run("masks_draft_title_and_content", func(t *testing.T) {
		svc, _ := newFilteredService(t, &fakeTextFilter{words: []string{"冰毒"}})
		created, err := svc.Create(context.Background(), newFilteredCreateCmd("关于冰毒的科普", "本文讨论冰毒成瘾", domain.StatusDraft, true))
		if err != nil || created.FilteredCount != 2 || created.Article.Title() != "关于**的科普" || created.Article.Content() != "本文讨论**成瘾" {
			t.Fatalf("草稿过滤结果异常: err=%v created=%+v", err, created)
		}
	})
	t.Run("masked_words_still_pass_submit_when_disposition_off", func(t *testing.T) {
		svc, repos := newFilteredService(t, &fakeTextFilter{words: []string{"代开发票"}})
		created, err := svc.Create(context.Background(), newFilteredCreateCmd("关于代开发票的科普", "代开发票是违法行为，请勿尝试", domain.StatusExamining, false))
		if err != nil || created.FilteredCount != 2 || created.Article.Title() != "关于****的科普" || created.Article.Content() != "****是违法行为，请勿尝试" {
			t.Fatalf("替换后提交异常: err=%v created=%+v", err, created)
		}
		stored, err := repos.FakeArticles().Find(context.Background(), created.Article.ID())
		if err != nil || stored.Status() != domain.StatusPublished || stored.Visibility() != domain.VisibilityPendingReview ||
			stored.Title() != "关于****的科普" || stored.Content() != "****是违法行为，请勿尝试" {
			t.Fatalf("落库状态或文本异常: err=%v stored=%+v", err, stored)
		}
		if names := repos.FakeOutbox().Names(); len(names) != 1 || names[0] != app.EventArticlePublished {
			t.Fatalf("应发一条 article.published，实际 %v", names)
		}
		if tasks, _ := repos.FakeReviews().ListPendingByArticle(context.Background(), stored.ID()); len(tasks) != 0 {
			t.Fatalf("已替换文章不应建同步人工任务，实际 %d 条", len(tasks))
		}
	})
	t.Run("fail_open_when_filter_broken", func(t *testing.T) {
		svc, _ := newFilteredService(t, &fakeTextFilter{words: []string{"冰毒"}, broken: true})
		created, err := svc.Create(context.Background(), newFilteredCreateCmd("冰毒", "冰毒", domain.StatusDraft, true))
		if err != nil || created.Article.Title() != "冰毒" || created.FilteredCount != 0 {
			t.Fatalf("过滤失败应按原文落库: err=%v created=%+v", err, created)
		}
	})
}

func TestCreateCollectionFiltersTitleAndDescription(t *testing.T) {
	t.Parallel()
	filter := &fakeTextFilter{words: []string{"博彩"}}
	svc, _ := newFilteredService(t, filter)
	if _, err := svc.CreateCollection(context.Background(), app.CreateCollectionCmd{
		Actor: adminViewer(), Title: "博彩合集", Description: "关于博彩的一切", Displayed: true,
	}); err != nil {
		t.Fatalf("创建合集应成功: %v", err)
	}
	if len(filter.calls) != 2 || filter.calls[0] == "" || filter.calls[1] == "" {
		t.Fatalf("合集应过滤非空标题与描述各一次: %v", filter.calls)
	}
}
