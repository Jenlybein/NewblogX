# INV-OUTBOX-004 修复前最小反例：无租约围栏覆盖与 Reschedule 误发“已发布!”通知

- **不变量 ID**：`INV-OUTBOX-004`（`platform/cdc/outboxrelay` / `app` 模块，关联 ADR-0008 / ADR-0028 / #564）
- **当前状态**：`已证明`（以下缺陷已在本票当期以零 DDL 方式修复并经 TLC 复验 0 违例）
- **规约文件**：`docs/verification/tla/outbox_dlq.tla#LeaseFencingNoStaleOverwrite`
- **对应 Go 代码与回归测试**：
  - `backend/internal/platform/cdc/outboxrelay/relay.go`（`markDone`、`markFailed`、`runSubscribers`）
  - `backend/internal/platform/cdc/outboxrelay/reschedule.go`（`markScheduled`）
  - `backend/app/outbox_wiring.go`（`notifySubscriber`）
  - `backend/internal/platform/cdc/outboxrelay/relay_safety_test.go`（`TestRelay_LeaseFencingPreventsStaleWorkerOverwrite`、`TestRelay_LeaseFencingBlocksReplayABA`、`TestRelay_RescheduleShortCircuitsFollowingSubscribers`）
  - `backend/app/outbox_notify_test.go`（`TestPublishedNoticeSkipsUnvisibleOrNonPublishedArticle`）

## 反例 A：慢 worker 租约过期后迟到 `markDone` 覆盖新接管租约

配置：`UseLeaseFence = FALSE`、`INVARIANTS LeaseFencingNoStaleOverwrite`。

**TLC 原始最小反例（深度 8，322 generated / 109 distinct，exit=12）**：

```text
Error: Invariant LeaseFencingNoStaleOverwrite is violated.
State 1: <Initial predicate>                  -> obStatus = "none", obAttempts = 0, now = 0
State 2: <TxCommit line 230>                  -> obStatus = "pending"
State 3: <WorkerRead line 254>                -> w1 reads attempts = 0
State 4: <WorkerClaim line 271>               -> w1 claims (attempts = 1, obUpdatedAt = 0)
State 5: <Tick line 573>                      -> now = 1 (w1 lease expired)
State 6: <WorkerRead line 254>                -> w2 reads attempts = 1
State 7: <WorkerClaim line 271>               -> w2 claims (attempts = 2, obUpdatedAt = 1)
State 8: <WorkerMarkDone line 309 of module outbox_dlq>
/\ wPc = (w1 :> "idle" @@ w2 :> "claimed")
/\ obStatus = "done" /\ obAttempts = 2 /\ obUpdatedAt = 1 /\ staleOverwrite = TRUE
```

注：同时若仅围栏 `attempts` 而不带 `updated_at`，在「`w1` 持 `attempts=1` 超时 → `w2` 失败入 `dead` → 人工重投 `attempts` 归零 → `w3` 重领 `attempts=1`」时会触发 Replay ABA；因此修复中联合校验 `(status='processing', attempts=?, updated_at=?)`（`leaseAt` 按 `datetime(3)` 毫秒对齐）。

## 反例 B：`RescheduleError` 不短路导致误发“已发布!”站内信

配置：`UsePublishNoticeGuard = FALSE`、`INVARIANTS LeaseFencingNoStaleOverwrite`。

**TLC 原始最小反例（深度 5，30 generated / 14 distinct，exit=12）**：

```text
Error: Invariant LeaseFencingNoStaleOverwrite is violated.
State 1: <Initial predicate>                  -> obStatus = "none", falsePubNotice = FALSE
State 2: <TxCommit line 230>                  -> obStatus = "pending"
State 3: <WorkerRead line 254>                -> w1 reads attempts = 0
State 4: <WorkerClaim line 271>               -> w1 claims (attempts = 1)
State 5: <WorkerMarkScheduled line 328 of module outbox_dlq>
/\ obStatus = "pending" /\ obAttempts = 0 /\ obRescheduled = 1 /\ falsePubNotice = TRUE
```

## 当期零 DDL 修复

1. `markDone` / `markFailed` / `markScheduled` 统一追加 `WHERE id = ? AND status = 'processing' AND attempts = ? AND updated_at = ?` 租约围栏。
2. `runSubscribers` 遇到 `*RescheduleError` 立即返回短路后续订阅者。
3. `outbox_wiring.go` `notifySubscriber` 发送「已发布!」前校验 `PublishStatus == ArticleStatusPublished && Visibility == ArticleVisibilityVisible`。
