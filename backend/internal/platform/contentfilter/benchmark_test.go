package contentfilter_test

import (
	"fmt"
	"strings"
	"testing"

	"myblogx/internal/platform/contentfilter"
)

func buildBenchEngine(b *testing.B) *contentfilter.Engine {
	b.Helper()
	words := []contentfilter.Word{
		{Word: "vpn", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryPolitics},
		{Word: "冰毒", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryDrugs},
		{Word: "办假证", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryFakeDocs},
		{Word: "代开发票", Tier: contentfilter.TierWatch, Category: contentfilter.CategoryFraud},
		{Word: "炸弹", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence},
		{Word: "套接", Tier: contentfilter.TierWatch, Category: contentfilter.CategoryFraud},
		{Word: "赌场", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryGambling},
		{Word: "色情网站", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryPorn},
	}
	for i := 0; i < 200; i++ {
		words = append(words, contentfilter.Word{
			Word:     fmt.Sprintf("违禁样本词%03d", i),
			Tier:     contentfilter.TierWatch,
			Category: contentfilter.CategoryFraud,
		})
	}
	whitelist := []string{
		"安全套接层",
		"fork 炸弹",
		"冰毒科普",
		"瑞士军刀",
	}
	for i := 0; i < 40; i++ {
		whitelist = append(whitelist, fmt.Sprintf("安全科普白名单短语%02d", i))
	}
	eng, err := contentfilter.NewEngine(words, whitelist)
	if err != nil {
		b.Fatalf("NewEngine failed: %v", err)
	}
	return eng
}

var (
	benchCleanShort = "这是一条非常正常的读者评论，讨论 Go 语言并发模型、数据库索引优化与缓存一致性问题，没有任何违规内容。"
	benchCleanLong  = strings.Repeat("在生产环境排查 MySQL 慢查询与 Redis 管线延迟时，首先要建立可复现的基准测试，再逐项量化收益与分配开销。", 80)
	benchHitLong    = strings.Repeat("这是一段正常的技术文章正文，用于模拟真实文章篇幅与中英文标点混合排版。", 30) +
		" 这里讨论了安全套接层协议，也测试全角绕过 ＶＰＮ 以及零宽插入 冰\u200b毒 和分隔符 办、假、证 的等长替换。" +
		strings.Repeat("后续段落继续说明性能基准采集口径与回归验证流程，不包含任何敏感词。", 30)
	benchFilterSink contentfilter.Result
)

func BenchmarkEngineFilter_CleanShort(b *testing.B) {
	eng := buildBenchEngine(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchFilterSink = eng.Filter(benchCleanShort)
	}
}

func BenchmarkEngineFilter_CleanArticle(b *testing.B) {
	eng := buildBenchEngine(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchFilterSink = eng.Filter(benchCleanLong)
	}
}

func BenchmarkEngineFilter_HitArticle(b *testing.B) {
	eng := buildBenchEngine(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchFilterSink = eng.Filter(benchHitLong)
	}
}
