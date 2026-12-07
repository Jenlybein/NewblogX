# INV-RUNHUB-007 修复前最小反例：`CreateRun` 与 `CancelRun` 对 `active.cancel` 的数据竞争与早取消漏触发

- **关联不变量**：`INV-RUNHUB-007`（`ai/agent` 模块，**已当期修复并验证转绿**）
- **规约符号**：`docs/verification/tla/agent_runhub.tla#CreateCancelNoDataRaceAndEarlyCancel`（`FixCancelRace = FALSE` 复现修复前行为）
- **修复位置**：`backend/internal/ai/agent/manager.go`（`CancelRun` 在 `m.mu` 内写入 `canceledByUser` 并复制 `cancelFn := active.cancel`；`CreateRun` 在 `m.mu` 内写入 `active.cancel = cancel` 后立即检查 `active.canceledByUser.Load()`，若早取消已到达则立即调用 `cancel()`；`executeRun.releaseRunResources` 同样在 `m.mu` 内读取 `active.cancel`）
- **回归测试**：`backend/internal/ai/agent/manager_t5_regression_test.go`（`TestRunManagerCancelDuringCreateRunNoRaceAndCancelsCtx`）

## 修复前 TLC 原始最小反例 Trace（深度 4，15 generated / 13 distinct，exit=12）

```text
Error: Invariant CreateCancelNoDataRaceAndEarlyCancel is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>  /\ runPc = "init"  /\ inActiveRuns = FALSE  /\ cancelWired = FALSE
State 2: <CreateRunPublishMeta>
/\ runPc = "meta_created"  /\ inActiveRuns = TRUE  /\ metaStatus = "running"  /\ cancelWired = FALSE
State 3: <CancelVerify>
/\ cancelPc = "verified"  /\ cancelSeenMeta = "running"
State 4: <CancelExec>
/\ runPc = "meta_created"  /\ inActiveRuns = TRUE  /\ cancelWired = FALSE
/\ canceledByUser = TRUE  /\ ctxCanceled = FALSE  /\ cancelDataRace = TRUE
```

## TDD 红→绿验证（含真实 Go `-race` 报错）

- **修复前红灯**：
  - `WARNING: DATA RACE`: Write in `(*RunManager).CreateRun (manager.go:416)` vs Previous read in `(*RunManager).CancelRun (manager.go:569)`；
  - 断言失败：`expected runCtx to be canceled immediately after early CancelRun before active.cancel wiring`（上游推理在早取消后仍未被中断）。
- **修复后绿灯**：`FixCancelRace = TRUE` 下 `CreateCancelNoDataRaceAndEarlyCancel` TLC 0 违例通过，Go `-race` 零竞态全绿。
