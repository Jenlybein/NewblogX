package river

import (
	"strings"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"

	"github.com/go-mysql-org/go-mysql/canal"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
)

func BenchmarkUserUpdate_UnchangedProjectedCols(b *testing.B) {
	r := &River{}
	userID := ctype.NewID(301900000000000001)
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

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.handleArticleSearchProjectionEvent(ev); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCategoryUpdate_UnchangedProjectedCols(b *testing.B) {
	r := &River{}
	catID := ctype.NewID(301900000000000002)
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

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.handleArticleSearchProjectionEvent(ev); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTagUpdate_UnchangedProjectedCols(b *testing.B) {
	r := &River{}
	tagID := ctype.NewID(301900000000000003)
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

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.handleArticleSearchProjectionEvent(ev); err != nil {
			b.Fatal(err)
		}
	}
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
