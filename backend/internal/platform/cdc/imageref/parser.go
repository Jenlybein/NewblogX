package imageref

import (
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

var (
	htmlImageSrcRegexp  = regexp.MustCompile(`(?i)<img[^>]+src=["']([^"']+)["']`)
	markdownImageParser = goldmark.New().Parser()
)

// containsHTMLImgTag 以零分配 ASCII 大小写无关扫描判断是否包含 "<img"。
func containsHTMLImgTag(s string) bool {
	if len(s) < 4 {
		return false
	}
	for i := 0; i <= len(s)-4; i++ {
		if s[i] != '<' {
			continue
		}
		if (s[i+1]|0x20) == 'i' && (s[i+2]|0x20) == 'm' && (s[i+3]|0x20) == 'g' {
			return true
		}
	}
	return false
}

// ParseMarkdownImageURLs 解析 Markdown 内的图片 URL
func ParseMarkdownImageURLs(content string) []string {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil
	}
	hasMDImg := strings.Contains(content, "![")
	hasHTMLImg := containsHTMLImgTag(content)
	if !hasMDImg && !hasHTMLImg {
		return nil
	}

	result := make([]string, 0, 8)
	appendURL := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		result = append(result, raw)
	}

	if hasMDImg {
		source := []byte(content)
		doc := markdownImageParser.Parse(text.NewReader(source))
		_ = gast.Walk(doc, func(node gast.Node, entering bool) (gast.WalkStatus, error) {
			if !entering {
				return gast.WalkContinue, nil
			}
			imageNode, ok := node.(*gast.Image)
			if ok {
				appendURL(string(imageNode.Destination))
			}
			return gast.WalkContinue, nil
		})
	}

	if hasHTMLImg {
		for _, matches := range htmlImageSrcRegexp.FindAllStringSubmatch(content, -1) {
			if len(matches) > 1 {
				appendURL(matches[1])
			}
		}
	}
	return result
}
