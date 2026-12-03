# ADR-0037：发布链路串行化、风险分流与三道闸门可配置

- 状态：已交付
- 日期：2026-12-01（已合并原 ADR-0024 第③层模型合规判定与 ADR-0025 风险分流发布口径）
- 来源：#302 / #312（合规与分流）· #497–#505（串行化与开关）· #534（`ai.enable` 归位）

## 背景与问题

文章发布涉及三道把关：关键词过滤、质量评分闸门、第③层 AI 模型合规判定。早期三者并行执行，导致明显违规稿仍白烧模型调用、驳回原因互相矛盾，且缺少评分总开关与 AI 故障落点策略。需要将整条发布链路收敛为**串行短路、零 DDL 分流、开关分层清晰**的单一流水线。

## 决策

### 1. 串行短路（关键词 → 质量 → AI 合规）

发布判定按固定顺序串行执行，任一环非放行即短路，不调用后续模型：

1. **第①环：内容过滤（落库前）**：过滤层只报事实（`BlockTierMasked` / `WatchTierMasked`），档位判定收口在 `dispositionAfterFilter`：
   - 拦截词 `block_action`：`release`（打星照发）/ `draft`（退回草稿 + 不退配额 + 通知 + 记风险）/ `reject`（落已拒绝）；
   - 观察词 `watch_action`：`release` / `draft`；
   - 评论无草稿态：`release` 打星，其余一律拒收；旧值 `mask` 读面映射为 `release`、保存升级。
2. **第②环：异步质量闸门**（详见 [ADR-0023](./0023-quality-gate.md)）：未过线退回草稿并通知，短路第③环。
3. **第③环：异步 AI 合规判定与 `article_risk_models`**（原 ADR-0024/0025 并入）：
   - 合规结论单行覆盖写入 `article_risk_models`（经 ADR 指名授权的独立表，一文一行、不存历史；AI 模块只产出结论，文章模块执行落库）。
   - 结论三档 `clean / suspect / violation`（未知收敛到 `suspect`），风险级别 `0–3` 独立；规则来自 `skills/moderation/SKILL.md`（场景名 `moderation`）；结论与依据仅管理员可见，绝不透给作者。

### 2. 风险分流与 `pending_review`（原 ADR-0025 并入）

1. **同步提交落点**：通过第①环后，同步跑 `moderation.Evaluate`（仅消费评分派生标签）：
   - 命中 `medium` 及以上 → 直接 `REJECTED` + `source=risk_check` 复盘任务（作者只见 `article.risk_rejected`）；
   - `skip_examining=true` 或无开启的异步机器判据（`PublishPolicy.NeedsAsyncJudge()==false`）→ 直接 `Published + visible`；
   - 否则落 `Published + pending_review`（复用 `visibility_status` 列，零 DDL；仅系统可写，不可被改可见性接口绕过），交发件箱异步判定。
2. **异步合规分流**：
   - `clean` → `PublishForCompliance` 转 `visible`（要求合法 `QualityClearance`）；
   - `suspect` 或 `violation` 但 `risk_level < 2` → 转 `EXAMINING` + `model_suspect` 人工任务；
   - `violation` 且 `risk_level ≥ 2` → `AutoRejectForCompliance` 转 `REJECTED` + `source=compliance` 复盘任务（作者只见枚举文案「内容不合规」，不二次扣配额；草稿与已拒绝文章不被自动拒）。

### 3. 三道开关与 `ai_failure_action`

| 配置项 | 段 | 语义 |
| --- | --- | --- |
| `score_enabled` | `site.article` | 质量评分总开关；关闭时停三条评分路径、隐藏分数、后端强写 `quality_gate.enabled=false`，评分接口报 `article.score_disabled` |
| `ai_compliance_enabled` | `site.article` | AI 合规加强开关；关闭时质量过线文章直接 `visible`（已取代并删除 `quality_auto_release`） |
| `ai_failure_action` | `site.article` | 仅支配 AI 调用失败：`manual`（默认，转人工）/ `hold`（次日重投）/ `draft`（退草稿并说明服务暂不可用）/ `release`（放行落未判定 + warn） |

