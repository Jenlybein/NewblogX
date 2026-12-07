# INV-QUOTA-006 最小反例：`Reservation.Release` 遇 Redis 瞬断后 `atomic.Bool` 永久落锁，当日少还 1 次额度

- **不变量 ID**：`INV-QUOTA-006`（`platform/redis/redis_ai_quota`，关联 ADR-0028 约束 5/6 / #563）
- **状态**：`已证伪`（过强假设：单计数键零 DDL 下的「宁漏还 1 次、绝不双次 `DECR` 放大额度」保守权衡）
- **规约文件**：`docs/verification/tla/ai_daily_quota.tla#NoQuotaLeakOnReleaseError`
- **对应 Go 代码**：
  - `backend/internal/platform/redis/redis_ai_quota/quota.go:74-87`（`if r.released.Swap(true) { return nil }` 位于 `releaseScript.Run(...)` 之前）
  - 边界测试：`backend/internal/platform/redis/redis_ai_quota/quota_test.go`（`TestReleaseLatchesTrueOnRedisErrorBoundary`）

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/v1.7.4/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg ai_daily_quota.tla
```

```tla
SPECIFICATION Spec
CONSTANTS
    Workers = {w1, w2}
    DailyLimit = 1
    MaxDay = 1
    FixCompanionBucket = TRUE
SYMMETRY WorkerSym
INVARIANTS
    NoQuotaLeakOnReleaseError
```

## TLC 原始最小反例 Trace（深度 5，960 generated / 507 distinct，exit=12）

```text
Error: Invariant NoQuotaLeakOnReleaseError is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ day = 0 /\ redisDown = FALSE /\ bucketUsed[<<"metainfo", 0>>] = 0 /\ leakedQuota = FALSE

State 2: <StartBillable line 191, col 5 to line 220, col 98 of module ai_daily_quota>
/\ day = 0 /\ redisDown = FALSE /\ bucketUsed[<<"metainfo", 0>>] = 1
/\ wPc[w1] = "running" /\ wKind[w1] = "outbound"
/\ wLease[w1] = [held |-> TRUE, bucket |-> "metainfo", day |-> 0, released |-> FALSE]

State 3: <ToggleRedis line 168, col 5 to line 172, col 70 of module ai_daily_quota>
/\ redisDown = TRUE

State 4: <FailUpstream line 297, col 5 to line 304, col 52 of module ai_daily_quota>
/\ wPc[w1] = "releasing" /\ wOutcome[w1] = "err_upstream"

State 5: <ReleaseOnce line 310, col 5 to line 332, col 57 of module ai_daily_quota>
/\ redisDown = TRUE /\ bucketUsed[<<"metainfo", 0>>] = 1
/\ wLease[w1] = [held |-> TRUE, bucket |-> "metainfo", day |-> 0, released |-> TRUE]
/\ leakedQuota = TRUE
```

## 根因与处置结论（为何刻意不改为失败复位）

- 若在 `releaseScript.Run` 报错时盲目把 `r.released.Store(false)` 复位以允许重试，在**网络超时不确定**（Redis 服务端实际已执行 `DECR` 但回包丢失）场景下，重试会执行第二次 `DECR`，把同一用户其他并发调用占用的计数扣掉，直接破坏 `INV-QUOTA-001`（`used <= DailyLimit`，额度被凭空放大）。
- 在 ADR-0028 约束 6（单整数计数键 `ai:daily:<scene>:<yyyymmdd>:<userID>`、不引入每笔 `lease_id` 去重集合）前提下，先 `Swap(true)` 再 `Run` 是正确的失败关闭权衡：最坏情况当日少还 1 次额度（跨零点换桶自愈），绝不发生越界放行。
- **处置**：保持代码不变，登记为 `已证伪` 并补边界测试 `TestReleaseLatchesTrueOnRedisErrorBoundary`。
