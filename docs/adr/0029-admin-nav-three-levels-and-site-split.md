# ADR-0029：后台菜单多级化、站点配置按受影响方分组与单组件切片归属

- 状态：已交付
- 日期：2026-12-01
- 来源：后台信息架构重组（#481）、发布链路闸门拆分（#497 / ADR-0037）、AI 助手四子页聚合与 `ai.enable` 归位（#534 / #535 / #538 / ADR-0038）· 关联 [ADR-0020](./0020-config-section-registry-and-named-sections.md) · [ADR-0032](./0032-content-filter.md) · [ADR-0033](./0033-captcha-configurable-and-redis-store.md) · [ADR-0036](./0036-comment-moderation.md)

## 背景与问题

管理后台的侧栏导航、路由路径与配置段归属必须讲同一个故事。早期后台按配置段平铺页面，留下四类结构问题：

1. **配置与处置混在一起**：词表配置、发布规则、审核规则与待审队列散落或混塞在同一组，运营改完规则容易与待处理队列混淆。
2. **「站点配置」未按受影响方分组**：登录开关、第三方登录、图形验证码、邮件/短信通道凭据平铺一层，且 `site.login` 同时承担通道开关，导致单条通道的能力与凭据撕裂在两段配置里；`site` 段又有匿名公开读面，把通道开关留在 `site` 段会混淆公开面与凭据面。
3. **AI 配置分散且单页过载**：`ai.enable` 曾临时挂在「站点基础」页导致单页跨写 `site` 与 `ai` 两段，违反「一页只碰一段」原则；升级三层模型路由与全站智能体后，AI 总闸、浮窗外观、模型配置池/档位/场景路由、智能体开关/工具/FAQ 与分场景额度无法塞进同一页，又禁止引入页内 `NTabs`。
4. **多页共写同段易互相覆盖**：多张子页共享 `site` / `ai` / `content_filter` 配置段时，若各自整段 PUT 或散落手写补丁器，后保存的一页会把兄弟页字段与无 UI 块覆写回旧值。

## 决策

### 一、菜单分组：处置与配置分离、站点配置按受影响方分组

1. **处置队列归「审核」组**，内容本体与评论处置归「文章管理」组：
   - **审核**：图片审核（`/review/images`）、关键词风险（`/review/content-filter`）、文章审核（`/review/article`）；
   - **文章管理**：文章列表（`/articles`）、热门置顶（`/articles/hot-top`）、合集管理（`/articles/collections`）、项目管理（`/articles/projects`）、标签管理（`/articles/tags`）、评论管理（`/articles/comments`）。
2. **「站点配置」按受影响方拆为三级/四级分组**（分组父项本身无页面，不产生空壳页）：
   - **站点**：站点基础（`/site`，`SettingsSiteBasics`，仅写 `site.basics` = `site_info` + `seo`）；
   - **用户操作**：登录设置（`/site/login`，`site.login`）、私信设置（`/site/chat`，`site.chat`）、第三方登录（`/site/oauth`，`oauth`）；
   - **验证码与通知**：图形验证码（`/site/captcha`，`captcha`）、邮件（`/site/mail`，`mail`）、短信（`/site/sms`，`sms`）——「邮件」「短信」唯一入口在此；
   - **内容修改与发布**：关键词过滤（`/content/keywords`，`content_filter.words`）、关键词白名单（`/content/keywords/whitelist`，`content_filter.whitelist`）、文章发布（`/content/publish`，`site.article.publish`），以及四级分组**文章审核设置**：审核规则（`/site/article-review`，`site.article.review`）与关键词命中处理（`/site/article-review/keywords`，`content_filter.auto_dispose`）；
   - **站点界面**：装饰（`/site/deco`，`deco`）、右栏卡片（`/site/sidebar-cards`，独立运营位）；
   - **AI 助手**（4 个单组件互斥切片子页，`ai.enable` 回归本组，彻底消除「站点基础」跨段双写）：
     - **基础与外观**（`/site/ai`，`SettingsAi`，`ai.basics`：`enable`、`assistant_enabled`、`nickname`、`avatar`、`abstract`）；
     - **模型与路由**（`/site/ai/models`，`SettingsAiModels`，`ai.routing`：`profiles`、`scene_routes` + 模型配置池 CRUD）；
     - **智能体与工具**（`/site/ai/agent`，`SettingsAiAgent`，`ai.agent`：`agent` 分支开关、只读工具白名单、最大步数、站点 FAQ）；
     - **额度与策略**（`/site/ai/quotas`，`SettingsAiQuotas`，`ai.quotas`：`daily_limits`、`timeout_sec`、`max_input_chars`、`temperature`、`max_concurrent_runs` + `scene_skills` 只读展示）；
   - **平铺独立能力**：对象存储（`/site/storage`，`storage`）、日志（`/site/log`，`log`）。
