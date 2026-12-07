package river

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/platform/idgen"
	"myblogx/internal/testkit/schema"

	"github.com/elastic/go-elasticsearch/v7"
	"github.com/go-mysql-org/go-mysql/canal"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openRiverBenchDB(b *testing.B, queryCounter *atomic.Int64) *gorm.DB {
	b.Helper()
	if !idgen.MustReady() {
		if err := idgen.Init(1); err != nil {
			b.Fatalf("init idgen: %v", err)
		}
	}
	dsn := fmt.Sprintf("file:river_bench_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		b.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		b.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	b.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(
		&schema.UserRow{},
		&schema.UserConfRow{},
		&schema.UserStatRow{},
		&schema.UserSessionRow{},
		&schema.CategoryRow{},
		&schema.TagRow{},
		&schema.ArticleRow{},
		&schema.ArticleTagRow{},
	); err != nil {
		b.Fatalf("automigrate: %v", err)
	}

	if queryCounter != nil {
		_ = db.Callback().Query().After("gorm:query").Register("bench:count_query", func(*gorm.DB) {
			queryCounter.Add(1)
		})
	}
	return db
}

func newBenchMockES(b *testing.B, reqCounter *atomic.Int64) *elasticsearch.Client {
	b.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reqCounter != nil {
			reqCounter.Add(1)
		}
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"took":1,"errors":false,"items":[]}`)
	}))
	b.Cleanup(srv.Close)

	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{srv.URL}})
	if err != nil {
		b.Fatalf("create mock es client: %v", err)
	}
	return client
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

func BenchmarkUserUpdate_UnchangedProjectedCols(b *testing.B) {
	var sqlQueries, esReqs atomic.Int64
	db := openRiverBenchDB(b, &sqlQueries)
	userID, _, _ := seedRiverBenchFixtures(b, db)
	esClient := newBenchMockES(b, &esReqs)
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
				{Name: "addr"},
				{Name: "token_version"},
				{Name: "updated_at"},
				{Name: "deleted_at"},
			},
		},
		Rows: [][]any{
			{userID.Uint64(), "Author", "/images/a.png", int64(enum.RoleUser), "192.0.2.1", "Beijing", int64(1), t1, nil},
			{userID.Uint64(), "Author", "/images/a.png", int64(enum.RoleUser), "192.0.2.2", "Shanghai", int64(2), t2, nil},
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

func BenchmarkUserUpdate_ChangedNickname(b *testing.B) {
	var sqlQueries, esReqs atomic.Int64
	db := openRiverBenchDB(b, &sqlQueries)
	userID, _, _ := seedRiverBenchFixtures(b, db)
	esClient := newBenchMockES(b, &esReqs)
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

func BenchmarkCategoryUpdate_UnchangedProjectedCols(b *testing.B) {
	var sqlQueries, esReqs atomic.Int64
	db := openRiverBenchDB(b, &sqlQueries)
	_, catID, _ := seedRiverBenchFixtures(b, db)
	esClient := newBenchMockES(b, &esReqs)
	r := &River{db: db, es: esClient}

	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	ev := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table: &mysqlschema.Table{
			Name: "category_models",
			Columns: []mysqlschema.TableColumn{
				{Name: "id"},
				{Name: "title"},
				{Name: "updated_at"},
				{Name: "deleted_at"},
			},
		},
		Rows: [][]any{
			{catID.Uint64(), "Go Engineering", t1, nil},
			{catID.Uint64(), "Go Engineering", t2, nil},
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

func BenchmarkTagUpdate_UnchangedProjectedCols(b *testing.B) {
	var sqlQueries, esReqs atomic.Int64
	db := openRiverBenchDB(b, &sqlQueries)
	_, _, tagID := seedRiverBenchFixtures(b, db)
	esClient := newBenchMockES(b, &esReqs)
	r := &River{db: db, es: esClient}

	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	ev := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table: &mysqlschema.Table{
			Name: "tag_models",
			Columns: []mysqlschema.TableColumn{
				{Name: "id"},
				{Name: "title"},
				{Name: "sort"},
				{Name: "updated_at"},
				{Name: "deleted_at"},
			},
		},
		Rows: [][]any{
			{tagID.Uint64(), "performance", int64(10), t1, nil},
			{tagID.Uint64(), "performance", int64(10), t2, nil},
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

func BenchmarkCollectArticleModelDeltas_50Rows(b *testing.B) {
	body := strings.Repeat("# Section\nParagraph content for article delta benchmark.\n", 180) // ~10KB
	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Second)

	rows := make([][]any, 0, 100)
	for i := 0; i < 50; i++ {
		id := ctype.NewID(uint64(301900000000000001 + i)).Uint64()
		rows = append(rows,
			[]any{id, t1, t1, "Article Title", "Abstract", body, int64(100), "/cover.png", int64(7), int64(10 + i), int64(2), int64(3), int64(4), int8(1), int64(3), "visible", nil},
			[]any{id, t1, t2, "Article Title", "Abstract", body, int64(100), "/cover.png", int64(7), int64(11 + i), int64(2), int64(3), int64(4), int8(1), int64(3), "visible", nil},
		)
	}

	ev := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table: &mysqlschema.Table{
			Name: "article_models",
			Columns: []mysqlschema.TableColumn{
				{Name: "id"},
				{Name: "created_at"},
				{Name: "updated_at"},
				{Name: "title"},
				{Name: "abstract"},
				{Name: "content"},
				{Name: "category_id"},
				{Name: "cover"},
				{Name: "author_id"},
				{Name: "view_count"},
				{Name: "digg_count"},
				{Name: "comment_count"},
				{Name: "favor_count"},
				{Name: "comments_toggle"},
				{Name: "publish_status"},
				{Name: "visibility_status"},
				{Name: "deleted_at"},
			},
		},
		Rows: rows,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		deltas := collectArticleModelDeltas(ev)
		if len(deltas) != 50 {
			b.Fatalf("expected 50 deltas, got %d", len(deltas))
		}
	}
}
