# INV-LEDGER-007 最小反例：并账瞬间瞬时双算/偏斜与 `:syncing` 读降窗口

- **不变量 ID**：`INV-LEDGER-007`（`article` / `platform/redis/redis_article` 模块，关联 ADR-0016 §10 / 决策 10）
- **状态**：`已证伪`（过强隐式假设：ADR-0016 §10 已显式接受并账瞬间单次偏斜，下一轮 `COUNT(*)` 覆盖自愈且不累积漂移）
- **规约文件**：`docs/verification/tla/count_ledger_cache.tla#StrictDiggInstantExact`
- **对应 Go 代码**：
  - `backend/internal/article/app/interaction.go:195-217`（关系行写 MySQL 与 `Counters().Add` 写 Redis 非跨存储原子）
  - `backend/internal/platform/rediscounter/flusher.go:53-143`（`prepareScript` `RENAME active -> :syncing` 后逐条写库再 `DEL :syncing`）
  - `backend/internal/article/adapter/mysql/counter_flush.go:48-62,78-98`（`recomputeArticleCount` 按 `COUNT(关系行)` 覆盖整列，注释明确说明临时 ±1 不累积）
  - `backend/internal/platform/redis/redis_article/enter.go:97-100`（`GetBatchCounters` 仅 `HMGET activeKey`，忽略 `:syncing`）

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
    MaxDiggOps = 2
    MaxSsrEntries = 1
    ClampLedger = FALSE
SYMMETRY UserSym
INVARIANTS
    StrictDiggInstantExact
```

## TLC 原始最小反例 Trace（深度 7，2,903 generated / 550 distinct，exit=12）

```text
Error: Invariant StrictDiggInstantExact is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ diggRel = {}  /\ persistedDigg = 0  /\ activeDigg = 0  /\ syncDigg = 0
/\ pendingHincr = 0  /\ syncExists = FALSE  /\ flushPc = "idle"  /\ diggHealed = FALSE

State 2: <DiggCommitRel line 251 of module count_ledger_cache>
/\ diggRel = {u1}  /\ persistedDigg = 0  /\ activeDigg = 0  /\ pendingHincr = 1

State 3: <DiggApplyHincr line 272 of module count_ledger_cache>
/\ diggRel = {u1}  /\ persistedDigg = 0  /\ activeDigg = 1  /\ pendingHincr = 0

State 4: <DiggCommitRel line 251 of module count_ledger_cache>
/\ diggRel = {}  /\ persistedDigg = 0  /\ activeDigg = 1  /\ pendingHincr = -1

State 5: <FlushPrepare line 325 of module count_ledger_cache>
/\ diggRel = {}  /\ persistedDigg = 0  /\ activeDigg = 0  /\ syncDigg = 1
/\ syncExists = TRUE  /\ flushPc = "renamed"  /\ pendingHincr = -1

State 6: <DiggApplyHincr line 272 of module count_ledger_cache>
/\ diggRel = {}  /\ persistedDigg = 0  /\ activeDigg = -1  /\ syncDigg = 1
/\ syncExists = TRUE  /\ flushPc = "renamed"  /\ pendingHincr = 0

State 7: <FlushApply line 348 of module count_ledger_cache>
/\ diggRel = {}  /\ persistedDigg = 0  /\ activeDigg = -1  /\ syncDigg = 1
/\ syncExists = TRUE  /\ flushPc = "applied"  /\ pendingHincr = 0  /\ diggHealed = TRUE
```

在 State 7 中，真实关系行 `Cardinality(diggRel) = 0`，但 `RawAuthoritativeDigg = persistedDigg + activeDigg = 0 + (-1) = -1`（对称路径下若 State 4 为 `u2` 点赞 `diggRel = {u1, u2}`、`pendingHincr = +1`，则在 `FlushPrepare` → `FlushApply`（`persistedDigg = 2`）→ `DiggApplyHincr`（`activeDigg = +1`）后读出 `2 + 1 = 3`，即 ADR-0016 §10 记载的「同一次事件被 `COUNT` 与 `active` 增量各算一次」的瞬时单次双算）。

此外，在 State 5（`RENAME` 之后、`FlushApply` 之前），由于 `redis_article.GetBatchCounters` 仅查 `activeKey` 不叠加 `:syncing`，若没有取消点赞，展示计数也会短暂回落为旧 `persistedDigg`。

## 根因与处置结论

- **ADR-0016 §10 已接受边界**：跨 MySQL 关系表与 Redis 哈希不做分布式两阶段提交；`digg` / `favor` 在下一轮 `FlushApply` 时以 `COUNT(关系行)` 覆盖整列，零累积漂移（已由 `INV-LEDGER-002` / `ReconcileOverwriteNoCumulativeDrift` 穷举证明）。
- **当期配套修复**：`CountLedger.Authoritative`（`backend/internal/article/app/ledger.go`）已补充负值归零钳位（见 `INV-LEDGER-003` 与 `INV-LEDGER-003-prefix-raw-negative.md`），消除 `-1` 外泄到接口响应与 `reportArticleWrite` 的症状。
- **可选后续优化**：`redis_article.GetBatchCounters`（超出 T5 模块边界）若需消除 `:syncing` 窗口的短暂回落，可在同一 Pipeline 中兼读 `<active>:syncing`（需注意 `FlushApply` 完成到 `DEL :syncing` 之间的极短重叠同样可能瞬时 +1，仍以 ADR-0016 §10 为准）。
