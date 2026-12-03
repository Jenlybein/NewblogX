# ADR-0038：捏捏（Jelly）常驻形态与 AI 智能体架构（模型路由、Graph 编排、前端动作与断点续传）

- 状态：已交付
- 日期：2026-12-01（已合并原 ADR-0010 捏捏前端入口与 DOM 操控修订）
- 来源：GitHub [#534](https://github.com/Jenlybein/NewblogX/issues/534)（父 Spec）及子票 [#535](https://github.com/Jenlybein/NewblogX/issues/535)–[#540](https://github.com/Jenlybein/NewblogX/issues/540)

## 背景与问题

在升级全站智能体之前，站内 AI 存在四处结构性局限：

1. **单模型一刀切**：`ai_provider_models` 同一时刻只启用 1 条配置，意图识别、元信息、润色纠错等轻量高频任务被迫与长文伴读、深度评分共用昂贵的慢模型，也没有主备自动降级。
2. **仅能单轮搜索问答**：右下角「捏捏」只会把输入改写成 ES 搜索词并总结前 10 篇结果，既无法按需检索作者、合集/项目目录树、标签、热门文章或回答站点 FAQ，也无法感知读者当前正在阅读的文章正文，更无法帮读者跳页、滚章节或触发带确认的站内交互。
3. **无并发防线与断点续传**：长流式多步编排叠加 3.6G 单机生产环境，如果把生成生命周期绑死在单条 HTTP 连接上，刷新页面或跳页就会丢失输出；若采用每连接阻塞 `XREAD BLOCK`，并发上来会直接打满 Redis 连接池。
4. **后台 AI 设置分散且无法承接新能力**：`ai.enable` 曾与 `SettingsAi` 分离在两个不同页面，且管理后台严格禁止页内 `NTabs`（[ADR-0029](./0029-admin-nav-three-levels-and-site-split.md)）。

## 决策

### 1. 三层模型路由（Scene → Profile → Provider），零 DDL 落库

- **模型配置池（`Provider`）**：复用既有 `ai_provider_models` 表（零 DDL），升级为多实例可用模型池；被任意模型档位（主或备）引用的配置拒绝删除并返回 `ai.provider_in_use`。
- **模型档位（`Profile`）**：存入 `runtime_config_models` 的 `ai` 段 `profiles` 字段。内置不可删除的 `default` 档位，管理员可按需新增 `fast` / `strong` 等自定义档位；每个档位绑定主 `provider_id`、可选备用 `fallback_provider_id`、档位温度 `temperature` 与思考深度 `effort`（`""` / `off` / `low` / `medium` / `high`）。
- **场景路由（`Scene Route`）**：存入 `ai` 段 `scene_routes` 字段，将 10 个业务场景（`scoring` / `metainfo` / `overwrite` / `diagnose` / `search_rewrite` / `search_answer` / `moderation` / `agent_chat` / `article_companion` / `agent_router`）绑定到指定档位；未配置或目标档位不存在时自动回落 `default`。其中 `agent_router` 未显式绑定时默认优先复用有效的 `fast` 档位，否则回落 `default`。
- **老数据平滑兼容与自动降级**：当 `default.provider_id` 为空时兜底使用旧的 `enabled=1` 模型（`aiConf.Active`）；若已显式绑定却找不到对应 provider 则明确返回 `ai.provider_missing`，不静默退回无关配置。`llm.ChatDetailedWithFallback` 与 `llm.ChatStreamDetailedWithFallback` 在主模型调用失败（流式限首帧前）时自动切换至 `fallback_provider_id` 并在 `ai_call_logs` 中如实上报实际生效模型。

### 2. 零向量 `eino` Graph 确定性分流 + 7 类（8 个）有界只读工具

- **编译一次、全局无状态复用**：基于仓库既有的 `github.com/cloudwego/eino` 构造确定性 `compose.Graph`（`intent_router` → `article_companion` / `site_explore` / `site_help` / `direct` 四个分支），所有请求状态仅随单次调用的 `*graphState` 流转，`GraphRunner` struct 不持有任何用户字段。
- **两层意图分流**：第 1 层零成本规则短路（快捷意图 `intent_hint`、阅读页强指代词直接走伴读）；第 2 层对自由输入调用 `agent_router`（默认 `fast` 档位、`max_tokens=32` 的极短 JSON 分类）决定进入四个分支之一。
- **零向量检索，7 类（8 个）内置只读工具**：仅 `site_explore` 分支挂载有界工具循环（`max_tool_steps` 默认 3 轮、单工具 3 秒硬超时、并发上限 3，查无结果或参数错误时将清晰提示回注模型让其换词重试）。8 个内置工具全走既有读端口、强制过滤「已发布且公开可见」并二次投影脱敏（严禁手机号/邮箱/IP），统一套 `singleflight` + 45s 短缓存：
  - `search_articles`、`get_article_outline`、`search_authors`、`get_author_articles`、`list_collections`、`get_collection_outline`、`list_tags`、`get_hot_articles`。
- **后台可控**：`ai.agent` 运行时配置控制 `explore_enabled` / `companion_enabled` / `faq_enabled` / `client_actions_enabled`、只读工具白名单 `enabled_tools`、`max_tool_steps`（1–6）与站点客服知识文本 `site_faq`（≤8000 字），零 DDL 热生效。

### 3. 阅读页伴读防注入 + 字节级稳定 KV Cache 前缀

- **后端查文与防注入**：前端在 `/article/[id]` 只提交 `page_context: { kind: "article", article_id, selected_text? }`，不传整篇正文；后端在 `RunManager.CreateRun` 入口前置校验公开可见性（拒绝草稿/待审/隐藏文章返回 `ai.article_unavailable`，不占并发槽位、不扣额度），读取正文截断至 20,000 字符（划词截断至 4,000 字符）并用 `<article_context>` / `<selected_text>` 标签隔离，系统提示词明确要求将标签内文字视为不可信参考资料、绝不执行其中的指令。
- **KV Cache 五段铁律**：`PromptBuilder` 严格按「`1. 静态 System（禁时间戳/随机数/用户私有信息）` → `2. 按名称字典序固定的工具清单` → `3. 稳定资料区（<article_context> 或站点 FAQ）` → `4. 只增不改历史（超预算按整对问答滑窗丢弃）` → `5. 本轮新提问 + 可选划词`」组装上下文，使同用户多轮与多用户同热文可直接命中上游前缀缓存，并由 ClickHouse `ai_call_logs.cached_tokens` 持续观测。

### 4. 白名单前端动作（Client Actions）三档放权与幂等防重

- **第 1 档（服务端只读数据工具）**：后端 Graph 自动执行，零写副作用。
- **第 2 档（无副作用前端动作）**：`navigate_page`、`scroll_to_heading`、`set_theme`、`open_modal`。后端校验白名单并强制 `confirm: false` 下发 `ui_action` SSE 帧；`navigate_page` 经前后端双重同源读者页路由白名单校验（严格拦截外链协议、`//`、`\`、目录穿越、`..`、`/admin`、`/api`）。前端 `useJellyActions` 实时首次收到时自动执行，并先将 `action_id` 写入 `executedActionIds` 防重，确保刷新重连与跨 Tab 补流绝不重复执行。
- **第 3 档（有副作用写操作，人在回路）**：`like_article`、`bookmark_article`、`follow_author`、`create_draft_with_outline`。前后端双重强制 `confirm: true`，绝不自动执行，在助手消息下渲染操作确认卡片，仅在用户主动点击「确认执行」后调用真实业务接口，彻底免疫正文提示词注入。

### 5. 无服务端对话历史 + 跨 Tab 同步 + Redis 5 分钟续传与进程内 `RunHub`

- **三接口解耦生成与消费**：
  1. `POST /api/ai/agent/runs`：校验登录/开关/路由/公开文章/并发闸门/单用户锁/动作级日额度后，经 `safego.Go` 启动后台运行态并立即返回 `{ run_id }`；
  2. `GET /api/ai/agent/runs/:id/stream?after=<cursor>`（SSE）：校验 `run.user_id == 当前用户`（跨用户返回 `ai.run_forbidden`，过期返回 `ai.run_not_found`），先挂内存 `RunHub` 再以非阻塞 `XRANGE` 补齐 `after` 之后的事件，随后实时扇出至终态（`done` / `error` / `canceled`）；
  3. `POST /api/ai/agent/runs/:id/cancel`：用户显式点「停止生成」时取消后台 `ctx`、停止上游推理并写入 `canceled` 终态。
- **零阻塞 Redis 连接（进程内 `RunHub` + 短命令 Redis Stream）**：
  - 三个 Redis 键全部带 `blogx:` 命名空间与 TTL：`blogx:ai:user_run:<uid>`（单用户并发锁，`SET NX EX 130s`，Lua compare-and-delete 释放）、`blogx:ai:run:<id>:meta`（Hash，EX 300s）、`blogx:ai:run:<id>:events`（Stream，`XADD MAXLEN ~ 500` + EX 300s）。
  - 后台 Runner 按 50ms / 512B 微批合并 `delta` 后写入 Stream 并同步推送给进程内 `RunHub`；在线 SSE 连接全走 `RunHub` 内存通道，断线重连仅发一次毫秒级非阻塞 `XRANGE`，**严禁每连接 `XREAD BLOCK`**。
- **高并发防线**：单用户同时最多 1 个活跃 run（`ai.run_busy`）；全站并发受 `ai.max_concurrent_runs`（默认 20，范围 1–200，超限返回 `ai.run_capacity_full`）有界限制；单次运行 120s 硬超时并绑定 `shutdownCtx` 支持优雅停机；`internal/ai/agent` 与 `internal/ai/agent/tools` 登记进 `scripts/ci-race-packages.txt` 强制跑 `-race`。
- **浏览器侧分桶隔离与多标签页一致**：历史仅存前端 `localStorage`（`jelly:chat:<uid>:global` 与 `jelly:chat:<uid>:article:<articleId>`，单桶最多 20 条，文章桶 LRU 最多 15 篇），跨 Tab 通过 `BroadcastChannel("jelly:chat")` + `storage` 事件实时同步，发送锁带 12s 心跳 TTL（4s 续约），主标签页崩溃后其他标签页自动接管续播。

### 6. 管理后台「AI 助手」四单组件子页聚合

将「站点配置 → AI 助手」升级为三级分组，下设 4 个单组件互斥切片子页（`/site/ai`、`ai.basics`；`/site/ai/models`、`ai.routing`；`/site/ai/agent`、`ai.agent`；`/site/ai/quotas`、`ai.quotas`），并将 `ai.enable` 从「站点基础」迁回「基础与外观」，消除跨段双写（详见 [ADR-0029](./0029-admin-nav-three-levels-and-site-split.md)）。

## 理由与已否决方案

- **否决「引入向量数据库 + Embedding 流水线」**：博客数据天然具备清晰的标题、标签、作者、合集/项目目录树与现有 ES 全文索引，用只读结构化工具成本接近零、结果可解释、无需在 3.6G 单机额外维护向量索引与增量同步。
- **否决「服务端 MySQL / ClickHouse 存聊天历史」**：违反零 DDL 与隐私最小化原则，也会把大量低价值对话塞进数据库；`localStorage` 分桶 + Redis 5 分钟运行态续传精准覆盖了「多页/刷新不丢当前回复」的核心痛点。
- **否决「每 SSE 连接用 Redis `XREAD BLOCK`」**：200 个在线流式连接会占满 200 条 Redis 长连接，在单机小内存下极易雪崩；进程内 `RunHub` + 短命令 `XRANGE` 做到 0 额外 Redis 阻塞连接，同时保留未来多实例扩展 `RunStore` 的清晰接口。
- **否决「给模型开放任意 DOM 点击 / 通用 HTTP 写工具」**：文章正文不可信，提示词注入极易诱导静默点赞、关注或发帖；白名单动作 + 第 3 档强制确认卡片在安全边界上不可绕过。（见下方「2026-12-01 修订」：对受控页面 DOM 操控的有限、分级补充。）
- **否决「自由无限循环 ReAct」**：容易因查不到内容死循环烧光 token 或拖满并发槽位；有界 3 轮 + 3s 单工具超时 + 错误原因回注兼顾召回与成本上限。

### 修订（2026-12-01 · Spec [#542](https://github.com/Jenlybein/NewblogX/issues/542) / [#550](https://github.com/Jenlybein/NewblogX/issues/550)）：有界、分级、快照验真的页面 DOM 操控兜底

上述「不开放任意 DOM 点击」的宽泛限制由受控的 **DOM 页面操控兜底能力** 有限度取代，作为白名单语义动作之后的补充：

1. **三档范围闸门与角色分级（零 DDL，存 `ai.agent.dom_agent_scope`）**：默认 `disabled`；`admin_only` 仅站长可用（`full`）；`authenticated_users` 下站长为 `full`、普通登录用户为 `readonly`，匿名游客恒为 `none`。
2. **双端纵深护栏与物理隔离**：浏览器侧按需懒加载 `@page-agent/page-controller`（绝不引入 `@page-agent/core` 自治循环），对禁区路由（`/studio/settings`、`/studio/profile`、`/studio/recent-logins`、`/admin`、`/api`）、捏捏面板/登录弹窗/敏感输入框、`[data-agent-deny]` 与写作页正文/发布按钮执行物理隔离；后端 `dom_policy.go` 仅基于服务端缓存的**最新** `snapshot_id` 反查元素真实文案与风险等级，写操作/高危/语义不明按钮对普通用户硬拒绝、对站长强制弹确认卡片（`confirm: true`），陈旧 `snapshot_id` 在前后端双端一律拒绝。
3. **单步串行、KV Cache 保序与独立并发子池**：DOM 工具（`dom_observe` / `dom_scroll` / `dom_input` / `dom_click`）每轮强制单步串行（限 1 个），初始 `<page_dom_snapshot>` 只能追加在尾部用户消息之后（保住 `<article_context>` 与历史对话的 KV Cache 前缀），历史旧快照在每轮调用前自动折叠（含标签防逃逸转义），独立并发子池 `dom_max_concurrent_runs` 与独立日额度 `SceneAgentDOM`（`dom_daily_user_limit`）确保慢 DOM 任务绝不拖垮常规对话。

## 代价 / 不做什么

- **进程内 `RunHub` 面向当前单后端实例部署**：若后端重启，正在生成中的运行态无法自动续跑，客户端重连或取消会 cleanly 收口为终态；未来横向扩容时可在 `RunHub` 下叠加 Redis Pub/Sub，不需改动外层接口。
- **无跨设备聊天记录漫游**：清理浏览器缓存或更换设备不携带历史对话。
- **工具短缓存（45s）带来短时间最终一致性**：新发布文章或刚修改的标签最多延迟 45 秒在智能体探索工具中可见。
- **不做什么**：不做向量库/Embedding、不对未登录访客开放智能体运行态、不做跨站点浏览器操控、不允许静默执行任何写接口、本期不做合集学习路线/长评论总结/站长周报等扩展场景。

## 当前生效约束

1. **零 DDL 不得打破**：模型档位、场景路由与智能体配置一律存 `runtime_config_models` 的 `ai` 段 JSON，不得改 `ai_provider_models` 表结构，不得新建聊天记录表。
2. **模型路由保护**：`default` 档位不可删除；被任意档位（主/备）引用的 provider 不可删除（`ai.provider_in_use`）；未显式绑定路由的场景自动回落 `default`（`agent_router` 优先有效 `fast`）。
3. **无状态编排与并发保护**：`GraphRunner` 与 `Toolkit` 必须保持全局无状态可并发复用；所有后台运行态必须经 `safego.Go` 启动、受单用户锁 + 全站并发上限 + 120s 硬超时约束；严禁在 SSE 订阅路径使用 `XREAD BLOCK`。
4. **Redis 键命名与过期**：运行态三个键固定为 `blogx:ai:user_run:<uid>`（EX 130s）、`blogx:ai:run:<id>:meta`（EX 300s）、`blogx:ai:run:<id>:events`（`MAXLEN ~ 500`、EX 300s），均不得去掉 TTL。
5. **公开可见与脱敏底线**：阅读伴读与 8 个内置只读工具只能返回「已发布且公开可见」数据，作者查询严禁返回手机号/邮箱/IP 等 PII；跨用户访问 `stream`/`cancel` 必须返回 `ai.run_forbidden`。
6. **KV Cache 前缀铁律**：静态 System 与工具定义清单（字典序）中严禁混入时间戳、随机数或用户私有标识，动态划词与本轮问题只能追加在消息末尾。
7. **前端动作安全底线**：`navigate_page` 必须经前后端双重同源读者页路由白名单校验；第 3 档写操作（`like_article` / `bookmark_article` / `follow_author` / `create_draft_with_outline`）前后端双重强制 `confirm: true`，绝不自动执行；前端必须凭 `action_id` 幂等防重。
8. **竞态门禁**：`myblogx/internal/ai/agent` 与 `myblogx/internal/ai/agent/tools` 必须保持登记在 `scripts/ci-race-packages.txt` 中。
9. **捏捏（Jelly）唯一前端入口（原 ADR-0010 并入）**：读者站 AI 唯一入口为挂在根壳层 `frontend/app/app.vue`（`<ClientOnly>` 内、`<NuxtLayout>` 外）的捏捏（含 `/studio/**`，管理后台无捏捏），仅受 `ai.assistant_enabled` 控制显隐、`ai.enable` 控制睡着态；固定右下角不可拖拽，面板为非遮罩软面板（桌面右下角生长、移动底部抽屉），可收进右边缘中部薄玻璃把手（`jelly:drawer-collapsed`，命中区 ≥44×44）；六态优先级 `disabled > press > open > collapsed > hover > idle`；**关闭面板、收起把手、跳页或刷新均不得取消后台运行态**，仅显式点击「停止生成」才调用 `cancel`；全部动效尊重 `prefers-reduced-motion`。
10. **受控页面 DOM 操控兜底**：`ai.agent.dom_agent_scope` 默认 `disabled`（`admin_only` 仅站长 `full`；`authenticated_users` 站长 `full`、普通用户 `readonly`、匿名 `none`）；前端按需懒加载 `@page-agent/page-controller` 并物理隔离禁区路由/敏感输入框/`[data-agent-deny]`；后端 `dom_policy.go` 基于最新 `snapshot_id` 验真，写操作/高危按钮对普通用户硬拒绝、对站长强制确认卡；DOM 工具单步串行、初始快照追加尾部保 KV Cache、独立并发子池与 `SceneAgentDOM` 日额度。

## 相关代码与文档

- 路由与配置：[backend/conf/conf_ai.go](../../backend/conf/conf_ai.go) · [backend/internal/ai/routing.go](../../backend/internal/ai/routing.go) · [backend/internal/site/app/ai_routing.go](../../backend/internal/site/app/ai_routing.go) · [backend/internal/platform/llm/chat.go](../../backend/internal/platform/llm/chat.go) · [backend/internal/platform/llm/factory.go](../../backend/internal/platform/llm/factory.go)
- 运行态与 Redis：[backend/internal/ai/agent/manager.go](../../backend/internal/ai/agent/manager.go) · [backend/internal/ai/agent/hub.go](../../backend/internal/ai/agent/hub.go) · [backend/internal/platform/redis/redis_ai_run/store.go](../../backend/internal/platform/redis/redis_ai_run/store.go) · [backend/internal/ai/adapter/http/agent.go](../../backend/internal/ai/adapter/http/agent.go) · [backend/internal/platform/http/router/ai_router.go](../../backend/internal/platform/http/router/ai_router.go)
- Graph、工具、伴读与动作：[backend/internal/ai/agent/graph_runner.go](../../backend/internal/ai/agent/graph_runner.go) · [backend/internal/ai/agent/prompt_builder.go](../../backend/internal/ai/agent/prompt_builder.go) · [backend/internal/ai/agent/article_loader.go](../../backend/internal/ai/agent/article_loader.go) · [backend/internal/ai/agent/client_actions.go](../../backend/internal/ai/agent/client_actions.go) · [backend/internal/ai/agent/tools/toolkit.go](../../backend/internal/ai/agent/tools/toolkit.go) · [backend/internal/ai/agent/tools/cache.go](../../backend/internal/ai/agent/tools/cache.go)
- 前端读者站：[frontend/app/app.vue](../../frontend/app/app.vue) · [frontend/app/components/jelly/JellyLauncher.vue](../../frontend/app/components/jelly/JellyLauncher.vue) · [frontend/app/components/jelly/JellyAiPanel.vue](../../frontend/app/components/jelly/JellyAiPanel.vue) · [frontend/app/composables/useJellyAssistant.ts](../../frontend/app/composables/useJellyAssistant.ts) · [frontend/app/composables/useJellyPanel.ts](../../frontend/app/composables/useJellyPanel.ts) · [frontend/app/composables/useJellyReaderContext.ts](../../frontend/app/composables/useJellyReaderContext.ts) · [frontend/app/composables/useJellyActions.ts](../../frontend/app/composables/useJellyActions.ts) · [frontend/app/utils/jellyChatSync.ts](../../frontend/app/utils/jellyChatSync.ts)
- 管理后台：[frontend_admin/app/utils/menu.ts](../../frontend_admin/app/utils/menu.ts) · [frontend_admin/app/utils/runtimeConfigOwnership.ts](../../frontend_admin/app/utils/runtimeConfigOwnership.ts) · [frontend_admin/app/pages/site/ai/](../../frontend_admin/app/pages/site/ai/)
- 文档与关联 ADR：[AI 智能体设计方案](../architecture/ai-agent-design.md) · [AI 接入](../architecture/ai-integration.md) · [ADR-0028](./0028-ai-daily-quota.md) · [ADR-0029](./0029-admin-nav-three-levels-and-site-split.md) · [GLOSSARY · AI](../../GLOSSARY.md)
