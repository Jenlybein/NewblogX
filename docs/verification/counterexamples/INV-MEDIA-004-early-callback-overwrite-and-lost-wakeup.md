# INV-MEDIA-004 修复前最小反例：早到回调暂存覆盖与 Dekker 丢唤醒

- **不变量 ID**：`INV-MEDIA-004`（`media` / `platform/redis/redis_image` 模块，关联 ADR-0034 决策 4 / #564）
- **当前状态**：`已证明`（以下两处缺陷均已在本票当期以零 DDL 方式修复并经 TLC 复验 0 违例）
- **规约文件**：`docs/verification/tla/media_audit_imageref.tla#EarlyCallbackNoOverwriteNoLostWakeup`
- **对应 Go 代码与回归测试**：
  - `backend/internal/platform/redis/redis_image/enter.go`（`storeStrictestAuditStatusScript` / `StoreAuditStatus`）
  - `backend/internal/media/app/service.go`（`HandleAuditCallback` 写后回查）
  - `backend/internal/platform/redis/redis_image/audit_store_test.go`（`TestStoreAuditStatus_StrictestWins`）
  - `backend/internal/media/app/audit_concurrency_test.go`（`TestEarlyCallback_StrictestWinsAndNoLostWakeup`）

## 反例 A：早到回调 plain `SET` 允许 `"pass"` 覆盖 `"block"`

配置：`UseStatusCAS = TRUE`、`UseStrictestEarlyCache = FALSE`、`UseDekkerRecheck = TRUE`、`INVARIANTS EarlyCallbackNoOverwriteNoLostWakeup`。

**TLC 原始最小反例（深度 5，329 generated / 207 distinct，exit=12）**：

```text
Error: Invariant EarlyCallbackNoOverwriteNoLostWakeup is violated.
State 1: <Initial predicate>                  -> imgExists = FALSE, earlyCache = "none"
State 2: <CbLookup line 367>                  -> cb1("block") miss DB -> cbPc[1] = "miss_db"
State 3: <CbLookup line 367>                  -> cb2("pass")  miss DB -> cbPc[2] = "miss_db"
State 4: <CbStoreEarly line 386>              -> earlyCache = "block"
State 5: <CbStoreEarly line 386 of module media_audit_imageref>
/\ earlyCache = "pass" /\ earlyOverwriteBad = TRUE
```

## 反例 B：`FindByObjectKey(miss)` 与 `Store("block")` 间丢唤醒

配置：`UseStatusCAS = TRUE`、`UseStrictestEarlyCache = TRUE`、`UseDekkerRecheck = FALSE`、`INVARIANTS EarlyCallbackNoOverwriteNoLostWakeup`。

**TLC 原始最小反例（深度 6，937 generated / 549 distinct，exit=12）**：

```text
Error: Invariant EarlyCallbackNoOverwriteNoLostWakeup is violated.
State 1: <Initial predicate>                  -> imgExists = FALSE, earlyCache = "none"
State 2: <CbLookup line 367>                  -> cb1("block") miss DB -> cbPc[1] = "miss_db"
State 3: <PersistCreate line 280>             -> imgExists = TRUE, imgStatus = "pending"
State 4: <PersistConsumePending line 294>     -> GETDEL miss (earlyCache = "none")
State 5: <PersistFinalizeWithoutCensor line 345> -> persistPc = "ready", imgStatus = "pending"
State 6: <CbStoreEarly line 386 of module media_audit_imageref>
/\ cbPc = <<"done", "idle">> /\ earlyCache = "block"
/\ imgStatus = "pending" /\ cbDeliveredRank = 3
```

`block` 结论滞留在 `image:audit:<objectKey>` 键中长达 24 小时永不被消费；若同步 `CensorNow` 同时给出 `pass`，违规图甚至会长期对外可见。

## 当期零 DDL 修复

1. `redis_image.StoreAuditStatus` 改用原子 Lua 脚本 `storeStrictestAuditStatusScript`，按 `block(3) > review(2) > pass(1)` 仅在键不存在或新结论严格更严时覆写。
2. `HandleAuditCallback` 在 `Store` 成功后执行 Dekker 写后回查（`FindByObjectKey`）：若图片行已并发入库，立即 `applyPendingAudit`（`GETDEL`）并经 CAS 推进 `status`。
