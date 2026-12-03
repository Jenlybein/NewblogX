# blogx

个人博客与内容社区项目：Go 后端（`backend/`，module `myblogx`）+ 两个 Nuxt 前端（`frontend/` 读者站、`frontend_admin/` 管理后台）+ `deploy/` 基础设施。前后端唯一耦合是后端生成的 OpenAPI 契约。

- 运行 / 部署 / 运维：[`README.md`](./README.md)
- 文档地图：[`docs/README.md`](./docs/README.md)（架构总纲、26 条现行 ADR、待办、第三方词表声明）
- 领域词汇：[`GLOSSARY.md`](./GLOSSARY.md)
- 运行时策略技能：[`skills/README.md`](./skills/README.md)

## 分支与 CI

- **`main` 只走 PR，禁止直接 push 或用管理员权限 bypass**。固定流程：开分支 → push → `gh pr create` → 等 20 项状态检查全绿 → squash merge → 删分支。
- `backend (integration)` 切 6 片（`1/6`…`6/6`），`backend (integration race)` 切 2 片（并发包名单见 `scripts/ci-race-packages.txt`）。**改分片数或 job 名必须同步改分支保护必过列表**。
- **push 后必须核对 CI 结果**，不以本地部分测试代替 CI：
  ```bash
  gh pr checks <pr>
  gh run view <run-id> --log-failed
  ```
- **合并后 `main` 上的 CI 会被跳过是有意的**：`precheck` 对以 `(#数字)` 结尾的 squash 提交跳过重复验证；需强制跑全量用 `workflow_dispatch`。

## 开发与门禁红线

- **提交前跑门禁**：改动涉及对应模块时，至少跑通 `scripts/gates/run.mjs --group <backend|frontend|contract>`（完整对齐 CI 用 `bash scripts/check.sh`）。
- **契约改动必三步同步**：改 Go HTTP/DTO 注解后依次执行 `cd backend && make openapi` → 两端 `pnpm openapi:types` → `node scripts/check-contract-freshness.mjs`，按需抬高 `scripts/contract-structures.json` 的 `minimumEntries`，**禁止手改生成物**。
- **运行时策略与敏感数据**：改 `skills/**/SKILL.md` 后必跑 `node scripts/check-skills.mjs` 与 `--self-test`；涉政/暴恐敏感词条与私密配置绝不进仓库、默认 yaml 或 CI 日志。
- **架构约束**：业务模块间零 import、禁止 `type Deps struct`、ID 统一用 `ctype.ID`（非裸 `uint64`）、运行时配置必须登记在 `sectionRegistry`、所有配置回写必须整段回写。

## 生产部署（3.6G 小内存机）

1. **动前检查**：先看 `free -h` / `df -h`，给当前镜像打回滚 tag（`docker tag blogx-server:production blogx-server:<日期>-pre<票号>`），备份数据库到 `backups/`。
2. **固定顺序**：先 `docker compose down`（**不加 `-v`**，避免 nginx 握旧容器 IP 导致 502），再**串行**构建镜像，最后 `up -d`。禁止直接 `up -d --build` 并行构建。
3. **防 OOM**：构建 `blogx_web` / `blogx_admin` 前如内存吃紧，先 `docker compose stop es clickhouse`（约腾 1.5G），并用 `NODE_OPTIONS=--max-old-space-size=768`（或 `1024`）串行构建；以 `docker images` 的 `CREATED` 时间戳判断镜像是否编完（OOM 重启会清空 `/tmp` 日志）。
4. **必跑 `-db`**：任何新表、新列或开关数据迁移，必须在新镜像 `up -d` 且 healthy 后执行（`schema.sql` 编译在二进制内，且 `-db` 依赖已就绪的 Redis/MySQL，**用 `exec` 而非 `run --rm --no-deps`**）：
   ```bash
   docker compose exec blogx_server /app/server -f config/settings.yaml -db
   ```
5. **部署验收**：验证站点 200、`/robots.txt`、`/api/sitemap.xml`、新接口匿名鉴权返回 `code:1003`（非 404），且 `docker logs` 无启动错误。

## Agent 技能配置

- **Issue tracker**：GitHub Issues（`Jenlybein/NewblogX`），`gh` CLI 读写，见 [`docs/agents/issue-tracker.md`](./docs/agents/issue-tracker.md)。
- **Triage labels**：`needs-triage` / `needs-info` / `ready-for-agent` / `ready-for-human` / `wontfix`，见 [`docs/agents/triage-labels.md`](./docs/agents/triage-labels.md)。
- **Domain docs**：单上下文（`GLOSSARY.md` + `docs/adr/`），见 [`docs/agents/domain.md`](./docs/agents/domain.md)。
