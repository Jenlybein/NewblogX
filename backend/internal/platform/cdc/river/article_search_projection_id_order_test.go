package river

import (
	"testing"

	"myblogx/internal/kernel/ctype"

	"github.com/go-mysql-org/go-mysql/canal"
	"github.com/go-mysql-org/go-mysql/schema"
)

func TestCollectRowsIDs_NumericOrder(t *testing.T) {
	e := &canal.RowsEvent{
		Action: canal.InsertAction,
		Table: &schema.Table{
			Name:    "article_models",
			Columns: []schema.TableColumn{{Name: "id"}},
		},
		Rows: [][]any{
			{int64(10)},
			{int64(9)},
			{int64(100)},
			{int64(2)},
			{int64(10)},
		},
	}

	got := collectRowsIDs(e, "id")
	want := []ctype.ID{ctype.NewID(2), ctype.NewID(9), ctype.NewID(10), ctype.NewID(100)}
	if len(got) != len(want) {
		t.Fatalf("collectRowsIDs 长度不符: got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("collectRowsIDs 应按数值升序返回（避免 \"10\" < \"9\"）: got=%v want=%v", got, want)
		}
	}
}
