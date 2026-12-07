# INV-PUB-005 修复前最小反例：跨事务陈旧合规结论 TOCTOU 放行改版正文 v2

- **不变量 ID**：`INV-PUB-005`（`article/app`，关联 ADR-0025 / ADR-0030 / ADR-0037 / #563）
- **状态**：**已在 T3（#563）当期修复**（台账状态 `已证明`，`counterexample_ref: null`；本文归档修复前捕获的真实 TLC 最小反例）
- **规约文件**：`docs/verification/tla/publish_compliance.tla#NoStaleVerdictPromotion`
- **对应 Go 代码**：
  - `backend/internal/article/app/publish_judge.go`（在 `tx1` 捕获 `judgeRevision`，在 `saveComplianceResult` / `demotePendingForQuality` / `autoRejectForCompliance` / `settleQualityUnavailable` 前核对快照）
  - `backend/internal/article/app/compliance_transition.go`（在 `publishForCompliance` / `deferForCompliance` / `backToReviewForCompliance` / `demoteForComplianceFailure` 写事务内校验 `rev.matches(a)`）
  - 回归测试：`backend/internal/article/app/publish_compliance_invariants_test.go`（`TestPublishJudge_StaleVerdictDoesNotMutateEditedRevision`）

## 复现修复前反例命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/v1.7.4/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg publish_compliance.tla
```

```tla
SPECIFICATION Spec
CONSTANTS
    AllowSnapshotSkew = FALSE
    FailureCounterDown = FALSE
    FixSystemRejectGuard = TRUE
    FixStaleVerdictGuard = FALSE
INVARIANTS
    NoStaleVerdictPromotion
```

## TLC 原始最小反例 Trace（深度 5，115 generated / 83 distinct，exit=12）

```text
Error: Invariant NoStaleVerdictPromotion is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ rev = 0
/\ status = "none"
/\ vis = "visible"
/\ judgePc = "idle"
/\ judgeRev = 0
/\ judgedCleanRev = 0

State 2: <CreateSubmit line 261, col 5 to line 290, col 70 of module publish_compliance>
/\ rev = 1
/\ status = "published"
/\ vis = "pending_review"
/\ outbox = "ready"

State 3: <JudgeStartQualityPass line 383, col 5 to line 406, col 58 of module publish_compliance>
/\ rev = 1
/\ status = "published"
/\ vis = "pending_review"
/\ judgePc = "checking"
/\ judgeRev = 1
/\ judgeClearance = "gate_passed"

State 4: <AuthorEditResubmit line 314, col 5 to line 344, col 54 of module publish_compliance>
/\ rev = 2
/\ status = "published"
/\ vis = "pending_review"
/\ judgePc = "checking"
/\ judgeRev = 1
/\ outbox = "ready"

State 5: <JudgeCommitClean line 475, col 5 to line 495, col 37 of module publish_compliance>
/\ rev = 2
/\ judgedCleanRev = 1
/\ status = "published"
/\ vis = "visible"
/\ clearance = "gate_passed"
/\ judgePc = "idle"
```

## 根因与修复验证

- **根因**：`publishJudge.run` 在 `tx1` 读出 `v1` 后，于事务外执行耗时数秒的 AI 评分/合规判定；若作者在此期间编辑并重投恶意 `v2`（仍落 `Published + pending_review` 并另发 `article.published`），修复前 `tx2` 直接按 ID 放行，使未经过审的 `v2` 被 `v1` 的 `clean` 结论直接公开为 `visible`。
- **修复**：零 DDL 引入 `judgeRevision`（比对 `title` / `abstract` / `content` / `cover` / `categoryID` / `commentsToggle` / `submittedAt`，同毫秒时钟冻结下亦可识别正文改写）。`tx2` 检测到快照失配时安静丢弃旧结论，不写 `article_risk_models`、不发陈旧通知、不重调度旧事件，交由 `v2` 自身的发件箱事件重判。
- **边界说明**：本修复消除跨事务 1–30s 的外部 AI 调用 TOCTOU 窗口；`tx2` 内部若与并发 `Update` 在 MySQL `REPEATABLE READ` 下同毫秒快照读交错，需在仓储层补 `SELECT ... FOR UPDATE`（见 `INV-PUB-007`）。
- **修复后验证**：`publish_compliance.cfg`（`FixStaleVerdictGuard = TRUE`）TLC 0 违例通过；Go 回归测试 6 个子用例全部由红转绿。
