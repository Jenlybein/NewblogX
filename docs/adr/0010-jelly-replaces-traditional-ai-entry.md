# ADR-0010：捏捏（Jelly）常驻角色取代传统 AI 入口

- 状态：已交付
- 日期：2026-12-01
- 来源：issue #1（JellyBin 双前端视觉体系重构）、#9 / #10（角色与 AI 面板）、#423 / #425（右边缘收起把手与固定右下角收敛）、#534 / #536 / #537 / #539（全站智能体升级：全用户页可见、运行态断点续传、阅读伴读与白名单前端动作）

## 背景与问题

读者站最初的 AI 入口只是首页右栏卡片里的「进行对话」按钮，点开是居中 `980px` 的白色 `NModal`：

- **入口与内容分属两个空间**：入口只在首页；读者在文章页、合集页或创作区想提问时必须跳离当前页面，无法边读边问或跨页连续对话。
- **形态割裂且缺乏状态表达**：旧对话框样式硬编码白色补丁，缺少暗色适配、打字态与错误分类，读者也看不出全站 AI 是否开启。
- **跨页与刷新易断线**：如果面板挂在单个布局内、并在关闭面板时粗暴中断请求，用户跳页、收起面板或刷新浏览器都会直接丢失正在生成的回答。

读者需要的是一个常驻在右下角、可收进右边缘、跨所有用户页面不销毁的伴随式角色——点它就能打开非遮罩面板，随时进行全站导览、阅读页伴读与站内操作辅助。

## 决策

1. **全用户站常驻（含 `/studio/**`），后台不放捏捏**：`provideJellyAssistant()`、`provideJellyReaderContext()`、`<JellyLauncher />` 与 `<JellyAiPanel />` 统一挂在读者站根壳层 `frontend/app/app.vue` 的 `<ClientOnly>` 内（`<NuxtLayout>` 之外），覆盖首页、文章页、合集/项目、搜索、个人中心与创作区 `/studio/**`。跨布局跳页时面板不销毁、正在进行的流式回复不断线；创作页通过合理的 `z-index` 与右边缘收起把手避让写作工具栏。管理后台仍不出现捏捏，保持工作台专注。
2. **固定右下角、不可拖拽**：角色位置纯 CSS 固定在右下角（`position: fixed` + `right: max(12px, env(safe-area-inset-right))`、`bottom: calc(12px + env(safe-area-inset-bottom))`），不持久化任何坐标，窗口 resize 仅由 CSS 重新布局。
3. **面板从角色身上生长（非遮罩）**：打开时捏捏被压成面板右下角的把手（同一元素、同一位置），关闭回弹复位；桌面端以 `transform-origin: 100% 100%` 生长、宽约 420px，**非遮罩**，可边读边问；移动端为底部抽屉。
4. **状态唯一真相源**：角色组件只负责外观与指针交互；可用性、六态机、气泡节奏、收起持久化与减少动态收在 `useJellyAssistant`，对话运行态与跨标签页同步收在 `useJellyPanel` + `jellyChatSync`，阅读页上下文收在 `useJellyReaderContext`，前端动作分发收在 `useJellyActions`。角色组件不得直接发请求。
5. **接入智能体运行态三接口，关闭/收起面板不中断后台生成**：面板通过 `frontend/app/services/ai.ts` 调用智能体运行态三接口（`POST /api/ai/agent/runs`、`GET /api/ai/agent/runs/:id/stream?after=<cursor>`、`POST /api/ai/agent/runs/:id/cancel`），历史仅存前端 `localStorage` 并经 `BroadcastChannel` 实时同步多标签页（详见 [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md)）。关闭面板、收进右边缘、站内跳页或刷新页面**均不取消后台运行态**，5 分钟内回来可无缝续播；**只有用户显式点击「停止生成」才触发取消接口**。
6. **阅读伴读与前端动作**：处于 `/article/[id]` 时仅向后端提交 `article_id` 与可选划词文本，面板提供快捷伴读问句；收到服务端白名单 `ui_action` 事件后，无副作用动作（跳页 / 滚章节高亮 / 切主题 / 打开登录弹窗）自动幂等执行，有副作用写操作（点赞 / 收藏 / 关注 / 带大纲建草稿）强制渲染确认卡片由用户点击确认。
7. **两层开关与可用性表达**：`ai.assistant_enabled` 控制浮窗显隐（关掉时不渲染浮窗，不影响后端评分/合规能力）；`ai.enable` 控制 AI 能力总闸（关掉时角色呈「睡着」态 `disabled`，点击只提示「AI 还开着小差」）；未登录时点击引导打开登录弹窗。
8. **六态与优先级**：视觉状态为 `idle` / `hover` / `press` / `open` / `collapsed` / `disabled`，优先级 `disabled > press > open > collapsed > hover > idle`。
9. **可收进窗口右边缘**：悬停角色、cluster `focus-within` 或触摸端长按 ≥500ms（`JELLY_CHIP_PIN_MS = 4000`）时右上角浮出收起按钮（chip）；收起后角色向右滑出并淡出，右边缘垂直中部（`top: 45%`、`z-index: 50`、可见宽 16px、高 56px、命中区 44×56、`glass-thin` 材质、内嵌焦点环、`aria-label="展开 AI 助手"`）保留薄玻璃把手，避开底部进度条、页脚与移动端底栏。收起状态存 `jelly:drawer-collapsed`（`"1"` 收起，缺失/脏值/存储异常一律按展开），收起/展开经 `role="status"` 播报「我先躲起来」/「我回来了」，并通过 `BroadcastChannel` 同步至同源标签页。
10. **气泡节奏与无障碍**：气泡首次进入一次、闲置 90s 再一次，每会话最多 2 次（sessionStorage `jelly:bubble-count`），点击即关闭。键盘可聚焦、回车/空格触发、带 `aria-label` / `aria-expanded`；收起/展开仅使用 `transform` / `opacity` 的 transition；`prefers-reduced-motion` 时动效经 `--motion-*` 归零、角色退化为静态贴片。
11. **彻底退役旧入口**：首页右栏 AI 卡片与旧居中模态组件已物理删除，不再保留第二入口。

