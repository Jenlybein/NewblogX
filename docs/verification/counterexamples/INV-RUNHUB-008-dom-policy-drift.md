# INV-RUNHUB-008 最小反例：PR #557 PageAgent 能力矩阵与 ADR-0038 修订版严格策略漂移

- **不变量 ID**：`INV-RUNHUB-008`（`ai/agent` 模块，关联 ADR-0038 2026-12-01 修订版与 PR #557 `864c327e`）
- **状态**：`已证伪`（规约与已交付测试契约漂移，**不可静默改代码破坏 PR #557 显式契约**，需人工拍板收口）
- **规约文件**：`docs/verification/tla/agent_runhub.tla#DOMClickMatchesADR0038StrictPolicy`
- **对应 Go 代码与测试**：
  - `backend/internal/ai/agent/dom_policy.go:552-619`（`EvaluateDOMClickPolicyWithActions` 仅判断 `mode == DOMAgentModeNone`，未区分 `DOMAgentModeReadOnly` 与 `DOMAgentModeFull`，且对 `conf.DOMActionLikeFavorite` 返回 `DOMDecisionAuto` 即 `confirm = false`）
  - `backend/internal/ai/agent/dom_tools.go:311`（工具描述仍写着「写操作与高危按钮对普通用户强制拒绝，对站长强制弹出确认卡片等待确认」）
  - `backend/internal/ai/agent/dom_agent_test.go:161-197,292-300`（PR #557 显式断言 `readonly` 与 `full` 均放行可配置能力且 `like_favorite` 返回 `DOMDecisionAuto`）
  - 关联提交：`864c327e feat(ai): 后台可配置 PageAgent 页面操作能力矩阵与面板防遮挡 (#557)`（同步涉及 `frontend/app/utils/jellyDomGuard.ts` 与 `frontend_admin/app/components/settings/SettingsAiAgent.vue`）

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
    DOMClickMatchesADR0038StrictPolicy
```

## TLC 原始输出（静态常值即刻证伪，exit=151）

```text
Starting... (2026-12-07 16:25:27)
Error: The invariant of DOMClickMatchesADR0038StrictPolicy is equal to FALSE
Finished in 00s at (2026-12-07 16:25:27)
```

反例输入点：
- `EvalDOMClick("readonly", {"like_favorite"}, "like_favorite") = "auto"`（ADR-0038 2026-12-01 修订版要求 `"deny"`）
- `EvalDOMClick("full", {"like_favorite"}, "like_favorite") = "auto"`（ADR-0038 2026-12-01 修订版及 §4 第 3 档写操作要求 `"confirm"`）

## 风险说明与处置结论

- **注意区分两套通道**：语义白名单 **Client Actions**（`client_actions.go` + `useJellyActions.ts` 的 `like_article` / `bookmark_article` / `follow_author` / `create_draft_with_outline`）仍在前后端双端严格强制 `confirm: true`，已由 `INV-RUNHUB-005` 证明。
- **绕过面 / 漂移面**：开启 `dom_mode` 且保持默认 `dom_allowed_actions`（含 `like_favorite`）时，文章正文提示词注入可能经 `dom_click` 自动触发点赞/收藏（`confirm: false`），且 `DOMAgentModeReadOnly` 普通登录用户与站长共享同一写能力矩阵。
- **为何本票未直接改 `dom_policy.go`**：`dom_agent_test.go`、`jellyDomGuard.ts` 与管理后台 `SettingsAiAgent.vue` 均由 PR #557 显式锁定该行为；擅自改写会破坏既有功能契约。
- **待人工拍板二选一**：
  1. **收紧安全口径**：在后端 `dom_policy.go`、前端 `jellyDomGuard.ts` 与后台 `SettingsAiAgent.vue` 同步恢复 `like_favorite -> DOMDecisionConfirm` 及 `DOMAgentModeReadOnly` 只读隔离；或
  2. **追认 PR #557 修订 ADR-0038**：更新 `docs/adr/0038-*.md`、`dom_tools.go:311` 描述，并将 `DOMAgentModeReadOnly` 重命名为准确语义。
