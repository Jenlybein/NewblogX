package app

import (
	"fmt"
	"strings"
	"testing"

	articleapp "myblogx/internal/article/app"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"
)

func TestFilterDraftedNotice(t *testing.T) {
	db := testutil.SetupSQLite(t, &schema.ArticleRow{}, &schema.ArticleMessageRow{}, &schema.OutboxRow{})
	articleID := ctype.NewID(304000000000000001)
	seedOutboxArticle(t, db, schema.ArticleRow{
		BaseRow: schema.BaseRow{ID: articleID}, Title: "一篇学术讨论", AuthorID: ctype.NewID(304000000000000002),
	})

	sent := dispatchArticleOutbox(t, db, articleapp.EventArticleFilterDrafted, articleID, 1).All()
	if len(sent) != 1 {
		t.Fatalf("应给作者发一条退回草稿通知，实际 %d 条", len(sent))
	}
	notice := sent[0]
	for _, want := range []string{"已退回草稿", "配额", "一篇学术讨论"} {
		if !strings.Contains(notice.Content, want) {
			t.Fatalf("正文缺少 %q: %q", want, notice.Content)
		}
	}
	for _, leak := range []string{"代开发票", "拦截词", "观察词", "drugs", "block_action"} {
		if strings.Contains(notice.Content, leak) {
			t.Fatalf("正文不能泄露 %q: %q", leak, notice.Content)
		}
	}
	if want := fmt.Sprintf("/article/%d", articleID.Uint64()); notice.LinkHref != want {
		t.Fatalf("链接=%q want=%q", notice.LinkHref, want)
	}
}

func TestFilterDraftedNoticeIsIdempotent(t *testing.T) {
	db := testutil.SetupSQLite(t, &schema.ArticleRow{}, &schema.ArticleMessageRow{}, &schema.OutboxRow{})
	articleID := ctype.NewID(304000000000000011)
	seedOutboxArticle(t, db, schema.ArticleRow{
		BaseRow: schema.BaseRow{ID: articleID}, Title: "另一篇讨论", AuthorID: ctype.NewID(304000000000000012),
	})
	if got := len(dispatchArticleOutbox(t, db, articleapp.EventArticleFilterDrafted, articleID, 2).All()); got != 1 {
		t.Fatalf("重复投递只能产生一条通知，实际 %d 条", got)
	}
}
