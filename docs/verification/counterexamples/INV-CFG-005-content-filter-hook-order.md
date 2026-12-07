# INV-CFG-005 最小反例：`contentFilterChanged` 位于 `writeMu` 外导致并发乱序重建

- **不变量 ID**：`INV-CFG-005`（`site/app` × `platform/config` 模块，关联 ADR-0020 / ADR-0032）
- **状态**：`已证伪`（过强隐式假设：词表保存后线上 AC 过滤引擎总与最新提交的数据库/缓存一致）
- **规约文件**：`docs/verification/tla/runtime_config_secrets.tla#PostCommitHookMatchesCache`
- **对应 Go 代码**：
  - `backend/internal/site/app/service.go:613`（`UpdateArticleReview` 在 `s.runtime.Mutate(...)` 返回、释放 `writeMu` 之后调用 `s.contentFilterChanged(updatedFilter)`）
  - `backend/internal/site/app/service.go:660`、`687`（其余词表保存入口同样在 `Mutate` 返回后执行 `contentFilterChanged`）
  - `backend/internal/platform/contentfilter/contentfilter.go:133-143`（`Engine.Rebuild` 以 `atomic.Value.Store(m)` 无版本号覆写）

## 复现命令

```bash
# 确保已安装 tla2tools.jar（node scripts/gates/install.mjs tla），
# 将 docs/verification/tla/runtime_config_secrets.tla 复制到临时目录并配合 cex.cfg 运行 TLC：
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/v1.7.4/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg runtime_config_secrets.tla
```

其中 `cex.cfg`：

```tla
SPECIFICATION Spec
CONSTANTS
    Writers = {w1, w2}
    RealSecrets = {"s1", "s2"}
    MaxOps = 2
INVARIANTS
    PostCommitHookMatchesCache
```

## TLC 原始最小反例 Trace（深度 9，23,472 generated / 5,135 distinct，exit=12，1s）

```text
Error: Invariant PostCommitHookMatchesCache is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
  epoch = 0, lockHolder = "none", wHook = (w1 :> 0 @@ w2 :> 0), liveTrieVer = 0

State 2..4: w1 completes MutatePrepare -> MutateCommitDB -> MutateSwapCache
  epoch = 1, dbSite.ver = 1, cacheSite.ver = 1, lockHolder = "none",
  wHook = (w1 :> 1 @@ w2 :> 0), liveTrieVer = 0

State 5..7: w2 completes MutatePrepare -> MutateCommitDB -> MutateSwapCache
  epoch = 2, dbSite.ver = 2, cacheSite.ver = 2, lockHolder = "none",
  wHook = (w1 :> 1 @@ w2 :> 2), liveTrieVer = 0

State 8: <RunPostCommitHook (w2)>
  epoch = 2, wHook = (w1 :> 1 @@ w2 :> 0), liveTrieVer = 2

State 9: <RunPostCommitHook (w1)>
  epoch = 2, dbSite.ver = 2, cacheSite.ver = 2,
  wHook = (w1 :> 0 @@ w2 :> 0), liveTrieVer = 1   \* VIOLATION: liveTrieVer (1) # epoch (2)
```

## 根因与处置结论

`RuntimeConfigService.Mutate` 的 `logApplier` 在 `writeMu` 保护期内同步执行（`backend/internal/platform/config/runtime.go:546-548`），而 `site/app.Service` 的 `contentFilterChanged` 钩子位于 `Mutate` 返回之后（`writeMu` 已释放）。两名管理员并发保存词表 `A`（先提交）与 `B`（后提交）时，操作系统调度可能让 `B` 的 `Engine.Rebuild` 先完成、`A` 的 `Engine.Rebuild` 后覆写 `atomic.Value`，导致线上过滤引擎长期停留在旧词表 `A`，直到下一次保存或进程重启。

- **当前范围**：`backend/internal/site/app/` 属后续修复范围；已在 `invariants.yaml` 登记为 `已证伪`。
- **建议修复**：将 `contentFilterChanged` 纳入 `RuntimeConfigService` 写锁内提交后钩子（与 `SetLogApplier` 同形），或在回调中持有单调版本号/直接重读 `s.snapshot().ContentFilter` 并在互斥锁内 `Rebuild`。
