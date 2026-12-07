package markdown

import (
	"bytes"
	"strings"

	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

type ContentPart struct {
	Order   int      `json:"order,omitempty"`
	Level   int      `json:"level,omitempty"`
	Title   string   `json:"title,omitempty"`
	Path    []string `json:"path,omitempty"`
	Content string   `json:"content,omitempty"`
}

// MdToContentParts 按顶层标题将 Markdown 拆分为纯文本段落列表（供 ES 搜索分段与 AI 问答引用）。
func MdToContentParts(md string) []ContentPart {
	parts, _ := MdToContentPartsAndHead(md, 0)
	return parts
}

// MdToContentPartsAndHead 在单次 AST 解析中同时生成分段纯文本（content_parts）与
// 前 headLen 个 rune 的单段落预览（content_head），避免对同一篇文章做 2H+2 次重复解析。
func MdToContentPartsAndHead(md string, headLen int) (parts []ContentPart, head string) {
	defer func() {
		if r := recover(); r != nil {
			fallback := normalizePlainTextLines(strictTextPolicy.Sanitize(degradeMarkdown(normalizeMarkdownSyntax(md))))
			if fallback == "" {
				parts, head = nil, ""
				return
			}
			parts = []ContentPart{{Order: 0, Level: 0, Content: fallback}}
			head = extractHeadFromParts(parts, headLen)
		}
	}()

	md = normalizeMarkdownSyntax(md)
	if md == "" {
		return nil, ""
	}
	source := []byte(md)
	doc := rawHTMLMarkdownEngine.Parser().Parse(text.NewReader(source))
	renderer := rawHTMLMarkdownEngine.Renderer()

	var (
		htmlBuf   bytes.Buffer
		titleBuf  bytes.Buffer
		pathStack = make([]string, 0, 6)
		order     int
		inSection bool
		curLevel  int
		curTitle  string
	)
	if len(source) > 0 {
		capHint := len(source)
		if capHint > 4096 {
			capHint = 4096
		}
		htmlBuf.Grow(capHint)
	}

	flushSection := func() {
		var body string
		if htmlBuf.Len() > 0 {
			body = normalizePlainTextLines(strictTextPolicy.Sanitize(htmlBuf.String()))
			htmlBuf.Reset()
		}
		if !inSection {
			if body != "" {
				parts = append(parts, ContentPart{
					Order:   order,
					Level:   0,
					Content: body,
				})
				order++
			}
			return
		}

		content := curTitle
		if body != "" {
			content = curTitle + "\n" + body
		}
		if curLevel <= len(pathStack) {
			pathStack = append(pathStack[:curLevel-1], curTitle)
		} else {
			pathStack = append(pathStack, curTitle)
		}
		parts = append(parts, ContentPart{
			Order:   order,
			Level:   curLevel,
			Title:   curTitle,
			Path:    append([]string(nil), pathStack...),
			Content: content,
		})
		order++
	}

	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		if heading, ok := node.(*gast.Heading); ok && heading.Lines().Len() > 0 {
			titleBuf.Reset()
			if err := renderer.Render(&titleBuf, source, heading); err == nil {
				title := normalizePlainTextLines(strictTextPolicy.Sanitize(titleBuf.String()))
				if title != "" {
					flushSection()
					inSection = true
					curLevel = heading.Level
					curTitle = title
					continue
				}
			}
		}
		_ = renderer.Render(&htmlBuf, source, node)
	}
	flushSection()

	if len(parts) == 0 {
		return nil, ""
	}
	return parts, extractHeadFromParts(parts, headLen)
}

// extractHeadFromParts 从已清洗的分段纯文本中取前 maxRunes 个 rune 的单段落预览。
// 每个 ContentPart.Content 内部行空白已折叠为单空格，只需把换行与段间边界折成单个空格。
func extractHeadFromParts(parts []ContentPart, maxRunes int) string {
	if maxRunes <= 0 || len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(maxRunes * 3)
	written := 0
	needSpace := false

	for _, part := range parts {
		if part.Content == "" {
			continue
		}
		if written > 0 {
			needSpace = true
		}
		for _, r := range part.Content {
			if r == '\n' {
				if written > 0 {
					needSpace = true
				}
				continue
			}
			if needSpace {
				if written >= maxRunes {
					return b.String()
				}
				b.WriteByte(' ')
				written++
				needSpace = false
			}
			if written >= maxRunes {
				return b.String()
			}
			b.WriteRune(r)
			written++
		}
	}
	return b.String()
}
