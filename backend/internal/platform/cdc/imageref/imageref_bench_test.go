package imageref

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkParseMarkdownImageURLs_CleanLongArticle(b *testing.B) {
	content := strings.Repeat("# Engineering Notes\nNo images in this long markdown article paragraph with code and lists.\n\n", 120)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if urls := ParseMarkdownImageURLs(content); len(urls) != 0 {
			b.Fatalf("expected 0 urls, got %d", len(urls))
		}
	}
}

func BenchmarkParseMarkdownImageURLs_ArticleWith10Images(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&sb, "## Section %d\n![img-%d](https://cdn.example.com/blogx/images/pic-%d.png?imageView2/2/w/800)\n\n", i, i, i)
	}
	for i := 6; i < 10; i++ {
		fmt.Fprintf(&sb, "<p><img src=\"https://cdn.example.com/blogx/images/pic-%d.webp\" alt=\"x\"/></p>\n", i)
	}
	content := sb.String()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if urls := ParseMarkdownImageURLs(content); len(urls) != 10 {
			b.Fatalf("expected 10 urls, got %d", len(urls))
		}
	}
}
