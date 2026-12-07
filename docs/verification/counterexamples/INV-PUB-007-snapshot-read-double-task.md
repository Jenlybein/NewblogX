# INV-PUB-007 最小反例：零点延迟重审与 05:10 兜底扫描并发快照读导致双重转人工

- **不变量 ID**：`INV-PUB-007`（`article/adapter/mysql` + `article/app`，关联 ADR-0028 / #563）
- **状态**：`已证伪`（受 T3 文件归属与 A1 零 DDL 边界约束，需在仓储层加 `SELECT ... FOR UPDATE` 或评估唯一约束）
- **规约文件**：`docs/verification/tla/publish_compliance.tla#NoDoubleManualTaskUnderSnapshotRead`
- **对应 Go 代码**：
  - `backend/internal/article/app/compliance_transition.go:88-96`（`backToReviewForCompliance` 在 `StatusExamining` 下读 `hasPendingReviewTask` 后 `createReviewTask`）
  - `backend/internal/article/app/compliance_sweep.go:25-47`（`EscalateForReview` 读 `ListPendingByArticle` 后 `createReviewTask`）
  - `backend/internal/article/adapter/mysql/article_repo.go:24-37`（`Find` 使用普通 `Take`，无 `FOR UPDATE`）
  - `backend/internal/article/adapter/mysql/social_repo.go:799-812`（`ListPendingByArticle` 使用普通 `Find`，无 `FOR UPDATE`）
  - `backend/internal/platform/mysql/ddl/schema.sql:153-176`（`article_review_task_models` 无 `(article_id, status='pending')` 唯一索引）

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/v1.7.4/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg publish_compliance.tla
```

```tla
SPECIFICATION Spec
CONSTANTS
    AllowSnapshotSkew = TRUE
    FailureCounterDown = FALSE
    FixSystemRejectGuard = TRUE
    FixStaleVerdictGuard = TRUE
INVARIANTS
    NoDoubleManualTaskUnderSnapshotRead
```

## TLC 原始最小反例 Trace（深度 10，2308 generated / 1182 distinct，exit=12）

```text
Error: Invariant NoDoubleManualTaskUnderSnapshotRead is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ day = 0 /\ status = "none" /\ manualTasks = 0 /\ judgePc = "idle" /\ sweepPc = "idle"

State 2: <CreateSubmit line 261, col 5 to line 290, col 70 of module publish_compliance>
/\ day = 0 /\ rev = 1 /\ status = "published" /\ vis = "pending_review" /\ outbox = "ready"

State 3: <JudgeStartQualityPass line 383, col 5 to line 406, col 58 of module publish_compliance>
/\ day = 0 /\ status = "published" /\ judgePc = "checking" /\ judgeRev = 1

State 4: <JudgeCommitDeferQuota line 602, col 5 to line 627, col 89 of module publish_compliance>
/\ day = 0 /\ status = "examining" /\ vis = "visible" /\ manualTasks = 0 /\ updatedDay = 0 /\ outbox = "scheduled" /\ schedDay = 1

State 5: <AdvanceDay line 655, col 5 to line 663, col 70 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 0 /\ updatedDay = 0 /\ outbox = "ready"

State 6: <JudgeStartQualityPass line 383, col 5 to line 406, col 58 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 0 /\ judgePc = "checking" /\ judgeRev = 1

State 7: <JudgeManualSnapshotRead line 571, col 5 to line 581, col 53 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 0 /\ judgePc = "read_examining" /\ sweepPc = "idle"

State 8: <SweepSnapshotRead line 681, col 5 to line 691, col 70 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 0 /\ judgePc = "read_examining" /\ sweepPc = "read_examining"

State 9: <JudgeManualSnapshotInsert line 584, col 5 to line 596, col 64 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 1 /\ judgePc = "idle" /\ sweepPc = "read_examining" /\ outbox = "done"

State 10: <SweepSnapshotInsert line 694, col 5 to line 704, col 52 of module publish_compliance>
/\ day = 1 /\ status = "examining" /\ manualTasks = 2 /\ judgePc = "idle" /\ sweepPc = "idle" /\ outbox = "done"
```

## 根因与处置结论

在 MySQL InnoDB 默认隔离级别 `REPEATABLE READ` 下，两条并发事务（`backToReviewForCompliance` 与 `EscalateForReview`）均使用普通一致性快照读，互不阻塞；当延迟重审与 `05:10` 兜底扫描恰好重叠（例如前一天 05:00 提交被延迟，次日重投延迟到 05:10，或连续两日延迟）时，双方都看到 `len(tasks) == 0`，各自插入一条 `status='pending'` 的审核任务（`model_suspect`/`model_failure` + `quota_deferred`），导致 `manualTasks = 2`（写偏斜 / write skew）。

- **为何不在 T3 当期改动**：修改 `ArticleRepo.FindForUpdate`（`SELECT ... FOR UPDATE`）需改动 `article/domain` 端口、`article/adapter/mysql` 与 `article/apptest`（超出 T3 划定的 `article/app` 最小修改范围），而新增部分唯一索引涉及 DDL 约束（A1）。
- **规约与后续建议**：`INV-PUB-006` 已显式声明「单篇写事务串行化」前提并通过 TLC 证明；后续建议在 `article/adapter/mysql` 补充 `FindForUpdate`（零 DDL，锁 `article_models` 单行）以在 `backToReviewForCompliance`、`EscalateForReview` 与 `publishForCompliance` 事务入口串行化。
