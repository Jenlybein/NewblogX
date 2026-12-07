package markdown

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

func referenceExtractText(text string, length int) string {
	if length <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) > length {
		return string(runes[:length])
	}
	return text
}

func referenceNormalizePlainText(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	lines := strings.Split(value, "\n")
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		result = append(result, line)
	}
	return strings.Join(result, "\n")
}

// TestExtractTextMatchesRuneSliceProperty 验证 ExtractText 零分配快路径与 []rune 切片完全等价。
func TestExtractTextMatchesRuneSliceProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		chunks := rapid.SliceOfN(rapid.SampledFrom([]string{
			"a", "Z", "0", " ", "\n", "中", "文", "测", "试", "🚀", "α", "β", "\u3000",
		}), 0, 80).Draw(rt, "chunks")
		text := strings.Join(chunks, "")
		length := rapid.IntRange(-2, 100).Draw(rt, "length")
		if got, want := ExtractText(text, length), referenceExtractText(text, length); got != want {
			rt.Fatalf("ExtractText(%q, %d) = %q, want %q", text, length, got, want)
		}
	})
}

// TestNormalizePlainTextMatchesReferenceProperty 验证单遍纯文本行规范化与原 Split+Fields 逐字节一致。
func TestNormalizePlainTextMatchesReferenceProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		chunks := rapid.SliceOfN(rapid.SampledFrom([]string{
			"foo", "bar", "中文", " ", "\t", "\u3000", "\n", "\r", "\r\n", "\u00a0", "123",
		}), 0, 50).Draw(rt, "chunks")
		s := strings.Join(chunks, "")
		if got, want := normalizePlainTextLines(s), referenceNormalizePlainText(s); got != want {
			rt.Fatalf("normalizePlainTextLines(%q) = %q, want %q", s, got, want)
		}
		wantCollapse := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
		if got := collapseWhitespace(s); got != wantCollapse {
			rt.Fatalf("collapseWhitespace(%q) = %q, want %q", s, got, wantCollapse)
		}
	})
}

// TestContentPartsAndHeadMatchesMdToTextParagraphProperty 验证单遍 AST 投影生成的 content_head
// 与整篇 MdToTextParagraph + ExtractText 逐字节一致。
func TestContentPartsAndHeadMatchesMdToTextParagraphProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		blocks := rapid.SliceOfN(rapid.SampledFrom([]string{
			"前言段落 **加粗** 与 `code`。",
			"# 一级标题",
			"## 二级 **标题**",
			"### 三级 [链接](https://example.com)",
			"- 列表一\n- 列表二",
			"<div class=\"svg-block\"><svg viewBox=\"0 0 10 10\"><title>忽略</title><text>图内文字</text></svg><center>图注</center></div>",
			"普通正文段落，含 [坏链接](### 目标 标题 ) 测试。",
		}), 0, 10).Draw(rt, "blocks")
		md := strings.Join(blocks, "\n\n")
		headLen := rapid.IntRange(0, 180).Draw(rt, "headLen")

		_, gotHead := MdToContentPartsAndHead(md, headLen)
		wantHead := ExtractText(MdToTextParagraph(md), headLen)
		if gotHead != wantHead {
			rt.Fatalf("content_head mismatch for headLen=%d:\nmd=%q\ngot =%q\nwant=%q", headLen, md, gotHead, wantHead)
		}
	})
}

// TestBluemondaySingletonsConcurrentSafe 并发压测包级共享 bluemonday 策略，配合 -race 确认零数据竞争。
func TestBluemondaySingletonsConcurrentSafe(t *testing.T) {
	const (
		svgInput  = `<div class="svg-block"><svg viewBox="0 0 10 10" onload="alert(1)"><title>t</title><rect width="10" height="10"/></svg><center>说明</center></div><script>x()</script>`
		richInput = `<p>Hello <span class="math inline">x^2</span> <a href="https://example.com">link</a></p><script>bad()</script>`
		mdInput   = "# 标题\n\n正文 **加粗** 与 " + svgInput
	)
	wantSafe := MdToSafe(mdInput)
	wantText := MdToText(mdInput)
	wantRich := SanitizeRichTextHTML(richInput)
	wantParts, wantHead := MdToContentPartsAndHead(mdInput, 150)

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []string
	)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if got := MdToSafe(mdInput); got != wantSafe {
					mu.Lock()
					errs = append(errs, fmt.Sprintf("MdToSafe drift: %q", got))
					mu.Unlock()
					return
				}
				if got := MdToText(mdInput); got != wantText {
					mu.Lock()
					errs = append(errs, fmt.Sprintf("MdToText drift: %q", got))
					mu.Unlock()
					return
				}
				if got := SanitizeRichTextHTML(richInput); got != wantRich {
					mu.Lock()
					errs = append(errs, fmt.Sprintf("SanitizeRichTextHTML drift: %q", got))
					mu.Unlock()
					return
				}
				gotParts, gotHead := MdToContentPartsAndHead(mdInput, 150)
				if gotHead != wantHead || len(gotParts) != len(wantParts) {
					mu.Lock()
					errs = append(errs, fmt.Sprintf("MdToContentPartsAndHead drift: head=%q len=%d", gotHead, len(gotParts)))
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("concurrent singleton drift: %s", errs[0])
	}
}