边界：模型判存疑/违规不是调用失败，不受 `ai_failure_action` 支配；当日额度用尽固定 `hold`；全站 AI 总闸 `ai.enable` 归属「AI 助手 → 基础与外观」（`/site/ai`）。

### 4. 后台聚合落库

后台「站点配置 → 内容修改与发布 → 文章审核设置」拆为「审核规则」（`/site/article-review`）与「关键词命中处理」（`/site/article-review/keywords`）两子页，共用 `PUT /site/article-review`（`RuntimeConfigService.Mutate` 同事务原子落库，强类型指针补丁缺键保现值）。

## 理由与已否决方案

- **否决三闸门并行**：浪费模型费用且驳回原因冲突。
- **否决同步等模型合规判定**：延迟高且失败面压给作者；改由 `Published + pending_review` 承接异步时间差。
- **否决合规判定布尔化 / 给作者看模型依据**：丢失中间态且暴露绕过规则。
- **否决放宽自动拒到 `suspect` / 额度用尽走 `ai_failure_action=release`**：前者无申诉通道误伤过大，后者会把资源上限变成风控旁路。

## 代价 / 不做什么

- 存在「已发布待可见」窗口；不保留合规历史、不做申诉与批量撤销恢复；
- 不做按词类分别配置命中处置、不做 AI 失败按错误类型细分；
- 新增布尔/枚举开关的存量迁移放进 `-db` 幂等执行（仅改 JSON，不动表结构）。

## 当前生效约束

1. 判定链必须串行（关键词 → 质量 → AI），任一环非放行即短路；过滤层只报事实，档位判定收口在 `dispositionAfterFilter`。
2. `score_enabled=false` ⇒ 后端归一化强写 `quality_gate.enabled=false` 且评分接口返 `article.score_disabled`。
3. `article_risk_models` 仅存合规结论（一文一行、三档、未知收敛到 `suspect`、AI 模块不得直接写表），响应区分「未判定（null）」与「干净（clean）」，`reasons` 不得外泄给作者。
4. `pending_review` 只能由系统写入且必有终态出口；模型自动拒门槛固定 `violation + risk_level ≥ 2`，草稿与已拒绝不自动拒，保留 `source=risk_check` / `source=compliance` 区分系统拒与人拒。
5. `ai_failure_action` 只支配调用失败；额度用尽固定 `hold`；同步与异步共用 `PublishPolicy.NeedsAsyncJudge()`。
6. `PUT /site/article-review` 同事务原子落库；评论面只有二档（`release` 打星、其余拒收）；`ai.enable` 归属 `ai.basics`。

## 相关代码与文档

- 链路与落点：`backend/internal/article/app/{filter.go,create.go,update.go,submit_outcome.go,submit_risk.go,auto_reject.go,compliance.go,compliance_transition.go}` · `backend/app/{publish_judge.go,outbox_wiring.go}`
- 合规与配置：`backend/internal/ai/moderation/moderation.go` · `backend/internal/article/domain/risk/risk.go` · `backend/conf/site/enter.go` · `backend/conf/conf_content_filter.go` · [`skills/moderation/SKILL.md`](../../skills/moderation/SKILL.md)
- 后台与端点：`backend/internal/site/adapter/http/handler_runtime_sections.go` · `frontend_admin/app/components/settings/{SettingsArticleReview.vue,SettingsHitDisposition.vue}`
- 关联决策：[ADR-0022](./0022-submit-quota.md) · [ADR-0023](./0023-quality-gate.md) · [ADR-0029](./0029-admin-nav-three-levels-and-site-split.md) · [ADR-0032](./0032-content-filter.md) · [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md)
