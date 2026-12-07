# INV-QUOTA-004 修复前最小反例：`SceneArticleCompanion` 落入独立计数桶造成 2 倍日额度泄露

- **不变量 ID**：`INV-QUOTA-004`（`ai`，关联 ADR-0028 决策 1 / #537 / #563）
- **状态**：**已在 T3（#563）当期修复**（台账状态 `已证明`，`counterexample_ref: null`；本文归档修复前捕获的真实 TLC 最小反例）
- **规约文件**：`docs/verification/tla/ai_daily_quota.tla#SharedAgentCompanionBucket`
- **对应 Go 代码**：
  - `backend/internal/ai/quota.go`（`SceneDailyLimit` 将 `SceneArticleCompanion` 映射到 `cfg.DailyLimits.AgentChat`，修复前 `reserveQuota` 把原始 `scene` 传给 `quotaGate.Reserve`；修复后经 `quotaBucketScene` 归一为 `SceneAgentChat`）
  - 回归测试：`backend/internal/ai/quota_test.go`（`TestArticleCompanionSharesAgentChatQuotaBucket`）

## 复现修复前反例命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/v1.7.4/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg ai_daily_quota.tla
```

```tla
SPECIFICATION Spec
CONSTANTS
    Workers = {w1, w2}
    DailyLimit = 1
    MaxDay = 1
    FixCompanionBucket = FALSE
SYMMETRY WorkerSym
INVARIANTS
    SharedAgentCompanionBucket
```

## TLC 原始最小反例 Trace（深度 2，11 generated / 7 distinct，exit=12）

```text
Error: Invariant SharedAgentCompanionBucket is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ day = 0
/\ bucketUsed[<<"agent_chat", 0>>] = 0
/\ bucketUsed[<<"article_companion", 0>>] = 0
/\ wPc = (w1 :> "idle" @@ w2 :> "idle")
/\ redisReserveCalls = 0

State 2: <StartBillable line 191, col 5 to line 220, col 98 of module ai_daily_quota>
/\ day = 0
/\ bucketUsed[<<"agent_chat", 0>>] = 0
/\ bucketUsed[<<"article_companion", 0>>] = 1
/\ bucketExists[<<"article_companion", 0>>] = TRUE
/\ wKind[w1] = "companion_direct"
/\ wLogScene[w1] = "article_companion"
/\ wLease[w1] = [ held |-> TRUE, bucket |-> "article_companion", day |-> 0, released |-> FALSE ]
/\ wChargeCount[w1] = 1
/\ redisReserveCalls = 1
```

随后 `w2` 在同一自然日 `day = 0` 执行 `StartAgentRun(w2)` 命中 `<<"agent_chat", 0>>`（仍为 `0 < 1`），两者均成功完成，`agentCompanionOk[0] = 2 > DailyLimit (1)`。

## 根因与修复验证

- **根因**：ADR-0028 决策 1 约定 `agent_chat` 日额度同时覆盖 `SceneAgentChat` 与 `SceneArticleCompanion`。`RunManager.CreateRun`（`manager.go:365`）手工硬编码传 `ai.SceneAgentChat` 掩盖了该缺口，但任何直接走 `ai.BuyActionQuota(..., SceneArticleCompanion, ...)` 或 `BillingNormal` 出站 `chargeCall` 的路径都会写入独立键 `ai:daily:article_companion:<yyyymmdd>:<userID>`，使单用户获得 `2 × DailyLimits.AgentChat` 次额度。
- **修复**：在 `backend/internal/ai/quota.go` 增加 `quotaBucketScene(scene)`，将 `SceneArticleCompanion` 归一到 `SceneAgentChat` 计数桶；`reportCall` 调用日志继续保留原始 `CallMeta.Scene`（`article_companion`），零 DDL、零契约变更。
- **修复后验证**：`ai_daily_quota.cfg`（`FixCompanionBucket = TRUE`）TLC 0 违例通过；`TestArticleCompanionSharesAgentChatQuotaBucket` 由红转绿。
