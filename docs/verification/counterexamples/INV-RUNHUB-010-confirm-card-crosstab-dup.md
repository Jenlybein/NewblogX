# INV-RUNHUB-010 最小反例：跨 Tab 陈旧确认卡片缺少 `action_id` 防重检查

- **不变量 ID**：`INV-RUNHUB-010`（`frontend/composables/useJellyActions` 模块，关联 ADR-0038 约束 7）
- **状态**：`已证伪`（真实跨 Tab 幂等缺口；对 `create_draft_with_outline` 等非幂等写接口可能创建重复草稿）
- **规约文件**：`docs/verification/tla/agent_runhub.tla#WriteCardCrossTabAtMostOnce`
- **对应前端代码**：
  - `frontend/app/composables/useJellyActions.ts:425-428`（`executeConfirmationCard` 仅检查 `card.status === "confirmed"`，**未检查 `isAlreadyExecuted(card.actionId)`**）
  - 对比第 2 档自动动作 `handleUiAction`（`useJellyActions.ts:369-371`）已正确检查 `isAlreadyExecuted(parsed.actionId)`

## 复现命令

```bash
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/${TLA_VERSION}/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg agent_runhub.tla
```

其中 `cex.cfg`：

```tla
SPECIFICATION Spec
CONSTANTS
    BufCap = 1
    MaxDeltas = 1
    FixDualTerminal = TRUE
    FixCancelRace = TRUE
    FixOverflow = TRUE
    FixStreamTTL = TRUE
    FixConfirmDedup = FALSE
INVARIANTS
    WriteCardCrossTabAtMostOnce
```

## TLC 原始最小反例 Trace（深度 10，1,397 generated / 659 distinct，exit=12）

```text
Error: Invariant WriteCardCrossTabAtMostOnce is violated.
Error: The behavior up to this point is:
State 1..8: CreateRunPublishMeta -> CreateRunWireAndStart -> RunnerFinishAndFlush ->
            ExecuteReleaseCapacity -> ExecuteEmitTerminal("done") -> ExecuteUpdateMeta("done") -> ExecuteClose
/\ runPc = "closed"  /\ metaStatus = "done"  /\ writeCardCount = 0  /\ writeActRecorded = FALSE  /\ writeCardTabBDone = FALSE

State 9: <ConfirmWriteCardTabA line 670 of module agent_runhub>
/\ writeCardCount = 1  /\ writeActRecorded = TRUE  /\ writeCardTabBDone = FALSE

State 10: <ConfirmWriteCardTabB line 683 of module agent_runhub>
/\ writeCardCount = 2  /\ writeActRecorded = TRUE  /\ writeCardTabBDone = TRUE
```

Tab A 点击确认执行 `create_draft_with_outline` 成功后调用 `deps.markActionExecuted(card.actionId)` 并广播 `action_executed` 到 Tab B（Tab B 的 `executedActionIds` 已包含该 `actionId`）；若此时 Tab B 本地消息卡片仍为 `status: "pending"`（尚未同步卡片状态对象），用户在 Tab B 再次点击确认将绕过 `card.status === "confirmed"` 检查并第二次调用 `createDraft`，产生重复草稿（`like_article` / `bookmark_article` / `follow_author` 后端具幂等性，`create_draft_with_outline` 非幂等）。

## 根因与处置结论

- **最小修复方案**：在 `frontend/app/composables/useJellyActions.ts:426` 将 `if (card.status === "confirmed")` 改为 `if (card.status === "confirmed" || isAlreadyExecuted(card.actionId))`（失败分支不会调用 `markActionExecuted`，因此失败重试语义保持不变），并在 `frontend/test/composables/useJellyActions.test.ts` 补齐单测；修复后可将 `agent_runhub.cfg` 中 `FixConfirmDedup` 切为 `TRUE`。
- **说明**：`INV-RUNHUB-005` 已明确声明当前已证明范围涵盖「第 2 档自动动作在 `executedActionIds`（近 100 条）窗口内防重」及「第 3 档写动作前后端双重强制 `confirm: true`」。
