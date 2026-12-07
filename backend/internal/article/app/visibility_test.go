package app_test

import (
	"context"
	"errors"
	"testing"

	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/favorite"
	"myblogx/internal/article/domain/hottop"
	"myblogx/internal/article/domain/viewhistory"
	"myblogx/internal/kernel/ctype"
)

const adminAuthorID = ctype.ID("300")

func TestDetailHidesNonAdminAuthorWhenSwitchOff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, repos, _ := newService(t)
	repos.FakeUsers().Seed(app.AuthorView{ID: adminAuthorID, Nickname: "管理员作者", Admin: true})
	seedArticle(t, repos, ctype.NewID(1), author, domain.StatusPublished)
	seedArticle(t, repos, ctype.NewID(2), adminAuthorID, domain.StatusPublished)

	cases := []struct {
		name             string
		id               ctype.ID
		onlyAdminAuthors bool
		viewer           domain.Viewer
		wantNotFound     bool
	}{
		{"开关打开×普通作者×路人", ctype.NewID(1), false, strangerViewer(), false},
		{"开关打开×普通作者×匿名", ctype.NewID(1), false, domain.Anonymous(), false},
		{"开关关闭×普通作者×路人", ctype.NewID(1), true, strangerViewer(), true},
		{"开关关闭×普通作者×匿名", ctype.NewID(1), true, domain.Anonymous(), true},
		{"开关关闭×普通作者×作者本人", ctype.NewID(1), true, authorViewer(), false},
		{"开关关闭×普通作者×管理员读者无例外", ctype.NewID(1), true, adminViewer(), true},
		{"开关关闭×管理员作者×路人", ctype.NewID(2), true, strangerViewer(), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			view, err := svc.Detail(ctx, domain.ArticleID(c.id), c.viewer, c.onlyAdminAuthors)
			if c.wantNotFound {
				if !errors.Is(err, domain.ErrArticleNotFound) {
					t.Fatalf("应返回文章不存在，实际 err=%v view=%+v", err, view)
				}
				return
			}
			if err != nil || view == nil || view.Article.ID() != domain.ArticleID(c.id) {
				t.Fatalf("应读到文章 %s，实际 err=%v view=%+v", c.id, err, view)
			}
		})
	}
}

func TestReadSurfacesThreadOnlyAdminAuthorsFlag(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	folderID := ctype.NewID(10)

	for _, onlyAdmin := range []bool{false, true} {
		svc, repos, _ := newService(t)
		repos.FakeFavorites().SeedFolder(favorite.RestoreFolder(favorite.RestoreFolderParams{
			ID: folderID, UserID: author, Title: "默认收藏夹", IsDefault: true,
		}))
		if err := repos.FakeFavorites().SaveItem(ctx, favorite.RestoreItem(favorite.RestoreItemParams{
			ArticleID: domain.ArticleID(ctype.NewID(1)), UserID: author, FolderID: folderID, ArticleTitle: "被收藏的文章", AuthorID: author,
		})); err != nil {
			t.Fatalf("预置收藏失败: %v", err)
		}
		if _, _, err := svc.ListFavoriteItems(ctx, authorViewer(), folderID, domain.Page{Limit: 10}, onlyAdmin); err != nil {
			t.Fatalf("列收藏内容失败: %v", err)
		}
		if got := repos.FakeFavorites().ListItemsOnlyAdminAuthors(); got != onlyAdmin {
			t.Fatalf("favorites onlyAdmin=%v want=%v", got, onlyAdmin)
		}

		if err := repos.FakeHistory().Upsert(ctx, viewhistory.NewRecord(author, domain.ArticleID(ctype.NewID(1)), apptest.DefaultTime)); err != nil {
			t.Fatalf("预置浏览历史失败: %v", err)
		}
		if _, err := svc.ListViewHistory(ctx, authorViewer(), app.ViewHistoryQuery{Limit: 10}, onlyAdmin); err != nil {
			t.Fatalf("列浏览历史失败: %v", err)
		}
		if got := repos.FakeHistory().ListOnlyAdminAuthors(); got != onlyAdmin {
			t.Fatalf("history onlyAdmin=%v want=%v", got, onlyAdmin)
		}

		repos.FakeHotTops().SeedCards(hottop.Card{ArticleID: domain.ArticleID(ctype.NewID(1)), Title: "置顶卡片"})
		cards, err := svc.ListHotTopCards(ctx, onlyAdmin)
		if err != nil || len(cards) != 1 || repos.FakeHotTops().ListCardsOnlyAdminAuthors() != onlyAdmin {
			t.Fatalf("hottop err=%v len=%d flag=%v want=%v", err, len(cards), repos.FakeHotTops().ListCardsOnlyAdminAuthors(), onlyAdmin)
		}
	}
}
