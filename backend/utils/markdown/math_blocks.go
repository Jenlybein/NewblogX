package markdown

import (
	"regexp"
	"strconv"
	"strings"
)

// 块级公式（`$$ … $$`）的搬运：解析前搬走，渲染后搬回。
//
// # 为什么不让 goldmark 自己解析块级公式
//
// 两件事叠在一起，导致「列表里写 $$」必然出事：
//
//  1. goldmark-mathjax 的块解析器把「当前打开的公式块缩进」存在**一个** parser.Context 键上
//     （block.go 的 mathBlockInfoKey），Close 时直接置 nil。于是只要「上一块先关、下一块还开着」，
//     随后的 Continue 就会对 nil 做类型断言 → panic。实测 `$$`+`$$`+`$$`（空块 + 未闭合块）
//     这种形状必崩，而它恰好是本文件第二条渲染出来的形态。
//  2. 消毒阶段必须把 MathBlock 换成裸文本（mdrenderer 没有 MathBlock 渲染器，不换就报
//     unsupported node 并把整篇正文写成空串）。裸文本里的换行不经过 mdrenderer 的「按行加前缀」
//     逻辑，于是 `  $$` / `  x^2` / `  $$` 被渲染成 `  $$`、`x^2`、`$$` —— 公式被拽出列表。
//     这条坏 Markdown 再进一次消毒就会踩中第 1 条（写文章的路径上 MdToText 会再解析一次），
//     接口直接 500。
//
// 所以块级公式改为**由这里搬运**：解析前把整块换成一行占位符（纯字母数字的普通文本），让
// goldmark 完全看不到 `$$`；渲染后按占位符那一行**实际渲染出来的前缀**把公式原样放回。
// 这样：
//   - 列表 / 引用里的公式留在原地，缩进与作者写的一致；
//   - goldmark 的块公式解析器一次都不会被调用，第 1 条 panic 从源头消失；
//   - 空公式块（`$$` 紧跟 `$$`，渲染出来是一条空公式）直接丢掉，不再产生必崩的形状。
//
// 不做的事：不把公式挪到列表外、不合并成单行 `$$ … $$`。前者会把有序列表劈成两段（编号重排），
// 后者是 goldmark-mathjax 不认的写法（它只认独占一行的闭合分隔符），会让下一次解析把后文吞进公式。

// mathBlockSpan 是一个公式块最多跨多少行：超了就当成「漏了闭合分隔符」，按原文留着。
const mathBlockSpan = 60

// mathListMarkerRe 匹配「整行前缀就是一个列表记号」的情况：`- ` / `1. ` / `*  `。
//
// 命中时续行要换成等宽的**空格**：`- $$` 的下一行该是 `  x^2` 而不是 `- x^2`。
var mathListMarkerRe = regexp.MustCompile(`^([ \t]*)(?:[-*+]|\d{1,9}[.)])([ \t]+)$`)

// mathOpenerOnMarkerRe 匹配「分隔符直接写在列表记号后面」的收尾部分：`- $$`。
//
// goldmark-mathjax 认这种写法（BlockOffset 指到 `$$` 就开块），前端也照常渲染成块级公式，
// 所以这里同样搬走，否则它又会走「MathBlock → 裸文本」那条丢缩进的老路。
var mathOpenerOnMarkerRe = regexp.MustCompile(`^(?:[-*+]|\d{1,9}[.)])[ \t]+\$\$$`)

// mathBlock 是一块被搬走的公式：占位符 + 公式内容行（已去掉容器前缀）。
type mathBlock struct {
	token string
	lines []string
}

// mathContainerPrefixLen 返回行首容器前缀字节长度（等价于 `^(?:[ \t]*>[ \t]*)*[ \t]*`）。
func mathContainerPrefixLen(line string) int {
	i := 0
	for i < len(line) {
		switch line[i] {
		case ' ', '\t', '>':
			i++
		default:
			return i
		}
	}
	return i
}

// leadingFenceMarker 解析行首围栏代码块标记（等价于对 TrimLeft(line, " \t") 跑 `^(`{3,}|~{3,})`）。
func leadingFenceMarker(line string) (byte, bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i+2 >= len(line) {
		return 0, false
	}
	ch := line[i]
	if ch != '`' && ch != '~' {
		return 0, false
	}
	if line[i+1] == ch && line[i+2] == ch {
		return ch, true
	}
	return 0, false
}

func stripMathContainerPrefix(line string) string {
	if n := mathContainerPrefixLen(line); n > 0 {
		return line[n:]
	}
	return line
}

func isBlankLines(lines []string) bool {
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			return false
		}
	}
	return true
}