3. **「媒体运营」保持两页**：轮播运营（`/media/banners`）、图片资源库（`/media/images`），各自独立加载与分页。
4. **多级菜单层级链 key 与独立滚动**：分组 key 采用完整层级链（`navGroupKey`，如 `group:站点配置 / AI 助手`），避免多层同名前缀共享展开态；后台 shell 固定 `100vh`，左侧栏与主内容区各自独立 `overflow-y: auto`，切页只复位内容区滚动位置。

### 二、单源路由注册表、单组件子页与切片互斥归属

5. **一个配置页 = 一个薄页面 + 一个 `components/settings/*` 组件**：页面只 import 并渲染注册表声明的那一个组件，严禁出现 `NTabs` / `NTabPane` / `useState` 活动态 tab。
6. **单源路由注册表 + 自动对账**：所有菜单节点、设置页组件映射、切片归属、旧路由跳转表（`ADMIN_REDIRECTS`）与公开页（`ADMIN_PUBLIC_PAGES`）唯一声明在 `frontend_admin/app/utils/menu.ts`，由 `reconcileAdminRoutes()` 在单测中守住路由↔文件双向覆盖、路径唯一、跳转一跳到底、单组件/无 tab 与切片覆盖。
7. **声明式切片归属表 + 统一编辑会话**：共享段（`site` / `ai` / `content_filter`）与独占段的字段归属唯一声明在 `frontend_admin/app/utils/runtimeConfigOwnership.ts`（`RUNTIME_CONFIG_SLICES`），所有 `Settings*.vue` 经 `useRuntimeSectionEditor(sliceId)` 完成读-改-写、回填与错误透传，保留兄弟页字段及无 UI 块（`site.about` / `site.project` / `site.reconcile`、`ai.scene_skills`）；同段切片互斥由 `assertDisjointOwnership` 强校验。
8. **旧路由一跳到底重定向**：页面迁移后旧路由不保留独立页，统一在 `ADMIN_REDIRECTS` 登记一跳到底跳转（`/media` → `/media/banners`、`/site/content-filter` → `/content/keywords`、`/site/publish` → `/content/publish`、`/content/review` → `/review/article`、`/review` → `/review/article`）。

### 三、通道拆段与公开登录能力面

9. **`site.login` 按通道拆开**：`mail`（凭据 + 邮箱登录/注册开关 + 码有效期与发码限流）、`sms`（同构 + 手机号登录开关）、`oauth`（第三方登录开关）、`captcha`（总开关 + 四入口闸门 + 渲染参数）各自收住整条通道；`site.login` 只保留 `username_pwd_login` 与登录失败限流。
10. **公开只读登录能力面**：新增 `GET /api/site/login_capabilities`，只返回 `login_methods` 与 `captcha_required` 两组布尔，避免读者站接触含凭据或运营参数的私密段。
11. **存量配置搬迁**：通过一次性 CLI `-migrate-runtime-config -apply` 物理迁出旧键（不保留双读回退），执行后需重启服务刷新内存配置缓存。

## 理由与已否决方案

- **菜单分组回答「谁在用这一页」，配置段回答「数据落在哪个 JSON 里」**：内容生产链配置聚在「内容修改与发布」，处置队列聚在「审核」，AI 能力与入口全部聚在「AI 助手」四子页，既符合运营心智，又让每张配置页严格满足「一页只写一段、互斥切片读-改-写」。
- **否决「在 AI 设置页内塞 `NTabs`」**：页内 tab 无法直达 URL、破坏面包屑与权限审计边界，也会让单个组件膨胀到上千行；拆成 4 个单组件子页并保留 `/site/ai` 为「基础与外观」，兼顾书签兼容与单一职责。
- **否决「继续把 `ai.enable` 留在站点基础页」**：把 `ai.enable` 放在「站点基础」迫使 `SettingsSiteBasics` 同时跨写 `site` 和 `ai` 两段，破坏一页一段原则；随着「AI 助手」升级为独立分组，将 `ai.enable` 迁回「AI 助手 → 基础与外观」并在卡片内明确区隔「AI 总闸」与「右下角浮窗开关」，语义更集中且完全消除了跨段双写。
- **否决「通道开关继续留在 `site.login` 或公开读 `mail`/`sms`/`captcha`」**：会把凭据段与公开读面重新黏在一起，放大泄漏面。
- **否决「各组件内手写 `OWNED_BLOCKS` 补丁器」**：分散声明缺乏互斥校验，历史上多次导致兄弟页互相覆写字段或吞掉校验错误。

## 代价 / 不做什么

