# blogx

个人博客项目：Go 后端（`backend/`，module `myblogx`）+ 两个 Nuxt 前端（`frontend/` 读者站、`frontend_admin/` 管理后台）+ `deploy/` 基础设施。前后端唯一耦合是后端生成的 OpenAPI 契约。

- 运行 / 部署 / 运维：看 [`README.md`](./README.md)
- 文档入口：看 [`docs/README.md`](./docs/README.md)
- 领域词汇：看 [`GLOSSARY.md`](./GLOSSARY.md)

## 分支与 CI

- **`main` 只走 PR，禁止直接 push。** 分支保护要求 20 项状态检查，但管理员权限能 bypass ——
  "能推上去"不等于"合规"，不要用 bypass 当捷径。流程一律是：开分支 → push → `gh pr create`
  → 等检查全绿 → squash merge → 删分支。
  其中 `backend (integration)` 切成 6 片（`integration 1/6`…`6/6`），
  `backend (integration race)` 切成 2 片，只跑并发相关包（名单见
  `scripts/ci-race-packages.txt`）。
  **改分片数或改 job 名必须同时改分支保护的必过列表**，否则 PR 永远满足不了旧名字、无法合并。
- **push 之后必须核对 CI 结果，不能只看本地绿灯。** 本地通过和 CI 通过是两件事：
  CI 跑的是 `scripts/gates/run.mjs --group <group>` 全组 + `archcheck --skip-tests=false` 那遍
  + `test-contract-freshness.mjs` 的 8 条行为用例 + 两端 lint/typecheck/`openapi:types`。
  只挑自己熟悉的那几条跑，就会漏。核对命令：

  ```bash
  gh pr checks <pr> # PR 的检查
  gh run list --branch main --limit 3   # 直接推过的话，看 main 上那次
  gh run view <run-id> --log-failed     # 红了先看失败 job 的日志再动手
  ```

  历史上 `#302` 一批连续三次红在 `contract up-to-date` / `archcheck` / `frontend lint`，
  都是"本地口径比 CI 少一步"造成的：漏抬高 `scripts/contract-structures.json` 的
  `minimumEntries`、测试文件里用了裸 `uint64`、手改生成物多留一个换行。

- **合并后 main 上的 CI 会被跳过，这是有意的。** squash merge 生成的提交树与 PR head
  完全一致，而 PR 上已经跑过同一套检查（分支保护要求全绿才允许合并），再跑一遍不会
  发现任何新问题，只让每次合并多等 5 分钟。`precheck` job 按提交标题是否以 `(#数字)`
  结尾来判定；直接 push 的提交不长这样，仍会跑全量 CI。需要强制全量时用
  `workflow_dispatch`。所以"main 上没有新的 CI run"不等于"没验证过"——去看 PR 那次。

## 部署

- **主路径：CI 预构建推送国内 OCI 仓库，生产机只 `pull` 不编译（[ADR-0041](./docs/adr/0041-ci-prebuilt-production-images-via-oci-registry.md)）。**
  `.github/workflows/publish-images.yml` 在 `main` 合并时按服务路径过滤自动构建 `linux/amd64` 镜像
  （`blogx-server` 监听 `backend/**`、`skills/**`、`deploy/docker/api/**`；`blogx-web` 与
  `blogx-admin` 除各自目录外同时监听 `backend/docs/swagger.json`），也支持 `workflow_dispatch`
  勾选 `build_server` / `build_web` / `build_admin`；每次成功构建推送双标签
  `sha-<7位>`（不可变回滚）与 `production`（滚动）。**不再在 3.6G 生产机本机编译 Go / Nuxt。**

  - **4 个必填 GitHub Repository Secrets**（`Settings → Secrets and variables → Actions`，
    缺任一项时 workflow 会明确列出缺失名并 `exit 1`，绝不静默跳过）：
    `BLOGX_REGISTRY_HOST`、`BLOGX_REGISTRY_NAMESPACE`、`BLOGX_REGISTRY_USERNAME`、`BLOGX_REGISTRY_PASSWORD`。
  - 默认示例用**腾讯云 TCR**（`ccr.ccs.tencentyun.com`）；切换**阿里云 ACR** 只需把 host 替换为
    `registry.cn-<region>.aliyuncs.com`（代码零硬编码厂商域名）。
  - 首次在生产机 `docker login ccr.ccs.tencentyun.com`（ACR 换对应域名），并在
    `deploy/compose/production/.env` 设置 `BLOGX_{SERVER,WEB,ADMIN}_IMAGE`
    （如 `ccr.ccs.tencentyun.com/<ns>/blogx-server:production`）。
  - **显式列出三个应用服务名 `pull`**（避免触碰 `es` 的 `pull_policy: never`），且先 `down` 再 `up -d`
    让 nginx 重新解析 upstream，避免握着旧容器 IP 导致 502：

  ```bash
  cd deploy/compose/production
  # 记录当前运行镜像 ID/digest（便于核对与回滚）
  docker compose images
  docker compose pull blogx_server blogx_web blogx_admin
  docker compose down                       # 不要加 -v：数据在命名卷/bind mount 里
  docker compose up -d                      # 先起服务（含 mysql / redis）
  docker compose ps                         # 等全部 healthy
  # 新增表、**新增列**、任何 schema.sql 改动都要跑这一步，可重复跑。
  # CREATE TABLE IF NOT EXISTS 对**已存在的表**无效 —— 加列靠 ddl.columnAdditions
  # 在 -db 里 ALTER TABLE 补齐（启动路径不跑它）。漏了的症状是接口报
  # `Error 1054 (42S22): Unknown column '<新列>' in 'field list'`（2026-11-27 踩过：
  # 迁移与新列都做完、服务也重启了，一点「强制退回草稿」就 1054）。
  # 必须在**新镜像就位并启动之后**：schema.sql 是 go:embed 进二进制的，旧镜像里没有新表。
  # 用 exec 而不是 `run --rm --no-deps`：这条命令会先初始化整条基础设施（Redis 也在内），
  # 栈停着的时候 run 会以 `lookup redis on 127.0.0.11:53: server misbehaving` 退出
  # （2026-11-08 踩过，且因为脚本 set -e 而卡在 up 之前，站点一直不起来）。
  docker compose exec blogx_server /app/server -f config/settings.yaml -db
  # 验收后台组件就绪（含 cdc_river running）
  bash ../../../scripts/verify-deploy.sh
  ```

