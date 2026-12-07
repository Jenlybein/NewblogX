# INV-PUB-010 最小反例：`notifySubscriber` 未核验可见性，对未过审/失败/退稿文章误发「已发布!」通知

- **不变量 ID**：`INV-PUB-010`（`app/outbox_wiring` + `platform/cdc/outboxrelay`，关联 ADR-0025 / ADR-0030 / #563）
- **状态**：`已证伪`（跨模块边界：`outbox_wiring.go` 与 `outboxrelay/` 归属 T4，T3 禁止修改）
- **规约文件**：`docs/verification/tla/publish_compliance.tla#PublishNoticeOnlyWhenTrulyVisible`
- **对应 Go 代码**：
  - `backend/app/outbox_wiring.go:51,54,154-187`（`publishJudgeSubscriber` 与 `notifySubscriber` 均订阅 `article.published`，`notifySubscriber` 不检查 `publish_status` 与 `visibility_status`，无条件拼出 `"您的文章《%s》已发布!"`）
  - `backend/internal/platform/cdc/outboxrelay/relay.go:503-509`（`runSubscribers` 遍历全部订阅者并用 `errors.Join` 汇总，即使 `publishJudgeSubscriber` 返回 `error` 或 `RescheduleError` 仍继续执行 `notifySubscriber`）

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/v1.7.4/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg publish_compliance.tla
```

```tla
SPECIFICATION Spec
CONSTANTS
    AllowSnapshotSkew = FALSE
    FailureCounterDown = FALSE
    FixSystemRejectGuard = TRUE
    FixStaleVerdictGuard = TRUE
INVARIANTS
    PublishNoticeOnlyWhenTrulyVisible
```

## TLC 原始最小反例 Trace（深度 3，12 generated / 12 distinct，exit=12）

```text
Error: Invariant PublishNoticeOnlyWhenTrulyVisible is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ rev = 0 /\ status = "none" /\ vis = "visible" /\ falseNoticeSent = FALSE

State 2: <CreateSubmit line 261, col 5 to line 290, col 70 of module publish_compliance>
/\ rev = 1 /\ status = "published" /\ vis = "pending_review" /\ outbox = "ready" /\ falseNoticeSent = FALSE

State 3: <JudgeScoreUnavailable line 438, col 5 to line 469, col 53 of module publish_compliance>
/\ rev = 1 /\ status = "published" /\ vis = "pending_review" /\ outbox = "ready"
/\ outboxAttempts = 1 /\ scoreFailCount = 1 /\ falseNoticeSent = TRUE
```

同类违例同样发生在：`JudgeQualityDemote`（退草稿）、`JudgeCommitAutoReject`（自动拒）、`JudgeCommitManualAtomic`（转人工）与 `JudgeCommitDeferQuota`（额度延迟重审）。

## 根因与处置结论

- `backend/app/outbox_wiring.go` 与 `backend/internal/platform/cdc/outboxrelay/` 属于 T4 并行独占边界，T3 严禁越界修改。
- 后续修复（零 DDL）：在 `notifySubscriber` 处理 `EventArticlePublished` 时回查 `article.PublishStatus == StatusPublished && article.VisibilityStatus == VisibilityVisible`，仅对真正公开可见的文章发送 `"您的文章《%s》已发布!"`。
