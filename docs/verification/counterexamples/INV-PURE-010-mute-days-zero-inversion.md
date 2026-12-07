# INV-PURE-010 最小反例：`comment` 与 `user` 禁言天数 `0` 语义反转

- **不变量 ID**：`INV-PURE-010`（`comment/domain` vs `user/domain`，关联 ADR-0032 决策 8）
- **状态**：`已证伪`（跨模块同名概念在 `0` 处语义完全相反）
- **对应 Go 代码**：
  - `backend/internal/comment/domain/admin.go:149-161`（`NormalizeAdminMuteDays`）
  - `backend/internal/user/domain/rule.go:114-139`（`NormalizeMuteDays` 与 `MuteUntilAt`）

## 最小反例

输入相同整数 `raw = 0`：

| 模块与函数 | 合法输入域 | `raw = 0` 返回值 | `raw = 0` 业务语义 | 错误码 |
| --- | --- | ---: | --- | --- |
| `comment/domain.NormalizeAdminMuteDays(0)` | `{0, 1, 7, 30}` | `0, nil` | **永久禁言**（显式选择） | `CodeCommentAdminDaysInvalid` |
| `user/domain.NormalizeMuteDays(0)` | `{0} ∪ [1, 365]` | `7, nil` | **未传参数 → 默认 7 天** | `CodeUserMuteDaysInvalid` |

若未来任一聚合层、管理端表单或跨模块桥接函数将 `days = 0` 在两条通道间透传：
- `comment` 意图「永久禁言 (`0`)」误传给 `user.NormalizeMuteDays(0)` → 静默降级为 **7 天临时禁言**；
- `user` 意图「缺省默认 7 天 (`0`)」误传给 `comment.NormalizeAdminMuteDays(0)` → 静默升级为 **永久禁言**。

另附算术边界：`user/domain.MuteUntilAt(now, days)`（`rule.go:138`）计算 `time.Duration(days) * 24 * time.Hour`；若调用方绕过 `NormalizeMuteDays` 传入 `days > 106751`（`math.MaxInt64 / (24*3600*1e9) = 106,751`），有符号 `int64` 纳秒乘法溢出翻负，产出早于 `now` 的到期时间。

## 处置结论

- **当前处置**：登记为 `已证伪`，在 `docs/verification/proofs/pure-logic-invariants.md` §8 显式隔离两套函数的前置契约（严禁混用 `0` 哨兵值）；
- **后续建议**：若统一两套禁言接口，使用独立布尔位/指针三态（如 `*int` 区分缺省 `nil` 与显式永久）或独立枚举 `Permanent`，避免 `0` 过载。
