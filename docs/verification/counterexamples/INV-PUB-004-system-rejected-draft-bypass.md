# INV-PUB-004 修复前最小反例：系统直接拒借 `TargetStatus=StatusDraft` / `HitDraft` 绕过终局

- **不变量 ID**：`INV-PUB-004`（`article/app`，关联 ADR-0025 / ADR-0037 / #302 / #563）
- **状态**：**已在 T3（#563）当期修复**（台账状态 `已证明`，`counterexample_ref: null`；本文归档修复前捕获的真实 TLC 最小反例）
- **规约文件**：`docs/verification/tla/publish_compliance.tla#SystemRejectedTerminal`
- **对应 Go 代码**：
  - `backend/internal/article/app/update.go`（修复前仅在 `intent.IsSubmit && check.HitDisposition != HitReject` 时调用 `rejectSystemRejectedResubmit`；修复后先算 `landing`，将守卫扩展为 `check.HitDisposition != HitReject && (intent.IsSubmit || landing.ToDraft || landing.CancelTasksReason != "")`）
  - `backend/internal/article/app/system_rejected.go`（`rejectSystemRejectedResubmit`）
  - 回归测试：`backend/internal/article/app/publish_compliance_invariants_test.go`（`TestSystemRejectedCannotEscapeViaExplicitDraftOrHitDraft`）

## 复现修复前反例命令

将 `docs/verification/tla/publish_compliance.tla` 复制到临时目录并配合 `cex.cfg` 运行 TLC（设 `FixSystemRejectGuard = FALSE`）：

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/v1.7.4/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg publish_compliance.tla
```

```tla
SPECIFICATION Spec
CONSTANTS
    AllowSnapshotSkew = FALSE
    FailureCounterDown = FALSE
    FixSystemRejectGuard = FALSE
    FixStaleVerdictGuard = TRUE
INVARIANTS
    SystemRejectedTerminal
```

## TLC 原始最小反例 Trace（深度 3，18 generated / 15 distinct，exit=12）

```text
Error: Invariant SystemRejectedTerminal is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ rev = 0
/\ status = "none"
/\ vis = "visible"
/\ lastDisp = "none"
/\ sysRejectTask = FALSE
/\ everSysRejected = FALSE

State 2: <CreateSubmit line 261, col 5 to line 290, col 70 of module publish_compliance>
/\ rev = 1
/\ status = "rejected"
/\ vis = "visible"
/\ lastDisp = "reject"
/\ sysRejectTask = TRUE
/\ everSysRejected = TRUE
/\ outbox = "done"
/\ quotaUsed = 1

State 3: <AuthorBackToDraftOrHitDraft line 350, col 5 to line 362, col 70 of module publish_compliance>
/\ rev = 1
/\ status = "draft"
/\ vis = "visible"
/\ lastDisp = "reject"
/\ sysRejectTask = FALSE
/\ everSysRejected = TRUE
/\ outbox = "done"
/\ quotaUsed = 1
```

## 根因与修复验证

- **根因**：作者对系统直接拒（挂有待处理 `risk_check` 或 `compliance` 复盘任务）的文章调用 `PUT /articles/{id}` 时，传 `TargetStatus = StatusDraft`（`ExplicitDraft=true`）或做非提交编辑触发 `HitDraft`，均令 `intent.IsSubmit == false`，从而跳过 `rejectSystemRejectedResubmit`，进入 `a.BackToDraft(now)` 并在同事务中 `cancelPendingReviewTasks` 撤销复盘任务；作者下一次提交即可完全绕过系统直接拒。
- **修复**：零 DDL 修改 `backend/internal/article/app/update.go`，对所有非 `HitReject` 且会触发提交、退草稿或撤销待处理任务的更新统一执行 `rejectSystemRejectedResubmit`；人工驳回（无 `risk_check` / `compliance` 待处理任务）仍允许退草稿与改稿重投（#303）。
- **修复后验证**：`publish_compliance.cfg`（`FixSystemRejectGuard = TRUE`）TLC 0 违例通过；Go 回归测试 4 条绕过用例由红转绿、人工驳回对照用例保持通过。
