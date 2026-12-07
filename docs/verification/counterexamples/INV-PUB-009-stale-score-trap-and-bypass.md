# INV-PUB-009 最小反例：评分记录未校验 `content_hash` 导致误永久拒稿与质量闸门绕过

- **不变量 ID**：`INV-PUB-009`（`ai/app` + `app` 装配层 + `article/app`，关联 ADR-0023 / ADR-0025 / ADR-0030 / #563）
- **状态**：`已证伪`（跨模块边界：表 `article_ai_score_record_models` 已有 `content_hash` 与 `article_updated_at_snapshot` 列，但未透传至 `moderation.ScoreFacts` 且 `EnsureScoreIfMissing` 未比对）
- **规约文件**：`docs/verification/tla/publish_compliance.tla#ScoreFreshnessAcrossEdits`
- **对应 Go 代码**：
  - `backend/internal/platform/mysql/ddl/schema.sql:27-53`（`article_ai_score_record_models` 已包含 `content_hash varchar(64)` 与 `article_updated_at_snapshot datetime(3)`）
  - `backend/app/moderation_wiring.go:41-63`（`LatestScores` 映射 `moderation.ScoreFacts` 时丢弃了 `content_hash` / `article_updated_at_snapshot`）
  - `backend/internal/ai/app/service.go:580-589`（`EnsureScoreIfMissing` 在 `!article.Published` 或 `existing != nil` 时直接返回 `nil`）
  - `backend/internal/article/app/submit_risk.go:44-62`（`scanSubmitRisk` 直接消费 `LatestScores`）
  - 边界测试：`backend/internal/article/app/publish_compliance_invariants_test.go`（`TestScanSubmitRisk_StaleLowScoreRejectsRewrittenDraftBoundary`）

## 复现命令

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
    FixStaleVerdictGuard = TRUE
INVARIANTS
    ScoreFreshnessAcrossEdits
```

## TLC 原始最小反例 Trace（深度 4，65 generated / 48 distinct，exit=12）

```text
Error: Invariant ScoreFreshnessAcrossEdits is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ rev = 0 /\ status = "none" /\ scoreVal = "none" /\ scoreRev = 0 /\ scoreMisjudged = FALSE

State 2: <CreateSubmit line 261, col 5 to line 290, col 70 of module publish_compliance>
/\ rev = 1 /\ quality = "low" /\ status = "published" /\ vis = "pending_review" /\ outbox = "ready"

State 3: <JudgeQualityDemote line 411, col 5 to line 433, col 57 of module publish_compliance>
/\ rev = 1 /\ quality = "low" /\ scoreVal = "low" /\ scoreRev = 1 /\ status = "draft" /\ vis = "visible" /\ outbox = "done"

State 4: <AuthorEditResubmit line 314, col 5 to line 344, col 54 of module publish_compliance>
/\ rev = 2 /\ quality = "high" /\ scoreVal = "low" /\ scoreRev = 1 /\ scoreMisjudged = TRUE
/\ status = "rejected" /\ sysRejectTask = TRUE /\ everSysRejected = TRUE /\ outbox = "done"
```

## 双向影响

1. **误永久拒稿（上迹）**：新文初版得低分（如 35 < `LowScoreThreshold = 60`）被异步质量闸门退回草稿；作者认真重写为高质量 `v2` 并重投 → `Update` 调 `scanSubmitRisk` 仍读到 `v1` 的 35 分（`LevelMedium`）→ 直接落终局 `StatusRejected` + `SourceRiskCheck`。
2. **质量闸门绕过（对偶迹）**：已发布高分（90 分）文章 `v1` 被作者编辑为低质灌水 `v2` → `scanSubmitRisk` 读到旧 90 分放行 → `EnsureScoreIfMissing` 见 `existing != nil` 跳过重评 → `assessDeferredQuality` 读旧 90 分放行可见。
3. **延迟重审漏评分**：`EnsureScoreIfMissing` 在 `!article.Published`（即 `StatusExamining`）时直接返回 `nil`，若文章在 `score_enabled=false` 时进入延迟重审、次日重开评分开关，重投不会补算评分。

## 根因与处置结论

`article_ai_score_record_models` 无需 DDL 变更（已有 `content_hash` 与索引），但修复涉及跨模块修改 `backend/internal/ai/app/service.go`、`backend/app/moderation_wiring.go` 与 `backend/internal/article/domain/moderation/moderation.go`（超出 T3 划定文件归属）。建议后续独立票（零 DDL）在 `EnsureScoreIfMissing` 中按 `content_hash` 判新鲜度并放宽延迟重审态，并在 `ModerationScorePort` 透传 `content_hash` 供 `scanSubmitRisk` 忽略过期旧分。
