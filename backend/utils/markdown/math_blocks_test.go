package markdown_test

import (
	"strings"
	"testing"

	"myblogx/utils/markdown"
)

// 块级公式（$$ … $$）与列表的相容性：不许 panic，也不许把公式拽出列表。
//
// # 事故复盘
//
// 线上写文章（含后台 AI 起草）只要在列表项里缩进写一段 $$ 公式，保存就 500。链路是：
//
//  1. 消毒要把 MathBlock 换成裸文本（mdrenderer 没有 MathBlock 渲染器，不换就报
//     unsupported node，整篇正文写成空串）；
//  2. 裸文本里的换行不经过 mdrenderer 的「按行加前缀」，于是 `  $$\n  x^2\n  $$` 被渲染成
//     `  $$\nx^2\n$$\n` —— 公式被拽出列表，成了一条坏 Markdown；
//  3. 同一次请求里 MdToText（生成摘要）会再解析一次这条坏 Markdown，而 goldmark-mathjax 的
//     块解析器把「当前公式块缩进」存在一个全局 context 键上、Close 时置 nil，碰上
//     「上一块先关、下一块还开着」就对 nil 做类型断言 → panic → 500。
//
// 修法：解析前把整块公式换成占位符、渲染后按实际缩进搬回（见 math_blocks.go），
// 让第三方块解析器一次都不碰 `$$`。下面这些用例锁的就是这个不变量。

// mathBlockShapes 是所有历史事故形状 + 常见写法：每个都必须「不 panic、可重复消毒」。
var mathBlockShapes = map[string]string{
	"列表内缩进公式":    "- 第一项\n\n  $$\n  x^2\n  $$\n\n- 第二项\n",
	"公式在列表记号后":   "- $$\n  x^2\n  $$\n",
	"有序列表公式":     "1. 第一步\n\n   $$\n   w := w + \\eta y x\n   $$\n",
	"嵌套列表公式":     "- 外层\n\n  - 内层\n\n    $$\n    x^2\n    $$\n",
	"列表里两段公式":    "- 第一项\n\n  $$\n  a\n  $$\n\n  $$\n  b\n  $$\n",
	"空公式块":       "前文\n\n$$\n$$\n",
	"空块接未闭合块":    "$$\n$$\n$$\n",
	"已丢缩进的历史坏内容": "- 第一项\n  $$\nx^2\n$$\n- 第二项\n",
	"引用内列表内公式":   "> - 第一项\n>\n>   $$\n>   x^2\n>   $$\n",
	"顶层公式":       "行内 $a+b$ 与块级：\n\n$$\nx^2+y^2=z^2\n$$\n",
	"公式后接正文":     "- 第一项\n\n  $$\n  x^2\n  $$\n\n  续写正文\n",
	"分隔符带行尾空白":   "- 第一项\n\n  $$  \n  x^2\n  $$  \n",
	"代码块里的美元符":   "- 第一项\n\n  ```bash\n  echo $$\n  ```\n",
}

func TestMathBlockShapesNeverPanic(t *testing.T) {
	for name, md := range mathBlockShapes {
		t.Run(name, func(t *testing.T) {
			// 测试框架自带 recover：真 panic 就是这个用例失败，不需要手写断言。
			safe := markdown.MdToSafe(md)
			// 写文章路径上紧接着会跑这两条（摘要 / 纯文本），它们会再解析一次消毒结果。
			_ = markdown.MdToText(safe)
			_ = markdown.MdToPlainText(md)
			_ = markdown.MdToHTMLSafe(md)
		})
	}
}

func TestMdToSafeKeepsMathBlockInsideListItem(t *testing.T) {
	md := "- 第一项\n\n  $$\n  x^2\n  $$\n\n- 第二项\n"
	safe := markdown.MdToSafe(md)

	// 公式仍在列表项里（缩进 2），闭合分隔符也带同样缩进 —— 这是"没被拽出列表"的判据。
	if !strings.Contains(safe, "  $$\n  x^2\n  $$\n") {
		t.Fatalf("列表内公式丢了缩进：%q", safe)
	}
	// 后一个列表项还在（坏 Markdown 会把第二项吞进公式或粘进第一项）。
	if !strings.Contains(safe, "- 第二项") {
		t.Fatalf("列表第二项被吞掉：%q", safe)
	}
	// 顶层不该冒出裸的闭合分隔符（`\n$$\n` 前面没有缩进就是被拽出去了）。
	if strings.Contains(safe, "\n$$\n") {
		t.Fatalf("公式被拽到顶层：%q", safe)
	}
}

func TestMdToSafeKeepsMathBlockInBlockquote(t *testing.T) {
	md := "> - 第一步\n>\n>   $$\n>   x^2\n>   $$\n"
	safe := markdown.MdToSafe(md)

	if !strings.Contains(safe, ">   $$\n>   x^2\n>   $$") {
		t.Fatalf("引用内的公式丢了引用前缀：%q", safe)
	}
}

func TestMdToSafeDropsEmptyMathBlock(t *testing.T) {
	// 空公式渲染出来就是一条空公式，留着只会喂给第三方解析器去崩。
	safe := markdown.MdToSafe("前文\n\n$$\n$$\n")
	if strings.Contains(safe, "$$") {
		t.Fatalf("空公式块应被丢掉：%q", safe)
	}
	if !strings.Contains(safe, "前文") {
		t.Fatalf("正文不该被一起丢掉：%q", safe)
	}
}

func TestMdToSafeHealsMathBlockEscapedFromList(t *testing.T) {
	// 历史数据的形状：消毒把公式拽出了列表（`  $$` 之后的行没有缩进）。
	// 再存一次应该自愈回列表里，而不是继续烂下去。
	safe := markdown.MdToSafe("- 第一项\n  $$\nx^2\n$$\n- 第二项\n")

	if !strings.Contains(safe, "  $$\n  x^2\n  $$\n") {
		t.Fatalf("坏内容没有自愈：%q", safe)
	}
}

func TestMdToSafeIsIdempotentOnMathBlocks(t *testing.T) {
	for name, md := range mathBlockShapes {
		t.Run(name, func(t *testing.T) {
			once := markdown.MdToSafe(md)
			twice := markdown.MdToSafe(once)

			// 幂等：第二次保存不再加壳、不再挪位置，也不再 panic。
			if once != twice {
				t.Fatalf("消毒不幂等：\n一轮 %q\n二轮 %q", once, twice)
			}
		})
	}
}

func TestMdToSafeLeavesDollarSignsInCodeFence(t *testing.T) {
	md := "```bash\nprintf '%s\\n' $$\n$$\n```\n"
	safe := markdown.MdToSafe(md)

	// 代码块里的 `$$` 是代码，不是公式：既不搬走，也不被吞掉。
	if strings.Count(safe, "$$") != 2 {
		t.Fatalf("代码块里的美元符被动过：%q", safe)
	}
}

func TestMdToTextKeepsMathContentOutOfAbstract(t *testing.T) {
	// 摘要走 MdToText：公式正文不该 panic，且列表项文字要留下来。
	text := markdown.MdToText(markdown.MdToSafe("- 第一项\n\n  $$\n  x^2\n  $$\n"))
	if !strings.Contains(text, "第一项") {
		t.Fatalf("列表项文字丢了：%q", text)
	}
}
