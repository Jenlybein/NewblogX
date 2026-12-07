package markdown

import (
	"bytes"
	"strings"
	"unicode"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark/text"
)

var (
	strictTextPolicy   = newStrictTextPolicy()
	userContentPolicy  = newUserContentPolicy()
	htmlEscapeReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

func init() {
	// 预先触发 bluemonday 内部的 sync.Once 初始化，确保运行期 Sanitize 纯只读、零首次初始化抖动。
	_ = strictTextPolicy.Sanitize("")
	_ = userContentPolicy.Sanitize("")
	_ = safeHTMLFragmentPolicy.Sanitize("")
}

func newStrictTextPolicy() *bluemonday.Policy {
	// 移除所有 HTML 标签，只保留文本内容
	p := bluemonday.StrictPolicy()
	// 图形内部的文字不算正文：整棵 SVG 子树连内容一起丢掉。
	p.SkipElementsContent("svg")
	return p
}

// MdToText 输出纯文本：不允许任何 HTML 标签存在。
//
// # 为什么要跳过整个 SVG 子树
//
// 正文放行内联 SVG 之后（#137），图形里的文字（<title> / <desc> / <text>）
// 会被 StrictPolicy 剥掉标签后当成正文留下来。但它们是**图的内部标注**，
// 不属于作者叙述——漏进摘要会让列表页冒出看不懂的碎片（例如"图里的文字"）。
//
// 所以这里把 <svg> 连同其内容整体丢弃。图注（<center> 之类）不在 SVG 内部，
// 仍会保留，因为它确实是作者写的说明。
func MdToText(md string) string {
	raw := getRawHTML(md)
	return strictTextPolicy.Sanitize(raw)
}

// 纯文本输出，且清空所有换行和冗余空白，适合单个段落使用
func MdToTextParagraph(md string) string {
	return collapseWhitespace(MdToText(md))
}

// 纯文本输出，且清空所有冗余空白
func MdToPlainText(value string) string {
	return normalizePlainTextLines(MdToText(value))
}

// collapseWhitespace 将任意空白序列折叠为单个空格并去掉首尾空白，语义等价于
// strings.Join(strings.Fields(strings.TrimSpace(s)), " ")，避免中间切片分配。
func collapseWhitespace(s string) string {
	var b strings.Builder
	inSpace := false
	hasWord := false
	for _, r := range s {
		if isUnicodeSpace(r) {
			inSpace = true
			continue
		}
		if hasWord && inSpace {
			b.WriteByte(' ')
		}
		if !hasWord {
			b.Grow(len(s))
			hasWord = true
		}
		b.WriteRune(r)
		inSpace = false
	}
	return b.String()
}

// normalizePlainTextLines 按行折叠行内空白并跳过空行，语义等价于
// 统一换行符 → 逐行 strings.Join(strings.Fields(line), " ") → 跳过空行 → "\n" 拼接。
func normalizePlainTextLines(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	hasOutput := false
	lineHasWord := false
	pendingSpace := false

	for _, r := range s {
		if r == '\r' || r == '\n' {
			lineHasWord = false
			pendingSpace = false
			continue
		}
		if isUnicodeSpace(r) {
			if lineHasWord {
				pendingSpace = true
			}
			continue
		}
		if !lineHasWord {
			if hasOutput {
				b.WriteByte('\n')
			}
			hasOutput = true
			lineHasWord = true
		} else if pendingSpace {
			b.WriteByte(' ')
		}
		pendingSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// isUnicodeSpace 与 unicode.IsSpace 完全一致，为常见 ASCII 空白走 O(1) 快路径。
func isUnicodeSpace(r rune) bool {
	if r < 0x80 {
		switch r {
		case ' ', '\t', '\n', '\v', '\f', '\r':
			return true
		default:
			return false
		}
	}
	return unicode.IsSpace(r)
}

// 允许所有 HTML 标签存在，不做任何过滤
func MdToHTMLUnsafe(md string) string {
	return getRawHTML(md)
}

// newUserContentPolicy 造一份"用户内容"白名单（UGC 策略 + 站内放行项）。
//
// 这是全仓**唯一**一份用户可写 HTML 的白名单：文章正文（markdown 渲染后）与
// 右栏富文本卡都从这里取。两处若各自抄一份 Allow/Block 清单，迟早一边补了
// 另一边没补。需要更窄的档位时在本函数上收窄参数，不另起一份。
func newUserContentPolicy() *bluemonday.Policy {
	// 以 UGC 策略为基础（允许基本格式、链接等）
	// UGC策略已经很严格，想再禁用一些标签则使用SkipElementsContent
	p := bluemonday.UGCPolicy()

	// 允许数学公式用到的 class 和标签
	p.AllowAttrs("class").Matching(reMath).OnElements("span", "div")

	// 放行标题 id（用于标题锚点）
	p.AllowAttrs("id").Matching(reUserContentID).OnElements("h1", "h2", "h3", "h4", "h5", "h6")

	// 放行图片缩放（Typora 常用）
	p.AllowStyles("zoom").Matching(reZoomValue).OnElements("img")

	return p
}

// 过滤掉不安全的 HTML，如 <script>, <onerror> 等
func MdToHTMLSafe(md string) string {
	raw := getRawHTML(md)
	return userContentPolicy.Sanitize(raw)
}

// SanitizeRichTextHTML 清洗"后台直接写出的 HTML"（右栏富文本卡）。
//
// 与 MdToHTMLSafe 共用同一份白名单，区别只在入口：这里拿到的已经是 HTML，
// 不再过 markdown 渲染器（否则运营写的 `<h2>` 会被当成源码文本转义）。
// 脚本、内联事件、iframe 与 javascript:/data: 伪协议由 UGC 策略剥离。
func SanitizeRichTextHTML(html string) string {
	if strings.TrimSpace(html) == "" {
		return ""
	}
	return userContentPolicy.Sanitize(html)
}

// Markdown 内容过滤，确保安全合规
func MdToSafe(md string) string {
	safe, ok := safeMarkdown(md)
	if ok {
		return safe
	}
	// 走到这里说明第三方解析器 panic 了。宁可退化成「HTML 全部转义的源码」，也不要
	// 500，更不要把正文写成空串 —— 内容还在，只是标签变成可见文本（详见 degradeMarkdown）。
	return degradeMarkdown(md)
}

// safeMarkdown 是 MdToSafe 的本体：ok=false 表示解析/渲染过程中 panic。
func safeMarkdown(md string) (out string, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			ok = false
		}
	}()

	md = normalizeMarkdownSyntax(md)

	// 块级公式先整块搬走：既保住列表 / 引用里的缩进，也不让 goldmark-mathjax 的块解析器
	// 碰到 `$$`（它的 Close 会把 context 键置 nil，空块 / 嵌套形状必 panic）。
	// 机制与事故复盘见 math_blocks.go。
	masked, blocks := maskMathBlocks(md)
	source := []byte(masked)

	// 每次调用新建一份干净引擎：mdrenderer 的渲染状态粘在实例上且无法外部重置，
	// 复用会让上一次的残留状态污染本次输出（根因与取舍详见 init.go 注释）。
	eng := newSafeEngine()

	doc := eng.Parser().Parse(text.NewReader(source))
	sanitizeSafeMarkdownAST(doc, source)

	var buf bytes.Buffer
	if err := eng.Renderer().Render(&buf, source, doc); err != nil {
		return "", true
	}
	return restoreMathBlocks(buf.String(), blocks), true
}

// degradeMarkdown 是「消毒器自己崩了」时的最后一道：把 HTML 元字符转义后原样返回。
//
// 为什么不是返回空串：空串会把作者的正文直接写没；整篇转义只是让标签变成可见文本 ——
// 读者看到的是源码，但内容还在，也不会漏过脚本。Markdown 语法（标题 / 列表 / 公式）
// 不受影响，因为它不依赖这三个字符。
func degradeMarkdown(md string) string {
	return htmlEscapeReplacer.Replace(md)
}

// 提取纯文本前 n 个字符
func ExtractText(text string, length int) string {
	if length <= 0 {
		return ""
	}
	count := 0
	for i := range text {
		if count == length {
			return text[:i]
		}
		count++
	}
	return text
}
