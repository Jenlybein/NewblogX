//go:build integration

package imageref

import (
	"fmt"
	"sync/atomic"
	"testing"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/mysqlcontainer"
	"myblogx/internal/testkit/schema"

	"github.com/go-mysql-org/go-mysql/canal"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
	"gorm.io/gorm"
)

func openImageRefBenchDB(b *testing.B, queryCounter *atomic.Int64) *gorm.DB {
	b.Helper()
	db := mysqlcontainer.DB(b, &schema.ImageRow{}, &schema.ImageRefRow{})
	if queryCounter != nil {
		_ = db.Callback().Query().After("gorm:query").Register("bench:count_q", func(*gorm.DB) { queryCounter.Add(1) })
		_ = db.Callback().Create().After("gorm:create").Register("bench:count_c", func(*gorm.DB) { queryCounter.Add(1) })
		_ = db.Callback().Delete().After("gorm:delete").Register("bench:count_d", func(*gorm.DB) { queryCounter.Add(1) })
		_ = db.Callback().Update().After("gorm:update").Register("bench:count_u", func(*gorm.DB) { queryCounter.Add(1) })
	}
	return db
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
