package markdown_test

import (
	"strings"
	"testing"

	"myblogx/utils/markdown"
)

var (
	benchPlainArticle = strings.Repeat(`## 架构与并发设计

这是一篇包含**粗体**、*斜体*、`+"`行内代码`"+`与[外部链接](https://example.com/docs/arch)的技术文章段落。
在真实博客阅读与同步链路中，文章正文通常包含多级标题、列表项、表格以及代码块。

- 第一项：保证数据一致性与可复现验证
- 第二项：减少不必要的堆分配与重复解析
- 第三项：在零语义变更的前提下压低 CPU 与延迟

| 维度 | 基线方案 | 说明 |
| --- | --- | --- |
| 解析 | goldmark | GFM + MathJax |
| 消毒 | bluemonday | 策略白名单过滤 |

`+"```go\nfunc Add(a, b int) int {\n\treturn a + b\n}\n```"+`

`, 10)

	benchMathArticle = `# 数值优化与概率推导

行内公式 $f(x) = \sum_{i=1}^{n} w_i x_i + b$ 与条件期望 $\mathbb{E}[X \mid Y]$。

` + strings.Repeat(`## 推导小节

1. 先写出目标函数：

   $$
   \mathcal{L}(\theta) = \frac{1}{N} \sum_{i=1}^{N} \left(y_i - f_\theta(x_i)\right)^2 + \lambda \|\theta\|_2^2
   $$

   其中正则项控制模型复杂度。

> 引用中的块级公式：
>
> $$
> \nabla_\theta \mathcal{L}(\theta) = -\frac{2}{N} \sum_{i=1}^{N} (y_i - f_\theta(x_i)) \nabla_\theta f_\theta(x_i) + 2\lambda\theta
> $$

`, 4)

	benchSVGArticle = `# 系统架构图解

下面展示请求处理与异步投影的核心数据流：

` + strings.Repeat(`<div class="svg-block">

<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 820 260" role="img" style="width:100%;max-width:760px;height:auto">
<title>请求与同步链路</title><desc>从 API 到 MySQL 与 ES 的异步投影流程</desc>
<g>
  <rect x="20" y="30" width="180" height="80" rx="12" fill="#fbfcfd" stroke="#3f6ea6" stroke-width="2"/>
  <text x="110" y="75" font-size="15" text-anchor="middle" fill="#1f2430">HTTP API</text>
  <path d="M200,70 L280,70" stroke="#3f6ea6" stroke-width="2"/>
  <rect x="280" y="30" width="180" height="80" rx="12" fill="#fbfcfd" stroke="#3f6ea6" stroke-width="2"/>
  <text x="370" y="75" font-size="15" text-anchor="middle" fill="#1f2430">MySQL Binlog</text>
  <path d="M460,70 L540,70" stroke="#3f6ea6" stroke-width="2"/>
  <rect x="540" y="30" width="200" height="80" rx="12" fill="#fbfcfd" stroke="#3f6ea6" stroke-width="2"/>
  <text x="640" y="75" font-size="15" text-anchor="middle" fill="#1f2430">ES Projection</text>
</g>
</svg>

<center>图：核心数据流示意</center>

</div>

这是图表下方的正文说明段落，包含 [参考链接](https://example.com) 与 **重点描述**。

`, 3)

	benchContentPartsArticle = buildMultiHeadingArticle(10)
	benchLongUTF8Text        = strings.Repeat("这是一段用于基准测试的中文与English混合长文本，用来度量按rune截断摘要前缀时的内存分配开销。", 400)
	benchRichTextHTML        = `<div class="card"><h3>站长公告</h3><p>欢迎阅读 <strong>NewblogX</strong> 技术笔记，查看 <a href="https://example.com/about">关于页</a> 或 <span class="math inline">O(n \log n)</span> 复杂度说明。</p><img src="https://cdn.example.com/a.png" style="zoom:80%"><script>alert(1)</script></div>`
)

func buildMultiHeadingArticle(headings int) string {
	var b strings.Builder
	b.WriteString("前言段落：本文系统梳理后端性能优化的方法论与实证基准。\n\n")
	for i := 0; i < headings; i++ {
		if i%3 == 0 {
			b.WriteString("## 一级章节 ")
		} else {
			b.WriteString("### 子章节 ")
		}
		b.WriteString(strings.Repeat("主题", 2))
		b.WriteString("\n\n")
		b.WriteString("这里包含 **加粗说明**、`code_token` 以及 [文档链接](https://example.com/doc) 等常规 Markdown 内容。\n\n")
		b.WriteString("- 要点一：零语义变更优先\n- 要点二：实测前后对比\n\n")
		if i%4 == 0 {
			b.WriteString("<div class=\"svg-block\"><svg viewBox=\"0 0 100 40\"><title>示意图</title><text>图内标注</text><rect width=\"100\" height=\"40\"/></svg><center>图注说明</center></div>\n\n")
		}
	}
	return b.String()
}

var benchSinkString string
var benchSinkParts []markdown.ContentPart

func BenchmarkMdToSafe_Plain(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		benchSinkString = markdown.MdToSafe(benchPlainArticle)
	}
}

func BenchmarkMdToSafe_Math(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		benchSinkString = markdown.MdToSafe(benchMathArticle)
	}
}

func BenchmarkMdToSafe_InlineSVG(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		benchSinkString = markdown.MdToSafe(benchSVGArticle)
	}
}

func BenchmarkMdToText_Article(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		benchSinkString = markdown.MdToText(benchSVGArticle)
	}
}

func BenchmarkMdToPlainText_Article(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		benchSinkString = markdown.MdToPlainText(benchPlainArticle)
	}
}

func BenchmarkMdToContentParts_Article(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		benchSinkParts = markdown.MdToContentParts(benchContentPartsArticle)
	}
}

func BenchmarkExtractText_LongArticle(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		benchSinkString = markdown.ExtractText(benchLongUTF8Text, 150)
	}
}

func BenchmarkSanitizeRichTextHTML(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		benchSinkString = markdown.SanitizeRichTextHTML(benchRichTextHTML)
	}
}
