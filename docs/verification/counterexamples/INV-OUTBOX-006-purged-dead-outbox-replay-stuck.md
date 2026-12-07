# INV-OUTBOX-006 最小反例：保留期清理 `dead` 发件箱行后，死信人工重投永久返回 `ErrSkipped`

- **不变量 ID**：`INV-OUTBOX-006`（`platform/cdc/outboxrelay` / `platform/cdc/dlq` 模块，关联 ADR-0008 / #564）
- **状态**：`已证伪`（保留期物理清理与重投语义边界）
- **规约文件**：`docs/verification/tla/outbox_dlq.tla#PurgedDeadOutboxStillReplayable`
- **对应 Go 代码**：
  - `backend/internal/platform/cdc/outboxrelay/relay.go`（`Cleanup` 按 `RetentionDead` 默认 30 天物理硬删 `status='dead'` 的 `outbox_event_models` 行）
  - `backend/internal/platform/cdc/outboxrelay/replay.go`（`UPDATE ... WHERE id = ? AND status = 'dead'`；`RowsAffected == 0` 一律返回 `deadletter.ErrSkipped`）
  - `backend/internal/platform/cdc/dlq/service.go`（`ErrSkipped` 不改库，提示“业务侧已经处理过该记录，无需重投”）
- **边界回归测试**：`backend/internal/platform/cdc/outboxrelay/relay_safety_test.go`（`TestRelay_BoundaryPurgedDeadRowReplayReturnsSkipped`）

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/${TLA_VERSION}/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg outbox_dlq.tla
```

其中 `cex.cfg`：

```tla
SPECIFICATION Spec
CONSTANTS
    Workers = {w1, w2}
    MaxAttempts = 2
    LeaseDuration = 1
    MaxTime = 2
    UseCasClaim = TRUE
    UseLeaseFence = TRUE
    UseReapExhausted = TRUE
    UseAtomicDeadLetter = TRUE
    UseDlqResolvedGuard = TRUE
    UsePublishNoticeGuard = TRUE
    AllowDeadCleanup = TRUE
SYMMETRY WorkerSym
INVARIANTS
    PurgedDeadOutboxStillReplayable
```

## TLC 原始最小反例（深度 12，1967 generated / 476 distinct，exit=12）

```text
Error: Invariant PurgedDeadOutboxStillReplayable is violated.
State 1: <Initial predicate>                  -> obStatus = "none", dlqStatus = "none", now = 0
State 2: <TxCommit line 230>                  -> obStatus = "pending"
State 3: <WorkerRead line 254>                -> w1 reads attempts = 0
State 4: <WorkerClaim line 271>               -> obStatus = "processing", obAttempts = 1
State 5: <Tick line 573>                      -> now = 1
State 6: <WorkerRead line 254>                -> w2 reads attempts = 1
State 7: <WorkerClaim line 271>               -> obStatus = "processing", obAttempts = 2
State 8: <WorkerMarkDead line 371>            -> obStatus = "dead", dlqStatus = "pending"
State 9: <Tick line 573>                      -> now = 2 (exceeds RetentionDead)
State 10: <CleanupDeadOutbox line 446>        -> obStatus = "purged", dlqStatus = "pending"
State 11: <OpReadPending line 463>            -> w1 reads pending DLQ row
State 12: <OpExecOutboxReplay line 479 of module outbox_dlq>
/\ obStatus = "purged" /\ dlqStatus = "pending" /\ purgeReplayStuck = TRUE
```

## 根因与处置结论

`Cleanup` 在 `RetentionDead`（30 天）后物理删除 `outbox_event_models` 中的 `dead` 行，但 `cdc_dead_letter` 中对应记录仍为 `pending`。此后人工重投时 `Replayer.Replay` 无法区分「行已被处理（`done`/`pending`/`processing`）」与「行已被保留期清理（不存在）」，均返回 `deadletter.ErrSkipped` 并给出“业务侧已经处理过该记录，无需重投”的误导性提示，记录永久滞留 `pending`（只能由管理员物理删除）。

- **处置**：维持 ADR-0008 两态契约与零 DDL，在 `INV-OUTBOX-005` 前置假设中显式声明「人工重投须在 `RetentionDead`（默认 30 天）内执行」；后续若需消除滞留与误导提示，应另立 ADR 评估「`Replayer` 查无此行时返回 `ErrUnsupported`（已超保留期清理）」或「`Cleanup` 仅清理对应死信已 `resolved` 的 `dead` 行」。
