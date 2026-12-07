# INV-LEDGER-008 最小反例：`rediscounter.Flusher` 批内崩溃重放导致 `view_count` 永久双算

- **不变量 ID**：`INV-LEDGER-008`（`platform/rediscounter` / `article/adapter/mysql` 模块，关联 ADR-0016 决策 10）
- **状态**：`已证伪`（真实崩溃恢复缺陷；因 `platform/rediscounter/flusher.go` 位于 T5 互斥文件所有权之外，本票登记反例与修复方案，待后续独立票修复）
- **规约文件**：`docs/verification/tla/count_ledger_cache.tla#ViewCountNoCrashReplayDoubleCount`
- **对应 Go 代码**：
  - `backend/internal/platform/rediscounter/flusher.go:53-62`（`prepareScript` 在 `EXISTS syncKey == 1` 时直接 `return 1` 续跑残留批次）
  - `backend/internal/platform/rediscounter/flusher.go:126-142`（逐条调用 `t.ApplyDelta(id, delta)` 后**不执行单字段 `HDEL`**，直到整批循环结束才 `DEL syncKey`）
  - `backend/internal/article/adapter/mysql/counter_flush.go:103-112`（`applyArticleDelta` 对 `view_count` / `comment_count` 执行非幂等累加 `col += delta`）

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/${TLA_VERSION}/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg count_ledger_cache.tla
```

其中 `cex.cfg`：

```tla
SPECIFICATION Spec
CONSTANTS
    Users = {u1, u2}
    TTL = 1
    MaxTime = 1
    MaxDiggOps = 1
    MaxSsrEntries = 1
    ClampLedger = TRUE
SYMMETRY UserSym
INVARIANTS
    ViewCountNoCrashReplayDoubleCount
```

## TLC 原始最小反例 Trace（深度 7，2,932 generated / 486 distinct，exit=12）

```text
Error: Invariant ViewCountNoCrashReplayDoubleCount is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ committedViews = 0  /\ persistedView = 0  /\ activeView = 0  /\ syncView = 0
/\ syncExists = FALSE  /\ flushPc = "idle"  /\ flusherCrashed = FALSE

State 2: <RecordView line 309 of module count_ledger_cache>
/\ committedViews = 1  /\ persistedView = 0  /\ activeView = 1  /\ syncView = 0

State 3: <FlushPrepare line 325 of module count_ledger_cache>
/\ committedViews = 1  /\ persistedView = 0  /\ activeView = 0  /\ syncView = 1
/\ syncExists = TRUE  /\ flushPc = "renamed"

State 4: <FlushApply line 348 of module count_ledger_cache>
/\ committedViews = 1  /\ persistedView = 1  /\ activeView = 0  /\ syncView = 1
/\ syncExists = TRUE  /\ flushPc = "applied"

State 5: <FlushCrashBeforeDrop line 377 of module count_ledger_cache>
/\ committedViews = 1  /\ persistedView = 1  /\ activeView = 0  /\ syncView = 1
/\ syncExists = TRUE  /\ flushPc = "idle"  /\ flusherCrashed = TRUE

State 6: <FlushPrepare line 325 of module count_ledger_cache>
/\ committedViews = 1  /\ persistedView = 1  /\ activeView = 0  /\ syncView = 1
/\ syncExists = TRUE  /\ flushPc = "renamed"  /\ flusherCrashed = TRUE

State 7: <FlushApply line 348 of module count_ledger_cache>
/\ committedViews = 1  /\ persistedView = 2  /\ activeView = 0  /\ syncView = 1
/\ syncExists = TRUE  /\ flushPc = "applied"  /\ flusherCrashed = TRUE
```

真实浏览事件仅提交 `committedViews = 1`，但崩溃重启后下一轮 `FlushPrepare` 复用残留的 `article_view:syncing`，再次对 `view_count` 执行 `+1`，最终 `persistedView = 2`（**永久双算**，无关系行可覆盖自愈；对比 `digg` / `favor` 在相同崩溃重放路径下因采用 `COUNT(*)` 覆盖而天然幂等）。

## 根因与处置结论

- **根因**：`Flusher.Flush` 仅在整批循环结束时执行一次 `DEL syncKey`；既放大了「已落库条目被整批重放」的窗口，也对非幂等的 `view_count` / `comment_count` / `tag.article_count` 缺乏逐条消费标记。
- **缓解与后续修复建议（零 DDL）**：
  1. 在 `backend/internal/platform/rediscounter/flusher.go:126-138` 中，每条 `ApplyDelta(id, delta)` 成功（或回补 `activeKey` 成功）后立即执行 `HDEL syncKey <id>`，将重放窗口从「整批」收敛为「单条 `UPDATE` 与 `HDEL` 之间的毫秒窗口」；
  2. `interaction.go:244` 的 `RecordView` 当前在 `WithinTx` 内先于 `ViewHistory.Upsert` 执行 `Counters().Add(View: 1)`，若事务回滚同样不会撤回 Redis `+1`，后续可将 `View` 增量移至事务提交成功之后执行。