- **精确回滚（`sha-<7位>` 标签）**：把 `.env` 中对应服务的 `BLOGX_*_IMAGE` 改为历史不可变标签
  （如 `ccr.ccs.tencentyun.com/<ns>/blogx-server:sha-<7位>`），执行
  `docker compose pull blogx_server blogx_web blogx_admin && docker compose down && docker compose up -d`
  （**严禁带 `--build`**，否则会触发本机重构建），随后重跑 `scripts/verify-deploy.sh`。

- **离线兜底（仅镜像仓库不可用或本地调试）：先 `compose down`，再逐个容器串行重构建，最后 `up -d`。**
  三份 `deploy/docker/{api,web,admin}/Dockerfile` 与 compose `build:` 块完整保留。
  一次性 `up -d --build` 会并行构建三个镜像；生产机内存小（3.6G），两个 Nuxt 构建同时跑
  会把机器压进换页抖动，连 sshd 都起不来（`#302` 就此让线上停了近 40 分钟）。
  串行构建 + `NODE_OPTIONS=--max-old-space-size=1024` 才稳。**串行不是万能的**：
  2026-11-27 单独构建 `blogx_web`（server 已建完）仍把机器压到 OOM 重启 ——
  `up 0 min`、SSH 断、站点 502、`/tmp` 里的构建日志消失，容器按 restart policy 爬起来
  继续用旧镜像。所以离线构建 Web 前先腾内存：

  ```bash
  docker compose stop es clickhouse         # 约省 1.5G；两者不在健康检查关键路径
  NODE_OPTIONS=--max-old-space-size=768 docker compose build blogx_web
  docker compose start es clickhouse
  docker compose up -d                      # 让新镜像生效
  ```

  判断"构建到底完成没有"看镜像时间戳而不是日志（`docker images` 的 `CREATED`）：
  重启会把 `/tmp` 清空，日志没了不代表构建没做完。`ps` 里容器全是 `Up <分钟>` 且
  uptime 归零 = 机器重启过，此时旧镜像可能仍在跑。

  ```bash
  cd deploy/compose/production
  docker compose down                       # 不要加 -v
  docker compose build blogx_server
  NODE_OPTIONS=--max-old-space-size=1024 docker compose build blogx_web
  NODE_OPTIONS=--max-old-space-size=1024 docker compose build blogx_admin
  docker compose up -d
  docker compose ps
  docker compose exec blogx_server /app/server -f config/settings.yaml -db
  bash ../../../scripts/verify-deploy.sh
  ```

- **动手前先看机器余量**：`free -h` / `df -h`。记录当前运行镜像 digest / `sha-<7位>`（离线构建时先
  `docker tag blogx-server:production blogx-server:<日期>-pre<票号>`），库先备份到 `backups/`。
- **部署完要验收**，不是看容器 healthy 就结束：`scripts/verify-deploy.sh`、站点 200、`/robots.txt`、
  `/api/sitemap.xml`、新端点的鉴权（匿名应返回 `code:1003` 而不是 404），以及 `docker logs` 里没有启动错误。

## Agent skills

### Issue tracker

Issues 在 GitHub Issues（`Jenlybein/NewblogX`），用 `gh` CLI 读写。见 `docs/agents/issue-tracker.md`。

### Triage labels

五个 triage 角色与标签字符串同名（`needs-triage` / `needs-info` / `ready-for-agent` / `ready-for-human` / `wontfix`）。见 `docs/agents/triage-labels.md`。

### Domain docs

单上下文（single-context）：根目录 `GLOSSARY.md` + `docs/adr/`。见 `docs/agents/domain.md`。