## 理由与已否决方案

入口与内容同源是核心取舍：捏捏本身承担「可用 / 睡着 / 打开 / 收起」状态表达，非遮罩软面板保住了阅读与创作场景下的连续协作；上移至根壳层与解耦后台运行态则消除了跳页销毁面板和误关丢失生成内容的问题。

已否决的方案：

- **保留旧的居中模态或首页右栏 AI 卡片**：入口分裂成两套状态，文章页与创作区无法随手使用。
- **全屏遮罩层**：切断边读边问，移动端直接压住正文。
- **在 `/studio/**` 屏蔽捏捏**：作者在创作区与个人中心同样需要站内导览、规则咨询与素材查询；改由右边缘收起把手与 `z-index` 避让解决遮挡。
- **关闭/收起面板即中断流式请求**：多步智能体回复耗时较长，用户常在生成期间收起面板继续看文章或跳页，关闭即取消会浪费上游 token 并打断体验；因此只将取消绑定到显式「停止生成」按钮。
- **保留坐标拖拽与坐标持久化**：拖拽在窗口缩放、移动端与安全区下易把角色拖出视口，维护第二份坐标状态得不偿失。

## 代价 / 不做什么

- **根壳层常驻与创作区避让**：捏捏在所有用户页面存在，需与文章页划词、写作页工具栏及移动端底栏共享视口空间，依赖固定安全区、合适 `z-index` 与右边缘收起把手。
- **多端状态机与同步复杂度**：六态机、面板运行态、`localStorage` 分桶与 `BroadcastChannel` 同步逻辑集中进纯 TypeScript 工具与 composable，作为前端核心单测覆盖面。
- **不做什么**：不在管理后台放捏捏、不做拖拽改位置、不在服务端保存对话历史、不恢复首页旧 AI 卡片。

