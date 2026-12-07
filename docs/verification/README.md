# 验证、减码与性能提速总路线图

> **这份文档是什么**：父 Spec [#560](https://github.com/Jenlybein/NewblogX/issues/560)（2026-12-07 `/grill-with-docs` 四轮访谈 Q1–Q26）敲定的四阶段工程总纲与目录契约。  
> **什么时候翻它**：启动阶段①–④任意子 PR、维护 `invariants.yaml` / `bug-ledger.yaml` / `benchmarks.md` / `tla/`，或核对减码/提速口径与验收门槛时。

关联 ADR：
- [ADR-0003：前后端契约以代码生成为单一来源（`openapi.d.ts` 构建期派生）](../adr/0003-generated-contract-single-source.md)（`已交付`，原 ADR-0039 已并入并物理删除）
- [ADR-0040：分层形式化验证、历史缺陷属性测试与双档门禁](../adr/0040-formal-verification-and-dual-tier-property-testing.md)（`已交付`）
- [ADR-0041：生产镜像改由 CI 预构建推送国内 OCI 仓库](../adr/0041-ci-prebuilt-production-images-via-oci-registry.md)（`已交付`）

---

## 一、核心原则与总顺序

四项目标存在天然张力（提速常加代码、属性测试与形式化规约加验证代码、减码在删代码），因此**严禁单 PR 大爆炸**，严格按「**安全网先行，再动刀瘦身，最后压榨性能**」分阶段独立分支/PR 推进（全部经 `main` PR + CI 必过检查合并，见 [AGENTS.md](../../AGENTS.md)）：

```text
阶段① 隐式不变量盘点与形式化验证（建数学与协议安全网）
  ↓
阶段② 历史缺陷台账与属性测试（建回归安全网）
  ↓
阶段③ 安全减码（先吃干无损删减，缺口列 ADR / 功能菜单）
  ↓
阶段④ 五赛道性能提速（先快反馈循环，再打生产热点）
```

---

## 二、基线快照（`main @ 921b68c7`，2026-12-07）

> 以下文本行数**排除**二进制文件（如 `backend/` 下的 `.xdb`）；lockfile 不计入。

| 分类 | `backend/` | `frontend/` | `frontend_admin/` | 其他 | 合计 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 手写生产代码（`.go`/`.ts`/`.vue`/`.js`/`.mjs`/`.css`/`.scss`） | 106,040 | 62,806 | 37,872 | `scripts/` 14,532 | **221,250** |
| 测试代码 | 76,849 | 53,654 | 18,112 | — | **148,615** |
| 自动生成契约（`swagger.json` / `openapi.d.ts`） | 19,252 | ~12,789 | ~12,789 | — | **~44,830** |
| 全仓追踪文本总计（含 `deploy/` 1,899、`docs/` 6,612 及 SQL/YAML 等） | 224,613 | 129,571 | 68,881 | 23,043 | **446,108** |

- **后端代码重心**：`article`（48,688 行）+ `platform`（42,071 行）+ `ai`（21,214 行）合计占后端 Go 代码 **61.2%**。
- **现有基准 / 属性测试 / 模糊测试**：全仓均为 **0**。
- **v2 历史语料**（v2 重建过 `.git`，见 [overview.md](../architecture/overview.md) §四.8）：**767 条提交**（明确 `fix`/修复类约 202–208 条，另含混带修复的 `feat:`/`refactor:`）；GitHub 已关闭 Issue **84 条**（注意 `label:bug` 为 **0**，必须按语义全量筛查）、未关闭 Issue **25 条**（不计入已修复缺陷）、PR 至 `#559`。
- **PR CI 实测耗时**：近期成功 PR 全程 **4m 14s–6m 07s**（`main` push 跳过为 6s）。
- **本机验证运行时**：OpenJDK **25.0.5 LTS**、`npx`/`pnpm`、Docker、Cargo、Python 已就绪；`tla2tools.jar` 待阶段①钉版本引入 `scripts/tool-versions.env`。

---

## 三、本目录产物布局（目标态）

```text
docs/verification/
├── README.md           # 本文：总路线图与口径契约
├── invariants.yaml     # 三态隐式不变量台账（已交付：82 条，68 已证明 / 14 已证伪 / 0 不可判定）
├── bug-ledger.yaml     # 去重历史缺陷台账（已交付：273/273 bound，--strict-bugs 硬门禁）
├── slimming-report.md  # 阶段③减码双口径终验报告与 −50% 缺口取舍菜单（已交付：T15）
├── proofs/             # 纯领域逻辑结构归纳与演绎证明
├── counterexamples/    # 最小可复现反例归档（含修复前历史反例与未决边界项）
├── benchmarks.md       # 基准环境、基线数据与优化前后 benchstat/压测对比
└── tla/                # 9 份 TLA+ 规约（*.tla）、PR 配置（*.cfg）与 Nightly 扩界配置（nightly/*.cfg，tla2tools.jar v1.7.4）
```

---

## 四、四阶段详细口径与验收标准

### 阶段①：隐式不变量盘点与形式化验证（[ADR-0040](../adr/0040-formal-verification-and-dual-tier-property-testing.md)）

- **分层验证**：
  1. **并发协议与跨模块状态机 → TLA+ / TLC（`tla2tools.jar`）**：下表 8 组全部纳入清单，按风险分 PR 逐个交付。
  2. **纯领域代数 / 解析 / 合并 / 过滤规则 → 结构归纳/演绎证明 + `rapid` / `go test -fuzz` / `fast-check` 反例搜索**。
  3. **代码结构 / 类型 / 契约 / DDL 不变量 → 编译期类型约束、`archcheck` AST 规则、`migrate_roundtrip_test`**。
- **8 组 TLA+ 核心建模协议**：

| # | 协议范围 | 关键不变量示例 | 关联 ADR |
| --- | --- | --- | --- |
| 1 | 文章发布合规链 + `quota-deferred review` + 24h 兜底扫描 | 关键词非放行必短路；`pending_review` 终必达终态；延迟重审与兜底扫描并发不丢任务/不双重转人工 | 0023 / 0025 / 0028 / 0030 / 0037 |
| 2 | `outbox` 同事务落库 + `outboxrelay` 重试退避 + `cdc_dead_letter` 重投 | 业务提交与事件落库原子性；`unsupported` 不改状态与 `retry_count`；终态无悬挂 | 0008 |
| 3 | `CountLedger` 并账 + `PUT /digg` 幂等 + 30s SWR/匿名 SSR 缓存 | 私有态永不进匿名 SSR 与共享 SWR；同态 `digg` 幂等无副作用；并账覆盖不累积漂移 | 0016 |
| 4 | `RunHub` 异步运行态 + Redis Stream `XRANGE` 补流 + `action_id`/DOM `snapshot_id` | 补流与内存扇出交界不丢终态；第 3 档写动作必经确认；陈旧 `snapshot_id` 必拒；单用户锁防误删 | 0038 |
| 5 | `ai daily quota` 动作级预扣（`BillingPrecharged`）+ 失败关闭 | 多步动作（评分/智能体）单次只扣 1；额度故障必拒放行；管理员与 `user_id=0` 豁免规则一致 | 0028 |
| 6 | `image-ref` 引用账本 + 孤儿图 GC 窗口 + 图片七态审核终局 | `block` 为终局态；三结论通道取最严；未过审不暴露可见 URL；GC 不误删在用图 | 0034 |
| 7 | `RuntimeConfigService.Mutate` 原子写 + `SensitivePlaceholder` 脱敏回写 | `"******"` 永不作为真密钥落库；多段修改同事务原子可见；`Provider` 闭包无陈旧拷贝 | 0020 |
| 8 | `captcha` `GETDEL` 一次性消费 + 私信双通道 HTTP 写/WS 通知与 `msgid` | 图形码不可重放；写消息以 HTTP 事务为唯一真相；排序与水位不依赖派生主键大小 | 0018 / 0033 |

- **`invariants.yaml` 最小字段契约**：`id`、`module`、`statement`、`tier`（`tla` / `deductive+property` / `static`）、`status`（`已证明` / `已证伪` / `不可判定`）、`assumptions`、`bounds`、`evidence_ref`、`counterexample_ref`（仅 `已证伪` 必填）、`resolution`。
- **反例分级处置**：证伪后先登记最小反例与失败用例；**数据损坏 / 越权 / 额度与安全泄露**当期修复；若代码行为本就合理、仅隐式假设过强（如 ADR-0016 §10 接受并账瞬间单次双算），则修订规约与文档。
- **验收**：工具版本钉入 `scripts/tool-versions.env`；台账校验脚本接入 `scripts/gates/gates.json`（含 `verify-gates.sh` 演练）；PR 档 TLC 增量与属性测试合计 ≤ 30s。

---

### 阶段②：历史缺陷台账与属性测试（[ADR-0040](../adr/0040-formal-verification-and-dual-tier-property-testing.md)）

- **语料边界**：v2 全部 767 条提交（含混带修复的 `feat`/`refactor`）+ 84 条已关闭 GitHub Issue（**按语义筛查**）+ 已合并 PR（`#1`–`#559`）+ [AGENTS.md](../../AGENTS.md) 事故记录，去重落盘 `bug-ledger.yaml`；**不含** 25 条未关闭 open Issue，不追溯已销毁的 v1 旧 `.git`。
- **升级与分类规则**：
  - 凡存在有意义输入域（解析、状态机、并发、配置合并、过滤、边界）的已修复缺陷，即使已有 1–2 个具体例子单测，一律升级为真正的属性测试（Go `pgregory.net/rapid` + 关键解析器 `go test -fuzz`；前端 `fast-check`；数据库侧遵守硬约束 D6 真 MySQL），原具体例子收编进语料/固定用例。
  - 布局/CSS 溢出、Nuxt 水合时机、打包差异、容器 OOM 等**不可属性化**缺陷，严禁硬套 `forAll`；必须在台账注明 `non_property_reason`，转为确定性回归测试、静态检查或 `verify-gates.sh` canary。
- **`bug-ledger.yaml` 最小字段契约**：`id`、`sources`（commit / PR / issue / doc）、`summary`、`module`、`classification`（`property` / `fuzz` / `deterministic_regression` / `gate_canary`）、`non_property_reason`（非属性类必填）、`test_ref`、`status`。
- **双档 CI**：PR 跑固定 seed 有界迭代 + `testdata/fuzz` 语料回放；nightly workflow 跑高样本随机 seed 与长时 fuzz。
- **验收**：`bug-ledger.yaml` 100% 绑定可执行测试/canary，门禁脚本核验无悬空条目与空引用。

---

### 阶段③：安全减码（[ADR-0003](../adr/0003-generated-contract-single-source.md) · 已交付，终验见 [slimming-report.md](./slimming-report.md)）

- **减码双口径与可复现统计工具**：主口径为**全仓 git 追踪文本行**（排除二进制 `.xdb`/图片/字体与 JS lockfile），辅口径单列**手写生产代码净行数**与角色完全划分；统一由零依赖脚本 [`scripts/measure-loc.mjs`](../../scripts/measure-loc.mjs)（`--self-test` 守卫分桶守恒）经 `git ls-tree` + `git cat-file --batch` 确定性复算。
- **三难冲突优先级**：严格守住 **「零功能破坏」+「现行硬约束（A1–A12、`archcheck` R1–R13 基线 0、两端解耦、D8 覆盖率、273/273 缺陷绑定）」**；不静默裁剪功能，也不放宽架构约束。
- **阶段③交付汇总（`T12` + `T13` + `T14` + `T15`，复现命令 `node scripts/measure-loc.mjs --ref 921b68c7 --ref 26565436 --ref 83dce26b --ref HEAD`；T14 误删的 10 份历史性能基线快照 4,831 行已从 `main` 原样恢复，不计入阶段③无损减码）**：

| 指标 | 基线 `921b68c7` | 阶段①②后 `26565436` | 阶段③原始 `83dce26b` | Spec #560 终态 `HEAD` | 阶段③纠偏纯无损净减 *(不含 4,831 基线)* | 终态相对基线 (`921b68c7 → HEAD`) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| **全仓追踪文本合计（主口径）** | **459,005** | **494,715** | **455,101** | **471,006** | **-34,783 (-7.03%)** | **+12,001 (+2.61%)** |
| **手写生产代码小计（辅口径）** | **216,072** | **219,582** | **218,276** | **222,731** | **-1,306 (-0.59%)** | +6,659 (+3.08%) |
| 测试代码（含 `testkit` / `apptest` / `testdata`） | 173,807 | 191,438 | 183,594 | 189,422 | -7,844 (-4.10%) | +15,615 (+8.98%) |
| 自动生成契约（`swagger.json` / `openapi.d.ts`） | 44,830 | 44,830 | 19,252 | 19,252 | -25,578 (-57.06%) | -25,578 (-57.06%) |
| 形式化与验证产物（`docs/verification/`） | 0 | 13,616 | 13,617 | 14,388 | +1 (+0.01%) | +14,388 (—) |
| 文档 / 部署 / 配置 / 其他 | 24,296 | 25,249 | 20,362 | 25,213 | -56 (-0.22%) *(+4,831 已恢复)* | +917 (+3.77%) |

- **已交付子票**：
  1. **T12**（[#572](https://github.com/Jenlybein/NewblogX/issues/572)，并入 [ADR-0003](../adr/0003-generated-contract-single-source.md)）：两端 `openapi.d.ts` 改构建期派生移出 git（−25,578 生成契约行，净减 **−24,710 行**，护住 Docker 依赖缓存层，改写 canary §6）。
  2. **T13**（[#573](https://github.com/Jenlybein/NewblogX/issues/573)）：后端无损瘦身（净减 **−8,134 行**：生产 Go −1,764 行去死包/重复 helper/薄壳包装；测试 −6,370 行清旧重复 `backend/test/` 并表驱动收拢，守住 D8 覆盖率与 273/273 缺陷绑定）。
  3. **T14**（[#574](https://github.com/Jenlybein/NewblogX/issues/574)）：双端与 `scripts/` 无损瘦身（纠偏净减 **−1,939 行** + lockfile −302 行：根除 `frontend_admin → frontend` 跨 app import 与 CI 冗余安装步骤、删除 `@fontsource/noto-sans-sc` 等 6 个未用依赖、删死模块 `projectAdmin.ts`、收拢 NaiveUI 测试桩；原提交误删的 10 份历史 `scripts/perf/baselines/*` 快照 4,831 行已从 `main` 恢复）。
  4. **T15**（[#575](https://github.com/Jenlybein/NewblogX/issues/575)）：交付 `scripts/measure-loc.mjs`、清理 `nightly-verification.yml` 残留读者站安装步骤、完成全组门禁终验，并在 [slimming-report.md](./slimming-report.md) 给出终态距 −50% 目标上限（`229,503` 行，仍差 **−241,503 行**；对照初期 `446,108` 口径上限 `223,054` 行）的 **Part A（7 项架构/ADR 修订）与 Part B（16 项可选功能下线）** 量化取舍菜单供维护者逐条拍板。

---

### 阶段④：五赛道性能提速（[ADR-0041](../adr/0041-ci-prebuilt-production-images-via-oci-registry.md)）

- **交付顺序**（先快反馈循环，再打生产热点）：
  1. **赛道 1 · CI 与本地门禁**（基线 PR 4m 14s–6m 07s；已授权按需调整 job/分片结构，**变更 job 名必须同步更新 GitHub 分支保护 20 项必过列表**）。注：runner 启动下限约 10–15s，按物理极限压榨。
  2. **赛道 2 · 生产镜像构建与部署**（实施 [ADR-0041](../adr/0041-ci-prebuilt-production-images-via-oci-registry.md)：GitHub Actions 预构建 `linux/amd64` 推送参数化国内 OCI 仓库，默认示例腾讯云 TCR，彻底消除 3.6G 内存 OOM）。
  3. **赛道 3 · 后端核心 HTTP 读路径与纯计算热点**（文章详情/列表、评论、搜索、Markdown/公式渲染、`content_filter`、ES 文档投影）。
  4. **赛道 4 · 读者站 Nuxt SSR 首屏渲染与客户端水合**（对照 [ADR-0016](../adr/0016-reader-rendering-and-cache-strategy.md) 验收口径与 Playwright 探测）。
  5. **赛道 5 · 异步 CDC 与日志管道**（`river` / `image-ref` 全量转储与投影回放、`outboxrelay`、`platform/log`）。
- **语义红线与授权边界**：
  - **强一致 / 安全红线（绝不降级）**：鉴权与会话、`captcha` `GETDEL` 一次性、`ai daily quota` 失败关闭、`outbox` 同事务、`PUT /digg` 幂等与写响应回填权威计数、合规审核拦截。
  - **零语义变更直接授权**：SQL 改写、消除 N+1、批读（`HMGET` 管道）、`singleflight`、对象池/预分配、减少重复解析与序列化，以及**按 A1 零 DDL 口径新增 MySQL 二级索引**（走 `-db` 幂等通道，不改既有列名/类型/列顺序）。
  - **需逐项开 ADR 确认**：任何可能引入陈旧度的**后端只读缓存**，或突破 [ADR-0016](../adr/0016-reader-rendering-and-cache-strategy.md) 现行边界的改动（拉长 30s TTL、跨进程失效、CDN/边缘缓存等）。
- **基准与压测口径**：纯计算热点使用 Go `testing.B`（`benchstat` 对比 ns/op、B/op、allocs/op）；HTTP 读路径与 CDC 使用本地 Docker 真 MySQL / Redis / ES 固定种子数据集压测（遵守 D6 不假 Safe），结果统一归档至 `docs/verification/benchmarks.md`，**严禁直打线上生产机**。
