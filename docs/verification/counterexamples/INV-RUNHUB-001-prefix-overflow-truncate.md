# INV-RUNHUB-001 修复前最小反例：SSE 订阅者缓冲溢出后提前静默关闭并截断回答

- **关联不变量**：`INV-RUNHUB-001`（`ai/agent` 模块，**已当期修复并验证转绿**）
- **规约符号**：`docs/verification/tla/agent_runhub.tla#SubscribeHandoffNoTerminalLossNoDup`（`FixOverflow = FALSE` 复现修复前行为）
- **修复位置**：`backend/internal/ai/agent/manager.go`（`Subscribe` 在命中 `sub.Overflowed()` 或因溢出导致的 `!ok` 通道关闭时，**先重新 `hub.Subscribe(runID)` 再执行非阻塞 `XRANGE` 补齐**，持续推流至真实终态或 `ctx.Done()`，并用闭包 `defer func() { unsubscribe() }()` 防止重挂句柄泄漏）
- **回归测试**：`backend/internal/ai/agent/manager_t5_regression_test.go`（`TestRunManagerSubscribeRecoversFromOverflowUntilTerminal`）

## 修复前 TLC 原始最小反例 Trace（深度 8，1,112 generated / 506 distinct，exit=12）

```text
Error: Invariant SubscribeHandoffNoTerminalLossNoDup is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>  /\ runPc = "init"  /\ subPc = "init"
State 2: <CreateRunPublishMeta>  /\ runPc = "meta_created"  /\ metaStatus = "running"
State 3: <CreateRunWireAndStart>  /\ runPc = "running"  /\ hubActive = TRUE
State 4: <SubRegister(0)>  /\ subPc = "subscribed"  /\ subRegistered = TRUE  /\ subBuf = <<>>
State 5: <EmitDelta>  /\ stream = <<"delta">>  /\ subBuf = <<[cursor |-> 1, kind |-> "delta"]>>
State 6: <EmitDelta>  /\ stream = <<"delta", "delta">>  /\ subOverflow = TRUE  /\ subClosed = TRUE  /\ subRegistered = FALSE
State 7: <SubInitialReplay>  /\ subPc = "streaming"  /\ subLastCursor = 2  /\ subOverflow = TRUE
State 8: <SubHandleOverflow>
/\ runPc = "running"  /\ metaStatus = "running"  /\ hubActive = TRUE
/\ subPc = "closed_ok"  /\ subTruncatedNoTerm = TRUE
/\ subDelivered = <<[cursor |-> 1, kind |-> "delta"], [cursor |-> 2, kind |-> "delta"]>>
```

修复前 `RunManager.Subscribe` 在 128 缓冲溢出后仅执行一次 `replayMissed` 即返回 `nil` 关闭 SSE 连接；`frontend/app/composables/useJellyPanel.ts:1297-1308` 在无终态帧且连接正常关闭时将其误标为 `terminalStatus = "done"` 并清空 `activeRun`，导致长回复被静默截断。

## TDD 红→绿验证

- **修复前红灯**：`TestRunManagerSubscribeRecoversFromOverflowUntilTerminal` 失败：`expected Subscribe to continue after overflow until EventDone, got 151 events ending with delta`。
- **修复后绿灯**：`FixOverflow = TRUE` 下 `SubscribeHandoffNoTerminalLossNoDup` TLC 0 违例通过，Go `-race` 单测完整收到全部 152 条 delta + `done` 且游标严格递增。
