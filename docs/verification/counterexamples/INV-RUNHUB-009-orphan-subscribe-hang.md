# INV-RUNHUB-009 最小反例：后端重启后孤立 `running` 运行态导致 `Subscribe` 永久挂起

- **不变量 ID**：`INV-RUNHUB-009`（`ai/agent` 模块，关联 ADR-0038 §代价）
- **状态**：`已证伪`（真实活性/收口缺口：ADR-0038 §代价声明重启后客户端重连应 cleanly 收口为终态，但当前 `Subscribe` 仅在 `meta.Status.IsTerminal()` 时退出）
- **规约文件**：`docs/verification/tla/agent_runhub.tla#OrphanRunningRunSubscribeTerminates`
- **对应 Go 代码**：
  - `backend/internal/ai/agent/manager.go:519-526`（`if meta.Status.IsTerminal() && !m.hub.IsActive(runID)`；当后端重启丢失进程内 `RunHub` 且 Redis `meta.Status == "running"` 时，`!m.hub.IsActive(runID)` 为真但 `IsTerminal()` 为假，直接进入 `select` 阻塞等待 `sub.Events()` 至客户端 `ctx.Done()`）

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/${TLA_VERSION}/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg agent_runhub.tla
```

其中 `cex.cfg`：

```tla
SPECIFICATION Spec
CONSTANTS
    BufCap = 1
    MaxDeltas = 1
    FixDualTerminal = TRUE
    FixCancelRace = TRUE
    FixOverflow = TRUE
    FixStreamTTL = TRUE
    FixConfirmDedup = FALSE
INVARIANTS
    OrphanRunningRunSubscribeTerminates
```

## TLC 原始最小反例 Trace（深度 6，117 generated / 71 distinct，exit=12）

```text
Error: Invariant OrphanRunningRunSubscribeTerminates is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>  /\ runPc = "init"  /\ metaStatus = "none"  /\ hubActive = FALSE
State 2: <CreateRunPublishMeta>  /\ runPc = "meta_created"  /\ metaStatus = "running"  /\ hubActive = FALSE
State 3: <CreateRunWireAndStart>  /\ runPc = "running"  /\ metaStatus = "running"  /\ hubActive = TRUE
State 4: <ServerRestartOrphan>
/\ runPc = "closed"  /\ isOrphan = TRUE  /\ inActiveRuns = FALSE  /\ hubActive = FALSE  /\ metaStatus = "running"
State 5: <SubRegister(0)>
/\ subPc = "subscribed"  /\ subRegistered = TRUE  /\ hubActive = FALSE  /\ metaStatus = "running"
State 6: <SubInitialReplay>
/\ subPc = "hung_orphan"  /\ subRegistered = TRUE  /\ hubActive = FALSE  /\ metaStatus = "running"
```

用户若未主动点击「停止生成」（调用 `CancelRun`），重连的 SSE 订阅会一直挂起直到连接超时或客户端断开（5 分钟内 Redis 键尚未过期）。

## 根因与处置结论

- **注意边界**：在当前单实例部署下，`!m.hub.IsActive(runID)` 且 `runID` 不在 `m.activeRuns` / `m.finishingRuns` 内，即可判定该 `running` 元数据属于重启前遗留的孤立运行态（不能单靠 `!m.hub.IsActive(runID)`，否则会误伤 `CreateRun` 刚写完 `meta` 尚未执行 `hub.OpenRun` 的微秒窗口）。
- **为何本票仅登记反例**：属于低频运维重启时的活性挂起（无数据损坏/越权，且 `CancelRun` 可立即收口）；后续可在单实例前提下于 `Subscribe` 二次检查 `!isActiveOrStarting(runID) && !meta.Status.IsTerminal()` 时优雅补发 `error`/`canceled` 终态（若未来扩展多实例 Pub/Sub 则需改为按实例租约判定）。
