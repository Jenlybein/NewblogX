package contentfilter

import (
	"testing"
	"unicode"
)

// TestIsSeparatorFastPathMatchesUnicode 穷举 ASCII 与 CJK 统一表意文字区间，
// 确认快路径与标准库 unicode.IsSpace/IsPunct/IsSymbol 逐码点等价。
func TestIsSeparatorFastPathMatchesUnicode(t *testing.T) {
	for r := rune(0); r < 128; r++ {
		want := unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
		if got := isSeparator(r); got != want {
			t.Fatalf("ASCII rune %U: isSeparator=%v want=%v", r, got, want)
		}
	}
	for r := rune(0x4E00); r <= 0x9FFF; r++ {
		want := unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
		if got := isSeparator(r); got != want {
			t.Fatalf("CJK rune %U: isSeparator=%v want=%v", r, got, want)
		}
	}
}
