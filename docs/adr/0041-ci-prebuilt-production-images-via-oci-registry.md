# ADR-0041：生产镜像改由 CI 预构建并推送国内 OCI 镜像仓库

- 状态：已交付
- 日期：2026-12-07
- 来源：父 Spec [#560](https://github.com/Jenlybein/NewblogX/issues/560) · `/grill-with-docs` 设计访谈（2026-12-07，Q2 / Q15 / Q16 / Q22 / Q25 / Q26）

## 背景与问题

生产主机仅有 **3.6G 内存**，在宿主机上直接执行 `docker compose build` 多次引发严重线上停机（见 [AGENTS.md](../../AGENTS.md)）：

- 并行构建 `blogx_server` / `blogx_web` / `blogx_admin` 会直接压垮机器进入换页抖动，导致 sshd 失联与近 40 分钟停机（`#302`）。
- 即使改为串行构建，单独构建 `blogx_web`（Nuxt 4）仍曾触发整机 OOM 重启（2026-11-27），被迫在构建前手动 `docker compose stop es clickhouse` 腾内存并限制 `--max-old-space-size=768`。

[deploy/compose/production/docker-compose.yml](../../deploy/compose/production/docker-compose.yml) 已原生支持通过 `${BLOGX_SERVER_IMAGE}` / `${BLOGX_WEB_IMAGE}` / `${BLOGX_ADMIN_IMAGE}` 覆盖镜像名与 tag；同时两个前端 Dockerfile 默认使用 `registry.npmmirror.com`，生产机位于国内网络环境，直连 `ghcr.io` 存在拉取不稳风险。

## 决策

1. **构建与运行分离（`linux/amd64` 单架构）**：将 `blogx-server`、`blogx-web`、`blogx-admin` 三个生产镜像的构建迁移至 GitHub Actions（`ubuntu-latest`，`linux/amd64`），使用 Buildx 层缓存加速；生产主机部署时**不再编译 Go 或 Nuxt**，只执行 `docker compose pull`、`docker compose down`、`docker compose up -d` 及幂等 `-db` 迁移。
2. **标准 OCI Registry 参数化（厂商无关，默认示例腾讯云 TCR）**：
   - workflow 通过 `docker/login-action` 与 GitHub Repository Secrets 注入镜像仓库配置，**不在仓库代码中硬编码云厂商域名或命名空间**：
     - `BLOGX_REGISTRY_HOST`（如腾讯云 TCR `ccr.ccs.tencentyun.com` 或阿里云 ACR `registry.cn-<region>.aliyuncs.com`）
     - `BLOGX_REGISTRY_NAMESPACE`
     - `BLOGX_REGISTRY_USERNAME`
     - `BLOGX_REGISTRY_PASSWORD`
   - 运维文档与 `.env` 示例默认以**腾讯云 TCR**（与 [README.md](../../README.md) 现有腾讯云 SES 生态一致）给出，替换上述 Secrets 即可无缝切换阿里云 ACR 或其他标准 OCI 仓库。
3. **触发时机（按路径过滤）**：
   - 仅在 **`main` 分支合并**（仅当对应服务的路径有变更时）或手动 **`workflow_dispatch`**（支持勾选单个或全部服务）时构建推送，不浪费 PR 阶段 Actions 额度：
     - `blogx-server`：`backend/**`、`skills/**`（`deploy/docker/api/Dockerfile` `COPY skills /app/skills`）、`deploy/docker/api/**`
     - `blogx-web`：`frontend/**`、`backend/docs/swagger.json`、`deploy/docker/web/**`
     - `blogx-admin`：`frontend_admin/**`、`backend/docs/swagger.json`、`deploy/docker/admin/**`
4. **双标签策略（不可变回滚 + 滚动消费）**：
   - 每次成功构建同时推送 **`sha-<7位提交哈希>`**（不可变，用于生产精确回滚与排障审计）与 **`production`**（滚动标签，便于常规 `docker compose pull`）。
   - 生产部署文档保留「先记录当前运行镜像 digest / `sha-*` 标签，再 pull 升级」与 `-db` 补列步骤（`docker compose exec blogx_server /app/server -f config/settings.yaml -db`）。
5. **保留 Dockerfile 作离线兜底**：不删除 `deploy/docker/{api,web,admin}/Dockerfile` 与 compose 中的 `build:` 块，当镜像仓库不可用或本地调试时仍可退回串行本机构建。

## 理由与已否决方案

- **已否决：继续在 3.6G 生产机本机构建**。哪怕停掉 ES 与 ClickHouse，构建停机窗口长、内存余量极薄，随时因依赖升级再次 OOM 重启。
- **已否决：默认只推 GHCR（`ghcr.io`）**。虽然仓库公开支持匿名 pull，但国内生产机直连 `ghcr.io` 易受跨境网络抖动影响，拉取失败会直接卡住上线与回滚。
- **已否决：仅在打 Git Release Tag（`v*`）时构建**。本仓为持续合并 `main` 的个人博客迭代模式，要求每次发版额外打 tag 会增加心智与运维摩擦。
- **已否决：每次 `main` 合并无条件全量重建三镜像**。纯文档或单端改动时重复构建另外两个镜像纯属浪费 CI 时长与仓库存储配额。
- **已否决：硬编码单一云厂商 SDK/CLI**。标准 OCI 登录协议已同时覆盖腾讯云 TCR 与阿里云 ACR，零厂商锁定。

## 代价 / 不做什么

- **代价**：需在 GitHub Secrets 与生产主机 `docker login` 中维护国内镜像仓库凭据；免费个人版 TCR/ACR 通常有镜像版本数或命名空间配额限制，需定期清理旧 `sha-*` 标签；`main` 合并后需等待镜像推送完成（不再受 `precheck` 跳过，因仅执行发布构建而非重复跑 CI 测试）。
- **不做什么**：不构建 `linux/arm64` 多架构（除非生产机切换 ARM）；不做自动 SSH 免密推线上（仍由人工或显式验收命令执行 `pull` + `down` + `up -d` + `-db` + `verify-deploy.sh`）；不改动 ES / ClickHouse / MySQL / Redis / Nginx 官方基础镜像来源。

## 当前生效约束

1. workflow 与脚本中禁止硬编码云厂商镜像域名、账号或密码，一律经 Secrets / `.env` 参数化；任一必填 Secret 缺失或 `BLOGX_REGISTRY_HOST` 含协议头/路径/空白时，workflow 必须明确列出缺失项并**非零退出**，禁止静默跳过。
2. 每个预构建镜像必须带不可变 `sha-<7位>` 标签与滚动 `production` 标签；生产回滚优先切换 `.env` 中的 `BLOGX_*_IMAGE` 到旧 `sha-<7位>` 标签（且禁止带 `--build`），而不是覆盖历史标签。
3. 目标平台固定 `linux/amd64`（关闭 `provenance` attestation 以兼容国内个人版 OCI 仓库）；`blogx-server` 路径过滤必须包含 `skills/**`，`blogx-web` 与 `blogx-admin` 路径过滤必须包含 `backend/docs/swagger.json`（与 [ADR-0003](./0003-generated-contract-single-source.md) 构建期派生类型联动）；发布 workflow 的 `concurrency.cancel-in-progress` 固定 `false`。
4. 生产机更新 `blogx_server` 时显式拉取三服务（`docker compose pull blogx_server blogx_web blogx_admin`，避免触碰 `es` 的 `pull_policy: never`）；凡涉及新表或 `ddl.columnAdditions` 补列，仍必须在 `docker compose up -d` 之后执行 `docker compose exec blogx_server /app/server -f config/settings.yaml -db` 并运行 `scripts/verify-deploy.sh` 验收。
5. 既有 `deploy/docker/{api,web,admin}/Dockerfile` 与 compose `build:` 块必须保持可用，不得因迁至 CI 构建而破坏本地/离线串行构建。
6. 以上约束由 `scripts/deploy-config/publish-images.test.mjs` 自动校验（含 `validate-secrets` 与 `detect` 真实 bash 行为用例，随 CI `frontend-lint` 与 `scripts/check.sh gates` 运行）。

## 相关代码与文档

- 发布 workflow 与断言：[publish-images.yml](../../.github/workflows/publish-images.yml) · [publish-images.test.mjs](../../scripts/deploy-config/publish-images.test.mjs)
- 路线图：[验证与提速路线图](../verification/README.md)
- 运维约定：根 [AGENTS.md](../../AGENTS.md) · 根 [README.md](../../README.md)
- 编排与 Dockerfile：[production/docker-compose.yml](../../deploy/compose/production/docker-compose.yml) · [production/env.example](../../deploy/compose/production/env.example) · [api/Dockerfile](../../deploy/docker/api/Dockerfile) · [web/Dockerfile](../../deploy/docker/web/Dockerfile) · [admin/Dockerfile](../../deploy/docker/admin/Dockerfile)
- 关联决策：[ADR-0003](./0003-generated-contract-single-source.md)