- **「站点」三级下仅剩「站点基础」一页**：刻意保留该分组承接 `site` 段基础信息（未来若给 `about`/`project` 补 UI 也归属此处）。
- **页面所属菜单组与所编辑配置段可不同名**：例如 `/content/publish` 在「内容修改与发布」下但写 `site.article.publish`，靠单源注册表 `menu.ts` 与 `RUNTIME_CONFIG_SLICES` 消除心智歧义。
- **旧地址多一次前端重定向**：通过 `ADMIN_REDIRECTS` 与对账门禁统一收口。
- **不做**：菜单项级权限门控（`AdminNavNode` 无权限字段）、后台 i18n、`site.about` / `site.project` / `site.reconcile` 编辑 UI（原样往返保值）。

## 当前生效约束

1. **菜单与路由唯一事实源**是 `frontend_admin/app/utils/menu.ts`（`ADMIN_NAV_TREE` / `ADMIN_REDIRECTS` / `ADMIN_PUBLIC_PAGES`），由 `reconcileAdminRoutes()` 在单测强制对账。
2. **核心设置路由清单**：
   - 站点：`/site`（`SettingsSiteBasics`，仅 `site.basics`）；
   - 用户操作：`/site/login`、`/site/chat`、`/site/oauth`；
   - 验证码与通知：`/site/captcha`、`/site/mail`、`/site/sms`；
   - 内容修改与发布：`/content/keywords`、`/content/keywords/whitelist`、`/content/publish`、`/site/article-review`、`/site/article-review/keywords`；
   - 站点界面：`/site/deco`、`/site/sidebar-cards`；
   - AI 助手：`/site/ai`（`SettingsAi` / `ai.basics`，拥有 `ai.enable`）、`/site/ai/models`（`SettingsAiModels` / `ai.routing`）、`/site/ai/agent`（`SettingsAiAgent` / `ai.agent`）、`/site/ai/quotas`（`SettingsAiQuotas` / `ai.quotas`）；
   - 其它：`/site/storage`、`/site/log`、`/review/images`、`/review/content-filter`、`/review/article`、`/media/banners`、`/media/images`。
3. **每页只能 import 一个** `components/settings/*` 组件，严禁 `NTabs` / `NTabPane` / `useState` 页内切换；**每张配置页只写自己声明的一个配置段切片**，不存在跨段双写例外。
4. **切片归属唯一声明在 `RUNTIME_CONFIG_SLICES`**，同段切片必须两两互斥（`assertDisjointOwnership` 通过），所有 `Settings*.vue` 统一经 `useRuntimeSectionEditor(sliceId)` 读写。
5. **`site.login` 只允许保留登录失败限流与 `username_pwd_login`**；通道策略归 `mail` / `sms` / `oauth` / `captcha`，含凭据的段严禁提供公开读。
6. **公开可读配置面只有三处**：`site` 段、`deco` 段、`GET /api/site/login_capabilities`（只含 `login_methods` 与 `captcha_required` 两组布尔；以及 `GET /api/site/ai_info` 的非敏感展示信息与开关）。
7. **旧路由跳转必须一跳到底**，登记在 `ADMIN_REDIRECTS` 且不进菜单。
8. **两栏独立滚动**：shell 固定 `100vh`，左栏与内容区各自 `overflow-y: auto`，切页不得复位左栏滚动位置。

## 相关代码与文档

- 菜单与路由对账：[frontend_admin/app/utils/menu.ts](../../frontend_admin/app/utils/menu.ts) · [frontend_admin/test/unit/menu.test.ts](../../frontend_admin/test/unit/menu.test.ts)
- 切片归属与编辑会话：[frontend_admin/app/utils/runtimeConfigOwnership.ts](../../frontend_admin/app/utils/runtimeConfigOwnership.ts) · [frontend_admin/app/composables/useRuntimeSectionEditor.ts](../../frontend_admin/app/composables/useRuntimeSectionEditor.ts) · [frontend_admin/app/services/runtimeConfigTransport.ts](../../frontend_admin/app/services/runtimeConfigTransport.ts)
- AI 四子页与站点基础页：[frontend_admin/app/pages/site/ai/](../../frontend_admin/app/pages/site/ai/) · [frontend_admin/app/components/settings/SettingsAi.vue](../../frontend_admin/app/components/settings/SettingsAi.vue) · [frontend_admin/app/components/settings/SettingsAiModels.vue](../../frontend_admin/app/components/settings/SettingsAiModels.vue) · [frontend_admin/app/components/settings/SettingsAiAgent.vue](../../frontend_admin/app/components/settings/SettingsAiAgent.vue) · [frontend_admin/app/components/settings/SettingsAiQuotas.vue](../../frontend_admin/app/components/settings/SettingsAiQuotas.vue) · [frontend_admin/app/components/settings/SettingsSiteBasics.vue](../../frontend_admin/app/components/settings/SettingsSiteBasics.vue)
- 关联决策与文档：[ADR-0020](./0020-config-section-registry-and-named-sections.md) · [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md) · [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) · [配置分层](../architecture/configuration.md) · [GLOSSARY · 后台信息架构](../../GLOSSARY.md)
