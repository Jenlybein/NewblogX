//go:build integration

package river

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/testkit/mysqlcontainer"
	"myblogx/internal/testkit/schema"

	"github.com/go-mysql-org/go-mysql/canal"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
	"gorm.io/gorm"
)

func openRiverBenchDB(b *testing.B, queryCounter *atomic.Int64) *gorm.DB {
	b.Helper()
	db := mysqlcontainer.DB(b,
		&schema.UserRow{},
		&schema.UserConfRow{},
		&schema.UserStatRow{},
		&schema.UserSessionRow{},
		&schema.CategoryRow{},
		&schema.TagRow{},
		&schema.ArticleRow{},
		&schema.ArticleTagRow{},
	)
	if queryCounter != nil {
		_ = db.Callback().Query().After("gorm:query").Register("bench:count_query", func(*gorm.DB) {
			queryCounter.Add(1)
		})
	}
	return db
}

func seedRiverBenchFixtures(b *testing.B, db *gorm.DB) (userID, categoryID, tagID ctype.ID) {
	b.Helper()
	user := schema.UserRow{
		Username: "bench_author",
		Nickname: "Author",
		Avatar:   "/images/a.png",
		Role:     enum.RoleUser,
	}
	if err := db.Create(&user).Error; err != nil {
		b.Fatalf("seed user: %v", err)
	}
	cat := schema.CategoryRow{Title: "Go Engineering", UserID: user.ID}
	if err := db.Create(&cat).Error; err != nil {
		b.Fatalf("seed category: %v", err)
	}
	tag := schema.TagRow{Title: "performance", Sort: 10}
	if err := db.Create(&tag).Error; err != nil {
		b.Fatalf("seed tag: %v", err)
	}
	for i := 0; i < 10; i++ {
		art := schema.ArticleRow{
			Title:            fmt.Sprintf("Bench Article %d", i),
			Abstract:         "Benchmark abstract",
			Content:          "# Heading\nBenchmark article content paragraph.",
			CategoryID:       &cat.ID,
			AuthorID:         user.ID,
			PublishStatus:    enum.ArticleStatusPublished,
			VisibilityStatus: enum.ArticleVisibilityVisible,
		}
		if err := db.Create(&art).Error; err != nil {
			b.Fatalf("seed article: %v", err)
		}
		if err := db.Create(&schema.ArticleTagRow{ArticleID: art.ID, TagID: tag.ID}).Error; err != nil {
			b.Fatalf("seed article_tag: %v", err)
		}
	}
	return user.ID, cat.ID, tag.ID
}

func BenchmarkUserUpdate_ChangedNickname(b *testing.B) {
	var sqlQueries, esReqs atomic.Int64
	db := openRiverBenchDB(b, &sqlQueries)
	userID, _, _ := seedRiverBenchFixtures(b, db)
	esClient := newCountingMockES(b, &esReqs)
	r := &River{db: db, es: esClient}

	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	ev := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table: &mysqlschema.Table{
			Name: "user_models",
			Columns: []mysqlschema.TableColumn{
				{Name: "id"},
				{Name: "nickname"},
				{Name: "avatar"},
				{Name: "role"},
				{Name: "ip"},
				{Name: "updated_at"},
				{Name: "deleted_at"},
			},
		},
		Rows: [][]any{
			{userID.Uint64(), "Author", "/images/a.png", int64(enum.RoleUser), "192.0.2.1", t1, nil},
			{userID.Uint64(), "AuthorRenamed", "/images/a.png", int64(enum.RoleUser), "192.0.2.1", t2, nil},
		},
	}

	sqlQueries.Store(0)
	esReqs.Store(0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.handleArticleSearchProjectionEvent(ev); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(sqlQueries.Load())/float64(b.N), "sql_queries/op")
	b.ReportMetric(float64(esReqs.Load())/float64(b.N), "es_reqs/op")
}
