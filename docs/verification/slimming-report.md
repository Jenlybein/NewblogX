# 阶段③ 减码双口径终验报告与 −50% 缺口取舍菜单（T15 / #575）

> **这份文档是什么**：父 Spec [#560](https://github.com/Jenlybein/NewblogX/issues/560) 阶段③（`T12` / `T13` / `T14` / `T15`）的最终减码复算、三里程碑双口径对比、全套门禁终验结论，以及面向维护者拍板的「−50% 缺口取舍菜单」。  
> **红线声明**：阶段③全程严格守住 **零功能破坏、零 ADR / 硬约束松动、零覆盖率门槛下降、零静默裁剪**。下文第五节取舍菜单中的每一项架构修订与功能下线均**未执行**，全部等待维护者逐条拍板并另立 ADR / Issue 后实施。

关联文档：
- [总路线图与口径契约](./README.md) · [性能基准对比](./benchmarks.md) · [领域词汇表 · 减码双口径](../../GLOSSARY.md)
- [架构总纲 §四 / §六硬约束](../architecture/overview.md) · [ADR 索引](../adr/README.md) · [ADR-0003（构建期派生 `openapi.d.ts`）](../adr/0003-generated-contract-single-source.md)

---

## 一、可复现统计工具与统一口径

全仓行数由零外部依赖脚本 [`scripts/measure-loc.mjs`](../../scripts/measure-loc.mjs) 经 `git ls-tree -r -z` + `git cat-file --batch` 确定性复算，任何提交均可随时一键重演：

```bash
# 自检（验证 .xdb / 零字节二进制排除、lockfile 排除、双口径分桶守恒、git 端到端）
node scripts/measure-loc.mjs --self-test

# 三里程碑 + 终态双口径复算（基线 → 阶段①②完成 → 阶段③原始快照 → 当前 HEAD 终态）
node scripts/measure-loc.mjs --ref 921b68c7 --ref 26565436 --ref 83dce26b --ref HEAD

# 输出机器可读 JSON 或实时统计当前 HEAD / 工作区
node scripts/measure-loc.mjs --ref HEAD --json
node scripts/measure-loc.mjs --working-tree
```

**排除与划桶口径**（主口径分桶之和 = 辅口径角色分桶之和 = 全仓追踪文本总计，守恒由脚本断言强制校验）：
1. **严格排除二进制文件**：按已知后缀（`.xdb` / 图片 / 字体 / 压缩包 / `.jar` / `.wasm` 等）叠加前 8 KiB 零字节（`0x00`）检测排除（全仓 11 个文件、45.71 MiB，含 `ip2region_v4.xdb` 与 `ip2region_v6.xdb`）。
2. **严格排除 JS/Node lockfile**：`pnpm-lock.yaml` / `package-lock.json` / `yarn.lock` 不计入主/辅口径，单独在脚注列示（`backend/go.sum` 865–867 行计入文档/配置/其他桶）。
3. **行数定义**：按真实文本行数计数（空文件 = 0 行；末行无换行符的非空文件如单行 golden JSON 计 1 行，不再被 `wc -l` 漏计为 0）。
4. **与路线图 §二 初期估算基线（`446,108`）的口径对账**：
   - Spec `#560` 立项访谈时的 `446,108` 行快照仅覆盖部分白名单后缀，遗漏了 `docs/third-party/apache-2.0.txt`（330 行）、`deploy/` 下的 `.tmpl`/`.xml`/`.cnf`/`.example`/`Dockerfile`（974 行）、`backend/go.sum`（865 行）、`go.mod`（246 行）、`backend/test/htmls/image_upload_test.html`（661 行）及若干无尾换行 JSON/配置，合计差额 **+12,897 行**。
   - `scripts/measure-loc.mjs` 统一对 `921b68c7`、`26565436`、`83dce26b` 使用**同一无遗漏、守恒的算法**，因此下表所有跨里程碑差值均为严格同口径净变化；第五节缺口测算同时列示两套基线的 −50% 门槛（`229,503` vs `223,054`）供对照。

---

## 二、里程碑与终态双口径复算结果

> 里程碑定义：
> - **基线（`main @ 921b68c7`）**：Spec `#560` 启动前 `main` 分支快照。
> - **阶段①②完成（`26565436`）**：完成 T1–T11 + T16 + T17（9 份 TLA+ 模型、82 条不变量台账、273 条历史缺陷台账、46 个后端 `rapid` 包、12 份前端 `fast-check` 套件、CI 提速与 OCI 预构建工作流）后的安全网峰值。
> - **阶段③原始快照（`83dce26b`）与口径纠偏**：原 T14 提交误删了 `scripts/perf/baselines/` 下 10 份历史性能基线快照（`2026-11-01-*/report.{json,md}`，合计 **4,831 行**），现已从 `main` 原样恢复。剔除该 4,831 行后，**阶段③真实纯无损净减为 −34,783 行（−7.03% 相对 `26565436`，−7.58% 相对 `921b68c7`）**，阶段③纠偏后总规模为 **459,932 行**（相对 `main` **+927 / +0.20%**）。
> - **Spec #560 终态（`HEAD`）**：在恢复上述 10 份历史基线之上，叠加阶段④（`T18` / `T19` / `T20` 性能优化、增量二级索引与压测脚本）及代码评审修复（5 条高危证伪不变量修复、9 份 Nightly 扩界 TLA+ 配置、CDC 测试迁真 MySQL 容器与重复实现清理）后的全仓实测终态。

### 2.1 主口径：全仓追踪文本行数（按顶层目录拆分）

| 目录桶 | 基线 `921b68c7` | 阶段①②后 `26565436` | 阶段③原始 `83dce26b` | Spec #560 终态 `HEAD` | 阶段③纠偏净减 *(不含 4,831 基线)* | 终态相对基线 (`921b68c7 → HEAD`) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `backend/` | 228,544 | 242,022 | 233,888 | 241,690 | **-8,134 (-3.36%)** | +13,146 (+5.75%) |
| `frontend/` | 132,211 | 134,673 | 121,308 | 122,047 | **-13,365 (-9.92%)** | -10,164 (-7.69%) |
| `frontend_admin/` | 68,957 | 69,963 | 55,745 | 55,745 | **-14,218 (-20.32%)** | -13,212 (-19.16%) |
| `scripts/` | 14,681 | 18,905 | 15,065 | 21,656 | +991 (+5.24%) *(+4,831 已恢复)* | +6,975 (+47.51%) |
| `deploy/` | 2,875 | 2,900 | 2,906 | 2,906 | +6 (+0.21%) | +31 (+1.08%) |
| `docs/` | 6,943 | 20,768 | 20,723 | 21,495 | -45 (-0.22%) | +14,552 (+209.59%) |
| `.github/` | 783 | 1,359 | 1,336 | 1,337 | -23 (-1.69%) | +554 (+70.75%) |
| `root / config / skills` | 4,011 | 4,125 | 4,130 | 4,130 | +5 (+0.12%) | +119 (+2.97%) |
| **全仓追踪文本合计（主口径）** | **459,005** | **494,715** | **455,101** | **471,006** | **-34,783 (-7.03%)** | **+12,001 (+2.61%)** |

### 2.2 辅口径：手写生产代码与全仓角色划分（各桶之和 = 主口径总计）

| 角色桶 | 基线 `921b68c7` | 阶段①②后 `26565436` | 阶段③原始 `83dce26b` | Spec #560 终态 `HEAD` | 阶段③纠偏净减 *(不含 4,831 基线)* | 终态相对基线 (`921b68c7 → HEAD`) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 手写生产代码 · `backend` (Go 非测试) | 106,076 | 106,990 | 105,226 | 107,459 | **-1,764 (-1.65%)** | +1,383 (+1.30%) |
| 手写生产代码 · `frontend` (非测试非生成) | 65,380 | 65,380 | 65,392 | 65,854 | +12 (+0.02%) | +474 (+0.72%) |
| 手写生产代码 · `frontend_admin` (非测试非生成) | 37,872 | 37,873 | 37,686 | 37,686 | **-187 (-0.49%)** | -186 (-0.49%) |
| 手写生产代码 · `scripts` (非测试) | 6,744 | 9,339 | 9,972 | 11,732 | +633 (+6.78%) | +4,988 (+73.96%) |
| **手写生产代码小计（辅口径）** | **216,072** | **219,582** | **218,276** | **222,731** | **-1,306 (-0.59%)** | **+6,659 (+3.08%)** |
| 测试代码（含 `testkit` / `apptest` / `testdata` / canary） | 173,807 | 191,438 | 183,594 | 189,422 | **-7,844 (-4.10%)** | +15,615 (+8.98%) |
| 自动生成契约（`swagger.json` / `openapi.d.ts`） | 44,830 | 44,830 | 19,252 | 19,252 | **-25,578 (-57.06%)** | -25,578 (-57.06%) |
| 形式化与验证产物（`docs/verification/`） | 0 | 13,616 | 13,617 | 14,388 | +1 (+0.01%) | +14,388 (—) |
| 文档 / 部署 / 配置 / 其他 | 24,296 | 25,249 | 20,362 | 25,213 | -56 (-0.22%) *(+4,831 已恢复)* | +917 (+3.77%) |
| **全仓角色合计（校验 = 主口径）** | **459,005** | **494,715** | **455,101** | **471,006** | **-34,783 (-7.03%)** | **+12,001 (+2.61%)** |

> **测试代码四端明细**（不重复计入总计）：
> - `backend`（`*_test.go` + `testkit` + `apptest` + `testdata` + 旧 `test/`）：`100,118` → `112,679`（阶段①② +12,561）→ `106,309`（阶段③ −6,370）→ **`111,860`**（阶段④ + 评审修复 +5,551）
> - `frontend`（`frontend/test/**`）：`53,711` → `56,172`（阶段①② +2,461）→ `55,590`（阶段③ −582）→ **`55,867`**（T19 +277）
> - `frontend_admin`（`frontend_admin/test/**`）：`18,112` → `19,116`（阶段①② +1,004）→ **`17,875`**（阶段③ −1,241，低于基线）
> - `scripts`（`*.test.mjs` + `test-contract-freshness.mjs` + `fixtures/` + `verify-gates.sh`）：`1,866` → `3,471`（阶段①② +1,605）→ **`3,820`**（阶段③ +349）
>
> **排除项脚注（不计入主/辅口径）**：
> - **Lockfiles**（`frontend/pnpm-lock.yaml` + `frontend_admin/pnpm-lock.yaml` + `scripts/perf/pnpm-lock.yaml`）：`921b68c7` **23,999 行** → `26565436` **24,031 行** → `83dce26b` / `HEAD` **23,729 行**（T14 清理 6 个废弃/未用依赖额外净减 **−302 行** lockfile）。
> - **二进制文件**：各里程碑均为 **11 文件 / 45.71 MiB**（含 `ip2region_v4.xdb`、`ip2region_v6.xdb`、品牌图标、性能测试字体 `fixture.woff2`）。

---

## 三、阶段①②增量与阶段③逐票减码拆解

### 3.1 为什么阶段③纠偏净减为 −34,783 行，且合并阶段④与评审修复后终态相对基线为 +12,001 行？

遵守路线图「**安全网先行，再动刀瘦身，最后压榨性能**」铁律，阶段①②先向仓库注入了 **+35,710 行**高杠杆验证资产与工程基建（`921b68c7` `459,005` → `26565436` `494,715`）：
- **形式化验证产物（`+13,616 行`）**：9 份 TLA+ 规约与 `.cfg`、82 条不变量台账、273 条历史缺陷台账、纯逻辑演绎证明与反例归档、基准文档；
- **属性 / Fuzz / 回归测试（`+17,631 行`）**：后端 46 个 `rapid` 包 + 关键解析器 `Fuzz*` 语料、双前端 12 份 `fast-check` 套件、CI/部署契约测试；
- **脚本与修复增量（`+4,463 行`）**：`check-verification.mjs`、LPT 分片器与按需容器调度器、`publish-images.yml` / `cache-warm.yml` / `nightly-verification.yml`、证伪不变量与历史缺陷修复、`archcheck R13`。

阶段③在不撤回任何一项安全网、不删除任何一条产品功能、并**恢复 T14 误删的 10 份历史性能基线快照（4,831 行）**的前提下，完成 **−34,783 行**真实纯无损瘦身（**−7.03%** 相对阶段②后，**−7.58%** 相对 `921b68c7` 基线），几乎全额消化阶段①②安全网增量（阶段③纠偏后仅比基线多 +927 行 / +0.20%，且三端产品应用手写生产代码净减 **−1,024 行**）。随后阶段④（`T18` / `T19` / `T20` 性能优化、16 条二级索引、`backend-load.mjs` 压测脚本、微基准与集成测试）及代码评审修复（修复 5 条高危证伪不变量、补齐 9 份 Nightly 扩界 TLA+ 配置、迁真 MySQL 容器测试）合计净增 **+11,074 行**，使 Spec #560 终态落在 **471,006 行**（相对 `main` **+12,001 / +2.61%**）。

### 3.2 阶段③逐票贡献明细

| 子票 | 合并提交 | 全仓净变化 | 关键交付与无损保障 |
| --- | --- | ---: | --- |
| **T12** ([#572](https://github.com/Jenlybein/NewblogX/issues/572)) | `b867a2f8` | **-24,710** | 两端 `openapi.d.ts`（各 12,789 行）移出 git 改构建期派生（−25,578 生成契约行），保留 Docker `pnpm install` 缓存层；新增 `scripts/check-contract-types.mjs` + `scripts/ensure-openapi-types.mjs`（+868 行门禁与自检）；将 ADR-0039 并入 [ADR-0003](../adr/0003-generated-contract-single-source.md) 并物理删除旧文件。 |
| **T13** ([#573](https://github.com/Jenlybein/NewblogX/issues/573)) | `6b0d6e99` | **-8,134** | 后端生产 Go **−1,764 行**（删除零引用死包 `relationship_enum`/`info_check`/`maps` 与未用 helper，去重 Redis 批计数解码、每日配额 Lua 脚本、CDC/Replay ClickHouse 读写器、HTTP 绑定 helper、`collection`/`project` 共享校验与 `site/app/service.go` 段读写包装）；后端测试 **−6,370 行**（删除与包内单测 100% 重复的旧 `backend/test/` 套件与 661 行无引用手动 HTML，将重复单测收拢为表驱动子测试），D8 覆盖率与 273/273 缺陷台账零下降。 |
| **T14** ([#574](https://github.com/Jenlybein/NewblogX/issues/574)) | `83dce26b` *(纠偏)* | **-1,939** *(原 -6,770 含 4,831 历史基线，已恢复)* | 根除 `frontend_admin → frontend` 跨 app 测试 import 与 CI 三处冗余「安装读者站依赖」步骤；移除已禁止的 `@fontsource/noto-sans-sc` 与 5 个未用 npm 依赖（额外减 302 行 lockfile）；删除零调用死模块 `projectAdmin.ts` + 单测（−260）；收敛后台设置页保存栏与双端 NaiveUI 测试桩（前端测试 **−1,823**、后台生产 **−187**）。**纠偏**：原提交误删的 10 份历史 `scripts/perf/baselines/2026-11-01-*` 快照（4,831 行）已从 `main` 原样恢复，不计入无损减码。 |
| **T15** ([#575](https://github.com/Jenlybein/NewblogX/issues/575)) | 本票 | *(报告与度量)* | 交付 `scripts/measure-loc.mjs`（含 `--self-test`）、本终验报告与 −50% 缺口菜单；清理 `.github/workflows/nightly-verification.yml` 残留的 5 行过时「安装读者站依赖」步骤；回填 PR #581 实测 CI 提速数据至 [benchmarks.md](./benchmarks.md) §1.5。 |
| **阶段③纠偏无损小计（T12+T13+T14）** | `26565436 → 83dce26b + baselines` | **-34,783** | **零功能损失 · 零架构松动 · 零覆盖率降级 · 历史性能基线完整保留** |

---

## 四、全套门禁终验核对

本票在提交前已完成全组门禁实测验证（具体运行日志留档于票据验收汇报）：
- **`scripts/measure-loc.mjs --self-test`**：5 组用例全绿（行数计数、`.xdb`/零字节二进制排除、lockfile 排除、双口径分桶守恒、`git ls-tree`/`cat-file` 端到端）。
- **`node scripts/gates/run.mjs --group backend`**：`archcheck` 规则自检 + R1–R13 两遍（含 `--skip-tests=false`）**0 违规**；`skills-format`（含 `--self-test`）通过；`verification --tla --strict-bugs` **82 条不变量（68 已证明 / 14 已证伪 / 0 不可判定）+ 273/273 历史缺陷全绑定 + PR 9/9 TLC 0 违规**，另补齐 Nightly 扩界配置 `docs/verification/tla/nightly/*.cfg`（9/9 TLC 0 违规）。
- **`node scripts/gates/run.mjs --group frontend`**：`token-parity`、`image-shaping-parity` 全绿。
- **`node scripts/check-contract-types.mjs --all` + `--self-test`**：两端 `openapi.d.ts` 未追踪/已忽略且可确定性重生成、paths/schemas 完整覆盖。
- **`node scripts/gates/run.mjs --check-coverage`**：15 道仓库级门禁 × 14 节 canary 覆盖完备无遗漏。
- **`scripts/ci`（`node --test`）与 `scripts/deploy-config`（`node --test`）**：全部通过；`.github/workflows/nightly-verification.yml` 经 `gopkg.in/yaml.v3` 校验合法。
- **文档链接与换行自检**：`docs/verification/*.md` 全部相对链接 **0 断链**；所有改动文件 **0 CRLF**。

---

## 五、−50% 缺口量化与取舍决策菜单（待维护者逐条拍板）

### 5.1 诚实数学核算：为什么纯无损减码不可能到达 −50%

| 统计基线口径 | 基线总行数 | −50% 目标上限 | 阶段③纠偏后 (`83dce26b + baselines`) | Spec #560 终态 (`HEAD`) | 终态距 −50% 仍差净删行数 |
| --- | ---: | ---: | ---: | ---: | ---: |
| **可复现口径（`measure-loc.mjs`，`921b68c7`）** | **459,005** | **229,503** | **459,932** | **471,006** | **−241,503 行** |
| 路线图 §二 初期估算口径（`921b68c7` 对比参考） | 446,108 | 223,054 | 459,932 *(同树)* | 471,006 *(同树)* | −247,952 行 |

**核心结论**：
1. 阶段③已经吃干了「构建期派生 `openapi.d.ts` + 后端死包/重复代码/冗余测试 + 双端未用依赖/死模块/测试桩」全部无损红利，合计 **−34,783 行（−7.58% 相对基线）**；完整保留了 `scripts/perf/baselines/` 下 10 份历史性能基线快照（4,831 行）。
2. Spec #560 终态全仓 **471,006 行**由五块高密度资产构成：手写生产代码 **222,731**（47.3%）+ 测试代码 **189,422**（40.2%）+ 唯一入库契约 `swagger.json` **19,252**（4.1%）+ 形式化验证产物 **14,388**（3.1%）+ 文档/部署/配置 **25,213**（5.4%）。
3. 要把全仓从 **471,006 行**压到 **≤ 229,503 行**（再删 **~24.2 万行**），**仅靠重构或格式压缩在数学上不可行**——必须由维护者从下方 **Part A（修订既定 ADR / 架构约束）** 与 **Part B（下线可选非核心功能）** 中按取舍勾选组合包。

> **计数说明**：下表所有文件数与行数均于 `83dce26b` 实时精确统计（同 `measure-loc.mjs` 口径，排除二进制与 lockfile）。部分候选桶之间存在明确交集（例如 `B5` 孤儿图 GC 与 `B4` 图片模块重叠 2,573 行，`B14` 数据分析与 `B10` CDC 死信页重叠 1,151 行），文中已单独标注交集并给出**去重并集精确值**，拍板组合前勿直接机械相加。

---

### Part A — 候选架构 / ADR 修订（保留产品功能，松动既有架构约束）

| 编号 | 候选项 | 涉及 ADR / 硬约束 | 涉及文件数 | `83dce26b` 实测规模 / 预计可删行数 | 收益 | 不可逆代价与风险 |
| --- | --- | --- | ---: | ---: | --- | --- |
| **A1** | **`backend/docs/swagger.json` 也改为构建期生成并移出 git** | [ADR-0003](../adr/0003-generated-contract-single-source.md) · 硬约束 D5 | 1 | **19,252 行**（全删入库文件） | 消除全仓最大单文件（19.2k 行）与每次改接口的巨型 diff 噪音。 | **失去 PR 级 OpenAPI 逐行 diff 审查**；前端本地开发与 Docker 镜像构建全部变成强依赖 Go 工具链 + `swag v2`；无法再把 `swagger.json` 当作 `publish-images.yml` 独立触发器。 |
| **A2** | **合并双端同源副本至共享包 `packages/shared`（恢复 workspace）** | [overview.md §四.1 / §四.7](../architecture/overview.md)（禁用共享包/monorepo） | 12 | **3,899 行**（含后台 10 份镜像文件 + `check-image-shaping-parity.mjs` + `check-token-parity.mjs`） | 消除双端手工双写与两道同源校验脚本；`imageShaping`/`ImageCrop`/`MetricCard`/`tokens.css`/`sidebarCardViews`/`decoParams` 真正单一来源。 | 重新引入 `pnpm-workspace.yaml` 与跨应用构建耦合；破坏「三目录完全独立自洽」原则；两端 Dockerfile 需改为拷贝共享包（变更构建上下文与缓存粒度）。 |
| **A3** | **精简或撤掉 `backend/internal/*/apptest` 有状态手写 fake（改以真 MySQL 集成测试或轻量泛型仓储替代）** | [ADR-0006](../adr/0006-test-pyramid-testkit-stateful-fakes.md)（`testkit` + 有状态 fake） | 27 *(含 `testkit` 共 51)* | **8,175 行**（`apptest`）；含 `testkit` 共 **12,320 行** | 大幅减少手写内存仓储维护成本（每次加表/改查询不必同步改 fake）。 | 单元/编排层测试速度变慢且强依赖本地 Docker MySQL；失去内存级精确故障注入（如模拟特定事务回滚或发件箱写入失败）；需大面积重写 `*/app/*_test.go`。 |
| **A4** | **收缩 `frontend/test/{design,gates}/` 静态 CSS / 源码正则扫描单测** | [ADR-0011](../adr/0011-neutral-glass-visual-system.md) · [ADR-0016](../adr/0016-reader-rendering-and-cache-strategy.md) · 视觉/设计门禁 | 68 | **11,646 行**（按需可删 ~8,000–11,646 行） | 减少对 CSS 源码文本形态的脆弱耦合，视觉样式演进时不再频繁修数十份静态源码扫描用例。 | 失去编译期对字体栈、token 规范、禁止自托管中文字体、圆角/玻璃层规约的自动回归拦截，改靠人工 Code Review 或 Playwright 视觉快照。 |
| **A5** | **将管理后台 `frontend_admin` 并入读者站 `frontend`（`/admin/**` SPA 路由）** | [overview.md §四.1 / §四.7](../architecture/overview.md)（双 Nuxt 独立应用） | 276 *(后台全量 55,745)* | **预计净删 ~18,000–25,000 行**（合并重复 Nuxt 脚手架、HTTP 客户端、鉴权、CSS、类型与 CI 矩阵） | 少维护 1 个 Nuxt 应用、1 份 Dockerfile、1 份 Nginx 站点与 4 个 CI job；生产容器少跑 1 个 Node 进程，直接省约 150–250 MiB 内存。 | 管理员重型依赖（NaiveUI 后台表单/日志页）需严格做路由级 code-split 防泄漏进读者首屏包；后台改动会触发读者站全量重构建与发版，故障域不再隔离。 |
| **A6** | **在守住 D8 覆盖率底线前提下深度压缩三端细粒度单测** | [ADR-0006](../adr/0006-test-pyramid-testkit-stateful-fakes.md) · [ADR-0040](../adr/0040-formal-verification-and-dual-tier-property-testing.md) · 硬约束 D8/D9 | 1,042 *(全仓测试 183,594)* | **激进压缩上限 ~40,000–60,000 行**（仍需保 273/273 缺陷绑定与覆盖率底线） | 在不删生产代码的前提下最大单块测试减负。 | **极高风险**：大幅降低边界场景回归粒度；若触及 `bug-ledger.yaml` 绑定用例或覆盖率门槛（domain ≥90%、app ≥85%、reader 60/50/66/60、admin utils 95/90/95/95），必须先修订 ADR-0040 与 D8 门槛。 |
| **A7** | **将 `docs/verification/`（TLA+ 模型、台账与证明）迁出至独立验证分支或仓库** | [ADR-0040](../adr/0040-formal-verification-and-dual-tier-property-testing.md) | 58 *(其中 `tla/` 18 文件 5,486 行)* | **13,617 行** | 主仓文本体积立刻回落，日常 grep 噪音减少。 | **破坏代码与规约同仓演进**：改动协议时无法在同 PR 内同步更新 TLA+ / `invariants.yaml` / `bug-ledger.yaml`，`verification` 门禁将退化为跨仓弱约束。 |

---

### Part B — 候选可选产品功能下线（聚焦纯个人博客核心：写作 / 阅读 / 分类标签 / 评论）

> **去重汇总**：下方 16 组可选功能簇在 `83dce26b` 上逐项相加为 174,004 行，**严格去重并集为 829 个文件 / 169,699 行**（已含对应后端模块、前端页面/组件、后台管理页与全部配套测试；不含删功能后顺带缩小的 `swagger.json` 约 6,000–9,000 行）。

| 编号 | 候选下线功能簇 | 关联 ADR | 文件数 | `83dce26b` 实测行数（含测试） | 收益 | 用户侧影响与不可逆代价 |
| --- | --- | --- | ---: | ---: | --- | --- |
| **B1** | **全站 AI 智能体 / 捏捏（Jelly）浮窗 / DOM 页面操控与 5 分钟续传**（`internal/ai/agent`、`redis_ai_run`、`Jelly*`、`SettingsAiAgent`） | [ADR-0010](../adr/0010-jelly-replaces-traditional-ai-entry.md) · [ADR-0038](../adr/0038-ai-agent-multi-model-routing-and-resumable-runs.md) | 62 | **28,014** | **全仓最大单功能块**；直接砍掉 Graph 编排、Redis Stream 续传、SSE 扇出与 DOM 守卫全部维护负担，读者站前端大文件（`JellyAiPanel.vue` / `useJellyPanel.ts` 共 4k 行）消失。 | 失去全站交互式 AI 助手、文章伴读对话、站内前端动作与页面操控能力。 |
| **B2** | **其余 AI 能力套件**（文章评分、元信息生成、润色、诊断、搜索改写/回答、模型审核、`platform/llm`、`redis_ai_quota`、`skills/`） | [ADR-0021](../adr/0021-runtime-policy-skills.md) · [ADR-0028](../adr/0028-ai-daily-quota.md) · [ADR-0038](../adr/0038-ai-agent-multi-model-routing-and-resumable-runs.md) | 99 | **16,346** *(与 B1 重叠 60)* | 彻底移除 `eino` 多供应商依赖、8 供应商模型路由、每日额度 Lua 与 `skills/` 运行时加载器；大幅减小 Go 二进制体积。 | 失去 AI 写作辅助、AI 质量评分与机审、AI 搜索问答；若仅下线 B1+B2 合计去重减 **44,300 行**（加 `swagger.json` 收缩约 **~48k 行**）。 |
| **B3** | **合集（Collections）+ 项目（Projects）+ 具名目录树（Outlines）与拖拽编排**（保留扁平分类与标签） | [ADR-0019](../adr/0019-named-outline-trees-as-the-only-shape.md) | 100 | **20,037** | 移除 6 张目录树/分组表相关读写模型、`sortablejs` 编排抽屉与两套镜像管理页。 | 失去系列专栏/项目文档树展示与章节上下篇导航；已有合集/项目 URL 需 301 重定向或归档静态页。 |
| **B4** | **图片资源库 + 七态图片审核闸门 + 前端手写定形裁剪窗**（改简版直传） | [ADR-0013](../adr/0013-banner-framing-as-parameters.md) · [ADR-0034](../adr/0034-image-display-styles-and-audit-gate.md) | 82 | **17,384** | 移除七态状态机、三通道审核汇合、七牛审核回调与双端 canvas 裁剪组件。 | 失去图片合规拦截与统一媒体库；若对外开放注册/投稿，存在涉黄涉政图片直出合规风险。 |
| **B5** | **CDC `image-ref` 引用账本与孤儿图 GC**（`-role=image-ref`） | [ADR-0034](../adr/0034-image-display-styles-and-audit-gate.md) | 32 | **4,581** *(与 B4 重叠 2,573；独享 2,008)* | 少运行一条 MySQL binlog 消费链路与离线 GC CLI。 | 编辑器未保存/已删文章的冗余图片不再自动回收，需接受对象存储缓慢增长或人工定期清理。 |
| **B6** | **多级文章审核 / 质量闸门 / 申诉队列 / 投稿日配额**（单作者个人博客直接发布） | [ADR-0022](../adr/0022-submit-quota.md) · [ADR-0023](../adr/0023-quality-gate.md) · [ADR-0024](../adr/0024-risk-models.md) · [ADR-0025](../adr/0025-risk-gated-publish.md) · [ADR-0030](../adr/0030-async-quality-gate.md) · [ADR-0037](../adr/0037-publish-chain-gates-and-serial-filtering.md) | 39 | **7,268** *(与前述重叠 263)* | 彻底简化发布状态机（去掉 `pending_review`、24h 兜底扫描、延迟重审与申诉单流转）。 | **仅适用于关闭外部投稿的个人单作者站点**；一旦开放多用户发文，失去自动质量门槛与风控隔离。 |
| **B7** | **私信（DM）+ WebSocket 通知 + 拉黑名单 + 消息中心收件箱** | [ADR-0018](../adr/0018-chat-dual-channel-http-write-ws-notify.md) | 58 | **10,828** | 移除整个 `internal/chat` 模块、Nuxt WS 代理与完整 IM 前端页面，消除长连接维护面。 | 失去站内用户间私信互动能力（评论回复仍保留）。 |
| **B8** | **全局内容过滤引擎（AC 自动机 + 影子串归一化）+ 历史扫库 CLI + 后台风险处置页** | [ADR-0032](../adr/0032-content-filter.md) · [ADR-0037](../adr/0037-publish-chain-gates-and-serial-filtering.md) | 71 | **14,232** | 移除 `internal/filter`、`platform/contentfilter`、`-filter-import`/`-filter-sweep` CLI 与后台敏感词风险面板。 | 失去站内落库前敏感词星号替换与 90 天命中追溯；公开评论区需改用外部风控或人工删评（[ADR-0036](../adr/0036-comment-moderation.md)）。 |
| **B9** | **首页/全站视觉装饰层**（光标挂件 Cursor Charm / 像素尾迹 / 指针墨流 / 彩屑 / 遮挡探测 / 生成式参数表） | [ADR-0014](../adr/0014-deco-segment-and-cursor-charm.md) · [ADR-0031](../adr/0031-home-trail-pixel-smoke-switch.md) | 38 | **11,267** | 移除 `deco` 配置段、四端参数生成器（同时消掉 `frontend (lint)` 对 `go test` 的跨语言调用，CI 更轻）、canvas 动画循环与大量物理/遮挡单测。 | 读者站回归极简静态版面，失去品牌交互特色与首页动态尾迹效果。 |
| **B10** | **CDC `river` + Elasticsearch 文章搜索投影 + 死信重投（DLQ）**（搜索改 MySQL `FULLTEXT` / `LIKE`） | [ADR-0008](../adr/0008-dead-letter-replay.md) · [ADR-0009](../adr/0009-es-sync-article-projection-only.md) | 93 | **14,275** | **重大运维减负**：3.6G 生产机直接停掉 Elasticsearch 容器（**立省 ~1 GiB 内存**），不再维护 binlog 位点 `master.yaml` 与死信队列；CI 也彻底去掉 ES 容器。 | 失去中文分词相关度排序、高亮摘要与大规模全文检索吞吐（个人博客数百篇文章规模下 MySQL 足以支撑）。 |
| **B11** | **热门置顶运营位 + 首页轮播图（Hot-Top & Banner Carousel）** | [ADR-0015](../adr/0015-publish-display-switches-and-hot-top-operator-slot.md) | 37 | **7,718** *(重叠 42)* | 移除独立置顶表/运营页与 986 行 `BannerCarousel.vue` 及对应管理端 CRUD。 | 首页仅保留按时间/热度排序的文章流，失去置顶推荐与首屏轮播展示位。 |
| **B12** | **Playwright 首屏性能探测套件（`scripts/perf/`）** | [ADR-0016](../adr/0016-reader-rendering-and-cache-strategy.md) | 27 *(含 10 份历史基线)* | **7,293** *(脚本 2,462 + 已恢复历史基线 4,831)* | 清理独立性能压测脚本、本地夹具与历史原始基线快照。 | 失去自动化首屏 LCP/TTFB/水合时序对比探针与历史基线对照档案。 |
| **B13** | **有界异步 ClickHouse + WAL 结构化日志管道**（退回 stdout JSON + `docker logs`/Loki） | [ADR-0005](../adr/0005-bounded-async-log-pipeline.md) · [治理 §四](../architecture/governance.md) | 41 | **7,865** *(重叠 216)* | 移除 `platform/log` 双限额队列、WAL 重放与后台日志检索页；配合 B14 可整体撤掉 ClickHouse 容器。 | 失去后台可视化审计/登录/访问/AI 调用日志检索与不可丢 WAL 保障。 |
| **B14** | **ClickHouse 运营数据分析大盘**（`internal/analytics` + `platform/clickhouse`） | — | 39 | **5,345** *(与 B10 重叠 1,151)* | 配合 B13 直接在 3.6G 生产机**停掉 ClickHouse 容器（再省 ~500 MiB 内存）**，CI 同步省去 3 个 ClickHouse 集成容器。 | 失去后台流量趋势、AI token 消耗趋势与多维统计面板。 |
| **B15** | **站内通知与全局公告系统**（`internal/notification`） | — | 33 | **5,118** | 移除全局公告与站内信读写模块及后台管理页。 | 失去点赞/评论/审核结果的站内提醒通知。 |
| **B16** | **短信验证码 / QQ OAuth / 手机号登录**（仅保留账号密码 + 邮箱登录） | [ADR-0029](../adr/0029-admin-nav-three-levels-and-site-split.md) | 11 | **1,264** | 去掉 `sms`/`oauth` 两段运行时配置与对应渠道设置页及短信刷量成本面。 | 不再支持手机号一键登录与 QQ 第三方登录。 |

---

### 5.2 缺口组合可达性示例（仅供参考，未执行）

| 组合方案 | 勾选范围（示例） | 预计额外净减（已去重估算） | 叠加阶段③后全仓规模 | 相对 `921b68c7` (`459k`) 净降幅 | 说明 |
| --- | --- | ---: | ---: | ---: | --- |
| **方案 1：保守（当前 Spec #560 终态）** | 无勾选 | 0 | **471,006** *(阶段③纠偏 459,932)* | **+2.61%** *(纯阶段③ −7.58%)* | 保留 100% 现行功能、10 份历史性能基线、全部有效 ADR、82 条不变量 + 273 条缺陷属性测试 + 阶段④优化安全网。 |
| **方案 2：个人博客聚焦版（不改核心架构）** | `B1` + `B2` + `B7` + `B8` + `B9` + `B10` + `B13` + `B14` + `B15` + `B16`（+ 对应 `swagger.json` 收缩 ~6k） | **~118,000** | **~353,000** | **−23.1%** | 砍掉 AI、私信、过滤、装饰、ES/ClickHouse、通知、SMS/OAuth；**3.6G 生产机可同时停掉 ES + ClickHouse（立省 ~1.5 GiB 内存）**，且仍完整保留全部架构约束、测试体系与形式化安全网。 |
| **方案 3：硬达 −50% 目标线（需同时改 ADR + 砍功能）** | **全部 Part B 去重并集（~175k，含 B12 历史基线）** + `A1`（`swagger.json` 构建期生成 19k）+ `A4`（设计正则单测 11.6k）+ `A5`（合并后台 ~20k）+ `A7`/对应 `swagger.json` 与测试联动 | **~242,000–250,000** | **~221,000–229,000** | **−50% ~ −52%** | **唯一数学上可达 −50% 的路径**；代价是退回纯极简个人博客并同时修订 ADR-0003/0005/0008/0009/0010/0014/0018/0019/0028/0032/0034/0038 与双应用解耦原则。 |

> **建议下一步**：若目标是以最小代价显著降低维护与 3.6G 生产机资源压力，优先在维护者评审时逐项勾选 **方案 2** 中的独立高收益模块（尤其是 `B1` 全站 AI 智能体 28k、`B10` ES/CDC 14.3k、`B13+B14` ClickHouse 日志/分析 12.1k、`B8` 内容过滤 14.2k、`B9` 装饰层 11.3k），**每勾选一项单独开 ADR 与清理 PR**；不建议为了凑 −50% 账面数字而削弱 `A6`/`A7`（测试安全网与形式化台账）。
