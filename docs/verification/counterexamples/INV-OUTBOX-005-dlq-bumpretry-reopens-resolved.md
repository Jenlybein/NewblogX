# INV-OUTBOX-005 修复前最小反例：并发重投失败的 `BumpRetry` 将 `resolved` 翻回 `pending`

- **不变量 ID**：`INV-OUTBOX-005`（`platform/cdc/deadletter` / `platform/cdc/dlq` 模块，关联 ADR-0008 §1 / §5 / #564）
- **当前状态**：`已证明`（已在本票当期以零 DDL 方式修复并经 TLC 复验 0 违例）
- **规约文件**：`docs/verification/tla/outbox_dlq.tla#ReplayIdempotentAndResolvedTerminal`
- **对应 Go 代码与回归测试**：
  - `backend/internal/platform/cdc/deadletter/status.go`（`MarkResolved`、`BumpRetry`）
  - `backend/internal/platform/cdc/dlq/service.go`（`emit`）
  - `backend/internal/platform/cdc/dlq/service_safety_test.go`（`TestReplay_ConcurrentFailureCannotReopenResolved`、`TestReplay_SkippedAndUnsupportedDoNotInflateEmittedRetryCount`）

## 复现配置

`UseDlqResolvedGuard = FALSE`、`INVARIANTS ReplayIdempotentAndResolvedTerminal`（`INV-OUTBOX-002` 同参数下在深度 2、4 generated / 3 distinct 同样捕获 `emit` 虚增 `retry_count`）。

## TLC 原始最小反例（深度 14，8174 generated / 1740 distinct，exit=12）

```text
Error: Invariant ReplayIdempotentAndResolvedTerminal is violated.
State 1..7: TxCommit -> w1 Claim(1) -> Tick(1) -> w2 Read(1) -> w2 Claim(2)
State 8: <WorkerMarkDead line 371 of module outbox_dlq>
/\ obStatus = "dead" /\ dlqStatus = "pending" /\ dlqRetryCount = 2 /\ dlqErrCode = "OUTBOX_DISPATCH_FAILED"
State 9: <OpReadPending line 463 of module outbox_dlq>
/\ opPc = (w1 :> "read_pending" @@ w2 :> "idle")
State 10: <OpExecOutboxReplay line 479 of module outbox_dlq>
/\ obStatus = "pending" /\ opPc = (w1 :> "replayed_ok" @@ w2 :> "idle")
State 11: <OpReadPending line 463 of module outbox_dlq>
/\ opPc = (w1 :> "replayed_ok" @@ w2 :> "read_pending")
State 12: <OpExecOutboxReplayFail line 502 of module outbox_dlq>
/\ opPc = (w1 :> "replayed_ok" @@ w2 :> "replayed_fail")
State 13: <OpWriteResolved line 515 of module outbox_dlq>
/\ dlqStatus = "resolved" /\ dlqRetryCount = 3 /\ dlqErrCode = "OUTBOX_DISPATCH_FAILED"
State 14: <OpWriteFailed line 533 of module outbox_dlq>
/\ dlqStatus = "pending" /\ dlqRetryCount = 3 /\ dlqErrCode = "DLQ_REPLAY_FAILED"
/\ resolvedRegressed = TRUE
```

## 当期零 DDL 修复

1. `deadletter.BumpRetry` 补齐 `WHERE id = ? AND status <> 'resolved'`（与 `MarkResolved` 及 ADR-0008 §5 对齐），并用 ANSI SQL `CASE WHEN retry_count >= ? THEN retry_count + 1 ELSE ? END` 避免并发丢计数。
2. `dlq.Service.emit` 仅在 `success` / `failed` 时上报 `record.RetryCount + 1`，`skipped` / `unsupported` 保持 `record.RetryCount`。
