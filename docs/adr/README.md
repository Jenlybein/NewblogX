# 架构决策记录（ADR）

本目录记录本仓库**当前仍在生效的 26 条架构与产品决策**。每条回答「为什么这样定、否决了什么、代价是什么、当前生效约束」。后端架构硬约束总表见 [`../architecture/overview.md`](../architecture/overview.md) §六，ADR 记录约束的出处与理由。

> **整理口径（2026-12）**：同一主题只保留一篇权威 ADR，已废弃的同步/旧机制与增量补丁/实施记录尾段均已物理删除或消化进正文；保留现行主 ADR 编号以避免震动全仓代码注释，历史合并去向见文末映射表，更早版本查 git。

## 索引

| 编号 | 标题 | 一句话结论 | 关联文档 |
| --- | --- | --- | --- |
| [0002](./0002-vertical-modules-and-composition-root.md) | 垂直模块切分、能力接口与合成根 | 模块内 `domain`/`app`/`adapter`，窄能力接口取代 `Deps`，合成根唯一连线跨模块适配器 | [架构总纲](../architecture/overview.md) · [治理 §二](../architecture/governance.md) |
| [0003](./0003-generated-contract-single-source.md) | 前后端契约以代码生成为单一来源 | Go struct → OpenAPI → 两端 TS 生成 | [契约](../architecture/contracts.md) |
| [0004](./0004-archcheck-ast-rules.md) | 架构守卫从符号匹配改为可执行 AST 规则 | `tools/archcheck`，AST + 类型信息；单文件行数上限 2200 行 | [治理 §二](../architecture/governance.md) |
| [0005](./0005-bounded-async-log-pipeline.md) | 日志改为有界异步管道 + 类型化事件 | 有界队列 + 批量直写 ClickHouse + WAL | [治理 §四](../architecture/governance.md) |
| [0006](./0006-test-pyramid-testkit-stateful-fakes.md) | 测试体系改为金字塔 + testkit + 有状态 fake | 分层阈值，禁用 SQLite 冒充 MySQL | [治理 §三](../architecture/governance.md) |
| [0007](./0007-id-string-type-as-truth.md) | ID 类型统一为 string 底层（类型即真相） | `ctype.ID` 底层改 string，R12 守卫 | [契约 §7](../architecture/contracts.md) · [治理 §2.2](../architecture/governance.md) |
| [0008](./0008-dead-letter-replay.md) | 文章搜索投影唯一路径、软删语义与死信重投 | ES 同步只留文章搜索投影 + 软删三层兜底；死信人工触发幂等重投、`unsupported ≠ failed` | [契约](../architecture/contracts.md) |
| [0011](./0011-neutral-glass-visual-system.md) | 中性玻璃视觉系统与首页首屏例外 | 中性石墨阶 + 功能蓝、圆角阶梯、液态玻璃只给导航/控制层、动效档位 C、`--md-*` 正文配色与首屏色带例外 | [GLOSSARY · 语义色 token](../../GLOSSARY.md) |
| [0014](./0014-deco-segment-and-cursor-charm.md) | 装饰配置段、光标挂件与首屏尾迹 | 装饰只放 `deco` 段；12 项挂件参数由单表生成四端；单 rAF + `fps_cap`；首屏尾迹默认自实现 `pixel`、可切 `smoke` | [配置分层](../architecture/configuration.md) · [GLOSSARY · 光标挂件](../../GLOSSARY.md) |
| [0015](./0015-publish-display-switches-and-hot-top-operator-slot.md) | 站点发布/展示开关与热门置顶运营位 | 发布/草稿/展示拆成三个布尔；热门置顶改独立表 + 后台运营页 | [GLOSSARY · 热门置顶](../../GLOSSARY.md) · [配置分层](../architecture/configuration.md) |
| [0016](./0016-reader-rendering-and-cache-strategy.md) | 读者站渲染、正文安全、缓存与计数真相 | SSR 白名单只留 `/` 与 `/article/**`；30s SWR + 匿名 SSR 缓存；私有态独立源；计数只认 `CountLedger`；内联 SVG 两层白名单 | [ADR-0003](./0003-generated-contract-single-source.md) · [GLOSSARY · 计数账本](../../GLOSSARY.md) |
| [0018](./0018-chat-dual-channel-http-write-ws-notify.md) | 私信：双通道 + 发送资格 + 消息中心 | `POST /chat/messages` 事务落库为唯一写通道，WS 只做通知；发送资格失败关闭；`chat_block_models` 经 ADR 授权 | [GLOSSARY · 私信与会话](../../GLOSSARY.md) |
| [0019](./0019-named-outline-trees-as-the-only-shape.md) | 合集/项目：目录树与分组编排 | 两张具名树表 + 具名端点；分组树为实体间唯一顺序真相，`compose` 单事务落库 | [GLOSSARY · 合集目录树 / 项目目录树](../../GLOSSARY.md) · [契约](../architecture/contracts.md) |
| [0020](./0020-config-section-registry-and-named-sections.md) | 配置段注册表与十二段具名化 | 12 段运行时配置收成 `sectionRegistry` 唯一事实源，每段一对具名端点与契约形状；敏感凭据加密落库 | [配置分层](../architecture/configuration.md) · [契约](../architecture/contracts.md) |
| [0021](./0021-runtime-policy-skills.md) | 运行时策略 skill 放仓库根 `skills/` | 启动扫描 frontmatter、正文按需读、缺失/不合规阻断启动；配 `check-skills.mjs` 门禁 | [GLOSSARY · 运行时策略 skill](../../GLOSSARY.md) · [skills/README.md](../../skills/README.md) |
| [0022](./0022-submit-quota.md) | 投稿配额按自然日计数、按提交动作计量 | Redis 日桶 + 26h TTL + 两段式 Lua；上限 `site.article.submit_daily_max` 默认 15、管理员豁免 | [GLOSSARY · 投稿配额](../../GLOSSARY.md) |
| [0023](./0023-quality-gate.md) | 异步发布质量闸门 | 提交立即返回，发件箱异步串行评分；木桶判定（总分过线 + 六项均 ≥ 及格线）+ 温度 0 + 形态硬封顶 + `skills/scoring`；未达标退草稿并通知 | [GLOSSARY · 发布质量闸门](../../GLOSSARY.md) · [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md) |
| [0026](./0026-taxonomy-delete-semantics.md) | 标签与分类的删除语义 | 软删行占住唯一键，重名创建优先恢复；标签以停用为主；分类删前同事务解除文章归属 | [GLOSSARY · 标签 / 分类](../../GLOSSARY.md) |
| [0027](./0027-relation-views-and-remove-fan.md) | 关注关系收成三视图与单向移除粉丝 | `GET /relations?type=follow\|fans\|mutual` + `RelationItem` + `/relations/counts` + `/relations/fans/{id}`；零 DDL | [GLOSSARY · 关系视图](../../GLOSSARY.md) |
| [0028](./0028-ai-daily-quota.md) | AI 每日额度按场景、按人、按自然日 | 具名场景上限（0=不限）；出站 `Chat`/`ChatStream` 收费，多步/智能体入口预扣一次；Redis Lua 原子预占、失败关闭 | [GLOSSARY · AI 每日额度](../../GLOSSARY.md) · [AI 接入](../architecture/ai-integration.md) |
| [0029](./0029-admin-nav-three-levels-and-site-split.md) | 后台菜单多级化、站点配置分组与单组件切片归属 | 处置归「审核」、生产规则归「站点配置 → 内容修改与发布」、AI 归 4 个互斥单组件子页；单源路由对账 | [GLOSSARY · 后台信息架构](../../GLOSSARY.md) · [ADR-0020](./0020-config-section-registry-and-named-sections.md) |
| [0032](./0032-content-filter.md) | 全局内容过滤与评论管理 | 第 11 段 `content_filter`（无公开读）；七文本面落库前 AC+影子串过滤，昵称/用户名命中拒收；两层白名单与必需类目红灯；评论审核退场 + 后台评论管理与行内删除 | [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md) · [词表声明](../third-party/content-filter-wordlist.md) · [GLOSSARY · 内容过滤](../../GLOSSARY.md) |
| [0033](./0033-captcha-configurable-and-redis-store.md) | 验证码策略：邮箱发码明确拒绝与图形验证码可配置 | 邮箱发码不静默、前端只写用途名；第 12 段 `captcha` 管参数与 4 入口闸门，越界报错；Redis `GETDEL` 原子校验、公开只读 `login_capabilities` | [ADR-0020](./0020-config-section-registry-and-named-sections.md) · [配置分层](../architecture/configuration.md) · [GLOSSARY · 图形验证码](../../GLOSSARY.md) |
| [0034](./0034-image-display-styles-and-audit-gate.md) | 图片上传前定形、展示样式与审核闸门 | 封面 16:9 / 头像 1:1 前端手写 canvas 定形，不存取景参数；单一入库点、七态契约枚举、三条通道单调升级、未过审不给地址、`?imageInfo` 首位签名 + 字节兜底 | [GLOSSARY · 图片与审核](../../GLOSSARY.md) |
| [0037](./0037-publish-chain-gates-and-serial-filtering.md) | 发布链路串行化、风险分流与三道闸门可配置 | 关键词 → 质量 → AI 合规串行短路；`article_risk_models` 三档合规与 `pending_review` 风险分流；`score_enabled` / `ai_compliance_enabled` / `ai_failure_action` 分层开关与聚合落库 | [ADR-0023](./0023-quality-gate.md) · [ADR-0032](./0032-content-filter.md) · [GLOSSARY · 发布链路](../../GLOSSARY.md) |
| [0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) | 捏捏（Jelly）常驻形态与 AI 智能体架构 | 根壳层全用户页常驻软面板 + 右边缘把手（关面板不中断生成）；三层模型路由、无状态 `eino` Graph + 8 只读工具、白名单前端动作与受控 DOM 兜底、`localStorage` + Redis Stream 5 分钟续传 | [AI 智能体设计](../architecture/ai-agent-design.md) · [AI 接入](../architecture/ai-integration.md) · [GLOSSARY · AI](../../GLOSSARY.md) |

