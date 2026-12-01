package tools

import (
	"fmt"
	"strings"
	"unicode"
)

// ExtractMarkdownHeadings 解析 Markdown 正文中的 H1–H3 标题（跳过围栏代码块），
// 并使用与读者端 `frontend/app/composables/useArticleMarkdown.ts:createHeadingId`
// 完全一致的 slug 规则生成锚点 ID，保证后续 scroll_to_heading 精确匹配 Shadow DOM 标题。
func ExtractMarkdownHeadings(content string) []Heading {
	if strings.TrimSpace(content) == "" {
		return nil
	}

	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var (
		headings []Heading
		inFence  bool
		fenceCh  byte
		fenceLen int
		seen     = make(map[string]int)
		serial   int
	)

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if ch, n, isFence := parseFenceMarker(trimmed); isFence {
			if !inFence {
				inFence = true
				fenceCh = ch
				fenceLen = n
			} else if ch == fenceCh && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}

		level, title, ok := parseATXHeading(trimmed)
		if !ok || level < 1 || level > 3 {
			continue
		}
		serial++
		id := buildHeadingID(title, serial, seen)
		headings = append(headings, Heading{
			Level: level,
			Title: title,
			ID:    id,
		})
	}
	return headings
}

func parseFenceMarker(trimmed string) (byte, int, bool) {
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return ch, n, true
}

func parseATXHeading(trimmed string) (int, string, bool) {
	if !strings.HasPrefix(trimmed, "#") {
		return 0, "", false
	}
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level < 1 || level > 6 || level >= len(trimmed) {
		return 0, "", false
	}
	if trimmed[level] != ' ' && trimmed[level] != '\t' {
		return 0, "", false
	}
	title := strings.TrimSpace(trimmed[level:])
	// 去除可选的尾部闭合 `#`（如 "## 标题 ##"）
	title = strings.TrimRight(title, " \t")
	if idx := len(title); idx > 0 && title[idx-1] == '#' {
		end := idx
		for end > 0 && title[end-1] == '#' {
			end--
		}
		if end == 0 || title[end-1] == ' ' || title[end-1] == '\t' {
			title = strings.TrimSpace(title[:end])
		}
	}
	if title == "" {
		return 0, "", false
	}
	return level, title, true
}

// buildHeadingID 与 frontend/app/composables/useArticleMarkdown.ts 保持逐字一致：
// title.toLowerCase().trim().replace(/[^\p{L}\p{N}\u4e00-\u9fa5]+/gu, "-").replace(/^-+|-+$/g, "")
// 兜底 `section-${serial}`，重名追加 `-${count + 1}`。
func buildHeadingID(title string, serial int, seen map[string]int) string {
	lower := strings.ToLower(strings.TrimSpace(title))
	var b strings.Builder
	b.Grow(len(lower))
	lastDash := true // 跳过前导连字符
	for _, r := range lower {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || (r >= 0x4e00 && r <= 0x9fa5) {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = fmt.Sprintf("section-%d", serial)
	}
	count := seen[base]
	seen[base] = count + 1
	if count == 0 {
		return base
	}
	return fmt.Sprintf("%s-%d", base, count+1)
}
