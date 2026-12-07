# INV-QUOTA-007 最小反例：`SceneAgentRouter` 未在 `SceneDailyLimit` 映射，直调 `BillingNormal` 绕过日额度

- **不变量 ID**：`INV-QUOTA-007`（`ai`，关联 ADR-0028 决策 1 / 约束 2 / #538 / #563）
- **状态**：`已证伪`（当前生产调用链全部运行在 `RunManager` 的 `BillingPrecharged` 上下文内安全，但若未来新增直接 `BillingNormal` 调用则会静默免计费）
- **规约文件**：`docs/verification/tla/ai_daily_quota.tla#DirectAgentRouterMetered`
- **对应 Go 代码**：
  - `backend/internal/ai/callmeta.go:78`（声明常量 `SceneAgentRouter = "agent_router"`）
  - `backend/internal/ai/quota.go:54-78`（`SceneDailyLimit` 未包含 `case SceneAgentRouter`，落入 `default: return 0`）
  - `backend/internal/ai/agent/graph_runner.go:341`（生产路径经 `WithCallMeta(ctx, {Scene: SceneAgentRouter})` 继承 `RunManager.CreateRun` 写入的 `BillingPrecharged`）
  - 边界测试：`backend/internal/ai/quota_test.go`（`TestAgentRouterDirectBillingNormalIsUnmeteredBoundary`）

## 复现命令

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
    FixCompanionBucket = TRUE
SYMMETRY WorkerSym
INVARIANTS
    DirectAgentRouterMetered
```

## TLC 原始最小反例 Trace（深度 2，12 generated / 8 distinct，exit=12）

```text
Error: Invariant DirectAgentRouterMetered is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ day = 0 /\ redisReserveCalls = 0 /\ billableAttempts = 0 /\ unmeteredRouterRan = FALSE

State 2: <StartRouterDirect line 229, col 5 to line 238, col 58 of module ai_daily_quota>
/\ day = 0 /\ redisReserveCalls = 0 /\ billableAttempts = 0
/\ wPc[w1] = "done" /\ wKind[w1] = "router_direct" /\ wLogScene[w1] = "agent_router"
/\ wChargeCount[w1] = 0 /\ wLlmRan[w1] = TRUE /\ wOutcome[w1] = "ok"
/\ unmeteredRouterRan = TRUE
```

## 根因与处置结论

- `SceneAgentRouter` 是全站智能体的轻量意图分流子场景；ADR-0028 决策 1 规定其运行在 `RunManager` 预扣的 `BillingPrecharged` 上下文内、不单独占第二份额度。但在 `SceneDailyLimit` 中缺省落入 `default: return 0`，导致它依赖调用方自觉携带 `BillingPrecharged`（若将来有人直接用 `SceneAgentRouter` + `BillingNormal` 调 `ai.Chat`，会以 `limit = 0` 静默放行而不触碰 Redis）。
- 现网唯一调用点 `graph_runner.go:341` 已继承 `BillingPrecharged`，无现网泄露；为避免擅自改变 `SceneDailyLimit("agent_router")` 契约，当期如实登记为 `已证伪` 并补边界测试 `TestAgentRouterDirectBillingNormalIsUnmeteredBoundary`。若后续决定收紧防误用，可将 `SceneAgentRouter` 同 `SceneArticleCompanion` 一并映射到 `cfg.DailyLimits.AgentChat` 与 `SceneAgentChat` 桶（`BillingPrecharged` 下依然 0 次扣费，仅兜底 `BillingNormal` 误调）。
