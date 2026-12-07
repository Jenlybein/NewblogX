# 纯领域逻辑与隐式不变量演绎 / 结构归纳证明（#566 / ADR-0040）

> 本文件收纳阶段①（T6 `#566`）全仓纯函数模块的书面结构归纳与分情况演绎证明。
> 每节严格列出：**源码位置 → 显式前置假设 → 形式化定理 → 证明步骤 → 边界 caveats / 已证伪反例**。
> 对应三态登记见 [invariants.yaml](../invariants.yaml)；最小可复现反例见 `docs/verification/counterexamples/`。

---

## 目录

1. [运行时配置深度合并（`platform/config/merge.go`）](#1-运行时配置深度合并platformconfigmergego)
2. [内容过滤影子串归一化与等长掩码（`platform/contentfilter/`）](#2-内容过滤影子串归一化与等长掩码platformcontentfilter)
3. [Markdown 块级公式有界搬运与恢复（`utils/markdown/math_blocks.go`）](#3-markdown-块级公式有界搬运与恢复utilsmarkdownmath_blocksgo)
4. [分页参数归一化与偏移边界（`internal/kernel/page/page.go`）](#4-分页参数归一化与偏移边界internalkernelpagepagego)
5. [图形验证码配置归一化（`internal/site/app/captcha.go`）](#5-图形验证码配置归一化internalsiteappcaptchago)
6. [AI 三层模型路由回落（`internal/ai/routing.go` + `internal/site/app/ai_routing.go`）](#6-ai-三层模型路由回落internalairoutinggo--internalsiteappai_routinggo)
7. [文章发布质量闸门木桶规则与形态封顶（`internal/article/app/quality_*.go` + `internal/ai/scoring/ai_scoring_shape.go`）](#7-文章发布质量闸门木桶规则与形态封顶internalarticleappquality_go--internalaiscoringai_scoring_shapego)
8. [禁言天数归一化跨模块对比（`comment/domain` vs `user/domain`）](#8-禁言天数归一化跨模块对比commentdomain-vs-userdomain)

---

## 1. 运行时配置深度合并（`platform/config/merge.go`）

- **源码**：`backend/internal/platform/config/merge.go:22-88`（`mergeJSON`、`toJSONMap`、`mergeMaps`）
- **台账条目**：`INV-PURE-001`（`已证明`）、`INV-PURE-002`（`已证伪`）

### 前置假设

1. `base`、`override` 均为**有限无环** JSON 值树（由 `encoding/json.Unmarshal` 产出），节点类型属于封闭集合：
   $\mathcal{V} ::= \texttt{nil} \mid \mathcal{S}\ (\text{bool/float64/string}) \mid \mathcal{A}\ (\texttt{[]any}) \mid \mathcal{M}\ (\texttt{map[string]any})$。
2. 结构体所有持久化字段均显式声明 `snake_case` `json` tag（由 `TestAllSections_都有jsonTag` 守护）。
3. 数值字段绝对值 $\le 2^{53}$（IEEE-754 `float64` 精确整数域）。

### 树深定义

$$
d(v) = \begin{cases}
0, & v \notin \mathcal{M} \text{ 或 } v = \{\} \\
1 + \max_{k \in \mathrm{dom}(v)} d(v[k]), & v \in \mathcal{M} \land v \neq \{\}
\end{cases}
$$

### 定理 1.1（逐键语义与默认回退）

对任意有限无环 $b, o \in \mathcal{M}$，令 $m = \mathrm{mergeMaps}(b, o)$，则对任意键 $k$：

1. **未提及键保留**：$k \notin \mathrm{dom}(o) \implies (k \in \mathrm{dom}(m) \iff k \in \mathrm{dom}(b)) \land (k \in \mathrm{dom}(b) \implies m[k] = b[k])$；
2. **`null` 不覆盖**：$k \in \mathrm{dom}(o) \land o[k] = \texttt{nil} \implies$ 同情形 1（不写入新键、不覆盖 `base` 已有键）；
3. **对象递归**：$k \in \mathrm{dom}(b) \cap \mathrm{dom}(o) \land b[k] \in \mathcal{M} \land o[k] \in \mathcal{M} \implies m[k] = \mathrm{mergeMaps}(b[k], o[k])$；
4. **标量 / 数组 / 类型不匹配整体替换**：其余所有 $k \in \mathrm{dom}(o) \land o[k] \neq \texttt{nil}$ 情形下，$m[k] = o[k]$（含 `""` 与 `[]any{}`）。
5. **空 / `null` 载荷回退**：`strings.TrimSpace(payload) ∈ {"", "null"}` 时，`mergeJSON(base, payload)` 直接返回 `toJSONMap(base)`（右单位元 $\mathrm{mergeMaps}(b, \{\}) = b$）。

**证明**：对 `mergeMaps`（`L69-88`）的两个循环做直接分情况检查：
- 第一个循环（`L71-73`）把 `base` 的全部键值浅复制到新分配的 `out`（因此不修改 `base` 的顶层 map）。
- 第二个循环（`L74-86`）遍历 `override`：
  - 若 `v == nil`（`L75-77`），`continue` 保持 `out[k]` 与第一个循环结束时一致，证得 (2)；
  - 若 `exists && baseIsMap && overrideIsMap`（`L78-84`），递归计算 `mergeMaps(baseMap, overrideMap)`；因 $d(o[k]) < d(o)$，递归按 $d(o) \in \mathbb{N}$ 严格递减必然终止，证得 (3)；
  - 否则（`L85`）直接 `out[k] = v`，覆盖标量、数组（不逐元素合并）或不同类型值，证得 (4)。
- $k \notin \mathrm{dom}(o)$ 在第二个循环中永不被触及，证得 (1)。`mergeJSON` `L28-31` 直接证得 (5)。$\square$

### 定理 1.2（幂等性）

对任意有限无环 $x \in \mathcal{M}$，$\mathrm{mergeMaps}(x, x) \equiv x$（深值相等 `reflect.DeepEqual`）。

**证明**（对树深 $d(x)$ 做结构归纳）：
- **归纳基** $d(x) = 0$：$x = \{\}$，循环为空，返回 $\{\} = x$。
- **归纳步** 设对所有深度 $< n$ 的 map 成立，取 $d(x) = n \ge 1$，任取键 $k \in \mathrm{dom}(x)$：
  - 若 $x[k] = \texttt{nil}$：由定理 1.1(2)，$m[k] = x[k] = \texttt{nil}$；
  - 若 $x[k] \in \mathcal{M}$：因 $d(x[k]) \le n - 1 < n$，由定理 1.1(3) 与归纳假设，$m[k] = \mathrm{mergeMaps}(x[k], x[k]) \equiv x[k]$；
  - 若 $x[k] \in \mathcal{S} \cup \mathcal{A}$：由定理 1.1(4)，$m[k] = x[k]$。
  - 若 $k \notin \mathrm{dom}(x)$：由定理 1.1(1)，$k \notin \mathrm{dom}(m)$。
  故 $\mathrm{mergeMaps}(x, x) \equiv x$。$\square$

### 推论 1.3（结合律边界）

- 在**模式同构**（同一路径上非 `nil` 值要么同为 $\mathcal{M}$，要么均非 $\mathcal{M}$）的 JSON 树上，$\mathrm{mergeMaps}(\mathrm{mergeMaps}(a, b), c) \equiv \mathrm{mergeMaps}(a, \mathrm{mergeMaps}(b, c))$（由深度归纳可得）。
- 在**允许类型变更**的一般 JSON 树上，**结合律不成立**！最小反例（已由 `TestMergeMaps_AlgebraAndSceneSkillsResurrection` 验证）：
  - $a = \{k: \{x: 1\}\},\ b = \{k: \text{"scalar"}\},\ c = \{k: \{y: 2\}\}$；
  - $\mathrm{merge}(\mathrm{merge}(a, b), c) = \{k: \{y: 2\}\} \neq \{k: \{x: 1, y: 2\}\} = \mathrm{merge}(a, \mathrm{merge}(b, c))$。

### 边界 Caveats 与已证伪反例

1. **`INV-PURE-002`（已证伪：动态 map 删键复活）**：`ai.scene_skills` 在 `site_default_settings.yaml:200-212` 预置 3 个默认键（`search_answer`、`moderation`、`scoring`）。由于 Go `map[string][]string` 与固定字段 `struct` 均序列化为 JSON object，删除 `search_answer` 键后重启会由定理 1.1(1) 从默认值复活；改写为空数组 `[]` 可由定理 1.1(4) 持久化清空。详见 [INV-PURE-002-scene-skills-resurrection.md](../counterexamples/INV-PURE-002-scene-skills-resurrection.md)。
2. **浅共享子对象**：`mergeMaps` 对未递归分支直接引用 `base` / `override` 的底层 map / slice；在 `decodeSection` 中因随后立刻 `json.Marshal(merged)` 只读消费而安全，但不宜直接把 `mergeMaps` 返回值暴露给可变调用方。
3. **大整数精度**：`toJSONMap` 经 `json.Unmarshal` 解入 `any` 时数字转为 `float64`，$|n| > 2^{53}$ 会丢精度（当前 `ctype.ID` 底层为 `string`，不受此限）。

---

## 2. 内容过滤影子串归一化与等长掩码（`platform/contentfilter/`）

- **源码**：`backend/internal/platform/contentfilter/{normalize.go,match.go,contentfilter.go}`
- **台账条目**：`INV-PURE-003`（`已证明`）、`INV-PURE-004`（`已证伪`）

### 前置假设

1. 输入 `text` 为合法 UTF-8 字符串（`len([]rune(text)) = utf8.RuneCountInString(text) = N`）。
2. `github.com/yihleego/trie.Trie.FindAll(shadowText, false)` 仅返回基于 rune 索引的区间，且 `findSpans`（`match.go:82`）额外做显式边界过滤 `emit.Begin < 0 || emit.End > len(shadowIndex) || emit.Begin >= emit.End`。

### 定理 2.1（1:1 长度守恒与影子串严格单调映射）

1. `folded` 由 `orig := []rune(text)` 逐元素经 `foldRune` 映射得到，故 `len(folded) == len(orig) == N`。
2. `shadow, shadowIndex := buildShadow(folded)` 满足：
   - `len(shadow) == len(shadowIndex) == M <= N`；
   - 对所有 $0 \le p < M$，$0 \le \texttt{shadowIndex}[p] < N$ 且 `shadow[p] == folded[shadowIndex[p]]`；
   - 对所有 $0 \le p < q < M$，$\texttt{shadowIndex}[p] < \texttt{shadowIndex}[q]$（严格递增）。

**证明**（对 `buildShadow` 循环变量 $i \in [0, N)$ 做归纳）：
- 初始 $M = 0$，性质空真成立；
- 第 $i$ 步若 `isSeparator(folded[i])` 为真则跳过；否则追加 `folded[i]` 与 $i$。由于此前追加的下标均来自 $\{0, \dots, i-1\}$，故新尾元素 $i$ 严格大于前驱且满足 $0 \le i < N$，`shadow` 与 `shadowIndex` 同步增 1。$\square$

### 定理 2.2（命中区间回映合法性）

对 `findSpans`（`match.go:75-91`）输出的每条 `span{start, end}`：

$$
0 \le \texttt{start} < \texttt{end} \le N
$$

**证明**：`L82` 保证 $0 \le b = \texttt{emit.Begin} < e = \texttt{emit.End} \le M$，故 $0 \le b \le e - 1 < M$。由定理 2.1 的严格单调性：

$$
0 \le \texttt{shadowIndex}[b] \le \texttt{shadowIndex}[e - 1] < N \implies 0 \le \texttt{shadowIndex}[b] < \texttt{shadowIndex}[e - 1] + 1 \le N. \quad \square
$$

### 定理 2.3（`mergeSpans` 并集归并正确性）

对非空输入区间集合 $S$（每个 $[s, e)$ 满足 $s < e$），`merged := mergeSpans(S)`（`match.go:137-163`）满足：
1. 两两严格不交且升序：$\forall j,\ \texttt{merged}[j].\texttt{end} < \texttt{merged}[j+1].\texttt{start}$；
2. 覆盖集合精确相等：$\bigcup_{I \in \texttt{merged}} I = \bigcup_{I \in S} I$。

**证明**：`sorted` 按 `(start ASC, end ASC)` 排序。维持循环不变量：已写入 `merged` 的区间两两严格不交且末段 `< current.start`，且 `merged ∪ {current}` 的并集等于已扫描前缀的并集。读取下一个区间 `next`（必有 `next.start >= current.start`）：
- 若 `next.start > current.end`：推送 `current` 并令 `current = next`，严格不交性与并集均保持；
- 若 `next.start <= current.end`：`current ∪ next = [current.start, max(current.end, next.end))`，`L158-160` 精确更新 `current.end`。
循环结束追加 `current`，证毕。$\square$

### 定理 2.4（按 rune 等长 `*` 替换）

对任意合法 UTF-8 文本 `text`，`res := engine.Filter(text)` 满足：
1. `utf8.RuneCountInString(res.Masked) == utf8.RuneCountInString(text)`；
2. 记 $U = \bigcup_{I \in \texttt{merged}} I \subseteq [0, N)$，则 $\forall i \in U,\ \texttt{out}[i] = \texttt{'*'}$；$\forall i \in [0, N) \setminus U,\ \texttt{out}[i] = \texttt{orig}[i]$；
3. `res.MaskedSpans == len(merged)`（非白名单覆盖命中的不交区间数）。

**证明**：
- 早退分支（`m == nil || text == ""`、`len(shadow) == 0`、`len(dictSpans) == 0`、`len(merged) == 0`）均原样返回 `text`（或 `string(orig)`），因 `text` 为合法 UTF-8，rune 数不变。
- `replaceRunes`（`match.go:166-186`）分配与 `orig` 等长的 `out` 切片，将每个钳位到 `[0, N]` 的 `[start, end)` 内元素原地覆写为 ASCII `'*'`（单 rune 合法 UTF-8），不增删任何元素，故 `len(out) == len(orig) == N`。由定理 2.2，所有区间已在 `[0, N]` 内。$\square$

### 边界 Caveats 与已证伪反例

1. **`INV-PURE-004`（已证伪：`foldRune` 全角大写未转小写）**：`normalize.go:18-33` 使用 Go 无 fallthrough 的 `switch`，`'Ａ'`（`U+FF21`）命中 `0xFF01..0xFF5E` 后直接返回 `'A'`（半角大写），未继续转 `'a'`。`foldRune(foldRune('Ａ')) = 'a' ≠ 'A' = foldRune('Ａ')`（非幂等），全角大写 `"ＶＰＮ"` 可绕过小写词表 `"vpn"`。详见 [INV-PURE-004-foldrune-fullwidth-upper.md](../counterexamples/INV-PURE-004-foldrune-fullwidth-upper.md)。
2. **白名单命中语义**：被 `whiteSpans` 完整包含（`white.start <= target.start && white.end >= target.end`）的命中**仍留在 `result.Hits` 中**且 `Masked = false`（有意设计，用于误报统计）；消费方判拒发时必须检查 `hit.Masked`。
3. **非法 UTF-8**：若输入含非法字节，`[]rune(text)` 会将其替换为 `U+FFFD`，仅在早退路径保留原字节，在替换路径返回合法化后的 rune 序列（与 `utf8.RuneCountInString` 的 `U+FFFD` 计数口径一致）。

---

## 3. Markdown 块级公式有界搬运与恢复（`utils/markdown/math_blocks.go`）

- **源码**：`backend/utils/markdown/math_blocks.go:1-212`（`mathBlockSpan = 60`、`maskMathBlocks`、`restoreMathBlocks`）
- **台账条目**：`INV-PURE-005`（`已证明`，带显式前置假设）

### 前置假设

1. 输入行结束符已规范为 LF（`\n`，无 `\r\n`）。
2. 作者正文不包含保留占位符字面量 `jellymathblock<k>x7f3a`（$k \ge 0$）。
3. 围栏代码块均使用等长三字符围栏（```` ``` ```` 或 `~~~`），且公式块 `$$ ... $$` 内部不穿插未闭合代码块围栏。
4. 块级公式行数（开行到闭行行号差 `closing - i`）不超过 `mathBlockSpan = 60`。

### 定理 3.1（终止性与线性时间上界）

对任意含 $L = \texttt{len(strings.Split(source, "\n"))}$ 行的字符串 `source`（**不依赖**前置假设 1–4）：
1. `maskMathBlocks(source)` 必然终止；
2. 内层闭合扫描循环（`L123-128`）对每个开行最多执行 `mathBlockSpan = 60` 次，总行扫描次数严格 $\le (1 + \texttt{mathBlockSpan}) \cdot L = 61 L = O(L)$；
3. 未在 60 行内找到闭合 `$$` 的开行按原文保留（`L129-133`），绝不吞噬后续正文。

**证明**：外层循环变量 `i` 从 `0` 增至 `L - 1`。每次迭代：
- 若命中代码围栏、处于 `inFence`、非开行或 `closing < 0`，`i` 由 `for` 步进 `i++`（增量为 $1$）；
- 若找到 `closing`，由内层条件 `j := i + 1` 知 `closing >= i + 1`，执行 `i = closing` 后再 `i++`，下一轮 `i >= old_i + 2`（严格递增）。
故外层迭代次数 $\le L$；每轮内层条件 `j - i <= mathBlockSpan` 限制 $j \in [i+1, \min(L-1, i+60)]$，至多 60 次。$\square$

### 定理 3.2（无冲突下的非空公式不丢失与空块剔除）

在满足前置假设 1–4 时：
1. 每个非空公式块 `blocks[k]`（`!isBlankLines(body)`）对应唯一 token `jellymathblock<k>x7f3a`（因 `k = len(blocks)` 严格递增）；
2. 每个空公式块（`isBlankLines(body)`）被整块丢弃（`L140-145`），防止喂给 `goldmark-mathjax` 触发 nil context 断言 panic；
3. `restoreMathBlocks(rendered, blocks)` 对 `blocks` 中每一项：若 `rendered` 含其 token 则按行首续行前缀（`continuationPrefix`）原地替换为标准多行 `$$\n...\n$$`；若渲染器意外丢弃 token，则追加至文末（`L171-178`），**永不静默丢失非空公式正文**。

**证明**：对 `blocks` 长度 $m$ 做直接遍历归纳：`k = 0..m-1` 的 token 互不相同（十进制 `strconv.Itoa(k)` 单射）且按假设 2 仅出现于 `maskMathBlocks` 写入的位置；`buildMathBlockText` 不含 `jellymathblock...x7f3a`，故替换第 `k` 块不干扰后续 `k' > k` 的查找。`index < 0` 分支显式将 `buildMathBlockText("", block.lines)` 追加至 `rendered` 末尾。$\square$

### 已知边界缺陷（不满足前置假设 1–3 时）

| 位置 | 触发输入 | 实际现象 |
| --- | --- | --- |
| `math_blocks.go:95` | 4 反引号围栏 ```` ```` ```` 内嵌 3 反引号 ```` ``` ```` | `strings.HasPrefix(m[1], fence[:1])` 忽略围栏长度与 info string，提前关闭围栏 |
| `math_blocks.go:147,170` | 正文在公式前写字面量 `jellymathblock0x7f3a` | `strings.Index` 替换了正文字面量而非真实占位符 |
| `math_blocks.go:109` | CRLF 输入 `"$$\r\nx^2\r\n$$"` | `TrimRight(..., " \t")` 残留 `\r`，`rest == "$$\r" != "$$"` 漏识别开行 |
| `math_blocks.go:123` | 开行 `$$` 后紧跟代码围栏内的 `$$` | 闭合扫描忽略中间围栏，错误配对代码内 `$$` |
| `math_blocks.go:140-144` | 空列表公式 `- $$\n$$` | 丢弃整块时连同 `- ` 列表标记一并删除 |
| `math_blocks.go:191` | 列表标记含制表符 `-\t$$` | `strings.Repeat(" ", len(prefix))` 按字节数补空格，`\t` 仅变成 1 个空格 |

---

## 4. 分页参数归一化与偏移边界（`internal/kernel/page/page.go`）

- **源码**：`backend/internal/kernel/page/page.go:15-68`
- **台账条目**：`INV-PURE-006`（`已证明`）

### 前置假设

1. `int` 为标准有符号二进制补码整数（64 位平台 `math.MaxInt = 2^63 - 1`）。
2. 对 `GetPage(count)` 与 `GetOffset(count)`，假设 `count <= math.MaxInt - limit + 1`（安全充分条件：`count <= math.MaxInt - 99`）。
3. 对 `GetOffsetNoCount()`，假设 `NormalizePage() - 1 <= math.MaxInt / GetLimit()`。

### 定理 4.1（区间封闭性与幂等性）

对任意 `p PageInfo`：

1. **每页条数封闭**：$L = p.\mathrm{GetLimit}() \in [1, 100]$（值接收者不修改调用方副本）。
2. **页码下界**：$p.\mathrm{NormalizePage}() \ge 1$。
3. **总页数夹紧**：
   - 若 $\texttt{count} \le 0$，则 $p.\mathrm{GetPage}(\texttt{count}) = 1$ 且 $p.\mathrm{GetOffset}(\texttt{count}) = 0$；
   - 若 $1 \le \texttt{count} \le \texttt{math.MaxInt} - L + 1$，记 $M = \lceil \texttt{count} / L \rceil = (\texttt{count} + L - 1) / L$，则 $M \ge 1$、$1 \le p.\mathrm{GetPage}(\texttt{count}) \le M$，且
     $$0 \le p.\mathrm{GetOffset}(\texttt{count}) < \texttt{count}.$$
4. **幂等性**：令 $p' = \texttt{PageInfo\{Page: } p.\mathrm{GetPage}(c), \texttt{Limit: } p.\mathrm{GetLimit}()\texttt{\}}$，则 $p'.\mathrm{GetLimit}() = p.\mathrm{GetLimit}()$ 且 $p'.\mathrm{GetPage}(c) = p.\mathrm{GetPage}(c)$。

**证明**：
- (1) `L54-56`：`p.Limit <= 0 || p.Limit > 100` 时置为 `10 ∈ [1, 100]`，否则原值必在 `[1, 100]`。
- (2) `L25-28`：`pg <= 0` 返回 `1`，否则 `pg >= 1`。
- (3) `count <= 0` 直接返回 `1`，偏移 `(1 - 1) * L = 0`。当 $1 \le c \le \texttt{MaxInt} - L + 1$ 时，$c + L - 1 \in [L, \texttt{MaxInt}]$ 无整数溢出；写 $c = q L + r$（$q \ge 0,\ 1 \le r \le L$，因 $c \ge 1$），则
  $$M = \left\lfloor \frac{qL + r + L - 1}{L} \right\rfloor = q + 1 + \left\lfloor \frac{r - 1}{L} \right\rfloor = q + 1 = \lceil c / L \rceil \ge 1.$$
  夹紧后 $g = \min(\mathrm{NormalizePage}(), M) \in [1, M]$，故
  $$0 \le (g - 1) L \le (M - 1) L = q L = c - r < c \quad (\text{因 } r \ge 1).$$
- (4) 因 $L \in [1, 100]$ 且 $g \in [1, M]$（或 $c \le 0$ 时 $g = 1$），再次归一化均命中恒等分支。$\square$

### 边界 Caveats

- 若 `count > math.MaxInt - limit + 1`（`page.go:43`），`count + limit - 1` 发生有符号整数溢出翻负，导致 `max < 0` 且 `GetPage` / `GetOffset` 返回负值（可用无溢出等价式 `max = (count-1)/limit + 1` 消除）。
- `GetOffsetNoCount()`（`L67`）未做上界检查，`Page` 极大时 `(pg - 1) * limit` 可溢出。

---

## 5. 图形验证码配置归一化（`internal/site/app/captcha.go`）

- **源码**：`backend/internal/site/app/captcha.go:86-256`（`NormalizeCaptcha`、`dedupCaptchaSource`、`defaultIfZero`）
- **台账条目**：`INV-PURE-007`（`已证明`）

### 前置假设

1. `input.MaxSkew` 非 `math.NaN()`（来自 JSON 请求体反序列化时天然满足，因 RFC 8259 不支持 `NaN`）。
2. `captcha.ParseBGColor` 仅接受合法 `#RRGGBB` / `#RRGGBBAA` 十六进制颜色。

### 定理 5.1（分字段精确规约：默认回落 vs 保留 0 vs 越界拒绝）

若 `out, err := NormalizeCaptcha(input)` 返回 `err == nil`，则必满足下表全部后置条件；任何违反下表范围的输入均返回 `apperr.CodeSiteCaptchaInvalid`（**越界即拒，不静默夹取**）：

| 字段 | 零值 / 空串语义 | 按驱动清零规则 | 合法值域 |
| --- | --- | --- | --- |
| `Driver` | `""` → `"string"`（先 trim+lower） | — | `{"string", "math", "digit"}` |
| `Width` | `0` → `200` | 无 | `[80, 400]` |
| `Height` | `0` → `60` | 无 | `[30, 120]` |
| `ExpireSeconds` | `0` → `600` | 无 | `[60, 3600]` |
| `Length` | `0` → `4`（非 `math`） | `math` → `0` | `string`: `[2, 8]`；`digit`: `[3, 8]` |
| `Source` | `""` → `DefaultCaptchaSource`（`string`） | `!= string` → `""` | 原长 `≤ 128` runes，去 ASCII 空白与重复后 `≥ 2` runes |
| `NoiseCount` | **`0` 保留**（不放噪点） | `digit` → `0` | `[0, 10]` |
| `BgColor` | `""` → `DefaultCaptchaBgColor`（非 `digit`） | `digit` → `""` | 合法 `#RRGGBB` / `#RRGGBBAA` |
| `MaxSkew` | **`0` 保留**（不倾斜） | **不清零**（保留跨驱动切换记忆） | `[0, 1]`（非 `NaN`） |
| `DotCount` | **`0` 保留**（不放点） | **不清零** | `[0, 20]` |
| `FailMessage` | `""` 保留（走默认文案） | 无 | trim 后 `≤ 80` runes |
| `Show*Line` | 原样保留 | `digit` → 全 `false` | `bool` |

### 定理 5.2（合法输出幂等性）

若 `out, err := NormalizeCaptcha(input)` 成功（且 `MaxSkew` 非 `NaN`），则 `NormalizeCaptcha(out) == (out, nil)`。

**证明**：逐字段验证 `out` 再次输入 `NormalizeCaptcha`：
- `Driver` 已为规范小写且在 3 枚举内；
- `Width / Height / ExpireSeconds` 均严格 $> 0$ 且落在闭区间内，`defaultIfZero` 返回自身；
- `Length` 在 `math` 下仍置 `0`，在 `string`/`digit` 下严格 $\ge 2$ 且在闭区间内；
- `Source` 在非 `string` 下仍置 `""`，在 `string` 下已无首尾空白、无 ASCII 空白、无重复 rune、长度 $\in [2, 128]$，再次经 `dedupCaptchaSource` 按原顺序逐 rune 输出自身；
- `NoiseCount / MaxSkew / DotCount` 均在闭区间内且 `0` 原样保留（不经 `defaultIfZero`）；
- `BgColor` 在 `digit` 下仍置 `""`，否则非空已 trim 且通过 `ParseBGColor`；
- `FailMessage` 已 trim 且 $\le 80$ runes；`Show*Line` 在 `digit` 下已全为 `false`。$\square$

### 边界 Caveats

1. **`NaN` 穿透**：Go 代码直接传入 `MaxSkew = math.NaN()` 时，`out.MaxSkew < 0 || out.MaxSkew > 1`（`captcha.go:180`）为 `false`（IEEE-754 有序比较对 `NaN` 恒假）；经 HTTP JSON 入口因 `encoding/json` 拒绝 `NaN` 不会触发，且 `json.Marshal` 落库前亦会报错。
2. **`dedupCaptchaSource` 两处细微口径**（`captcha.go:227-248`）：
   - 仅剔除 ASCII `' ' / '\t' / '\n' / '\r'`，保留全角空格 `U+3000` 与不换行空格 `U+00A0`；
   - 按精确 `rune` **区分大小写**去重，输入 `"aA"` 返回 `"aA"`（2 字符，通过 `>= 2`），而校验侧 `equalFoldTrim` 忽略大小写，实际熵退化为 1 个等价字符。

---

## 6. AI 三层模型路由回落（`internal/ai/routing.go` + `internal/site/app/ai_routing.go`）

- **源码**：`backend/internal/ai/routing.go:26-143`、`backend/internal/site/app/ai_routing.go:320-424`
- **台账条目**：`INV-PURE-008`（`已证明`）

### 前置假设

1. `aiConf.Active` 与 `aiConf.Providers` 由装配层现读注入（`backend/app/ai_wiring.go:73-74`）。
2. `Provider.ID` 唯一标识一条模型配置记录。

### 定理 6.1（三层优先级与显式绑定失败关闭）

调用 `spec, err := ResolveRoute(aiConf, scene)`（`routing.go:26-61`），记 $s = \mathrm{trim}(\texttt{scene})$：

1. **档位选择（`resolveProfileKey`，`L78-97`）满足全序优先级**：
   - 若 $s \neq \texttt{""}$、$t = \mathrm{trim}(\texttt{SceneRoutes}[s]) \neq \texttt{""}$ 且 $t \in \mathrm{dom}(\texttt{Profiles})$，返回 $t$；
   - 否则若 $s = \texttt{agent\_router}$、$\texttt{fast} \in \mathrm{dom}(\texttt{Profiles})$ 且 `lookupProvider(aiConf, Profiles["fast"].ProviderID) != nil`，返回 `"fast"`；
   - 否则返回 `"default"`。
2. **主模型解析（`resolvePrimaryProvider`，`L99-112`）**：
   - 若选定档位存在且 $\mathrm{trim}(\texttt{profile.ProviderID}) \neq \texttt{""}$：仅从 `Providers[id]`（或 `Active.ID == id`）查表；**查不到时返回 `nil` → `CodeAIProviderMissing`（失败关闭，绝不静默退回无关 `Active`）**；
   - 若选定档位为 `"default"` 且 `ProviderID == ""`，或 `Profiles` 中不存在该档位：平滑回落到 `aiConf.Active`（若仍为 `nil` 则报 `CodeAIProviderMissing`）；
   - 若选定档位为非 `"default"` 自定义档位且 `ProviderID == ""`：返回 `nil` → `CodeAIProviderMissing`（不退回 `Active`）。
3. **备用模型去重**：仅当 `FallbackProviderID != ""`、在模型池中存在且 `fbProvider.ID != primaryProvider.ID`（`L49`）时填充 `RouteSpec.Fallback`，保证主备绝不指向同一条配置。
4. **保存期 `default` 档位不可删**：`normalizeAIProfiles`（`site/app/ai_routing.go:321-323`）对任何非 `nil` 的 `incoming.Profiles`（含 `{}`）强制要求存在 `"default"` 键。

**证明**：`resolveProfileKey`、`resolvePrimaryProvider`、`lookupProvider` 与 `ResolveRoute` 均为无循环纯分支函数，直接按 `L27-59`、`L78-126` 穷举全部 6 条控制流路径即可验证每条结论。$\square$

### 边界 Caveats

1. **`Temperature == 0` 被静默覆盖**：保存校验允许 `Temperature ∈ [0, 2]`（`site/app/ai_routing.go:356`），但 `ResolveRoute`（`routing.go:38`）写成 `if profile.Temperature > 0`，导致管理员显式配置的确定性采样温度 `0` 被全局 `aiConf.Temperature`（默认 `0.7`）静默覆盖（需区分「未设」与「0」时应使用 `*float64`）。
2. **`Temperature = math.NaN()`**：同 §5，`p.Temperature < 0 || p.Temperature > 2` 在非 JSON 直接调用时放行 `NaN`。
3. **非确定性键裁剪碰撞**：`normalizeAIProfiles`（`L326`）与 `normalizeAISceneRoutes`（`L401`）在无序 Go `for range` 遍历中对 map 键做 `strings.TrimSpace`；若调用方同时传入 `"fast"` 与 `" fast "`，后者是否覆盖前者取决于 Go 运行时 map 随机种子。

---

## 7. 文章发布质量闸门木桶规则与形态封顶（`internal/article/app/quality_*.go` + `internal/ai/scoring/ai_scoring_shape.go`）

- **源码**：
  - `backend/internal/article/app/quality_gate.go:61-155`（`PublishLine`、`Level`、`judgeQuality`、`weakDimensions`）
  - `backend/internal/article/app/quality_deferred.go:16-42`（`evaluateQuality`）
  - `backend/conf/site/enter.go:288-310`（`QualityGate.Effective`）
  - `backend/internal/ai/scoring/ai_scoring_shape.go:139-199`（`applyShapeCaps`、`applyLowestDimensionCeiling`）
- **台账条目**：`INV-PURE-009`（`已证明`）

### 前置假设

1. 同步链路（`judgeQuality`）与异步链路（`assessDeferredQuality`）共用唯一判定函数 `evaluateQuality`。
2. 经 `QualityGate.Effective()` 归一化后，`PassScore ∈ [0, 100]`、`GrayBandWidth ∈ [0, 20]`。

### 定理 7.1（木桶放行充要条件与驳回解释完备性）

记 $R = \texttt{policy.PublishLine}() = \texttt{PassScore} + \texttt{GrayBandWidth}$，`v := evaluateQuality(policy, total, dims, issues)`，则：

1. **充要条件**：
   $$v.\mathrm{Passed} \iff (\texttt{total} \ge R) \land (\forall d \in \texttt{dims},\ d.\mathrm{Score} \ge \texttt{PassScore}).$$
2. **驳回差额非负**：$\neg v.\mathrm{Passed} \implies v.\mathrm{Gap} = \max(0, R - \texttt{total}) \ge 0$。
3. **驳回理由非空（无"莫名其妙差 0 分被拒"）**：
   $$\neg v.\mathrm{Passed} \implies (v.\mathrm{Gap} > 0) \lor (\texttt{len}(v.\mathrm{WeakDimensions}) \ge 1).$$
4. **短板确定性排序**：`v.WeakDimensions` 严格包含 `{d ∈ dims : d.Score < PassScore}`，按 `(Score ASC, Name ASC)` 稳定排序（最弱维度居首）。
5. **闸门关闭与端口缺失**：`!policy.Enabled => Passed = true`；`policy.Enabled && port == nil => err = CodeArticleScoreUnavailable`（失败关闭）。

**证明**：
- `weakDimensions`（`quality_gate.go:135-155`）收集所有 `item.Score < minScore` 的元素，故 `len(weak) == 0 ⟺ ∀ d ∈ dims, d.Score >= PassScore`。
- `evaluateQuality` `L24` 直接判 `total >= required && len(weak) == 0`，证得 (1)。
- 若进入 `L28`（即 `¬(total >= required ∧ len(weak) == 0)`）：
  - 若 `total < required`，则 `gap = required - total > 0`；
  - 若 `total >= required`，则 `gap` 被钳为 `0`（`L29-32`），且由 De Morgan 律必有 `len(weak) >= 1`，证得 (2)(3)。
- `L148-153` `sort.SliceStable` 证得 (4)；`quality_gate.go:110-117` 与 `quality_deferred.go:51-56` 证得 (5)。$\square$

### 边界 Caveats

1. **空维度退化**：当 `dims` 为空时，$\forall d \in \varnothing$ 空真成立（`len(weak) == 0`），退化为仅检查 `total >= PublishLine`（代码 `quality_gate.go:132-134` 显式声明的有意兼容）。
2. **不可达发布线**：`QualityGate.Effective()` 允许 `PassScore = 90, GrayBandWidth = 15`，此时 `PublishLine = 105 > 100`，对 `[0, 100]` 评分域恒不通过（属 ADR-0023 决策 11「不做交叉校验」的显式权衡）。
3. **形态封顶 `Greeting` 分支不对称**（`ai_scoring_shape.go:149-158`）：`Greeting` 分支设置 `completenessCap = 20, totalCap = 30`，未像 `Short` 分支那样设置 `structureCap = 45`（因总分仍受 `applyLowestDimensionCeiling` 压至 `≤ lowest + 15` 且 `≤ 30`，不影响总分拦截，但 `structure` 维度展示分可能偏高）。

---

## 8. 禁言天数归一化跨模块对比（`comment/domain` vs `user/domain`）

- **源码**：
  - `backend/internal/comment/domain/admin.go:149-161`（`NormalizeAdminMuteDays`）
  - `backend/internal/user/domain/rule.go:114-139`（`NormalizeMuteDays`、`MuteUntilAt`）
- **台账条目**：`INV-PURE-010`（`已证伪`）

### 单模块性质（各自内部成立）

1. **`comment/domain.NormalizeAdminMuteDays(raw)`**：
   - $\mathrm{raw} \in \{0, 1, 7, 30\} \implies (\mathrm{raw}, \texttt{nil})$；其余一切整数 $\implies (0, \texttt{CodeCommentAdminDaysInvalid})$。
   - 幂等性：合法输出再次传入恒返回自身。
   - **语义**：`0` = **永久禁言**。
2. **`user/domain.NormalizeMuteDays(raw)`**：
   - $\mathrm{raw} = 0 \implies (7, \texttt{nil})$；
   - $\mathrm{raw} \in [1, 365] \implies (\mathrm{raw}, \texttt{nil})$；
   - 其余一切整数（$\mathrm{raw} < 0 \lor \mathrm{raw} > 365$）$\implies (0, \texttt{CodeUserMuteDaysInvalid})$。
   - 幂等性：输出恒 $\in [1, 365]$，再次传入恒返回自身。
   - **语义**：`0` = **未传参 → 默认 7 天**。
3. **`user/domain.MuteUntilAt(now, days)`**：当且仅当 $0 \le \texttt{days} \le 106751$（$\lfloor (2^{63}-1) / (86400 \cdot 10^9) \rfloor$）时 `time.Duration(days) * 24 * time.Hour` 不溢出 `int64`；经 `NormalizeMuteDays` 校验后 `days ∈ [1, 365]` 严格安全。

### 跨模块已证伪反例（`INV-PURE-010`）

两套函数对同一输入 `raw = 0` 给出**完全相反的业务语义**（永久禁言 vs 默认 7 天），严禁在跨模块调用中裸传 `0` 哨兵值。详见 [INV-PURE-010-mute-days-zero-inversion.md](../counterexamples/INV-PURE-010-mute-days-zero-inversion.md)。

---

## 9. 静态结构 / 类型 / 契约 / 零 DDL 守卫盘点摘要

| 约束域 | 权威守卫 | 状态 | 已知残余盲区（非假绿，显式登记） |
| --- | --- | --- | --- |
| A3 · `ctype.ID` 禁字典序比较 | `archcheck` **R13** `id-no-lex-compare`（`go/types` 精确解析，含别名与跨包字段/方法） | `已证明`（`INV-ARCH-001`），基线 `0` | 泛型 `slices.Sort([]ctype.ID)` 绕过二元 `<`（3 处位于 `platform/es/articlesync`，登记为 `INV-ARCH-005` `已证伪`）；`ctype.ID(intLiteral)` 码点强转尚无 AST 规则 |
| A2 · ID 禁裸整型 | `archcheck` **R12** `id-must-be-ctype` | `已证明`（`INV-ARCH-002`），基线 `0` | 仅查 `ID/Id/IDs/Ids` 结尾的结构体裸整型字段；未覆盖小写 `id`（如 `review.Task.id uint64`）、`map[uint64]...`、函数签名与 `uint8/16` |
| A4–A12 · 分层 / 并发 / 错误 / 日志 | `archcheck` R1–R11（含 `rules_test.go` 全规则人造违规自检） | `已证明`（`INV-ARCH-002`），基线 `0` | R1 未查 `domain/app` 的 `*gorm.DB`；R4 可被 `import t "time"` 别名绕过；R8 未查 `fmt.Errorf("中文")`（`platform/config/runtime.go` 与 `secrets.go` 存在 6 处）；R9 `localStructField` 未解包 `*ast.MapType` |
| B1–B9 · 契约与可空性三态 | `check-contract-freshness.mjs` + `test-contract-freshness.mjs` + `check-contract-types.mjs`（构建期派生未追踪/已忽略与条目完整校验）+ `contract_routes_test.go` + `admin_gate_test.go` | `已证明`（`INV-ARCH-003`） | `RequiredSchema` / `Nullable` / `OptionalFields` 三态混用与注解中手写 `map[string]any` 仍依赖 review |
| A1 · 零 DDL 加法通道 | `schema.sql`（仅 `CREATE TABLE IF NOT EXISTS`）+ `ddl/migrate.go` `columnAdditions` + `migrate_roundtrip_test.go` | `已证明`（`INV-ARCH-004`） | 禁止改名/改类型/删列由 `migrate_roundtrip_test` 与 review 共同约束 |
