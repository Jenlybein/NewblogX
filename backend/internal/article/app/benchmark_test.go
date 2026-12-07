package app_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/hottop"
	"myblogx/internal/article/domain/taxonomy"
	"myblogx/internal/kernel/ctype"
)

func seedBenchArticleService(b *testing.B, count int) (*app.Service, *apptest.Repos, *apptest.Tx) {
	b.Helper()
	repos := apptest.NewRepos()
	tx := apptest.NewTx(repos)
	svc := app.New(tx, apptest.NewClock(apptest.DefaultTime), apptest.NewIDGen(10000), nil, nil, nil)

	for a := uint64(1); a <= 3; a++ {
		uid := ctype.NewID(100 + a)
		repos.FakeUsers().Seed(app.AuthorView{
			ID:       uid,
			Nickname: fmt.Sprintf("作者%d", a),
			Username: fmt.Sprintf("author%d", a),
			Admin:    a == 1,
		})
	}
	for c := uint64(1); c <= 12; c++ {
		cid := ctype.NewID(200 + c)
		repos.FakeCategories().Seed(taxonomy.RestoreCategory(cid, ctype.NewID(101), fmt.Sprintf("分类%d", c)))
	}
	for t := uint64(1); t <= 6; t++ {
		tid := ctype.NewID(300 + t)
		repos.FakeTags().Seed(taxonomy.RestoreTag(taxonomy.RestoreTagParams{
			ID:      tid,
			Title:   fmt.Sprintf("标签%d", t),
			Enabled: true,
		}))
	}

	body := strings.Repeat("这是一篇真实长度的博客正文段落，用于基准测试。\n\n", 40)
	var cards []hottop.Card
	for i := uint64(1); i <= uint64(count); i++ {
		aid := ctype.NewID(1000 + i)
		uid := ctype.NewID(101 + (i % 3))
		cid := ctype.NewID(201 + (i % 12))
		tid1 := ctype.NewID(301 + (i % 6))
		tid2 := ctype.NewID(301 + ((i + 1) % 6))
		art := domain.Restore(domain.RestoreParams{
			ID:             aid,
			AuthorID:       uid,
			Title:          fmt.Sprintf("基准测试文章 %d", i),
			Abstract:       "基准测试文章摘要",
			Content:        body,
			CategoryID:     &cid,
			Tags:           []domain.TagID{tid1, tid2},
			Status:         domain.StatusPublished,
			Visibility:     domain.VisibilityVisible,
			CommentsToggle: true,
			CreatedAt:      apptest.DefaultTime,
			UpdatedAt:      apptest.DefaultTime,
		})
		repos.FakeArticles().Seed(art)
		if i <= 4 {
			cards = append(cards, hottop.Card{
				ArticleID: aid,
				Title:     art.Title(),
				Abstract:  art.Abstract(),
				ViewCount: int(i * 10),
			})
		}
	}
	repos.FakeHotTops().SeedCards(cards...)
	return svc, repos, tx
}

func BenchmarkServiceList_20Articles(b *testing.B) {
	svc, repos, tx := seedBenchArticleService(b, 20)
	ctx := context.Background()
	filter := domain.Filter{OnlyPublic: true}
	page := domain.Page{Offset: 0, Limit: 20}
	viewer := domain.Anonymous()

	views, total, err := svc.List(ctx, filter, page, viewer)
	if err != nil || len(views) != 20 || total != 20 {
		b.Fatalf("warmup failed: err=%v len=%d total=%d", err, len(views), total)
	}

	catBefore := repos.FakeCategories().Calls("Find") + repos.FakeCategories().Calls("FindMany")
	txBefore := tx.Calls()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, _, err := svc.List(ctx, filter, page, viewer)
		if err != nil || len(got) != 20 {
			b.Fatalf("List failed: err=%v len=%d", err, len(got))
		}
	}
	b.StopTimer()

	catAfter := repos.FakeCategories().Calls("Find") + repos.FakeCategories().Calls("FindMany")
	txAfter := tx.Calls()
	b.ReportMetric(float64(catAfter-catBefore)/float64(b.N), "cat-queries/op")
	b.ReportMetric(float64(txAfter-txBefore)/float64(b.N), "tx-begins/op")
}

func BenchmarkServiceDetail(b *testing.B) {
	svc, _, tx := seedBenchArticleService(b, 5)
	ctx := context.Background()
	target := ctype.NewID(1001)
	viewer := domain.NormalUser(ctype.NewID(102))

	if _, err := svc.Detail(ctx, target, viewer, false); err != nil {
		b.Fatalf("warmup Detail failed: %v", err)
	}
	txBefore := tx.Calls()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Detail(ctx, target, viewer, false); err != nil {
			b.Fatalf("Detail failed: %v", err)
		}
	}
	b.StopTimer()

	b.ReportMetric(float64(tx.Calls()-txBefore)/float64(b.N), "tx-begins/op")
}

func BenchmarkServiceListHotTopCards(b *testing.B) {
	svc, _, tx := seedBenchArticleService(b, 5)
	ctx := context.Background()

	if _, err := svc.ListHotTopCards(ctx, false); err != nil {
		b.Fatalf("warmup ListHotTopCards failed: %v", err)
	}
	txBefore := tx.Calls()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.ListHotTopCards(ctx, false); err != nil {
			b.Fatalf("ListHotTopCards failed: %v", err)
		}
	}
	b.StopTimer()

	b.ReportMetric(float64(tx.Calls()-txBefore)/float64(b.N), "tx-begins/op")
}
