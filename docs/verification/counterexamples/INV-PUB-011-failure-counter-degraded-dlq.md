# INV-PUB-011 最小活性反例：Redis 故障时质量失败计数吞错返回 `(0, nil)`，文章进 DLQ 永久滞留 `pending_review`

- **不变量 ID**：`INV-PUB-011`（`app/publish_judge` + `article/app`，关联 ADR-0030 / #563）
- **状态**：`已证伪`（跨模块边界：`backend/app/publish_judge.go` 不在 T3 允许修改列表）
- **规约文件**：`docs/verification/tla/publish_compliance.tla#PendingReviewTerminalWhenFailureCounterDegraded`
- **对应 Go 代码**：
  - `backend/app/publish_judge.go:153-165`（`redisQualityFailureCounter.Increment` 在 `c.redis == nil` 或 `pipe.Exec` 报错时吞掉错误并返回 `(0, nil)`）
  - `backend/internal/article/app/publish_judge.go:247-260`（`settleQualityUnavailable` 忽略 `Increment` 错误，判断 `failures < 3` 后返回 `cause` 触发 outbox 重试）

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/v1.7.4/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg publish_compliance.tla
```

```tla
SPECIFICATION Spec
CONSTANTS
    AllowSnapshotSkew = FALSE
    FailureCounterDown = TRUE
    FixSystemRejectGuard = TRUE
    FixStaleVerdictGuard = TRUE
PROPERTIES
    PendingReviewTerminalWhenFailureCounterDegraded
```

## TLC 原始最小活性反例 Trace（4469 generated / 1869 distinct，exit=13，Lasso 滞留）

```text
Error: Temporal properties were violated.
Error: The following behavior constitutes a counter-example:

State 1: <Initial predicate>
/\ day = 0 /\ rev = 0 /\ status = "none" /\ vis = "visible" /\ scoreFailCount = 0 /\ outbox = "none"

State 2: <CreateSubmit line 261, col 5 to line 290, col 70 of module publish_compliance>
/\ day = 0 /\ rev = 1 /\ lastDisp = "draft" /\ status = "draft" /\ outbox = "done"

State 3: <AuthorEditResubmit line 314, col 5 to line 344, col 54 of module publish_compliance>
/\ day = 0 /\ rev = 2 /\ lastDisp = "release" /\ status = "published" /\ vis = "pending_review"
/\ outbox = "ready" /\ outboxAttempts = 0 /\ scoreFailCount = 0

State 4: <JudgeScoreUnavailable line 438, col 5 to line 469, col 53 of module publish_compliance>
/\ day = 0 /\ rev = 2 /\ status = "published" /\ vis = "pending_review"
/\ outbox = "ready" /\ outboxAttempts = 1 /\ scoreFailCount = 0

State 5: <JudgeScoreUnavailable line 438, col 5 to line 469, col 53 of module publish_compliance>
/\ day = 0 /\ rev = 2 /\ status = "published" /\ vis = "pending_review"
/\ outbox = "ready" /\ outboxAttempts = 2 /\ scoreFailCount = 0

State 6: <JudgeScoreUnavailable line 438, col 5 to line 469, col 53 of module publish_compliance>
/\ day = 0 /\ rev = 2 /\ status = "published" /\ vis = "pending_review"
/\ outbox = "dlq" /\ outboxAttempts = 3 /\ scoreFailCount = 0

State 7: <AdvanceDay line 655, col 5 to line 663, col 70 of module publish_compliance>
/\ day = 1 /\ status = "published" /\ vis = "pending_review" /\ outbox = "dlq"

State 8: <AdvanceDay line 655, col 5 to line 663, col 70 of module publish_compliance>
/\ day = 2 /\ status = "published" /\ vis = "pending_review" /\ outbox = "dlq"

State 9: Stuttering
```

## 根因与处置结论

- 当 `quality_gate.enabled = true`、评分服务不可用 **且** Redis 不可用（或 `c.redis == nil`）时，`redisQualityFailureCounter.Increment` 始终返回 `(0, nil)`，永远达不到 `scoreEscalateFailures = 3`；发件箱重试耗尽进入死信（`outbox = "dlq"`），且每日 `05:10` 兜底扫描只扫 `publish_status = 2 (StatusExamining)`，不会捞 `Published + pending_review`，文章永久滞留隐形态（安全未泄露，但活性违例）。
- `INV-PUB-003` 已显式声明「`qualityFailures` Redis 健康」前提并通过 TLC 活性证明；后续建议修改 `backend/app/publish_judge.go` 返回真实错误，并在 `settleQualityUnavailable` 计数端口报错时按保守策略直接转人工或回退到 `Event.Attempts >= 3` 判定。