// maskMathBlocks 把源码里的 `$$ … $$` 块换成占位符，返回替换后的源码与块表。
//
// 围栏代码块里的 `$$` 一律当代码，不动。
func maskMathBlocks(source string) (string, []mathBlock) {
	if !strings.Contains(source, "$$") {
		return source, nil
	}

	lines := strings.Split(source, "\n")
	out := make([]string, 0, len(lines))
	blocks := make([]mathBlock, 0, 2)
	changed := false

	inFence := false
	var fenceChar byte
	for i := 0; i < len(lines); i++ {
		line := lines[i]

		if ch, ok := leadingFenceMarker(line); ok {
			if !inFence {
				inFence, fenceChar = true, ch
			} else if ch == fenceChar {
				inFence, fenceChar = false, 0
			}
			out = append(out, line)
			continue
		}
		if inFence {
			out = append(out, line)
			continue
		}

		// 两种开行写法：独占一行的 `$$`，以及紧跟在列表记号后面的 `- $$`。
		// 行尾空白先去掉，占位符要独占「分隔符之前」的那段前缀。
		prefixLen := mathContainerPrefixLen(line)
		prefix := line[:prefixLen]
		rest := strings.TrimRight(line[prefixLen:], " \t")

		var head string
		switch {
		case rest == "$$":
			head = prefix
		case strings.HasSuffix(rest, "$$") && mathOpenerOnMarkerRe.MatchString(rest):
			head = prefix + strings.TrimSuffix(rest, "$$")
		default:
			out = append(out, line)
			continue
		}

		closing := -1
		for j := i + 1; j < len(lines) && j-i <= mathBlockSpan; j++ {
			if strings.TrimSpace(stripMathContainerPrefix(lines[j])) == "$$" {
				closing = j
				break
			}
		}
		if closing < 0 {
			// 没找到闭合分隔符：按原文留着（宁可显示成源码，也不吞掉后文）。
			out = append(out, line)
			continue
		}

		body := make([]string, 0, closing-i-1)
		for _, inner := range lines[i+1 : closing] {
			body = append(body, strings.TrimRight(stripMathContainerPrefix(inner), " \t"))
		}

		if isBlankLines(body) {
			// 空公式：整块丢掉（渲染出来本来就是一条空公式，留着只会喂给第三方解析器去崩）。
			changed = true
			i = closing
			continue
		}

		token := "jellymathblock" + strconv.Itoa(len(blocks)) + "x7f3a"
		blocks = append(blocks, mathBlock{token: token, lines: body})
		out = append(out, head+token)
		changed = true
		i = closing
	}

	if !changed {
		return source, nil
	}
	return strings.Join(out, "\n"), blocks
}

// restoreMathBlocks 把渲染结果里的占位符换回公式块。
//
// 缩进取**占位符那一行实际渲染出来的前缀**：列表项自己的 `  `、引用的 `> `、
// 或者 `- ` 这种列表记号（命中时续行换成等宽空格）。
func restoreMathBlocks(rendered string, blocks []mathBlock) string {
	if len(blocks) == 0 {
		return rendered
	}

	// 单遍定位全部按顺序出现的占位符，用 strings.Builder 一次性拼装，避免 O(B*N) 反复拷贝。
	var b strings.Builder
	b.Grow(len(rendered) + len(blocks)*64)
	cursor := 0
	var missing []mathBlock

	for idx, block := range blocks {
		rel := strings.Index(rendered[cursor:], block.token)
		if rel < 0 {
			// 若极端情况下顺序被打乱（占位符出现在 cursor 之前），回落逐块扫描保持完全等价。
			if strings.Contains(rendered[:cursor], block.token) {
				b.WriteString(rendered[cursor:])
				return restoreMathBlocksFallback(b.String(), blocks[idx:])
			}
			missing = append(missing, block)
			continue
		}
		pos := cursor + rel
		b.WriteString(rendered[cursor:pos])

		lineStart := strings.LastIndexByte(rendered[:pos], '\n') + 1
		prefix := continuationPrefix(rendered[lineStart:pos])
		writeMathBlockText(&b, prefix, block.lines)
		cursor = pos + len(block.token)
	}
	b.WriteString(rendered[cursor:])

	for _, block := range missing {
		// 占位符没出现在渲染结果里（理论上不会：它是一个普通段落）。
		// 宁可把公式补在末尾，也不能静默丢掉作者写的内容。
		cur := b.String()
		if !strings.HasSuffix(cur, "\n") && cur != "" {
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
		writeMathBlockText(&b, "", block.lines)
		b.WriteByte('\n')
	}
	return b.String()
}

func restoreMathBlocksFallback(rendered string, blocks []mathBlock) string {
	for _, block := range blocks {
		index := strings.Index(rendered, block.token)
		if index < 0 {
			if !strings.HasSuffix(rendered, "\n") && rendered != "" {
				rendered += "\n"
			}
			rendered += "\n" + buildMathBlockText("", block.lines) + "\n"
			continue
		}
		lineStart := strings.LastIndexByte(rendered[:index], '\n') + 1
		prefix := continuationPrefix(rendered[lineStart:index])

		rendered = rendered[:index] + buildMathBlockText(prefix, block.lines) + rendered[index+len(block.token):]
	}
	return rendered
}

// continuationPrefix 把「整行就是一个列表记号」的前缀换成等宽空格。
func continuationPrefix(prefix string) string {
	if mathListMarkerRe.MatchString(prefix) {
		return strings.Repeat(" ", len(prefix))
	}
	return prefix
}

// writeMathBlockText 将标准多行公式块直接写入 builder。
func writeMathBlockText(b *strings.Builder, prefix string, body []string) {
	b.WriteString("$$\n")
	for _, line := range body {
		if strings.TrimSpace(line) == "" {
			b.WriteByte('\n')
			continue
		}
		b.WriteString(prefix)
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(prefix)
	b.WriteString("$$")
}

// buildMathBlockText 用给定前缀拼回一个标准的多行公式块（闭合分隔符独占一行）。
func buildMathBlockText(prefix string, body []string) string {
	var b strings.Builder
	writeMathBlockText(&b, prefix, body)
	return b.String()
}
