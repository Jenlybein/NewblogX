# INV-OUTBOX-003 修复前最小反例：耗尽重试行悬挂与非原子死信丢失

- **不变量 ID**：`INV-OUTBOX-003`（`platform/cdc/outboxrelay` 模块，关联 ADR-0008 / #564）
- **当前状态**：`已证明`（以下三组缺陷已在本票当期以零 DDL 方式修复并经 TLC 复验 0 违例）
- **规约文件**：`docs/verification/tla/outbox_dlq.tla#NoStrandedExhaustedOrMissingDlq`
- **对应 Go 代码与回归测试**：
  - `backend/internal/platform/cdc/outboxrelay/relay.go`（`claim`、`reapExhausted`、`reapExhaustedRow`、`markFailed`）
  - `backend/internal/platform/cdc/outboxrelay/relay_safety_test.go`（`TestRelay_FinalAttemptCrashReapedToDeadAndDLQ`、`TestRelay_ExhaustedFailedRowReapedToDeadAndDLQ`）

## 复现方式

将 `docs/verification/tla/outbox_dlq.tla` 复制到临时目录，分别将对应模式常量置 `FALSE` 后执行：

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/${TLA_VERSION}/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg outbox_dlq.tla
```

## 反例 A：陈旧 `row.Attempts` 导致 `status="failed"` 且 `attempts=MaxAttempts` 永久悬挂

配置：`UseCasClaim = FALSE`、`UseLeaseFence = FALSE`、`INVARIANTS NoStrandedExhaustedOrMissingDlq`（其余与 `outbox_dlq.cfg` 相同）。

**TLC 原始最小反例（深度 8，313 generated / 113 distinct，exit=12）**：

```text
Error: Invariant NoStrandedExhaustedOrMissingDlq is violated.
State 1: <Initial predicate>
/\ obStatus = "none" /\ obAttempts = 0 /\ dlqStatus = "none"
State 2: <TxCommit line 230 of module outbox_dlq>
/\ obStatus = "pending" /\ obAttempts = 0
State 3: <WorkerRead line 254 of module outbox_dlq>
/\ wPc = (w1 :> "read" @@ w2 :> "idle") /\ wSnapAttempts = (w1 :> 0 @@ w2 :> 0)
State 4: <WorkerClaim line 271 of module outbox_dlq>
/\ obStatus = "processing" /\ obAttempts = 1 /\ wClaimedAttempts = (w1 :> 1 @@ w2 :> 0)
State 5: <Tick line 573 of module outbox_dlq>
/\ now = 1  \* w1 租约到期
State 6: <WorkerRead line 254 of module outbox_dlq>
/\ wPc = (w1 :> "claimed" @@ w2 :> "read") /\ wSnapAttempts = (w1 :> 0 @@ w2 :> 1)
State 7: <WorkerClaim line 271 of module outbox_dlq>
/\ obStatus = "processing" /\ obAttempts = 2 /\ wClaimedAttempts = (w1 :> 1 @@ w2 :> 2)
State 8: <WorkerMarkFailedRetry line 352 of module outbox_dlq>
/\ obStatus = "failed" /\ obAttempts = 2 /\ dlqStatus = "none" /\ staleOverwrite = TRUE
```

旧实现 `Sweep` 与 `claim` 均要求 `attempts < MaxAttempts`，因此 `status="failed", attempts=MaxAttempts` 永久不可见且永不进入 `cdc_dead_letter`。

## 反例 B：末次尝试 worker 崩溃，行永久卡在 `processing`

配置：`UseReapExhausted = FALSE`、`INVARIANTS NoStrandedExhaustedOrMissingDlq`。

**TLC 原始最小反例（深度 10，757 generated / 212 distinct，exit=12）**：

```text
Error: Invariant NoStrandedExhaustedOrMissingDlq is violated.
State 1: <Initial predicate>                  -> obStatus = "none", obAttempts = 0, now = 0
State 2: <TxCommit line 230>                  -> obStatus = "pending", obAttempts = 0
State 3: <WorkerRead line 254>                -> w1 reads attempts = 0
State 4: <WorkerClaim line 271>               -> obStatus = "processing", obAttempts = 1, obUpdatedAt = 0
State 5: <Tick line 573>                      -> now = 1 (lease expired)
State 6: <WorkerCrash line 414>               -> w1 crashes, obStatus = "processing", obAttempts = 1
State 7: <WorkerRead line 254>                -> w1 reads attempts = 1
State 8: <WorkerClaim line 271>               -> obStatus = "processing", obAttempts = 2, obUpdatedAt = 1
State 9: <Tick line 573>                      -> now = 2 (final-attempt lease expired)
State 10: <WorkerCrash line 414>              -> w1 crashes, obStatus = "processing", obAttempts = 2, dlqStatus = "none"
```

## 反例 C：`status = 'dead'` 与 `saveDeadLetter` 非原子，中间崩溃丢失死信

配置：`UseAtomicDeadLetter = FALSE`、`INVARIANTS NoStrandedExhaustedOrMissingDlq`。

**TLC 原始最小反例（深度 8，328 generated / 111 distinct，exit=12）**：

```text
Error: Invariant NoStrandedExhaustedOrMissingDlq is violated.
State 1..7: TxCommit -> w1 Claim(1) -> Tick(1) -> w2 Read(1) -> w2 Claim(2)
State 8: <WorkerMarkDead line 371 of module outbox_dlq>
/\ wPc = (w1 :> "claimed" @@ w2 :> "dead_no_dlq")
/\ obStatus = "dead" /\ obAttempts = 2 /\ dlqStatus = "none"
```

## 当期零 DDL 修复

1. `claim()` 改为 `WHERE id = ? AND attempts = ? AND attempts < ?` 条件 CAS，并返回精确 `(claimedAttempts, leaseAt)`。
2. `Sweep()` 与 `Dispatch()` 增加 `reapExhausted` / `reapExhaustedRow`，将 `attempts >= MaxAttempts` 且租约过期的 `processing` 行及 `failed` 行原子收割入 `dead` + `cdc_dead_letter`。
3. `markFailed()` 耗尽分支将 `UPDATE status='dead'`（带租约围栏）与 `deadletter.SaveBatch(tx, ...)` 收进同一数据库事务。
