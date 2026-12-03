# 文档地图

本仓库文档按「入口 → 架构/规则 → 决策 → 运行时策略 → 术语 → 待办」组织。正文中文，文件名使用 ASCII kebab-case。

## 目录

| 路径 | 内容 | 什么时候看 |
| --- | --- | --- |
| [根 `README.md`](../README.md) | 项目架构概览、快速开始、后台配置、本地开发与运维手册 | 起服务、配置、发版、排障 |
| [根 `AGENTS.md`](../AGENTS.md) | Agent 分支/CI、门禁红线、小机部署与技能配置摘要 | Agent 协作与发版前 |
| [根 `GLOSSARY.md`](../GLOSSARY.md) | 领域词汇表 | 命名、写 issue / ADR 前 |
| [`architecture/`](./architecture/) | 现行架构与治理：`overview` / `governance` / `contracts` / `configuration` / `ai-integration` / `ai-agent-design` | 改代码前 |
| [`adr/`](./adr/) | 26 条现行决策（ADR-0002–0038，历史合并去向见索引）；回答「为什么这样定、否决了什么、当前生效约束」 | **改规则或选型前先读** |
| [`agents/`](./agents/) | 工程技能配置：issue tracker、triage 标签、domain docs 消费规则 | 换 issue 工具 / 改标签 / 接新技能 |
| [`third-party/`](./third-party/) | 内容过滤上游词表（`houbb/sensitive-word-data`）的 Apache-2.0 许可与改动 NOTICE、复现步骤 | 维护/导入敏感词表或合规核查 |
| [`TODO.md`](./TODO.md) | 待办与想法池（未排期） | 选题 / 排期 |
| [根 `skills/`](../skills/README.md) | 后端运行时加载的产品策略文本（捏捏口吻、文章评分、合规机审） | 调整线上 AI 话术与机审口径 |
| [`scripts/perf/README.md`](../scripts/perf/README.md) | 读者站 Playwright 性能测量脚本说明（按需手动跑，不进 CI） | 做读者站性能验收时 |

## 分工与维护规则

- **决策 → `adr/`**：同一主题只保留一篇权威 ADR，正文直接写现行结论，不留补丁/实施记录/修订尾段或 `已取代` 占位文件；历史查 git。
- **现行规则与设计 → `architecture/`**：只写「现在是什么、必须遵守什么」；硬约束总表见 `overview.md` §六。
- **术语 → `GLOSSARY.md`**：概念释义与代码落点（词条 = 概念，ADR = 决策）。
- **待办 → `TODO.md`**：未排期的想法；排期后进 issue tracker。
- **过程与历史**（复盘、临时计划、性能快照、v1 归档）不单设目录，需要时查 git 历史。
- 文档链接一律用相对路径；重命名或删除文档时同步 `git grep` 全仓引用。
