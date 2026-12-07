# ADR-0039：两端 `openapi.d.ts` 改构建期派生、仅保留 `swagger.json` 入库

- 状态：提议
- 日期：2026-12-07
- 来源：父 Spec [#560](https://github.com/Jenlybein/NewblogX/issues/560) · `/grill-with-docs` 设计访谈（2026-12-07，Q4 / Q5 / Q12 / Q20）；交付时按 [ADR 整理口径](./README.md) 合并更新 [ADR-0003](./0003-generated-contract-single-source.md) 的对应条款

## 背景与问题

按 [ADR-0003](./0003-generated-contract-single-source.md) 与硬约束 D5，仓库目前同时追踪三份自动生成的契约产物：

- `backend/docs/swagger.json`（19,252 行）：后端 `swag v2 --v3.1` 直出的 OpenAPI 3.1 契约，是前后端**唯一耦合点**。
- `frontend/app/types/openapi.d.ts`（~12,789 行）与 `frontend_admin/app/types/openapi.d.ts`（~12,789 行）：两端各自用 `openapi-typescript` 从同一份 `swagger.json` 确定性派生的 TypeScript 类型文件，合计约 **25,578 行**（两份内容逐字节相同）。

每次改动单个后端接口字段，PR diff 都会同步产生三份生成文件的大段噪音；在全仓文本行数口径（~446k 行）下，这两份纯二次派生文件占了约 5.7% 的追踪行数，却没有提供超出 `swagger.json` 的任何新事实。同时，[web/Dockerfile](../../deploy/docker/web/Dockerfile) 与 [admin/Dockerfile](../../deploy/docker/admin/Dockerfile) 依赖「先只 `COPY package.json / pnpm-lock.yaml` 并 `pnpm install`，再 `COPY` 源码」的层序来保护 Docker 依赖缓存，派生时机若设计不当会击穿缓存层。

## 决策

1. **保留 `backend/docs/swagger.json` 入库**：它是代码审阅接口漂移、路由表对账（`route-contract`）与 `contract-freshness`（canary §5）的唯一追踪事实源，继续提交进 git 并由 CI 逐字比对。
2. **两端 `openapi.d.ts` 改为构建期派生、移出 git 追踪**：
   - 将 `frontend/app/types/openapi.d.ts` 与 `frontend_admin/app/types/openapi.d.ts` 从 git 移除并加入 `.gitignore`。
   - 保持两端各自独立生成到本 app 目录，**不引入**跨 app 共享代码包或 monorepo workspace（守住 [overview.md](../architecture/overview.md) §四.1 / §四.7）。
3. **自动派生时机（兼顾 IDE 开箱即用与 Docker 依赖缓存）**：
   - **`postinstall` 条件生成**：两端 `package.json` 的 `postinstall` 仅在 `../backend/docs/swagger.json` 存在时执行 `pnpm openapi:types`，再执行 `nuxt prepare`。这样开发者本地 `pnpm install` 后 IDE 开箱不红，而在 Docker `pnpm install` 阶段（此时尚未 `COPY` `swagger.json`）不会报错，也**不会迫使 `swagger.json` 提前进入依赖层**。
   - **开发与校验脚本前置生成**：在 `predev` / `prebuild` / `pretypecheck` / `prelint` / `pretest` 中无条件执行 `pnpm openapi:types`（若 `../backend/docs/swagger.json` 缺失则立即失败退出非 0），确保后端改完 `swagger.json` 后任一前端命令都读到最新类型。
   - **Docker 构建层序**：[web/Dockerfile](../../deploy/docker/web/Dockerfile) 与 [admin/Dockerfile](../../deploy/docker/admin/Dockerfile) 在 `pnpm install --frozen-lockfile` **之后**、`nuxt build` **之前**追加 `COPY backend/docs/swagger.json /build/backend/docs/swagger.json` 与 `RUN pnpm openapi:types`。
4. **改写 `contract-types` 门禁与 canary §6**：
   - 门禁不再比对「临时生成文件 vs git 已提交文件」，改为同时校验三件事：① `git ls-files` 确认两端 `openapi.d.ts` **未被追踪**；② 重新执行 `pnpm openapi:types` 退出码为 0、产物非空且结构条目不下降（防生成器静默跳过导致的「假绿」）；③ 随后两端 `typecheck` 通过。
   - 同步更新 `scripts/verify-gates.sh` 第 6 节演练，确保上述任一条失效时门禁会红。

## 理由与已否决方案

- **已否决：三份契约全部保留入库**。两份 `openapi.d.ts` 是 `swagger.json` 的纯确定性函数且完全重复，保留入库既放大 PR diff 噪音，又占用约 25.6k 行冗余追踪文本。
- **已否决：连 `swagger.json` 一并移出 git**。会失去 PR 中直观 review API 契约破坏性变更的能力，且前端独立构建/本地切换分支时必须先装 Go + `swag v2` 重跑后端注解扫描，耦合过重。
- **已否决：`postinstall` 无条件生成**。会逼迫 Dockerfile 在 `pnpm install` 之前 `COPY backend/docs/swagger.json`，每次修改任一后端接口都击穿前端 `node_modules` 缓存层。

## 代价 / 不做什么

- **代价**：审阅 PR 时只能看 `backend/docs/swagger.json` 的 OpenAPI diff，不能直接看 TS `openapi.d.ts` 的行级 diff；若 IDE 在未执行过 `pnpm install` 或任意前端脚本前直接打开源码，会短暂报找不到 `openapi.d.ts` 模块。
- **不做什么**：**本决策尚处 `提议` 状态**，在阶段③实施 PR 合并前，仓库仍执行现行 [ADR-0003](./0003-generated-contract-single-source.md)（三份契约入库）。交付时须按 [ADR 整理口径](./README.md) 将生效条款直接并入 `ADR-0003` 正文并清理旧条目，不留 `已取代` 占位文件。不改变 `openapi-typescript` 版本策略，不合并两个前端 app，不引入共享 `packages/`。

## 当前生效约束

> 以下约束在对应实施 PR 合并并将状态切换为 `已交付` 后生效（生效前以 ADR-0003 为准）：

1. `backend/docs/swagger.json` 是唯一提交入库的生成契约文件，由 `contract-freshness`（canary §5）逐字校验。
2. `frontend/app/types/openapi.d.ts` 与 `frontend_admin/app/types/openapi.d.ts` **禁止入库**（`.gitignore` 忽略 + `contract-types` 断言 `git ls-files` 为空），跨网络传输类型仍**只能**从该派生文件消费（硬约束 B5 不变）。
3. 两端 `postinstall` 仅在 `../backend/docs/swagger.json` 存在时派生类型；`predev`/`prebuild`/`pretypecheck`/`prelint`/`pretest` 与两个前端 Dockerfile 必须在有契约文件的前提下强制派生。
4. Dockerfile 中 `COPY backend/docs/swagger.json` 与 `RUN pnpm openapi:types` **必须位于 `pnpm install --frozen-lockfile` 之后**，不得击穿依赖缓存层。
5. `contract-types`（canary §6）必须检验非空与结构完整性，禁止仅凭 exit code 为 0 放行；`scripts/verify-gates.sh` 第 6 节必须验证人造违规能红。

## 相关代码与文档

- 上游决策：[ADR-0003](./0003-generated-contract-single-source.md) · [契约流水线](../architecture/contracts.md) · [架构总纲 §六 B/D](../architecture/overview.md)
- 路线图：[验证与提速路线图](../verification/README.md)
- 契约与构建：[backend/docs/swagger.json](../../backend/docs/swagger.json) · [frontend/package.json](../../frontend/package.json) · [frontend_admin/package.json](../../frontend_admin/package.json) · [web/Dockerfile](../../deploy/docker/web/Dockerfile) · [admin/Dockerfile](../../deploy/docker/admin/Dockerfile)
- 门禁：[scripts/gates/gates.json](../../scripts/gates/gates.json) · [scripts/check.sh](../../scripts/check.sh) · [scripts/verify-gates.sh](../../scripts/verify-gates.sh)
