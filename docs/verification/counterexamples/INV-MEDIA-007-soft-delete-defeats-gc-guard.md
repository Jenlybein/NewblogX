# INV-MEDIA-007 最小反例：`imageref` 软删硬清账本导致 `DeletedArticleRefs` 保护失效

- **不变量 ID**：`INV-MEDIA-007`（`media` / `platform/cdc/imageref` 模块，关联 ADR-0034 / #564）
- **状态**：`已证伪`（高危跨模块软删口径冲突；当前生产默认 `image_gc.enabled = false` 兜底）
- **规约文件**：`docs/verification/tla/media_audit_imageref.tla#GcProtectsSoftDeletedArticleRefs`
- **对应 Go 代码**：
  - `backend/internal/media/adapter/mysql/orphan.go:208-235`（`DeletedArticleRefs` 通过 `JOIN article_models ... AND articles.deleted_at IS NOT NULL` 读取 `image_ref_models` 保护回收站文章图片）
  - `backend/internal/media/adapter/mysql/orphan.go:156,253`（`LiveRefs` 扫描 `article_models` 带 `gorm.DeletedAt`，自动过滤软删文章）
  - `backend/internal/platform/cdc/imageref/article_refs.go:29-31`（`RebuildArticleRefsByRow` 在 `snapshot.IsDeleted()` 时立即调用 `DeleteOwnerRefs` 物理硬删 `image_ref_models` 行）
  - `backend/internal/platform/cdc/imageref/orphan_refs.go:20-21`（显式注释 `imageref` 将软删等同于已物理消失）
- **边界回归测试**：`backend/internal/media/adapter/mysql/audit_cas_test.go`（`TestOrphanStore_BoundarySoftDeleteHardDeletesLedger`）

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
    GcProtectsSoftDeletedArticleRefs
```

## TLC 原始最小反例（深度 9，9400 generated / 4395 distinct，exit=12）

```text
Error: Invariant GcProtectsSoftDeletedArticleRefs is violated.
State 1..5: PersistCreate -> PersistConsumePending -> PersistCensorStart("pass") -> PersistCensorApply -> imgStatus = "pass"
State 6: <EnterGracePassed line 547 of module media_audit_imageref>
/\ pastGrace = TRUE /\ gcEnabled = TRUE /\ imgStatus = "pass"
/\ coveredLive = FALSE /\ ledgerRef = TRUE /\ trashedArticle = TRUE
State 7: <CdcArticleSoftDeleteHardDeletesLedger line 576 of module media_audit_imageref>
/\ ledgerRef = FALSE /\ trashedArticle = TRUE   \* imageref CDC 硬删了账本行
State 8: <GcRescan line 592 of module media_audit_imageref>
/\ gcPc = "rescanned" /\ gcRescanLive = FALSE /\ gcRescanProtected = FALSE
State 9: <GcRemove line 628 of module media_audit_imageref>
/\ gcPc = "purged" /\ imgExists = FALSE /\ imgStatus = "deleted" /\ trashedArticle = TRUE
```

## 根因与处置结论

`media`（`OrphanPurger` / `DeletedArticleRefs`）假设回收站软删文章在 `image_ref_models` 中保留引用行，从而阻止误删可恢复文章的配图；而 `imageref` CDC 将软删视为无引用并立即 `Unscoped().Delete`。两者口径直接冲突，导致 CDC 正常工作后 `DeletedArticleRefs` 恒为 0，同时 `LiveRefs` 也排除 `deleted_at IS NOT NULL`，双闸同时失效。

- **处置**：需立项 ADR 二选一统一口径后再开启 `image_gc.enabled = true`：
  - 方案 A：`OrphanStore.DeletedArticleRefs`（或 `LiveRefs`）直接 `Unscoped()` 重扫 `article_models WHERE deleted_at IS NOT NULL`（独立于账本，不改变 CDC 口径）；
  - 方案 B：`imageref` 仅在物理 `DELETE`（而非软删 `UPDATE deleted_at`）时清 `article` 账本行，并同步修订 `orphan_refs.go` 口径。
