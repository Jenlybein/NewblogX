package imageref

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/idgen"
	"myblogx/internal/testkit/schema"

	"github.com/go-mysql-org/go-mysql/canal"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openImageRefBenchDB(b *testing.B, queryCounter *atomic.Int64) *gorm.DB {
	b.Helper()
	if !idgen.MustReady() {
		if err := idgen.Init(1); err != nil {
			b.Fatalf("init idgen: %v", err)
		}
	}
	dsn := fmt.Sprintf("file:imageref_bench_%d?mode=memory&cache=shared", time.Now().UnixNano())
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

	if err := db.AutoMigrate(&schema.ImageRow{}, &schema.ImageRefRow{}); err != nil {
		b.Fatalf("automigrate: %v", err)
	}

	if queryCounter != nil {
		_ = db.Callback().Query().After("gorm:query").Register("bench:count_q", func(*gorm.DB) { queryCounter.Add(1) })
		_ = db.Callback().Create().After("gorm:create").Register("bench:count_c", func(*gorm.DB) { queryCounter.Add(1) })
		_ = db.Callback().Delete().After("gorm:delete").Register("bench:count_d", func(*gorm.DB) { queryCounter.Add(1) })
		_ = db.Callback().Update().After("gorm:update").Register("bench:count_u", func(*gorm.DB) { queryCounter.Add(1) })
	}
	return db
}

func BenchmarkParseMarkdownImageURLs_CleanLongArticle(b *testing.B) {
	content := strings.Repeat("# Engineering Notes\nNo images in this long markdown article paragraph with code and lists.\n\n", 120)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if urls := ParseMarkdownImageURLs(content); len(urls) != 0 {
			b.Fatalf("expected 0 urls, got %d", len(urls))
		}
	}
}

func BenchmarkParseMarkdownImageURLs_ArticleWith10Images(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&sb, "## Section %d\n![img-%d](https://cdn.example.com/blogx/images/pic-%d.png?imageView2/2/w/800)\n\n", i, i, i)
	}
	for i := 6; i < 10; i++ {
		fmt.Fprintf(&sb, "<p><img src=\"https://cdn.example.com/blogx/images/pic-%d.webp\" alt=\"x\"/></p>\n", i)
	}
	content := sb.String()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if urls := ParseMarkdownImageURLs(content); len(urls) != 10 {
			b.Fatalf("expected 10 urls, got %d", len(urls))
		}
	}
}

func BenchmarkOnRow_InsertBatch50Articles(b *testing.B) {
	var sqlQueries atomic.Int64
	db := openImageRefBenchDB(b, &sqlQueries)
	qiNiu := conf.QiNiu{Prefix: "blogx"}

	for i := 0; i < 20; i++ {
		key := fmt.Sprintf("blogx/images/pic-%d.png", i)
		img := schema.ImageRow{
			ObjectKey: key,
			Hash:      fmt.Sprintf("hash-%d", i),
			URL:       "https://cdn.example.com/" + key,
			FileName:  fmt.Sprintf("pic-%d.png", i),
			UserID:    ctype.NewID(1),
		}
		if err := db.Create(&img).Error; err != nil {
			b.Fatalf("seed image: %v", err)
		}
	}

	rows := make([][]any, 0, 50)
	for i := 0; i < 50; i++ {
		artID := ctype.NewID(uint64(301900000000001001 + i))
		p1 := i % 20
		p2 := (i + 1) % 20
		content := fmt.Sprintf("# Title %d\n![a](https://cdn.example.com/blogx/images/pic-%d.png)\n![b](https://cdn.example.com/blogx/images/pic-%d.png?q=80)\n", i, p1, p2)
		cover := fmt.Sprintf("https://cdn.example.com/blogx/images/pic-%d.png", p1)
		rows = append(rows, []any{artID.Uint64(), content, cover, nil})
	}

	ev := &canal.RowsEvent{
		Action: canal.InsertAction,
		Table: &mysqlschema.Table{
			Schema: "blogx",
			Name:   "article_models",
			Columns: []mysqlschema.TableColumn{
				{Name: "id"},
				{Name: "content"},
				{Name: "cover"},
				{Name: "deleted_at"},
			},
		},
		Rows: rows,
	}

	r := &River{
		db:    db,
		qiNiu: func() conf.QiNiu { return qiNiu },
	}
	h := &eventHandler{river: r}

	sqlQueries.Store(0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := h.OnRow(ev); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(sqlQueries.Load())/float64(b.N), "sql_queries/op")
}

func BenchmarkOnRow_DeleteBatch50Articles(b *testing.B) {
	var sqlQueries atomic.Int64
	db := openImageRefBenchDB(b, &sqlQueries)

	rows := make([][]any, 0, 50)
	for i := 0; i < 50; i++ {
		artID := ctype.NewID(uint64(301900000000002001 + i))
		rows = append(rows, []any{artID.Uint64()})
	}

	ev := &canal.RowsEvent{
		Action: canal.DeleteAction,
		Table: &mysqlschema.Table{
			Schema: "blogx",
			Name:   "article_models",
			Columns: []mysqlschema.TableColumn{
				{Name: "id"},
			},
		},
		Rows: rows,
	}

	r := &River{
		db:    db,
		qiNiu: func() conf.QiNiu { return conf.QiNiu{Prefix: "blogx"} },
	}
	h := &eventHandler{river: r}

	sqlQueries.Store(0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := h.OnRow(ev); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(sqlQueries.Load())/float64(b.N), "sql_queries/op")
}
