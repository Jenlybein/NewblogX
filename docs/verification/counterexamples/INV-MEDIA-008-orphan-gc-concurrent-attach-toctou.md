# INV-MEDIA-008 最小反例：孤儿图 GC 批量重扫与 `Remove` 间并发重新绑定（TOCTOU）

- **不变量 ID**：`INV-MEDIA-008`（`media` 模块，关联 ADR-0034 / #564）
- **状态**：`已证伪`（中危并发窗口边界；当前生产默认 `image_gc.enabled = false` 兜底）
- **规约文件**：`docs/verification/tla/media_audit_imageref.tla#GcSafeUnderConcurrentAttachToctou`
- **对应 Go 代码**：
  - `backend/internal/media/app/orphan_purge.go:95-135`（批量调用 `LedgerSnapshot` / `LiveRefs` / `DeletedArticleRefs` 后逐条调用 `p.remover.Remove`，中间无行锁、无状态二次校验）
  - `backend/internal/media/app/service.go:605-625`（`removeImages` 先 `storage.Delete` 再 `DeleteWithRefs`，不阻止并发秒传命中或文章保存重新引用该 `pass` 图）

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
    GcSafeUnderConcurrentAttachToctou
```

## TLC 原始最小反例（深度 9，9397 generated / 4393 distinct，exit=12）

```text
Error: Invariant GcSafeUnderConcurrentAttachToctou is violated.
State 1..5: PersistCreate -> PersistConsumePending -> PersistCensorStart("pass") -> PersistCensorApply -> imgStatus = "pass"
State 6: <EnterGracePassed line 547 of module media_audit_imageref>
/\ pastGrace = TRUE /\ gcEnabled = TRUE /\ coveredLive = FALSE /\ ledgerRef = FALSE
State 7: <GcRescan line 592 of module media_audit_imageref>
/\ gcPc = "rescanned" /\ gcRescanLive = FALSE /\ gcRescanProtected = FALSE
State 8: <AttachCoveredAfterRescan line 611 of module media_audit_imageref>
/\ coveredLive = TRUE /\ gcAttachedAfterScan = TRUE   \* 并发业务写（含同哈希秒传复用）绑定该旧图
State 9: <GcRemove line 628 of module media_audit_imageref>
/\ gcPc = "purged" /\ imgExists = FALSE /\ imgStatus = "deleted" /\ coveredLive = TRUE
```

## 根因与处置结论

`OrphanPurger.Purge` 先完成整批 `LiveRefs` 分页重扫，再循环删对象与删行；在此窗口内若用户通过同哈希秒传（`CreateTask` 命中 `FindByHash` 返回该 `pass` 图）或保存草稿/文章/轮播/收藏重新引用该图片，`Remove` 仍会将存储对象与图片行物理删除。

- **处置**：已在 `INV-MEDIA-005` 显式收敛前提为「无重扫后并发绑定」；未来启用 `image_gc.enabled = true` 时，建议配合两阶段标记（先 CAS `pass -> orphaned` 阻止 `Attachable()` 新绑定与秒传复用，再过冷静期重扫真删），另立 ADR 实施。
