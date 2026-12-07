package readmodel

import (
	"testing"

	"myblogx/internal/kernel/ctype"
)

func TestNormalizeIDs_NumericOrder(t *testing.T) {
	got := NormalizeIDs([]ctype.ID{
		ctype.NewID(10),
		ctype.NewID(0),
		ctype.NewID(9),
		ctype.NewID(10),
		ctype.NewID(100),
		ctype.NewID(2),
	})
	want := []ctype.ID{ctype.NewID(2), ctype.NewID(9), ctype.NewID(10), ctype.NewID(100)}
	if len(got) != len(want) {
		t.Fatalf("NormalizeIDs 长度不符: got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("NormalizeIDs 应按数值升序排序（避免 \"10\" < \"9\"）: got=%v want=%v", got, want)
		}
	}
}