### 历史编号去向（兼容代码注释查阅）

- **已并入现行 ADR**：`0001` → [0002](./0002-vertical-modules-and-composition-root.md) · `0009` → [0008](./0008-dead-letter-replay.md) · `0010` → [0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) · `0012` → [0033](./0033-captcha-configurable-and-redis-store.md) · `0013` → [0034](./0034-image-display-styles-and-audit-gate.md) · `0017` → [0016](./0016-reader-rendering-and-cache-strategy.md) · `0024`/`0025` → [0037](./0037-publish-chain-gates-and-serial-filtering.md) · `0030` → [0023](./0023-quality-gate.md) · `0031` → [0014](./0014-deco-segment-and-cursor-charm.md) · `0036` → [0032](./0032-content-filter.md)
- **0035 预留**：「违规计分与申诉」在代码中有十余处注释引用 `ADR-0035`，补写时沿用 0035。

## 新增 / 修改 ADR 的规则

1. **编号**：四位补零，向当前最大值 +1 递增（或补写预留号 0035）。
2. **命名**：`NNNN-短横线小写英文.md`，标题写「决策」而不是「问题」。
3. **状态**：`提议` / `已接受` / `已交付` / `已否决`。**同一主题前后冲突只保留一篇**：直接按现行结论重写正文，不留「补丁」「实施情况」「后续修订」尾段，不留 `已取代` 占位文件；历史查 git。
4. **固定结构**：`# ADR-NNNN：<标题>` → 元信息（状态/日期/来源）→ `## 背景与问题` → `## 决策` → `## 理由与已否决方案` → `## 代价 / 不做什么` → `## 当前生效约束`（不得为空）→ `## 相关代码与文档`。
5. **登记**：新增或合并后同步更新本索引表。
