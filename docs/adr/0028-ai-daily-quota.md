# ADR-0028：AI 每日额度按场景、按人、按自然日计数；多步动作预扣一次、合规耗尽次日自动重审

- 状态：已交付
- 日期：2026-12-01
- 来源：[#336](https://github.com/Jenlybein/NewblogX/issues/336)（AI 每日额度）· [#534](https://github.com/Jenlybein/NewblogX/issues/534) / [#536](https://github.com/Jenlybein/NewblogX/issues/536)（全站智能体 `agent_chat` 日额度与多步运行态动作级预扣）

## 背景与问题

站内 AI 包含写作辅助、发布评分、合规判定、AI 搜索与全站智能体等多类功能，不同场景的单次模型成本差异悬殊：一次长文评分或一次多轮工具调用的智能体问答，与一次两行选区改写相差一到两个数量级。如果不分场景设限，站长既无法按成本维度管控预算，也看不到当日各场景被拦截的真实情况。

三个现实约束让「在底层出站口简单记一个站点总次数」不够用：

1. **一次用户动作会触发多次底层模型调用**：投稿评分对长文按段落分块顺序调 2..N 次模型；全站智能体一次提问内部可能先后经历意图分流（`agent_router`）、多轮只读工具推理与最终流式作答。若按每次底层调用重复计费，长文作者与多步导览用户会在远低于预期的位置撞上限。
2. **异步链路需要补齐用户归属**：合规判定与补评分由发件箱异步触发，需回查文章作者与角色，确保额度记在正确的人头上。
3. **合规判定额度耗尽需要合理落点**：若因作者当日额度耗尽就建人工审核任务，会把「明天自动能过」的噪音塞进管理员队列；若直接放行则会把限额变成绕过合规的口子。

## 决策

1. **八项场景每日额度（每人每自然日）**：具名结构 `ai.daily_limits` 包含 `scoring` / `metainfo` / `overwrite` / `diagnose` / `search_rewrite` / `search_answer` / `moderation` / `agent_chat`。`0` 合法，表示不限。默认值：评分 20、合规判定 20、诊断 20，其余五项（含 `agent_chat`）均为 50。其中 `agent_chat` 限额同时覆盖全站智能体对话（`SceneAgentChat`）与阅读页伴读（`SceneArticleCompanion`）；意图分流（`SceneAgentRouter`）运行在已预扣的智能体上下文内，不单独占第二份额度。
2. **出站唯一收费点 + 入口动作级预扣**：
   - `ai.Chat`（`ChatWithLimit`）/ `ai.ChatStream` 是默认出站收费点，归属与计费档位来自 ctx 上的 `CallMeta`；
   - 两类「一次动作触发多次模型调用」的场景在动作入口调用 `ai.BuyActionQuota` 预扣 **1 次**，并给 ctx 打上 `BillingPrecharged`，内部所有子调用看到该标记后不再重复扣费：
     - **文章评分（`scoring`）**：提交闸门评分与作者主动重评入口预扣 1 次，长文分块子调用不再重复扣；
     - **全站智能体运行态（`agent_chat` / `article_companion`）**：`RunManager.CreateRun` 在启动后台 `eino` Graph 前预扣 1 次（计入 `agent_chat` 桶），并为运行态 `runCtx` 注入 `BillingPrecharged`，使意图分流、多轮工具调用与最终流式作答全链路只消耗 1 次额度。
3. **三条跳过规则**：管理员（`CallMeta.IsAdmin`）、无用户归属（`UserID` 为零）、已预扣或只记日志（`BillingPrecharged` / `BillingUnmetered`）。管理员豁免为固定规则，不随站点开关变化。
4. **归属补齐**：发布闸门的同步评分写入作者并带上 `AuthorIsAdmin`；异步合规判定回查文章作者与角色；异步补评分只补日志归属、标 `BillingUnmetered` 不计费（避免与闸门评分竞态重复计量）。
5. **计数落在 Redis 日桶**：键 `ai:daily:<scene>:<yyyymmdd>:<userID>`，26 小时 TTL，单个 Lua 脚本原子完成「读—判—自增 + 设 TTL」；释放为独立幂等 Lua 脚本。跨零点靠自然过期，不依赖定时任务。`limit <= 0` 直接放行且不写键。
6. **失败与取消语义**：
   - 预占后因**系统性失败**（上游模型错误、超时、断流、panic、服务优雅停机）终止时，幂等归还预占，**失败不占额度**；
   - 智能体运行态被用户主动点击「停止生成」（`canceled`）时**不归还**已消耗额度（运行态已实际发起上游推理）；
   - Redis 不可用或脚本报错时**失败关闭**（拒绝请求，与投稿配额、私信限流同口径）。
7. **错误码分开**：额度用尽返回 `ai.daily_limit_exceeded`（明天恢复），额度服务故障返回 `ai.quota_unavailable`（稍后再试）；与总闸关闭、缺少模型配置各自独立。
8. **被拒调用照写 `ai_call_logs`**：出站口被额度拒绝的调用仍写一条调用日志（失败原因即错误码），便于后台观测当日被拦截分布。
9. **额度耗尽的合规判定**：不内联重试；文章从「已发布 + 待可见」改回**「审核中」且不建人工任务**；同一条发件箱事件借 `available_at` 推迟至次日零点后（带 0–10 分钟抖动）重投，并通知作者「明日自动重审」。
10. **兜底扫描**：每日扫「审核中 + 无待处理任务 + 超过 24 小时」的文章转人工，防止延迟事件丢失导致永久悬挂。
11. **保存期校验与零 DDL**：负数与 `> 9999` 保存时一律 400 拒绝（`site.ai_daily_limit_invalid`），`0` 合法；读取侧另有一道归一化防线。不新增表与列，延迟重投复用发件箱既有 `available_at` 列（通过 `RescheduleError` 在中继记账阶段完成）。

## 理由与已否决方案

- **否决「只留一个站点级总次数」**：高成本评分/智能体与低成本选区改写混用预算，运营无法精细控制成本。
- **否决「智能体每步工具调用都各扣 1 次额度」**：一次普通站内导览可能经历意图分类 + 2 次工具 + 1 次流式回答（4 次模型调用），按步扣费会让用户 12 轮对话就撞 50 次上限且心智不可预测；动作级 `BillingPrecharged` 保证「问一次只算一次」。
- **否决「新建账本表或用 ClickHouse 事后统计」**：零 DDL 下新建表与 Redis 日桶能力重合；ClickHouse 日志异步可丢，不能当准入闸门。
- **否决「合规额度耗尽直接放行或落死信/建人工任务」**：直接放行会变成绕过审核的漏洞；落死信污染死信语义；建人工任务制造大量次日可自动通过的噪音。

## 代价 / 不做什么

- **Redis 计数非绝对 durable**：清空 Redis 实例会重置当日计数，与投稿配额同一前提。
- **`scoring` 与 `agent_chat` 按动作计量，其余场景按出站调用计量**：这是刻意区分（多步编排与分块场景按动作计，单步场景由出站口兜底防漏）。
- **旧版 AI 搜索（`search/llm`）仍按两步计**：`search_rewrite` 与 `search_answer` 各扣一次；全站捏捏主入口已统一走 `agent_chat` 动作级预扣。
- **不做**：按 token / 金额计费预算、分钟级滑动窗口、按用户等级分档、向前端透出剩余次数。
- **兜底扫描只在装配了 AI 的进程角色里生效**（`api` / `all`）。

## 当前生效约束

1. `ai.daily_limits` 是八项场景上限的唯一定义处：`site_default_settings.yaml` 写字面量，`conf.DailyLimits` 承载类型，`internal/platform/config/effective.go` 负责读取归一化，`internal/site/app/ai_routing.go` 负责保存校验。
2. 任何新增会真实调用模型的路径必须经 `ai.Chat` / `ai.ChatStream` 或在动作入口调用 `ai.BuyActionQuota` 并传递 `BillingPrecharged`；新增场景必须在 `internal/ai/callmeta.go` 的 `Scene*` 常量与 `internal/ai/quota.go` 的 `SceneDailyLimit` 映射里同步登记。
3. `BillingPrecharged` / `BillingUnmetered` 只允许在动作入口或系统链路入口写入 `ctx`，出站口不得覆盖或回退为 `BillingNormal`。
4. 额度用尽错误码固定为 `ai.daily_limit_exceeded`，额度服务故障固定为 `ai.quota_unavailable`，不得混成通用 `ai.request_failed`。
5. 预占后的系统性失败必须幂等释放；用户主动取消智能体运行态不释放预占。
6. Redis 键格式 `ai:daily:<scene>:<yyyymmdd>:<userID>` 与 26 小时 TTL 不得随意改动，改 TTL 必须保证跨自然日零点。
7. 合规判定因额度被拒时**不建人工任务**，只走发件箱次日重投 + 每日兜底扫描。
8. 零 DDL 口径不变：不加表、不加列。

## 相关代码与文档

- 概念：[GLOSSARY · AI 每日额度](../../GLOSSARY.md) · [GLOSSARY · 额度延迟重审](../../GLOSSARY.md)
- 收费点与场景映射：[backend/internal/ai/quota.go](../../backend/internal/ai/quota.go) · [backend/internal/ai/llm.go](../../backend/internal/ai/llm.go) · [backend/internal/ai/callmeta.go](../../backend/internal/ai/callmeta.go)
- 智能体入口预扣：[backend/internal/ai/agent/manager.go](../../backend/internal/ai/agent/manager.go)（`CreateRun` / `executeRun`）
- Redis 计数：[backend/internal/platform/redis/redis_ai_quota/](../../backend/internal/platform/redis/redis_ai_quota/) · [backend/internal/ai/adapter/redis/](../../backend/internal/ai/adapter/redis/)
- 评分用例层预扣：[backend/internal/ai/app/quota.go](../../backend/internal/ai/app/quota.go)
- 归属、转态与延迟重投：[backend/app/outbox_wiring.go](../../backend/app/outbox_wiring.go) · [backend/app/cron_wiring.go](../../backend/app/cron_wiring.go) · [backend/internal/article/app/compliance_transition.go](../../backend/internal/article/app/compliance_transition.go) · [backend/internal/article/app/compliance_sweep.go](../../backend/internal/article/app/compliance_sweep.go) · [backend/internal/platform/cdc/outboxrelay/reschedule.go](../../backend/internal/platform/cdc/outboxrelay/reschedule.go)
- 配置与后台页面：[backend/conf/conf_ai.go](../../backend/conf/conf_ai.go) · [backend/config/site_default_settings.yaml](../../backend/config/site_default_settings.yaml) · [backend/internal/platform/config/effective.go](../../backend/internal/platform/config/effective.go) · [frontend_admin/app/components/settings/SettingsAiQuotas.vue](../../frontend_admin/app/components/settings/SettingsAiQuotas.vue)
- 文档：[AI 接入](../architecture/ai-integration.md) §五 · [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md)
