# 架构决策记录（ADR）

本目录是决策入口，**一条决策一个文件，编号连续 0001–0041（0035 预留；0039 为 `提议`）**。每条回答「为什么这样定、否决了什么、代价是什么、当前生效约束」。改某条规则或某个取舍前，先读对应的 ADR；后端架构的硬约束总表是 [`../architecture/overview.md`](../architecture/overview.md) §六，ADR 记录的是每条约束的**出处与理由**；前端呈现层的约束写在各自 ADR 的「当前生效约束」里。

> **整理口径（2026-11-13）**：同一主题前后冲突只保留最新一条。被取代的决策与修订型 ADR 已整体并入保留下来的条目，旧文件物理删除；正文一律直接写现行结论，不留「后续修订」「实施记录」「差异表」尾段，也不留 `已取代` 状态。编号因此压缩重排为 0001–0029（此后新增正常续号），**旧编号与本次之前的引用一律失效**；历史版本查 git。整理时笔记与归档目录一并删除，过程记录、实测数字与 v1 归档只存在于 git 历史。

## 索引

| 编号 | 标题 | 一句话结论 | 关联文档 |
| --- | --- | --- | --- |
| [0001](./0001-capability-interfaces-over-deps.md) | 用能力接口取代 `Deps` 结构体装箱 | 窄接口注入，`Deps` 全部删除；R2 只管跨模块依赖打包，模块内部私有接缝不算端口，端口由使用方定义 | [架构总纲](../architecture/overview.md) · [治理 §二](../architecture/governance.md) |
| [0002](./0002-vertical-modules-and-composition-root.md) | 垂直模块切分与合成根 | 模块内 `domain`/`app`/`adapter`，合成根唯一连线；合成根构造跨模块具体适配器，模块自己的 adapter 由模块装配入口构造 | [架构总纲](../architecture/overview.md) |
| [0003](./0003-generated-contract-single-source.md) | 前后端契约以代码生成为单一来源 | Go struct → openapi → TS 生成 | [契约](../architecture/contracts.md) |
| [0004](./0004-archcheck-ast-rules.md) | 架构守卫从符号匹配改为可执行 AST 规则 | `tools/archcheck`，AST + 类型信息；R6 单文件行数上限 2200 行 | [治理 §二](../architecture/governance.md) |
| [0005](./0005-bounded-async-log-pipeline.md) | 日志改为有界异步管道 + 类型化事件 | 有界队列 + 批量直写 ClickHouse + WAL | [治理 §四](../architecture/governance.md) |
| [0006](./0006-test-pyramid-testkit-stateful-fakes.md) | 测试体系改为金字塔 + testkit + 有状态 fake | 分层阈值，禁用 SQLite 冒充 MySQL | [治理 §三](../architecture/governance.md) |
| [0007](./0007-id-string-type-as-truth.md) | ID 类型统一为 string 底层（类型即真相） | `ctype.ID` 底层改 string，R12 守卫 | [契约 §7](../architecture/contracts.md) · [治理 §2.2](../architecture/governance.md) |
| [0008](./0008-dead-letter-replay.md) | 死信重投（DLQ Replay）闭环 | 人工触发、幂等执行器、`unsupported ≠ failed` | [契约](../architecture/contracts.md) |
| [0009](./0009-es-sync-article-projection-only.md) | 删除「通用规则」同步路径，ES 同步只留文章搜索投影 | 软删投影三层修复（删除语义 / 发件箱 / 读侧过滤）与死信重投共同保证索引不含已删文档 | [ADR-0008](./0008-dead-letter-replay.md) |
| [0010](./0010-jelly-replaces-traditional-ai-entry.md) | 捏捏（Jelly）常驻角色取代传统 AI 入口 | 根壳层 `app.vue` 全用户页常驻（含 `/studio/**`，后台无捏捏）+ 同源非遮罩软面板 + 右边缘收起把手；走智能体运行态三接口与前端动作，关闭/收起不中断后台生成，仅显式停止触发取消 | [GLOSSARY · Jelly](../../GLOSSARY.md) · [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) |
| [0011](./0011-neutral-glass-visual-system.md) | 中性玻璃视觉系统与首页首屏例外 | 克莱因蓝退役；中性石墨阶 + 功能蓝；圆角阶梯；液态玻璃只给导航/控制层；动效档位 C；中文字体系统栈；正文 markdown 区由 `--md-*` 独立治理；首屏满幅色带 + 超大 h1 + 指针墨流、轮播并入首屏 | [GLOSSARY · 语义色 token](../../GLOSSARY.md) · 无 `architecture/` 专篇 |
| [0012](./0012-email-code-refuse-instead-of-silent-skip.md) | 邮箱验证码「发不出就明说」 | 放弃静默防枚举：状态与用途不匹配时返回明确错误码；前端只写用途名，数字只在一处映射 | 根 [README](../../README.md) |
| [0013](./0013-banner-framing-as-parameters.md) | 封面上传前定形 | 按 16:9 裁切 + 降采样后只上传新文件，原图不入库；比例不合规时弹裁剪窗由作者自选区域；不存任何取景/crop 参数；读者端固定居中；零依赖手写 canvas | [GLOSSARY · 头像定形](../../GLOSSARY.md) |
| [0014](./0014-deco-segment-and-cursor-charm.md) | 装饰配置段与光标挂件 | 装饰只放 `deco` 段 / `deco.charm` 子块；挂件只有一条 `requestAnimationFrame` + 后台 `fps_cap`；指针端带阻尼跟随 + 可配偏移；12 个数值参数由一张生成式参数表派生四端并进契约 | [配置分层](../architecture/configuration.md) · [GLOSSARY · 光标挂件](../../GLOSSARY.md) |
| [0015](./0015-publish-display-switches-and-hot-top-operator-slot.md) | 站点发布/展示开关与热门置顶运营位 | 删掉从未生效的站点模式；发布/草稿/展示拆成三个布尔；热门置顶改独立表 + 后台运营页；删 ES 里无人消费的 `admin_top`/`top` | [GLOSSARY · 热门置顶](../../GLOSSARY.md) · [配置分层](../architecture/configuration.md) |
| [0016](./0016-reader-rendering-and-cache-strategy.md) | 读者站渲染、缓存、用户态与计数真相 | SSR 白名单只留 `/` 与 `/article/**`，其余 SPA；中文字体系统字体栈；客户端 30s SWR + 匿名 SSR 30s 缓存；私有态独立取数、手工 refresh 必真发请求；写响应回填权威计数收进阅读页取数模块；点赞/收藏数是派生值，并账按 `COUNT(关系行)` 覆盖整列、读路径只认 `app.CountLedger` | [ADR-0003](./0003-generated-contract-single-source.md) · [GLOSSARY · 计数账本](../../GLOSSARY.md) |
| [0017](./0017-inline-svg-in-article-body.md) | 文章正文放行内联 SVG（两层白名单） | 后端消毒策略与前端 markdown-it 同时放开同一份白名单，禁止 `script` / `on*` / `foreignObject` | [#134](https://github.com/Jenlybein/NewblogX/issues/134) |
| [0018](./0018-chat-dual-channel-http-write-ws-notify.md) | 私信：双通道 + 发送资格 + 消息中心 | `POST /chat/messages` 事务内落库为唯一发送通道，WS 只做通知；发送资格一次判完、一律失败关闭；列表按 `send_time` 升序 + 复合游标、已读改整会话、清除水位用时间口径；`chat_block_models` 是唯一经 ADR 指名新增的私信表 | [GLOSSARY · 私信与会话](../../GLOSSARY.md) · [TODO](../TODO.md) |
| [0019](./0019-named-outline-trees-as-the-only-shape.md) | 合集/项目：目录树与分组编排 | 两张具名树表 + 两个具名端点是对外唯一形状；归属树读模型收口一处；空文件夹允许、拖拽用 sortablejs、编排入口是编辑弹窗抽屉；分组树是「实体之间」的唯一顺序真相，4 张新表、整树换序幂等整份覆盖、`compose` 一个事务写字段与整棵树 | [GLOSSARY · 合集目录树 / 项目目录树](../../GLOSSARY.md) · [契约](../architecture/contracts.md) |
| [0020](./0020-config-section-registry-and-named-sections.md) | 配置段注册表与十段具名化（后增补第 11、12 段） | 十段（含 `sms`）运行时配置收成 `sectionRegistry` 唯一事实，漏登记在写库前失败；参数化 `/site/{name}` 与自由键值块退场，每段一对具名形状、两端类型从生成的契约派生；`sms` 机密经 `sealForStore` 加密落库 | [配置分层](../architecture/configuration.md) · [契约](../architecture/contracts.md) |
| [0021](./0021-runtime-policy-skills.md) | 运行时策略 skill 放仓库根 `skills/`，读不到就不启动 | 位置是我们自己的选择（启动读盘）；加载器只读目录层、正文按需读、版本号取 SKILL.md 字节 sha256 前 12 位；缺失或不合规**进程起不来**；`skills/**` 对 archcheck 不可见，另配 `check-skills.mjs` 门禁 | [GLOSSARY · 运行时策略 skill](../../GLOSSARY.md) · [Agent Skills 规范](https://agentskills.io/specification) |
| [0022](./0022-submit-quota.md) | 投稿配额按自然日计数、按提交动作计量 | Redis 日桶 `article:submit:daily:<yyyymmdd>:<uid>` + 26 小时 TTL；预占/释放两段式 Lua 调用；上限 `site.article.submit_daily_max` 默认 15、管理员固定豁免；被打回也计、自动重新送审也计 | [GLOSSARY · 投稿配额](../../GLOSSARY.md) · [#304](https://github.com/Jenlybein/NewblogX/issues/304) |
| [0023](./0023-quality-gate.md) | 发布前的质量闸门——木桶判定、事务外评分、策略文本 | 闸门与人工审核是两道独立开关；顺序「配额 → 评分 → 判定 → 落库 →（可选）建审核任务」；评分在事务外、温度 0、结果必须落库；放行 = 总分 ≥ `pass_score + gray_band_width` **且**六项每项 ≥ `pass_score`，灰带只加总分；`gap` 只表总分差额、`weak_dimensions` 只列未过线维度；评分宽严从 `skills/scoring/SKILL.md` 注入，代码按字数/段落/纯礼节形态硬封顶 | [GLOSSARY · 发布质量闸门 / 木桶判定](../../GLOSSARY.md) · [#306](https://github.com/Jenlybein/NewblogX/issues/306) |
| [0024](./0024-risk-models.md) | 第③层模型合规判定与 `article_risk_models` | 合规判定是新表的唯一用途（一篇文章一行、覆盖写）；走异步发件箱；结论三档 clean/suspect/violation、风险级别 0–3 独立；规则来自 `skills/moderation`；结论与依据只给管理员 | [GLOSSARY · 机审](../../GLOSSARY.md) · [#312](https://github.com/Jenlybein/NewblogX/issues/312) |
| [0025](./0025-risk-gated-publish.md) | 按风险分流的发布口径——标红直接拒、干净文章自动发 | 提交时同步跑 `moderation.Evaluate`（①层词表已退场，只剩评分派生标签），`medium` 及以上直接 `REJECTED`；`none`/`low` 落 `Published + pending_review`，模型判 `clean` 才转 `visible`；模型自动拒门槛固定 `violation + risk_level ≥ 2`；`pending_review` 只能由系统写入且必须转终态；`skip_examining` 开启时全部直接真发布；作者只见枚举文案、不二次扣配额、草稿不被自动拒 | [GLOSSARY · 待可见 / 机审](../../GLOSSARY.md) |
| [0026](./0026-taxonomy-delete-semantics.md) | 标签与分类的删除语义：软删行占住唯一键、恢复与停用 | 删过的名字可重用靠创建时先恢复同名软删行（保留原 ID）；标签以停用为主、删除只对零引用开放；分类删除在同一事务内先解除文章归属再软删，置空经 CDC 自动重算搜索投影 | [GLOSSARY · 标签 / 分类](../../GLOSSARY.md) · [#319](https://github.com/Jenlybein/NewblogX/issues/319) |
| [0027](./0027-relation-views-and-remove-fan.md) | 关注关系收成三视图与单向移除粉丝 | 读端点合成 `GET /relations?type=follow\|fans\|mutual`，互关在 SQL 里先筛后分页；条目形状合成 `RelationItem`；新增 `/relations/counts` 与 `/relations/fans/{id}`（不通知、不阻止再次关注）；零 DDL | [GLOSSARY · 关系视图 / 移除粉丝](../../GLOSSARY.md) · [ADR-0003](./0003-generated-contract-single-source.md) |
| [0028](./0028-ai-daily-quota.md) | AI 每日额度按场景、按人、按自然日；多步动作预扣一次、合规耗尽次日重审 | 八项场景具名上限（`ai.daily_limits`，含 `agent_chat`，0=不限）；出站 `ai.Chat`/`ai.ChatStream` 为默认收费点，`scoring` 与智能体运行态（`agent_chat`/`article_companion`）入口预扣一次并写 `BillingPrecharged`；Redis 日桶 Lua 原子预占、失败关闭；合规耗尽借 `available_at` 次日重投 | [GLOSSARY · AI 每日额度](../../GLOSSARY.md) · [AI 接入](../architecture/ai-integration.md) · [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) |
| [0029](./0029-admin-nav-three-levels-and-site-split.md) | 后台菜单多级化、站点配置按受影响方分组与单组件切片归属 | 处置归「审核」、内容生产规则归「站点配置 → 内容修改与发布」（含四级「文章审核设置」）、AI 配置归「站点配置 → AI 助手」4 个单组件互斥切片子页（`ai.enable` 回归基础与外观，站点基础不再跨段写）；`site.login` 按通道拆段、单源路由注册表对账、切片归属表互斥、旧路由一跳到底、公开只读登录能力面、两栏独立滚动 | [GLOSSARY · 后台信息架构](../../GLOSSARY.md) · [ADR-0020](./0020-config-section-registry-and-named-sections.md) · [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md) · [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) |
| [0030](./0030-async-quality-gate.md) | 发布质量闸门改为异步判定 | 提交立即返回；发件箱按「评分 → 质量判定 → 合规判定」串行执行；未达标退回草稿 + 站内通知（带分数与放行线）；拿不到分数失败关闭 | [ADR-0023](./0023-quality-gate.md) · [ADR-0025](./0025-risk-gated-publish.md) · [GLOSSARY · 发布质量闸门](../../GLOSSARY.md) |
| [0031](./0031-home-trail-pixel-smoke-switch.md) | 首屏指针尾迹可切换 | 默认像素尾迹（自实现、canvas 网格盖章 + 淡出，颜色取 `--jelly-yellow`），`deco.home_trail=smoke` 可切回指针墨流；后台装饰页单选，未知值回落 pixel；两套共用 `.home-cover__ink` 图层位 | [ADR-0011](./0011-neutral-glass-visual-system.md) · [ADR-0014](./0014-deco-segment-and-cursor-charm.md) · [GLOSSARY · 首屏装饰](../../GLOSSARY.md) |
| [0032](./0032-content-filter.md) | 全局内容过滤：命中替换为星号 + 关键词风险交后台处置 | 删除两处词表机审与整套评论审核；第 11 段运行期配置 `content_filter`（匿名不可读）；六个文本面**落库前**按 rune 等长替换成 `*`，不保留原文；命中记 `content_filter_hit`（±20 字上下文、90 天），后台风险页四个处置动作（删除 / 忽略 / 封禁 / 禁言）；引擎 AC + 影子串归一化；上线顺序 `-filter-import` → `-filter-sweep` → 重建 ES | [ADR-0020](./0020-config-section-registry-and-named-sections.md) · [ADR-0025](./0025-risk-gated-publish.md) · [GLOSSARY · 内容过滤](../../GLOSSARY.md) |
| [0033](./0033-captcha-configurable-and-redis-store.md) | 图形验证码参数后台可配置、按入口闸门、存储换 Redis | 第 12 段运行期配置 `captcha`（仅后台、无公开读）管驱动 / 尺寸 / 字符集 / 有效期 / 噪点 / 干扰线 / 失败文案；`site.login` 在总开关之外有四个入口闸门（登录 / 邮箱发码 / 短信发码 / 注册，均公开可读）；归一化「0/空串回落默认、越界即报错」，不适用字段按驱动清零（`max_skew` / `dot_count` 保留原值）；存储换 Redis（前缀 `blogx:captcha:`、TTL 现读、`GETDEL` 原子取删、装配期无 Redis 才降级 `TtlMemoryStore`）；四条入口各挂 `CaptchaGate(scope)`，注册闸门只挂专门注册路由；`/imagecaptcha` 回显 `expire_seconds`，前端据此定时换图 | [ADR-0020](./0020-config-section-registry-and-named-sections.md) · [ADR-0032](./0032-content-filter.md) · [GLOSSARY · 图形验证码](../../GLOSSARY.md) · [配置分层](../architecture/configuration.md) |
| [0034](./0034-image-display-styles-and-audit-gate.md) | 图片展示样式与审核闸门 | 六个上传入口汇到唯一入库点；七态审核状态机（`unknown/pass/deleted/orphaned/review/block/pending`）与`block` 终局；未过审不给地址（`uploadVisibleURL`）；三条结论通道取最严（同步机审 / 七牛回调 / 超时转人工）；违规即删对象并按管理员豁免记分；后台「图片审核」队列与「图片资源库」分栏；`?imageInfo` 必须首位且进签名，探测另有文件头兜底；审核状态是契约枚举，端点映射表按 `Record` 列全 | [ADR-0013](./0013-banner-framing-as-parameters.md) · [GLOSSARY · 图片与审核](../../GLOSSARY.md) |
| [0036](./0036-comment-moderation.md) | 评论管理（删除 / 禁言 / 封禁）与读者站行内删除 | 管理端「文章管理 → 评论管理」（五维筛选 + 单条/批量删除 + 禁言 1/7/30/永久 + 封禁 + 查看文章）；后端四个管理员端点（`/api/comments/admin/{list,}`、`/mute`、`/ban`），删除走同一套 `Service.Remove`（级联同根回复 / 清点赞 / 扣计数）；「已删除」判据以 `deleted_at` 为准（软删不改 `status`）；永久禁言走 `MuteForever`（`NormalizeMuteDays` 上限 365，3650 会被拒）；读者站文章页行内删除可见性 = 管理员 / 评论作者 / 文章作者；三写动作均写审计 | [ADR-0032](./0032-content-filter.md) · [GLOSSARY · 评论管理](../../GLOSSARY.md) |
| [0037](./0037-publish-chain-gates-and-serial-filtering.md) | 发布链路串行化与三道闸门可配置 | 关键词命中三档（放行 / 退回草稿 / 禁用），**任一非放行即短路**后面两道闸门；「文章审核设置」拆成「审核规则」（`site.article`）与「关键词命中处理」（`content_filter.auto_dispose`）两子页、共用聚合端点 `PUT /site/article-review` 同事务落库；`score_enabled=false` 停评分并强关闸门；`ai_compliance_enabled=false` 让质量过线文章直接可见；`ai_failure_action` 四档只支配调用失败；`ai.enable` 归位「AI 助手 → 基础与外观」 | [ADR-0029](./0029-admin-nav-three-levels-and-site-split.md) · [ADR-0032](./0032-content-filter.md) · [ADR-0036](./0036-comment-moderation.md) · [GLOSSARY · 发布链路](../../GLOSSARY.md) · [配置分层](../architecture/configuration.md) |
| [0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) | AI 智能体三层模型路由、零向量 Graph 编排、白名单前端动作与 5 分钟断点续传 | 三层模型路由（Scene → Profile → Provider，零 DDL 存 `ai` 段、自动降级与删除保护）；无状态 `eino` Graph 意图分流 + 7 类（8 个）有界只读工具（`singleflight` 45s 缓存 + 脱敏）；阅读页后端查文防注入 + 字节稳定 KV Cache 五段前缀；白名单前端动作三档放权（第 2 档幂等自动执行、第 3 档强制确认卡）；无服务端历史（`localStorage` 分桶 + `BroadcastChannel` 跨 Tab）+ Redis Stream 5 分钟续传与进程内 `RunHub`（零阻塞连接）+ 双层并发闸门；后台 AI 助手 4 单组件子页 | [AI 智能体设计方案](../architecture/ai-agent-design.md) · [AI 接入](../architecture/ai-integration.md) · [GLOSSARY · AI](../../GLOSSARY.md) |
| [0039](./0039-build-time-openapi-ts-types.md) | 两端 `openapi.d.ts` 改构建期派生、仅保留 `swagger.json` 入库（`提议`） | 仅保留 `backend/docs/swagger.json` 入库，两端 `openapi.d.ts` 移出 git 并 `.gitignore`（净减约 25.6k 行）；`postinstall` 仅在契约存在时生成，`pre*` 钩子与 Dockerfile 在 `pnpm install` 之后触发以护住依赖缓存层；`contract-types` 门禁改为验未入库与可复现生成；交付时并入 ADR-0003 | [ADR-0003](./0003-generated-contract-single-source.md) · [契约](../architecture/contracts.md) · [验证与提速路线图](../verification/README.md) |
| [0040](./0040-formal-verification-and-dual-tier-property-testing.md) | 分层形式化验证、历史缺陷属性测试与双档门禁 | `docs/verification/` 承载 82 条三态不变量（64 已证明 / 18 已证伪）、273/273 已绑定历史缺陷台账与 9 份有界 TLA+ 规约（`tla2tools.jar v1.7.4`）；纯逻辑用演绎证明 + `rapid`/`go test -fuzz`/`fast-check`，不可属性化项落确定性回归或部署/门禁 canary；`verification` 门禁启用 `--strict-bugs` 硬门槛（PR 固定 seed ≤30s）+ nightly 深度探索 | [验证与提速路线图](../verification/README.md) · [治理](../architecture/governance.md) · [GLOSSARY · 质量与门禁](../../GLOSSARY.md) |
| [0041](./0041-ci-prebuilt-production-images-via-oci-registry.md) | 生产镜像改由 CI 预构建并推送国内 OCI 镜像仓库 | 将 `blogx-{server,web,admin}` 生产构建迁至 GitHub Actions（`linux/amd64`，关闭 `provenance`），按标准 OCI 参数化 Secrets 推往国内镜像仓库（缺参显式非零退出，默认示例腾讯云 TCR，兼容阿里云 ACR），规避 3.6G 内存生产机 OOM；`main` 合并按路径触发（含 `swagger.json` 与 `skills/**`）+ `workflow_dispatch`，双标签 `sha-<7位>` 与 `production`；保留 Dockerfile 离线兜底 | [publish-images.yml](../../.github/workflows/publish-images.yml) · [验证与提速路线图](../verification/README.md) · 根 [AGENTS](../../AGENTS.md) |

> **0035 的位置**：「违规计分与申诉」在代码里有十几处注释引用 ADR-0035（`moderation` 模块、
> `filter/app` 与 `media/app` 的违规上报口、`app/moderation_score_wiring.go` 等），
> 但那份 ADR 文件还没落盘。补写时**用回 0035**，不要另占新号 —— 否则代码引用会指向空文档。

## 来源与拆分说明

- 0001–0009 是 v1 后端架构决策，原本按「一条决策一个文件」从 v1 归档合集拆出；归档原文已删除，需要对照历史时查 git。前 9 条在 v1 判定下全部 `已交付`。
- 0010 起是 v2 阶段的呈现层、前端行为、装饰层、渲染与性能策略、私信、目录树、配置与发布治理决策；呈现层决策没有对应的 `architecture/` 专篇，链接落在 `GLOSSARY.md` 与代码路径。
- 每条 ADR 记录的是**判断本身**；现状若有偏离，以 `docs/architecture/` 与代码为准，并按下面的规则更新 ADR 正文，而不是改写历史。

## 新增 / 修改 ADR 的规则

1. **编号**：四位补零、连续递增到当前最大值 +1；整理时允许整体重排压缩，但重排后必须同步全仓引用。
2. **命名**：`NNNN-短横线小写英文.md`，名字写「决策」而不是「问题」（例：`0007-id-string-type-as-truth.md`）。
3. **状态取值**只有四个：`提议` / `已接受` / `已交付` / `已否决`。一份 ADR 同时只有一个状态。**前后冲突只保留最新一条**：直接按现行结论重写该 ADR 正文，或把旧条目物理删除、把仍生效的条款并进保留下来的 ADR；不保留 `已取代` 占位文件，不追加「后续修订」尾段。需要历史理由时查 git。
4. **正文结构**固定，顺序不变：
   1. `# ADR-NNNN：<标题>`
   2. `- 状态：` / `- 日期：` / `- 来源：`
   3. `## 背景与问题`
   4. `## 决策`
   5. `## 理由与已否决方案`
   6. `## 代价 / 不做什么`
   7. `## 当前生效约束`（不得为空）
   8. `## 相关代码与文档`（链接到对应的 `../architecture/` 文档与具体代码路径）
5. **登记**：新增后在本索引表补一行，并在「关联文档」列写清它落在 `docs/architecture/` 的哪一篇。呈现层等没有 `architecture/` 专篇的决策，链接到根 `GLOSSARY.md`，**不要**为它另造一篇 architecture 文档——概念只在 GLOSSARY 定义一次。