## 当前生效约束

1. 读者站 AI 的唯一对话入口是捏捏；首页右栏 AI 卡片与旧居中模态不得恢复。
2. 捏捏挂载在读者站根壳层 `frontend/app/app.vue`（`<ClientOnly>` 内、`<NuxtLayout>` 外），**读者站全页面（含 `/studio/**`）可见**，仅受 `ai.assistant_enabled` 控制显隐；管理后台不得出现捏捏。
3. 状态唯一真相源在 `useJellyAssistant` / `useJellyPanel` / `useJellyReaderContext` / `useJellyActions`；角色外观组件不得自行发请求或另存状态。
4. 面板必须是非遮罩软面板（桌面右下角生长、移动端底部抽屉），不得改成全屏遮罩。
5. **关闭面板、收起把手、站内跳页或刷新页面均不得取消进行中的后台智能体运行态**；只有用户显式点击「停止生成」才调用 `POST /api/ai/agent/runs/:id/cancel`。
6. 对话走智能体运行态三接口（`POST /api/ai/agent/runs`、`GET /api/ai/agent/runs/:id/stream`、`POST /api/ai/agent/runs/:id/cancel`）及白名单 `ui_action` 事件；前端动作必须遵守第 2 档无副作用幂等自动执行、第 3 档写操作强制确认卡片的放权规则。
7. 新增存储键使用 `jelly:*` 中性命名（`jelly:drawer-collapsed`、`jelly:bubble-count`、`jelly:chat:<uid>:global`、`jelly:chat:<uid>:article:<articleId>`）；既有 `blogx_*` 键与 `blogx-theme` cookie 不改名；不持久化角色坐标。
8. 视觉状态为六态（`idle` / `hover` / `press` / `open` / `collapsed` / `disabled`），优先级 `disabled > press > open > collapsed > hover > idle`；角色固定右下角、不可拖拽。
9. 收起状态由 `jelly:drawer-collapsed` 决定，缺失或脏值一律按展开；收起把手命中区 ≥44×44、固定右边缘垂直中部（`top: 45%`、`z-index: 50`）、贴边使用内嵌焦点环、`aria-label="展开 AI 助手"`；chip 仅在 hover / cluster `focus-within` / 长按 pin 且 `!isOpen && !isCollapsed` 时出现。
10. 全部动效强制尊重 `prefers-reduced-motion`；收起/展开仅允许 `transform` / `opacity` 的 transition，减少动态时由 `--motion-*` 归零。

## 相关代码与文档

- 根挂载：[frontend/app/app.vue](../../frontend/app/app.vue)
- 组件：[frontend/app/components/jelly/JellyLauncher.vue](../../frontend/app/components/jelly/JellyLauncher.vue) · [frontend/app/components/jelly/JellyAiPanel.vue](../../frontend/app/components/jelly/JellyAiPanel.vue)
- 状态与动作：[frontend/app/composables/useJellyAssistant.ts](../../frontend/app/composables/useJellyAssistant.ts) · [frontend/app/composables/useJellyPanel.ts](../../frontend/app/composables/useJellyPanel.ts) · [frontend/app/composables/useJellyReaderContext.ts](../../frontend/app/composables/useJellyReaderContext.ts) · [frontend/app/composables/useJellyActions.ts](../../frontend/app/composables/useJellyActions.ts)
- 同步与服务：[frontend/app/utils/jellyChatSync.ts](../../frontend/app/utils/jellyChatSync.ts) · [frontend/app/services/ai.ts](../../frontend/app/services/ai.ts) · [frontend/app/stores/ui.ts](../../frontend/app/stores/ui.ts)
- 关联决策与文档：[ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) · [ADR-0011](./0011-neutral-glass-visual-system.md) · [AI 智能体设计方案](../architecture/ai-agent-design.md) · [GLOSSARY · Jelly](../../GLOSSARY.md)
