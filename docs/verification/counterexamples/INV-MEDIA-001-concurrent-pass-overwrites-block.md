# INV-MEDIA-001 修复前最小反例：无条件 `UpdateStatus` 导致并发 `pass` 覆盖终局 `block`

- **不变量 ID**：`INV-MEDIA-001`（联动 `INV-MEDIA-002`，`media` 模块，关联 ADR-0034 决策 2 / 4 / #564）
- **当前状态**：`已证明`（已在本票当期以零 DDL `CompareAndUpdateStatus` CAS + 重读循环修复并经 TLC 复验 0 违例）
- **规约文件**：`docs/verification/tla/media_audit_imageref.tla#BlockIsTerminalAndSingleViolation`
- **对应 Go 代码与回归测试**：
  - `backend/internal/media/domain/image.go`（`Repository.CompareAndUpdateStatus`）
  - `backend/internal/media/adapter/mysql/image.go`（`WHERE id = ? AND status = ?`）
  - `backend/internal/media/app/service.go`（`applyTransition` 有界 CAS 重读循环）
  - `backend/internal/media/app/audit.go`（`ApproveAudit` / `RejectAudit` 并发失配语义）
  - `backend/internal/media/app/audit_concurrency_test.go`（`TestAuditCAS_*`）
  - `backend/internal/media/adapter/mysql/audit_cas_test.go`（`TestRepoCompareAndUpdateStatus_EnforcesExpectedState`）

## 复现配置

`UseStatusCAS = FALSE`、`UseStrictestEarlyCache = TRUE`、`UseDekkerRecheck = TRUE`，检验 `BlockIsTerminalAndSingleViolation`（或 `ThreeChannelsStrictestWins`）。

## TLC 原始最小反例（深度 6，709 generated / 425 distinct，exit=12）

```text
Error: Invariant BlockIsTerminalAndSingleViolation is violated.
State 1: <Initial predicate>
/\ imgExists = FALSE /\ imgStatus = "unknown" /\ everBlocked = FALSE /\ violationCount = 0
State 2: <PersistCreate line 280 of module media_audit_imageref>
/\ imgExists = TRUE /\ imgStatus = "pending" /\ persistPc = "created"
State 3: <CbLookup line 367 of module media_audit_imageref>
/\ cbPc = <<"read_db", "idle">> /\ cbVerdict = <<"block", "none">> /\ imgStatus = "pending"
State 4: <CbLookup line 367 of module media_audit_imageref>
/\ cbPc = <<"read_db", "read_db">> /\ cbVerdict = <<"block", "pass">> /\ imgStatus = "pending"
State 5: <CbApply line 437 of module media_audit_imageref>
/\ cbPc = <<"done", "read_db">> /\ imgStatus = "block" /\ everBlocked = TRUE /\ violationCount = 1
State 6: <CbApply line 437 of module media_audit_imageref>
/\ cbPc = <<"done", "done">> /\ imgStatus = "pass" /\ everBlocked = TRUE /\ autoDowngraded = TRUE
```

注：同一并发窗口还会触发 `CensorNow("pass")` 覆盖 `HandleAuditCallback("block")`、`ApproveAudit` 覆盖 `HandleAuditCallback("block")`，以及双通道并发 `block` 重复上报 `+20` 违规计分（`violationCount = 2`）。

## 当期零 DDL 修复

`domain.Repository` 新增 `CompareAndUpdateStatus(ctx, id, from, to) (bool, error)`（MySQL 侧 `UPDATE image_models SET status = ? WHERE id = ? AND status = ?`）；`applyTransition` 采用最多 4 轮的 CAS + `FindByID` 重读循环，确保仅在原子更新成功时更新内存状态并触发计分/删对象/启禁用副作用，且失配时刷新 `image.Status` 防止 `persist()` 对外快照泄露已封禁图片 URL。
