# ADR-0040：分层形式化验证、历史缺陷属性测试与双档门禁

- 状态：已交付
- 日期：2026-12-07
- 来源：父 Spec [#560](https://github.com/Jenlybein/NewblogX/issues/560) · `/grill-with-docs` 设计访谈（2026-12-07，Q1 / Q6–Q11 / Q17–Q19）

## 背景与问题

仓库当前（`main @ 921b68c7`）已有约 **148.6k 行**测试代码与 14 道门禁 canary，但存在两处结构性空白：

1. **属性测试与模糊测试为 0**：全仓无 `Benchmark`、`Fuzz`、`rapid`、`gopter`、`testing/quick` 或 `fast-check`。v2 重建 `.git` 后的 **767 条提交**（约 202–208 条明确 `fix`/修复提交，另有若干 `feat:`/`refactor:` 混带修复）、**84 条已关闭 GitHub Issue**（注意 `label:bug` 计数为 **0**，按标签过滤会漏检全部 Issue）、已合并 PR（至 `#559`）及 [AGENTS.md](../../AGENTS.md) 登记的线上事故，大多只靠单个具体例子单测或人工记忆防回归。
2. **跨模块与并发隐式不变量缺少形式化检验**：诸如发布合规链与 `quota-deferred review`、`outbox` 与 `cdc_dead_letter`、`CountLedger` 并账与 30s 缓存隔离、`RunHub` `XRANGE` 补流、图片七态审核终局等规则分散在多模块与异步边界中，普通单测难以穷举调度交错。同时本机无 Lean/Dafny/Z3 等工具，但已预装 **OpenJDK 25.0.5 LTS**（CI `ubuntu-latest` 亦预装 Java）。

另一方面，近期 PR 全量 CI 耗时 **4m 14s–6m 07s**，若把高样本随机属性测试与长时 fuzz 直接塞进 PR 门禁，会引入偶发红灯并拖慢研发反馈。

## 决策

### 1. 统一目录与机器可读台账（`docs/verification/`）

所有验证资产收敛于 `docs/verification/`，供 `scripts/gates/` 机械校验完整性（杜绝「口头覆盖」与「假绿」）：

- `docs/verification/invariants.yaml`：**不变量台账（Invariant Ledger）**，三态枚举 `已证明` / `已证伪` / `不可判定`，每条必须登记唯一 ID、所属模块、验证层级、前置假设与模型边界，以及证据引用（`.tla` 模型 / 证明节 / `archcheck` 规则 / 测试名 / 最小反例）。当前已登记 **82 条**（`已证明 64 / 已证伪 18 / 不可判定 0`；按层级：`tla 67` / `deductive+property 10` / `static 5`），已证伪项与修复前反例 trace 均归档于 `docs/verification/counterexamples/`。
- `docs/verification/bug-ledger.yaml`：**历史缺陷台账（Bug Ledger）**，基于 v2 全部 767 条提交（含混带修复的 `feat`/`refactor`）、84 条已关闭 GitHub Issue（**按标题与正文语义筛查**，不依赖 `label:bug`）、已合并 PR 与 [AGENTS.md](../../AGENTS.md) 线上事故去重生成；**未关闭的 open Issue 属未修复缺陷，不纳入本台账**。当前 **273/273 条全部 `bound`（0 `pending`）**（`T8=57 / T9=76 / T10=97 / T11=43`；`property 118` / `fuzz 9` / `deterministic_regression 88` / `gate_canary 58`）。
- `docs/verification/tla/*.tla` 与 `*.cfg`：**9 份** TLA+ 规约与有界 TLC 模型配置（第 ⑧ 组拆分为 `captcha_getdel` 与 `chat_dual_channel`）。
- `docs/verification/proofs/`：纯领域逻辑结构归纳/演绎证明文档。
- `docs/verification/benchmarks.md`：性能基线与优化前后对比归档。

### 2. 隐式不变量三层验证与反例分级处置

按不变量性质匹配最强的工程可落地证明手段，**禁止把普通单测包装成「形式化证明」**：

1. **并发协议与跨模块状态机 → TLA+ / TLC 模型检验**：采用单文件 `tla2tools.jar`（已钉版本 **`v1.7.4`** 与 SHA256 于 `scripts/tool-versions.env`），复用 OpenJDK / CI Java 做有界显式状态穷举与确定性反例 trace 生成。8 组核心协议落地为 **9 份** TLA+ / TLC 模型（全部 0 违例通过）：
   - ① 文章发布合规链 + `quota-deferred review` + 24h 兜底扫描（ADR-0023 / 0025 / 0028 / 0030 / 0037）
   - ② `outbox` 同事务落库 + `outboxrelay` 重试退避 + `cdc_dead_letter` 人工重投（ADR-0008）
   - ③ `CountLedger` 增量并账 + `PUT /articles/{id}/digg` 幂等目标态 + 30s SWR/匿名 SSR 私有态隔离（ADR-0016）
   - ④ `RunHub` 异步运行态 + Redis Stream `XRANGE` 补流 + `action_id`/DOM `snapshot_id` 防重（ADR-0038）
   - ⑤ `ai daily quota` 动作级预扣（`BillingPrecharged`）+ 失败关闭（ADR-0028）
   - ⑥ `image-ref` 引用账本 + 孤儿图 GC 窗口 + 图片七态审核终局与三通道取最严（ADR-0034）
   - ⑦ `RuntimeConfigService.Mutate` 多段原子落库 + `SensitivePlaceholder`（`"******"`）脱敏/回写 + `Provider` 闭包现读（ADR-0020）
   - ⑧ `captcha` `GETDEL` 一次性消费 + 私信双通道 HTTP 写 / WS 通知与 `msgid`（ADR-0018 / 0033）
2. **纯领域代数 / 解析 / 合并 / 过滤规则 → 演绎证明 + 高样本反例搜索**：书面给出结构归纳/演绎证明（显式列前置假设），并用 `pgregory.net/rapid`、`go test -fuzz` 或 `fast-check` 做反例搜索。
3. **代码结构 / 类型 / 契约 / DDL 不变量 → 编译期与 AST 守卫**：固化为 Go/TS 类型约束、`archcheck` AST 规则或 `migrate_roundtrip_test`。

**反例分级处置**：证伪某条不变量后，必须先在 `invariants.yaml` 登记最小可复现反例并补失败用例；**数据损坏 / 越权 / 额度与安全泄露**类反例当期立项修复；若现有代码行为本就合理、仅隐式假设过强（如 [ADR-0016](./0016-reader-rendering-and-cache-strategy.md) §10 明确接受并账瞬间单次不累积双算），则修订规约、台账假设与文档。

### 3. 历史缺陷属性测试与不可属性化分类

- **测试依赖**：Go 侧引入 `pgregory.net/rapid` 并对关键解析器补原生 `go test -fuzz`；两端前端 TS 引入 `fast-check`。涉及 SQL / 锁 / JSON 函数的属性测试仍严格遵守硬约束 D6（真 MySQL，禁用 SQLite 冒充）。
- **已有单测升级**：对于已自带 1–2 个具体例子单测的历史缺陷，只要存在有意义的输入域（解析、状态机、并发、配置合并、过滤、边界计算），一律升级为真正的属性测试，原具体例子收编进 `testdata/fuzz` 语料或固定回归用例（并可收拢冗余样板单测）。
- **不可属性化诚实落点**：无合理随机输入域的缺陷（CSS 布局溢出、Nuxt 水合时机、Alpine 包名差异、Docker 3.6G 内存 OOM 等）**严禁硬套 `forAll` 制造假属性测试**；必须在 `bug-ledger.yaml` 写明不可属性化原因，并绑定对应层的确定性回归测试、静态检查或 `verify-gates.sh` canary。

### 4. 双档 CI 执行（PR 有界 / Nightly 深度）

- **PR 门禁档（增量目标 ≤ 30s，100% 可复现）**：跑固定 seed 的有界属性测试（`rapid` / `fast-check`）、`testdata/fuzz` 语料库确定性回放、9 份有界状态空间 TLC 检验，以及 `node scripts/check-verification.mjs --tla --strict-bugs`（100% 绑定、零 `pending`、零悬空符号引用硬门槛，由 `scripts/gates/gates.json` 的 `verification` 门禁与 `scripts/verify-gates.sh` §3 人造违规自检守卫）。
- **Nightly 深度档（[`.github/workflows/nightly-verification.yml`](../../.github/workflows/nightly-verification.yml) 定时 + `workflow_dispatch`）**：跑高样本随机 seed 属性测试、长时 `go test -fuzz` 与统一 `verification` 门禁；一旦发现新反例，须将最小化输入固化回仓库语料库后再修复。

## 理由与已否决方案

- **已否决：全量采用 Lean 4 / Dafny 定理证明器**。需把 Go/TS 核心语义手工重写为证明语言，投入极高且仍存在模型与实现的语义鸿沟。
- **已否决：采用 Quint（`@informalsystems/quint`）作为唯一模型检验器**。语法更现代，但其符号检验 `verify` 依赖额外 Apalache 后端服务；相比之下 `tla2tools.jar` 单文件即可在现有 JDK 25 与 CI 预装 Java 上稳定跑显式状态穷举。
- **已否决：仅按 Go 原生有界状态探索器替代 TLA+**。缺乏标准时序活性（liveness / fairness）检验表达能力，跨模块异步协议（如 24h 兜底扫描、outbox 重投）不易抽象。
- **已否决：PR 每次跑高样本随机 seed**。会拖慢 PR CI 并制造不可复现的偶发红灯（flaky，违反硬约束 D10）。
- **已否决：零新测试依赖（仅用 `testing/quick`）**。`testing/quick` 已冻结且缺乏自动 shrinking（反例最小化）与状态机建模能力。

## 代价 / 不做什么

- **代价**：引入 `tla2tools.jar`、`pgregory.net/rapid`、`fast-check` 三项验证依赖；TLA+ 模型与 Go 实现之间仍需通过人工评审和对应属性/状态机测试维持一致性；两份 YAML 台账需随 PR 维护。
- **不做什么**：不追溯已销毁的 v1 旧 `.git` 历史；不把尚未修复的 open Issue 塞入 `bug-ledger.yaml` 阻塞合入；不在 PR 档用无界状态空间或高样本随机 seed 拖慢反馈循环；对 18 条已证伪且无当期安全/数据损坏风险的边界项保留显式反例与前提说明，不强行静默掩盖。

## 当前生效约束

1. `tla2tools.jar` 版本（当前 `v1.7.4`）与 SHA256 必须登记在 `scripts/tool-versions.env`（单一来源），禁止在 CI 与本地脚本各写一份版本字面量。
2. `docs/verification/invariants.yaml` 中每条不变量只能取 `已证明` / `已证伪` / `不可判定` 三态之一，必须声明前置假设、模型边界与证据引用；`已证伪` 必填真实存在的 `counterexample_ref`，`已证明` 必须为 `null`（修复前历史反例归档在 `evidence_ref`）。
3. `docs/verification/bug-ledger.yaml` 必须保持 100% 绑定可执行测试、部署配置断言或门禁 canary（`--strict-bugs` 硬门禁禁止任何 `pending`、缺失/悬空引用或缺失 `non_property_reason`），禁止空壳属性测试。
4. PR 门禁中的属性测试必须固定 seed、有界迭代，`go test -fuzz` 只做语料回放；高样本随机探索与长时 fuzz 只放 [nightly-verification.yml](../../.github/workflows/nightly-verification.yml)。
5. 涉及数据库行为的属性测试仍须跑真 MySQL（`//go:build integration` + testcontainers），禁止用 SQLite 冒充（硬约束 D6）。
6. 凡新增或调整 CI job 名/分片数，必须同步更新 GitHub 分支保护必过状态检查列表（[AGENTS.md](../../AGENTS.md)）。

## 相关代码与文档

- 路线图与台账：[验证与提速路线图](../verification/README.md) · [invariants.yaml](../verification/invariants.yaml) · [bug-ledger.yaml](../verification/bug-ledger.yaml)
- 门禁与工作流：[check-verification.mjs](../../scripts/check-verification.mjs) · [infra-regressions.test.mjs](../../scripts/deploy-config/infra-regressions.test.mjs) · [nightly-verification.yml](../../.github/workflows/nightly-verification.yml)
- 词汇表：[GLOSSARY · 质量与门禁](../../GLOSSARY.md)
- 治理与工具版本：[governance.md](../architecture/governance.md) · [scripts/tool-versions.env](../../scripts/tool-versions.env) · [scripts/gates/gates.json](../../scripts/gates/gates.json)
- 核心建模协议 ADR：[ADR-0008](./0008-dead-letter-replay.md) · [ADR-0016](./0016-reader-rendering-and-cache-strategy.md) · [ADR-0018](./0018-chat-dual-channel-http-write-ws-notify.md) · [ADR-0020](./0020-config-section-registry-and-named-sections.md) · [ADR-0028](./0028-ai-daily-quota.md) · [ADR-0030](./0030-async-quality-gate.md) · [ADR-0033](./0033-captcha-configurable-and-redis-store.md) · [ADR-0034](./0034-image-display-styles-and-audit-gate.md) · [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md) · [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md)
