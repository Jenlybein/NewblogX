# INV-PUB-008 最小反例：连续两日延迟重审未刷新 `updated_at`，被 `05:10` 兜底扫描提前转人工

- **不变量 ID**：`INV-PUB-008`（`article/app`，关联 ADR-0028 / #563）
- **状态**：`已证伪`（过强假设 / 活性与噪声权衡）
- **规约文件**：`docs/verification/tla/publish_compliance.tla#HealthyMultiDayDeferralNotSwept`
- **对应 Go 代码**：
  - `backend/internal/article/app/compliance_transition.go`（`deferForCompliance`：文章已是 `StatusExamining` 时，`a.BackToReview(now)` 返回 `domain.ErrInvalidTransition`，直接返回 `(true, nil)` 而未更新 `updated_at`）
  - `backend/internal/article/app/compliance_sweep.go:16-18,53-77`（`SweepDeferredCompliance` 按 `updated_at < now - 24h` 捞取）
  - 边界测试：`backend/internal/article/app/publish_compliance_invariants_test.go`（`TestDeferredCompliance_ConsecutiveDayDeferralLeavesUpdatedAtStaleBoundary`）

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
    HealthyMultiDayDeferralNotSwept
```

## TLC 原始最小反例 Trace（深度 8，1339 generated / 723 distinct，exit=12）

```text
Error: Invariant HealthyMultiDayDeferralNotSwept is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ day = 0 /\ status = "none" /\ updatedDay = 0 /\ prematurelySwept = FALSE

State 2: <CreateSubmit line 261, col 5 to line 290, col 70 of module publish_compliance>
/\ day = 0 /\ rev = 1 /\ status = "published" /\ vis = "pending_review" /\ outbox = "ready"

State 3: <JudgeStartQualityPass line 383, col 5 to line 406, col 58 of module publish_compliance>
/\ day = 0 /\ status = "published" /\ judgePc = "checking" /\ judgeRev = 1

State 4: <JudgeCommitDeferQuota line 602, col 5 to line 627, col 89 of module publish_compliance>
/\ day = 0 /\ status = "examining" /\ manualTasks = 0 /\ updatedDay = 0 /\ outbox = "scheduled" /\ schedDay = 1

State 5: <AdvanceDay line 655, col 5 to line 663, col 70 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 0 /\ updatedDay = 0 /\ outbox = "ready"

State 6: <JudgeStartQualityPass line 383, col 5 to line 406, col 58 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 0 /\ judgePc = "checking" /\ judgeRev = 1

State 7: <JudgeCommitDeferQuota line 602, col 5 to line 627, col 89 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 0 /\ updatedDay = 0 /\ outbox = "scheduled" /\ schedDay = 2

State 8: <SweepEscalateAtomic line 667, col 5 to line 677, col 52 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 1 /\ updatedDay = 0 /\ outbox = "scheduled" /\ schedDay = 2 /\ prematurelySwept = TRUE
```

## 根因与处置结论

- 第 2 天零点重投再次撞上额度用尽（或 `AIFailureHold`）时，`deferForCompliance` 未推进 `article_models.updated_at`（`domain.Article` 无专门的 `TouchDeferredAt` 方法），但发件箱事件已健康重调度到第 3 天（`schedDay = 2`）；第 2 天 `05:10` 兜底扫描仍见 `updated_at < now - 24h`（`0 < 1`），提前建 `quota_deferred` 人工任务。
- **权衡分析**：该行为反而提供了「连续多日额度饥饿时不永久滞留」的活性兜底（无越权/数据损坏风险），仅与 `compliance_sweep.go:16-18` 注释「只有延迟事件丢失时才捞回」存在语义偏差。因此当期不强行刷新 `updated_at`（否则连续饥饿会无限期绕过兜底扫描），以 `已证伪` 登记并补边界测试 `TestDeferredCompliance_ConsecutiveDayDeferralLeavesUpdatedAtStaleBoundary`。
