# INV-RUNHUB-002 修复前最小反例：`CancelRun` 与 `executeRun` 收口并发导致双终态事件

- **关联不变量**：`INV-RUNHUB-002`（`ai/agent` 模块，**已当期修复并验证转绿**）
- **规约符号**：`docs/verification/tla/agent_runhub.tla#UniqueTerminalEvent`（`FixDualTerminal = FALSE` 复现修复前行为）
- **修复位置**：`backend/internal/ai/agent/manager.go`（引入受 `m.mu` 保护的 `finishingRuns map[ctype.ID]chan struct{}`：`releaseRunResources` 释放并发槽位的同时原子转入 `finishingRuns`，直至终态帧、`UpdateRunStatus` 与 `CloseRun` 完成后在 `defer` 移除；`CancelRun` 命中 `finishingRuns` 直接等待 `done`，孤立取消分支串行占位并**重新调用 `store.GetRunMeta`** 核验最新状态）
- **回归测试**：`backend/internal/ai/agent/manager_t5_regression_test.go`（`TestRunManagerCancelVsCompleteSingleTerminalEvent`，覆盖收口窗口、陈旧 `VerifyAccess` meta、孤立双并发取消三条子用例）

## 修复前 TLC 原始最小反例 Trace（深度 8，550 generated / 253 distinct，exit=12）

```text
Error: Invariant UniqueTerminalEvent is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>  /\ runPc = "init"  /\ stream = <<>>
State 2: <CreateRunPublishMeta>  /\ runPc = "meta_created"  /\ inActiveRuns = TRUE  /\ metaStatus = "running"
State 3: <CreateRunWireAndStart>  /\ runPc = "running"  /\ hubActive = TRUE
State 4: <RunnerFinishAndFlush>  /\ runPc = "flushed"
State 5: <ExecuteReleaseCapacity>
/\ runPc = "cap_released"  /\ inActiveRuns = FALSE  /\ inFinishing = FALSE  /\ metaStatus = "running"  /\ userLock = "none"
State 6: <ExecuteEmitTerminal>
/\ runPc = "term_emitted"  /\ stream = <<"done">>  /\ metaStatus = "running"
State 7: <CancelVerify>
/\ cancelPc = "verified"  /\ cancelSeenMeta = "running"
State 8: <CancelExec>
/\ runPc = "term_emitted"  /\ cancelPc = "done"  /\ metaStatus = "canceled"  /\ hubActive = FALSE
/\ stream = <<"done", "canceled">>
```

修复前同时存在三条触发双终态的竞态路径：
1. `executeRun` 先 `delete(m.activeRuns, runID)` 再写终态帧与 `UpdateRunStatus`，并发 `CancelRun` 误判为重启后孤立运行态并补发 `EventCanceled`；
2. `CancelRun` 在 `m.mu.Lock()` 前由 `VerifyAccess` 缓存陈旧 `meta.Status == running`，期间 `executeRun` 正常完成后 `CancelRun` 仍发 `EventCanceled`；
3. 两次并发 `CancelRun` 命中真正的重启后孤立 `running` 运行态时双双写入 `EventCanceled`。

## TDD 红→绿验证

- **修复前红灯**：三条子用例全部复现 `count=2` 双终态（`[delta, canceled, done]`、`[delta, done, canceled]`、`[canceled, canceled]`）。
- **修复后绿灯**：`FixDualTerminal = TRUE` 下 `UniqueTerminalEvent` TLC 0 违例通过，且保留了「发 `done` 前释放用户锁与并发槽位」的无竞态立即重发能力，Go `-race` 全绿。
