# INV-MEDIA-006 最小反例：孤儿图 GC 未覆盖合集封面、项目封面与私信图片表

- **不变量 ID**：`INV-MEDIA-006`（`media` / `platform/cdc/imageref` 模块，关联 ADR-0034 / #564）
- **状态**：`已证伪`（高危缺口；当前生产默认 `image_gc.enabled = false` 兜底）
- **规约文件**：`docs/verification/tla/media_audit_imageref.tla#GcNeverDeletesUncoveredLiveRef`
- **对应 Go 代码**：
  - `backend/internal/platform/cdc/imageref/river.go:57`（`imageRefTables` 仅含 `article_models` / `user_models` / `banner_models` / `favorite_models` 四张表）
  - `backend/internal/media/adapter/mysql/orphan.go:155-184`（`OrphanStore.LiveRefs` 同样仅重扫上述四张表）
  - `backend/internal/kernel/enum/image_ref_enum/enter.go:10-15`（`RefType` 枚举仅登记 4 类主体）
  - `backend/internal/platform/mysql/ddl/schema.sql:238,313,566`（`chat_msg_models.content`、`collection_models.cover`、`project_models.cover` 均存放统一上传入口产出的图片 URL）
- **边界回归测试**：`backend/internal/media/adapter/mysql/audit_cas_test.go`（`TestOrphanStore_BoundaryUncoveredTablesReturnZeroLiveRefs`）

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/${TLA_VERSION}/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg media_audit_imageref.tla
```

其中 `cex.cfg`：

```tla
SPECIFICATION Spec
CONSTANTS
    UseStatusCAS = TRUE
    UseStrictestEarlyCache = TRUE
    UseDekkerRecheck = TRUE
INVARIANTS
    GcNeverDeletesUncoveredLiveRef
```

## TLC 原始最小反例（深度 8，4120 generated / 2129 distinct，exit=12）

```text
Error: Invariant GcNeverDeletesUncoveredLiveRef is violated.
State 1: <Initial predicate>                  -> imgExists = FALSE, imgStatus = "unknown"
State 2: <PersistCreate line 280>             -> imgExists = TRUE, imgStatus = "pending"
State 3: <PersistConsumePending line 294>     -> persistPc = "consumed"
State 4: <PersistCensorStart line 312>        -> censorVerdict = "pass"
State 5: <PersistCensorApply line 326>        -> imgStatus = "pass", persistPc = "ready"
State 6: <EnterGracePassed line 547 of module media_audit_imageref>
/\ pastGrace = TRUE /\ gcEnabled = TRUE /\ imgStatus = "pass"
/\ coveredLive = FALSE /\ ledgerRef = FALSE /\ uncoveredLive = TRUE
State 7: <GcRescan line 592 of module media_audit_imageref>
/\ gcPc = "rescanned" /\ gcRescanLive = FALSE /\ gcRescanProtected = FALSE
State 8: <GcRemove line 628 of module media_audit_imageref>
/\ gcPc = "purged" /\ imgExists = FALSE /\ imgStatus = "deleted" /\ uncoveredLive = TRUE
```

## 根因与处置结论

ADR-0034 将 6 个上传入口（含私信图 `chat_msg_models`、合集封面 `collection_models`）以及后续镜像合集结构的项目封面（`project_models`）统一入库 `image_models`，但 `image_ref_enum.RefType`、`imageref.imageRefTables` 与 `OrphanStore.LiveRefs` 仍停留在早期 4 张表。一旦开启 `image_gc.enabled = true`，超过 14 天冷静期的在用合集封面、项目封面与私信图片会被判定为零引用孤儿并物理删除对象与库行。

- **为什么不在本票直接改**：补齐三张表涉及跨模块扩展 `kernel/enum/image_ref_enum`、CDC binlog 监听白名单（注意 `schema.sql:565` 显式声明 `project_models` 不接 CDC）及私信 JSON/图片消息解析，须经专门 ADR 与全量账本回填票统筹。
- **当前上线闸门**：在补齐上述引用源（至少 `OrphanStore.LiveRefs` 全覆盖）之前，**严禁在生产环境将 `image_gc.enabled` 设为 `true`**。
