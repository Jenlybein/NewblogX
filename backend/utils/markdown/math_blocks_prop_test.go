package markdown_test

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
	"myblogx/utils/markdown"
)

var mathPlaceholderRe = regexp.MustCompile(`jellymathblock\d+x7f3a`)

var adversarialMdLines = []string{
	"$$",
	"$$  ",
	"  $$",
	"   $$",
	"    $$",
	"- $$",
	"1. $$",
	"> $$",
	">   $$",
	"> - 第一项",
	">",
	"- 列表项",
	"  - 嵌套项",
	"1. 有序项",
	"x^2 + y^2 = z^2",
	"  w := w + \\eta y x",
	">   a_i = b_i",
	"```bash",
	"```",
	"~~~",
	"  ```",
	"echo $$",
	"普通段落 $a+b$ 结束",
	"# 标题",
	"<b>粗体</b>",
	"<script>alert(1)</script>",
	"<svg><text>图内文字</text></svg>",
	"",
	"   ",
}

func genAdversarialMarkdown() *rapid.Generator[string] {
	return rapid.Map(rapid.SliceOfN(rapid.SampledFrom(adversarialMdLines), 0, 20), func(lines []string) string {
		return strings.Join(lines, "\n")
	})
}

func genMathBodyLines() *rapid.Generator[[]string] {
	expr := rapid.SampledFrom([]string{
		"x^2 + 1",
		"a + b = c",
		"w := w + \\eta y x",
		"\\sum_{i=1}^{n} i",
		"E = mc^2",
		"f(x) = \\sin(x)",
	})
	return rapid.SliceOfN(expr, 1, 4)
}

// TestMdToSafeMathBlocksSafetyProperty verifies BUG-001 (#559):
// arbitrary combinations of list/blockquote/fence/empty/unclosed $$ blocks never panic
// across MdToSafe -> MdToText / MdToPlainText / MdToHTMLSafe and never leak placeholder tokens.
func TestMdToSafeMathBlocksSafetyProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		md := genAdversarialMarkdown().Draw(rt, "md")
		safe := markdown.MdToSafe(md)
		_ = markdown.MdToText(safe)
		_ = markdown.MdToPlainText(safe)
		html := markdown.MdToHTMLSafe(md)
		_ = markdown.MdToSafe(safe)

		if !mathPlaceholderRe.MatchString(md) && mathPlaceholderRe.MatchString(safe) {
			rt.Fatalf("internal math placeholder leaked into output:\nmd=%q\nsafe=%q", md, safe)
		}
		if strings.Contains(strings.ToLower(html), "<script") {
			rt.Fatalf("raw <script> survived MdToHTMLSafe:\nmd=%q\nhtml=%q", md, html)
		}
	})
}

// TestMdToSafeListNestedMathPreservesIndentProperty verifies BUG-001 (#559):
// math blocks nested in list items or blockquotes stay indented, preserve sibling items,
// and are idempotent under repeated MdToSafe calls; empty math blocks are dropped;
// code-fenced $$ markers remain untouched.
func TestMdToSafeListNestedMathPreservesIndentProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		body := genMathBodyLines().Draw(rt, "body")
		first := fmt.Sprintf("itemA%d", rapid.IntRange(1, 999).Draw(rt, "a"))
		second := fmt.Sprintf("itemB%d", rapid.IntRange(1, 999).Draw(rt, "b"))
		inBlockquote := rapid.Bool().Draw(rt, "inBlockquote")

		var md strings.Builder
		expectedPrefix := "  "
		if inBlockquote {
			expectedPrefix = ">   "
			md.WriteString("> - " + first + "\n>\n>   $$\n")
			for _, line := range body {
				md.WriteString(">   " + line + "\n")
			}
			md.WriteString(">   $$\n>\n> - " + second + "\n")
		} else {
			md.WriteString("- " + first + "\n\n  $$\n")
			for _, line := range body {
				md.WriteString("  " + line + "\n")
			}
			md.WriteString("  $$\n\n- " + second + "\n")
		}

		safe := markdown.MdToSafe(md.String())
		var expectedBlock strings.Builder
		expectedBlock.WriteString(expectedPrefix + "$$\n")
		for _, line := range body {
			expectedBlock.WriteString(expectedPrefix + line + "\n")
		}
		expectedBlock.WriteString(expectedPrefix + "$$")
		if !strings.Contains(safe, expectedBlock.String()) {
			rt.Fatalf("math block lost container indentation:\nwant substring=%q\ngot=%q", expectedBlock.String(), safe)
		}
		if strings.Contains(safe, "\n$$\n") {
			rt.Fatalf("math block escaped to top level:\ngot=%q", safe)
		}
		if !strings.Contains(safe, second) {
			rt.Fatalf("sibling list item %q swallowed:\ngot=%q", second, safe)
		}
		if twice := markdown.MdToSafe(safe); twice != safe {
			rt.Fatalf("MdToSafe not idempotent:\nonce=%q\ntwice=%q", safe, twice)
		}

		text := markdown.MdToText(safe)
		if !strings.Contains(text, first) || !strings.Contains(text, second) {
			rt.Fatalf("MdToText dropped list item text: first=%q second=%q text=%q", first, second, text)
		}

		// Empty math blocks must be stripped while preserving surrounding text.
		blankLines := rapid.IntRange(0, 3).Draw(rt, "blankLines")
		emptyMd := first + "\n\n$$\n" + strings.Repeat("  \n", blankLines) + "$$\n\n" + second + "\n"
		emptySafe := markdown.MdToSafe(emptyMd)
		if strings.Contains(emptySafe, "$$") {
			rt.Fatalf("empty math block survived:\ninput=%q\ngot=%q", emptyMd, emptySafe)
		}
		if !strings.Contains(emptySafe, first) || !strings.Contains(emptySafe, second) {
			rt.Fatalf("surrounding text dropped around empty math block:\ngot=%q", emptySafe)
		}

		// Code-fenced $$ markers must remain untouched.
		fenceDollars := rapid.IntRange(1, 4).Draw(rt, "fenceDollars")
		var fenced strings.Builder
		fenced.WriteString("```bash\n")
		for i := 0; i < fenceDollars; i++ {
			fenced.WriteString("$$\n")
		}
		fenced.WriteString("```\n")
		fencedSafe := markdown.MdToSafe(fenced.String())
		if gotCount := strings.Count(fencedSafe, "$$"); gotCount != fenceDollars {
			rt.Fatalf("fenced $$ count changed: want=%d got=%d output=%q", fenceDollars, gotCount, fencedSafe)
		}
	})
}

