# INV-PURE-004 最小反例：`contentfilter.foldRune` 对全角大写拉丁字母未转小写（非幂等 / 绕过）

- **不变量 ID**：`INV-PURE-004`（`platform/contentfilter` 模块，关联 ADR-0032）
- **状态**：`已证伪`（演绎证明过程中直接发现的代码缺陷）
- **对应 Go 代码**：
  - `backend/internal/platform/contentfilter/normalize.go:18-33`（`foldRune`）

## 源码片段

```go
func foldRune(r rune) rune {
	switch {
	// 全角 ASCII（U+FF01–U+FF5E）与半角 ASCII 一一对应。
	case r >= 0xFF01 && r <= 0xFF5E:
		return r - 0xFEE0
	// 全角空格折叠为普通空格（同样 1:1）。
	case r == 0x3000:
		return ' '
	// 只折 ASCII 拉丁：其它文种的 ToLower 不保证 1:1，折了会破坏对齐。
	case r >= 'A' && r <= 'Z':
		return r + ('a' - 'A')
	case isZeroWidth(r):
		return zeroWidthSentinel
	}
	return r
}
```

## 最小反例

取 `r = 'Ａ'`（`U+FF21`，全角大写拉丁字母 A，落在 `[0xFF01, 0xFF5E]`）：

1. `foldRune('Ａ')` 命中第一个 `case`，直接 `return 0xFF21 - 0xFEE0 = 0x0041 = 'A'`（**半角大写**），不会继续进入第三个 `case` 转小写；
2. 对比：`foldRune('A') = 'a'`，`foldRune('ａ') = 'a'`；
3. 破坏幂等性：`foldRune(foldRune('Ａ')) = 'a' != 'A' = foldRune('Ａ')`；
4. 实际影响：若词表登记 `"vpn"`（`compact("vpn") = "vpn"`），正文输入全角大写 `"ＶＰＮ"`（`U+FF36 U+FF30 U+FF2E`）经 `foldRune` 变为 `"VPN"`，AC 自动机按精确 rune 匹配时**漏检绕过**（对全部 26 个全角大写字母 `U+FF21..U+FF3A` 均成立）。

## 处置结论

- **当前范围**：`backend/internal/platform/contentfilter/` 不在本票（T6 #566）disjoint module ownership 内，本次登记为 `已证伪` 并上报父任务；
- **最小修复方案**（建议独立单票 + 回归单测）：在 `foldRune` 中先执行 `if r >= 0xFF01 && r <= 0xFF5E { r -= 0xFEE0 }`，再判断 `if r >= 'A' && r <= 'Z' { return r + ('a' - 'A') }`，即可严格保证 1:1 且 `∀ r: foldRune(foldRune(r)) == foldRune(r)`。
