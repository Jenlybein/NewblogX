# INV-LEDGER-003 修复前最小反例：`CountLedger.Authoritative` 在 `:syncing` 窗口返回 `-1`

- **关联不变量**：`INV-LEDGER-003`（`article/app` 模块，**已当期修复并验证转绿**）
- **规约符号**：`docs/verification/tla/count_ledger_cache.tla#RawCountLedgerNonNegative`（`ClampLedger = FALSE` 复现修复前行为）
- **修复位置**：`backend/internal/article/app/ledger.go:82-100`（`Authoritative` 对 4 个计数字段应用 `clampNonNegative`，`Pending` 仍保留有符号增量）
- **回归测试**：`backend/internal/article/app/ledger_clamp_test.go`（`TestCountLedgerAuthoritativeClampsNegativesToZero`）

## 修复前 TLC 原始最小反例 Trace（深度 6，1,333 generated / 276 distinct，exit=12）

```text
Error: Invariant RawCountLedgerNonNegative is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ diggRel = {}  /\ persistedDigg = 0  /\ activeDigg = 0  /\ syncDigg = 0  /\ syncExists = FALSE

State 2: <DiggCommitRel line 251 of module count_ledger_cache>
/\ diggRel = {u1}  /\ pendingHincr = 1

State 3: <DiggApplyHincr line 272 of module count_ledger_cache>
/\ diggRel = {u1}  /\ activeDigg = 1  /\ pendingHincr = 0

State 4: <DiggCommitRel line 251 of module count_ledger_cache>
/\ diggRel = {}  /\ activeDigg = 1  /\ pendingHincr = -1

State 5: <FlushPrepare line 325 of module count_ledger_cache>
/\ diggRel = {}  /\ activeDigg = 0  /\ syncDigg = 1  /\ syncExists = TRUE  /\ pendingHincr = -1

State 6: <DiggApplyHincr line 272 of module count_ledger_cache>
/\ diggRel = {}  /\ persistedDigg = 0  /\ activeDigg = -1  /\ syncDigg = 1  /\ syncExists = TRUE
```

修复前 `CountLedger.Authoritative` 直接返回 `persisted + active = 0 + (-1) = -1`，`PUT /articles/{id}/digg {liked: false}` 响应及 `useArticlePageSources.reportArticleWrite`（未像 `pickArticlePrivateState` 那样钳零）会直接把 `-1` 渲染给读者。

## TDD 红→绿验证

- **修复前红灯**：`TestCountLedgerAuthoritativeClampsNegativesToZero` 失败：`expected negative sums clamped to 0, got {View:-2 Digg:-1 Comment:-1 Favor:-3}`。
- **修复后绿灯**：`ClampLedger = TRUE` 下 `UnifiedReadAuthorityAndWriteBackfill` TLC 0 违例通过，Go 单测 `-race` 全绿。
