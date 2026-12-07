# ADR-0003：前后端契约以代码生成为单一来源（`openapi.d.ts` 构建期派生）

- 状态：已交付
- 日期：2026-12-07（初始决策 2026-10，构建期派生条款由 [#572](https://github.com/Jenlybein/NewblogX/issues/572) 合并）
- 来源：v1 归档期决策；父 Spec [#560](https://github.com/Jenlybein/NewblogX/issues/560)（原 ADR-0039 已按 [ADR 整理口径](./README.md) 并入本文并物理删除）

## 背景与问题

早期手写 `openapi/blogx.openapi.json`（14,462 行）零引用，前端手写 1,005 行 interface，118 个后端 operation 与 108 个前端 interface 缺乏机械校验，字段改名只能在运行时暴露为 `undefined` 或 500。

改为代码生成后，若同时把 `backend/docs/swagger.json`（OpenAPI 3.1，前后端唯一耦合点）与两端各自用 `openapi-typescript` 确定性派生的 `frontend/app/types/openapi.d.ts`、`frontend_admin/app/types/openapi.d.ts`（两份逐字节相同，合计约 25,578 行）全部提交进 git，每次改动单个后端接口字段都会放大三倍 PR diff 噪音，且两份二次派生文件不提供任何超出 `swagger.json` 的新事实。同时，[web/Dockerfile](../../deploy/docker/web/Dockerfile) 与 [admin/Dockerfile](../../deploy/docker/admin/Dockerfile) 依赖「先只 `COPY package.json / pnpm-lock.yaml` 并 `pnpm install`，再 `COPY` 源码」的层序保护 Docker 依赖缓存，类型派生时机若设计不当会击穿缓存层。

## 决策

1. **单一来源流水线**：Go handler 注解 + struct → `cd backend && make openapi`（`swag v2 --v3.1`）→ `backend/docs/swagger.json` → 两端各自用 `openapi-typescript` 派生 `app/types/openapi.d.ts`。
2. **仅保留 `backend/docs/swagger.json` 入库**：它是代码审阅接口漂移、路由表对账（`route-contract`）与 `contract-freshness`（canary §5）的唯一追踪事实源，继续提交进 git 并由 CI 逐字比对。
3. **两端 `openapi.d.ts` 改为构建期派生、移出 git 追踪**：
   - 将 `frontend/app/types/openapi.d.ts` 与 `frontend_admin/app/types/openapi.d.ts` 从 git 移除并加入仓库根 `.gitignore`。
   - 两端各自独立派生到本 app 目录，**不引入**跨 app 共享代码包或 monorepo workspace（守住 [overview.md](../architecture/overview.md) §四.1 / §四.7）。
4. **自动派生时机（兼顾 IDE 开箱即用、pnpm v10 行为与 Docker 依赖缓存）**：
   - **`postinstall` 条件生成**：两端 `package.json` 的 `postinstall` 仅在 `../backend/docs/swagger.json` 存在时执行 `openapi-typescript` 派生，再执行 `nuxt prepare`。本地 `pnpm install` 后 IDE 开箱不红；Docker `pnpm install` 阶段尚未 `COPY` `swagger.json` 或 `scripts/`，条件判断内联在 `postinstall` 中安静跳过，**不击穿依赖缓存层**。
   - **开发与校验脚本显式强制派生**：鉴于 pnpm v10 默认不触发用户 `pre*` 生命周期钩子且 `pre*` 不覆盖带冒号脚本（如 `test:coverage`、`build:production`、`dev:local-local`），`typecheck` / `lint` / `lint:fix` / `test` / `test:coverage` / `test:watch`（以及后台 `generate` / `preview`）在 `package.json` 中显式前置执行 `openapi-typescript`，`dev*` / `build*` 统一在两端 `scripts/run-env.mjs` 中前置校验 `../backend/docs/swagger.json` 存在并强制派生（契约缺失即非零失败）。
   - **Docker 构建层序**：[web/Dockerfile](../../deploy/docker/web/Dockerfile) 与 [admin/Dockerfile](../../deploy/docker/admin/Dockerfile) 在 `pnpm install --frozen-lockfile` 与 `COPY <app> ./` **之后**、`RUN pnpm exec nuxt build` **之前**执行 `COPY backend/docs/swagger.json /build/backend/docs/swagger.json` 与 `RUN pnpm openapi:types`。
5. **`contract-types` 门禁与 canary §6（三处共用 `scripts/check-contract-types.mjs`）**：
   - 门禁不再比对已提交 `openapi.d.ts`，改为同时校验：① `git ls-files` 确认两端 `openapi.d.ts` **未被追踪或暂存**（`TRACKED_IN_GIT`），且 `git check-ignore` 确认**已被 `.gitignore` 忽略**（`NOT_GITIGNORED`）；② 重新调用 `openapi-typescript` 写入临时文件，退出码为 0、产物落盘非空（防 `SILENT_SKIP` / `EMPTY_OUTPUT`）、包含 `export interface paths` 与 `export interface components`（`schemas`），且 paths / schemas 完整覆盖 `swagger.json` 并不低于 `scripts/contract-structures.json` 的 `minimumEntries` 基线（`ENTRY_COUNT_DROPPED`）；③ 配合两端 `typecheck` 通过完成编译期闭环。
   - 保留 CI 矩阵 job 显示名 `${{ matrix.app }} (contract types up-to-date)` 不变，与 `main` 分支保护 20 项必过检查完全兼容。

## 理由与已否决方案

漂移从「运行时 500」前移为「编译期报错」，同时消除 25,578 行纯确定性重复派生文件带来的 PR diff 噪音。

已否决方案：

- **tygo 直接出 TS**：只覆盖 struct，无法表达路由、状态码、参数位置。
- **tRPC / Connect**：要改 Gin 路由层与前端调用方式，迁移成本远超收益。
- **三份契约全部保留入库**：两份 `openapi.d.ts` 是 `swagger.json` 的纯确定性函数且完全重复，放大 PR diff 噪音且不提供新事实。
- **连 `swagger.json` 一并移出 git**：失去 PR 中直观 review API 契约破坏性变更的能力，且前端独立构建/切分支必须先装 Go + `swag v2`。
- **`postinstall` 无条件生成**：迫使 Dockerfile 在 `pnpm install` 之前 `COPY backend/docs/swagger.json`，每次修改后端接口都击穿前端 `node_modules` 缓存层。
- **仅靠 `pre*` 生命周期钩子**：pnpm v10 默认关闭用户 `pre*`/`post*` 且不触发于冒号后缀脚本，会导致 `test:coverage` / `build:production` / `dev:local-local` 静默漏派生。

## 代价 / 不做什么

- **代价**：审阅 PR 时直接看 `backend/docs/swagger.json` 的 OpenAPI diff，不再看到 TS `openapi.d.ts` 的行级 diff；若 IDE 在未执行过 `pnpm install` 或任意前端脚本前直接打开源码，会短暂报找不到 `openapi.d.ts` 模块；swag 对泛型响应支持有限。
- **不做什么**：**不追求消灭所有手写类型**——纯前端状态类型（`ThemeMode`、UI props）与后端未暴露的内部结构仍手写；不合并两个前端 app，不引入共享 `packages/` 或 workspace。

## 当前生效约束

1. **凡是跨网络传输的类型，都必须来自生成**：前端禁止从 `app/types/openapi.d.ts` 之外 import API 类型，手写类型与派生类型分文件（硬约束 B5）。
2. **`backend/docs/swagger.json` 是唯一提交入库的生成契约文件**，由 `contract-freshness`（canary §5）逐字校验。
3. **`frontend/app/types/openapi.d.ts` 与 `frontend_admin/app/types/openapi.d.ts` 禁止入库**：`.gitignore` 忽略 + `scripts/check-contract-types.mjs` 断言 `git ls-files` 为空且 `git check-ignore` 命中；禁止手改、禁止跨 app 共享。
4. **条件安装 + 显式强制派生**：两端 `postinstall` 仅在 `../backend/docs/swagger.json` 存在时内联派生类型（缺失时退出 0 兼容 Docker 依赖层）；开发、构建、类型检查、lint 与测试脚本必须显式前置强制派生（契约缺失即非零退出）。
5. **Docker 依赖缓存层零击穿**：`web/Dockerfile` 与 `admin/Dockerfile` 中 `COPY backend/docs/swagger.json` 与 `RUN pnpm openapi:types` 必须位于 `pnpm install --frozen-lockfile` 与 `COPY <app> ./` 之后、`nuxt build` 之前（由 `scripts/deploy-config/publish-images.test.mjs` 守卫）。
6. **门禁禁止假绿**：`contract-types`（canary §6）三处（`ci.yml` / `scripts/check.sh` / `scripts/verify-gates.sh`）共用 `scripts/check-contract-types.mjs`，必须检验未追踪、已忽略、非空与结构条目完整性；`verify-gates.sh` 第 6 节必须验证人造违规必红。

## 相关代码与文档

- 唯一入库契约：[backend/docs/swagger.json](../../backend/docs/swagger.json)（两端 `frontend/app/types/openapi.d.ts` 与 `frontend_admin/app/types/openapi.d.ts` 为构建期派生文件，不入库）
- 派生入口与容器：[frontend/package.json](../../frontend/package.json) · [frontend/scripts/run-env.mjs](../../frontend/scripts/run-env.mjs) · [frontend_admin/package.json](../../frontend_admin/package.json) · [frontend_admin/scripts/run-env.mjs](../../frontend_admin/scripts/run-env.mjs) · [web/Dockerfile](../../deploy/docker/web/Dockerfile) · [admin/Dockerfile](../../deploy/docker/admin/Dockerfile) · [.gitignore](../../.gitignore)
- 门禁与校验：[scripts/check-contract-types.mjs](../../scripts/check-contract-types.mjs) · [scripts/check-contract-freshness.mjs](../../scripts/check-contract-freshness.mjs) · [scripts/gates/gates.json](../../scripts/gates/gates.json) · [scripts/check.sh](../../scripts/check.sh) · [scripts/verify-gates.sh](../../scripts/verify-gates.sh) · [publish-images.test.mjs](../../scripts/deploy-config/publish-images.test.mjs)
- 文档：[契约：单一来源、生成流水线与类型真相](../architecture/contracts.md) · [架构总纲 §六 B/D](../architecture/overview.md) · [GLOSSARY · openapi.d.ts](../../GLOSSARY.md)
