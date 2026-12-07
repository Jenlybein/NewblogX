# INV-RUNHUB-004 修复前最小反例：`redis_ai_run.AppendEvent` 非原子 `XAdd` + `Expire` 导致流键永久泄漏

- **关联不变量**：`INV-RUNHUB-004`（`platform/redis/redis_ai_run` 模块，关联 ADR-0038 约束 4，**已当期修复并验证转绿**）
- **规约符号**：`docs/verification/tla/agent_runhub.tla#StreamKeyAlwaysHasTTL`（`FixStreamTTL = FALSE` 复现修复前行为）
- **修复位置**：`backend/internal/platform/redis/redis_ai_run/store.go:161-170`（改为 `TxPipeline` 原子执行 `XAdd` + `Expire`，与 `CreateRunMeta` / `UpdateRunStatus` 同口径，且不再丢弃 `Expire` 错误）
- **回归测试**：`backend/internal/platform/redis/redis_ai_run/store_test.go`（`TestAppendEventSetsTTLAtomicallyInTxPipeline`）

## 修复前 TLC 原始最小反例 Trace（深度 4，6 generated / 6 distinct，exit=12）

```text
Error: Invariant StreamKeyAlwaysHasTTL is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>  /\ runPc = "init"  /\ stream = <<>>  /\ streamHasTTL = TRUE
State 2: <CreateRunPublishMeta>  /\ runPc = "meta_created"  /\ metaStatus = "running"
State 3: <CreateRunWireAndStart>  /\ runPc = "running"  /\ hubActive = TRUE
State 4: <EmitDelta(flushNow=TRUE, expireOk=FALSE)>
/\ runPc = "running"  /\ stream = <<"delta">>  /\ streamHasTTL = FALSE
```

修复前 `AppendEvent` 在 `XAdd` 成功后以独立往返调用 `_ = deps.Client.Expire(ctx, key, ttl).Err()` 并静默丢弃错误；单事件运行态（或尾帧前连接抖动）一旦 `Expire` 失败，`blogx:ai:run:<id>:events` 将无 TTL 永久驻留 3.6G 单机 Redis 内存。

## TDD 红→绿验证

- **修复前红灯**：`TestAppendEventSetsTTLAtomicallyInTxPipeline` 失败：`expected AppendEvent to run XADD and EXPIRE inside an atomic TxPipeline`。
- **修复后绿灯**：`FixStreamTTL = TRUE` 下 `StreamKeyAlwaysHasTTL` TLC 0 违例通过，Go `-race` 单测验证 `MULTI`/`XADD`/`EXPIRE`/`EXEC` 与正 TTL。