// TestMdToSafeOrderAndConcurrencyIndependentProperty verifies BUG-002:
// each MdToSafe call runs on isolated renderer state, so output never depends on
// prior call history or concurrent invocations.
func TestMdToSafeOrderAndConcurrencyIndependentProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		docs := rapid.SliceOfN(genAdversarialMarkdown(), 2, 6).Draw(rt, "docs")

		forward := make([]string, len(docs))
		for i, doc := range docs {
			forward[i] = markdown.MdToSafe(doc)
		}

		// Reverse order must yield identical outputs (no sticky previousLineBlank/wasAtNL).
		for i := len(docs) - 1; i >= 0; i-- {
			if got := markdown.MdToSafe(docs[i]); got != forward[i] {
				rt.Fatalf("order-dependent output for doc[%d]=%q:\nforward=%q\nreverse=%q", i, docs[i], forward[i], got)
			}
		}

		// Concurrent calls must match serial outputs.
		concurrent := make([]string, len(docs))
		var wg sync.WaitGroup
		for i, doc := range docs {
			wg.Add(1)
			go func(idx int, input string) {
				defer wg.Done()
				concurrent[idx] = markdown.MdToSafe(input)
			}(i, doc)
		}
		wg.Wait()
		for i := range docs {
			if concurrent[i] != forward[i] {
				rt.Fatalf("concurrent output diverged for doc[%d]=%q:\nserial=%q\nconcurrent=%q", i, docs[i], forward[i], concurrent[i])
			}
		}
	})
}

// FuzzMdToSafeAndText fuzzes the markdown sanitizer and plain-text/HTML extraction chain (BUG-001).
// PR `go test` deterministically replays seeds + testdata/fuzz/FuzzMdToSafeAndText;
// nightly workflow runs bounded `-fuzz=FuzzMdToSafeAndText`.
func FuzzMdToSafeAndText(f *testing.F) {
	for _, seed := range mathBlockShapes {
		f.Add(seed)
	}
	f.Add("$$\n" + strings.Repeat("x\n", 65) + "$$\n")
	f.Add("- item\r\n\r\n  $$\r\n  x^2\r\n  $$\r\n")
	f.Add("$$\n$$\n$$\n$$\n")
	f.Add("> - $$\n>   a+b\n>   $$\n")
	f.Add("```md\n- $$\n  x\n  $$\n```\n")

	f.Fuzz(func(t *testing.T, md string) {
		if len(md) > 16<<10 {
			return
		}
		safe := markdown.MdToSafe(md)
		_ = markdown.MdToSafe(safe)
		_ = markdown.MdToText(safe)
		_ = markdown.MdToPlainText(md)
		_ = markdown.MdToHTMLSafe(md)

		if !mathPlaceholderRe.MatchString(md) && mathPlaceholderRe.MatchString(safe) {
			t.Fatalf("math placeholder leaked: input=%q safe=%q", md, safe)
		}
	})
}
