package articlesync

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
)

func buildBenchMarkdown(sections int) string {
	var b strings.Builder
	b.WriteString("前言：这篇文章介绍 MySQL binlog 到 Elasticsearch 的文章搜索投影架构与一致性保障。\n\n")
	for i := 1; i <= sections; i++ {
		if i%3 == 1 {
			b.WriteString("## 第 " + strconv.Itoa(i) + " 章：核心模块设计\n\n")
		} else {
			b.WriteString("### 第 " + strconv.Itoa(i) + " 节：实现细节与边界\n\n")
		}
		b.WriteString("本节围绕 **高并发读路径**、`content_parts` 分段索引以及 [设计文档](https://example.com/spec) 展开说明。\n\n")
		b.WriteString("- 减少冗余解析与内存拷贝\n- 保证搜索文档逐字节一致\n\n")
		if i%4 == 0 {
			b.WriteString("<div class=\"svg-block\"><svg viewBox=\"0 0 120 40\"><title>数据流</title><text>图内文字</text><rect width=\"120\" height=\"40\"/></svg><center>图 " + strconv.Itoa(i) + " 架构图注</center></div>\n\n")
		}
	}
	return b.String()
}

var benchDocSink map[string]any

func benchmarkArticleDoc(b *testing.B, sections int) {
	categoryID := ctype.NewID(301)
	authorID := ctype.NewID(101)
	articleID := ctype.NewID(9001)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	snapshot := ArticleRowSnapshot{
		ID:               articleID,
		CreatedAt:        now,
		UpdatedAt:        now,
		Title:            "后端读路径与纯计算性能优化实证",
		Abstract:         "系统梳理 Markdown 解析、ES 文档投影与内容过滤的性能瓶颈与零语义变更优化。",
		Content:          buildBenchMarkdown(sections),
		CategoryID:       &categoryID,
		Cover:            "https://image.example.com/myblogx/images/20261201/cover.png",
		AuthorID:         authorID,
		ViewCount:        1280,
		DiggCount:        64,
		CommentCount:     18,
		FavorCount:       42,
		CommentsToggle:   true,
		PublishStatus:    enum.ArticleStatusPublished,
		VisibilityStatus: enum.ArticleVisibilityVisible,
	}
	deps := articleProjectionOptions{
		CategoryTitleMap: map[ctype.ID]string{categoryID: "后端工程"},
		AuthorMap: map[ctype.ID]authorSnapshot{
			authorID: {Nickname: "架构师", Avatar: "https://image.example.com/myblogx/images/20261201/avatar.png", IsAdmin: true},
		},
		ArticleTagsMap: map[ctype.ID][]ESTag{
			articleID: {
				{ID: ctype.NewID(1), Title: "Go"},
				{ID: ctype.NewID(2), Title: "Elasticsearch"},
				{ID: ctype.NewID(3), Title: "Performance"},
			},
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchDocSink = buildArticleESDocumentFromSnapshot(snapshot, deps)
	}
}

func BenchmarkBuildArticleESDocument_10Sections(b *testing.B) {
	benchmarkArticleDoc(b, 10)
}

func BenchmarkBuildArticleESDocument_20Sections(b *testing.B) {
	benchmarkArticleDoc(b, 20)
}
