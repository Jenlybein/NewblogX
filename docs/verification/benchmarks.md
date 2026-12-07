# 性能基准与优化对比报告（Spec #560）

> **这份文档是什么**：父 Spec [#560](https://github.com/Jenlybein/NewblogX/issues/560) 阶段④五赛道性能提速的统一量化台账（环境说明、优化前基线、根因剖析、已落地优化、优化后实测与诚实物理下限）。  
> **口径原则**：所有基线与对比数字必须来自真实命令/CI run 采集，**禁止编造**；尚未触发推送的远端实测统一留占位行与复现采集命令。

---

## 赛道 1：本地门禁与 PR CI 提速（T16 / #576）

### 1.1 物理下限声明

在 GitHub-hosted `ubuntu-latest` 上存在不可绕过的物理下限（不靠跳过或削弱任何检查凑倍数）：

- **Runner 启动与 `precheck` 串联开销**：约 **10–15s**（实测 `precheck` 耗时 2–5s，于 `+6s..+9s` 结束，下游 20 个必过 job 在 `+9s..+13s` 开始执行）。
- **首次容器拉取与冷启动**（ephemeral VM 不预置镜像）：`mysql:8.0` 拉取+就绪约 **20–26s**、`clickhouse/clickhouse-server:25.3` 约 **18–22s**、`elasticsearch:8.15.3` 约 **35–45s**（通过按需启动 + 后台并行拉起与 Go 编译/纯单测重叠，仅在含 `myblogx/app` 的单片受 ES 启动影响）。
- **前端 Vitest + v8 覆盖率**：`frontend (test)` 实测 **69–113s**、`frontend_admin (test)` 实测 **34–53s**（并行于后端分片执行；当后端热缓存压进 ~60–75s 后，前端单测覆盖率将成为下一段次关键路径）。

### 1.2 优化前 PR CI 基线（真实 GitHub Actions Runs）

采集命令：`gh run view <run-id> --repo Jenlybein/NewblogX --json databaseId,startedAt,updatedAt,headSha,jobs`

| Run ID | 日期（UTC） | Commit SHA | PR / 标题 | `gates canary` 是否真跑 | 总墙钟时间 | 关键路径 Job |
| --- | --- | --- | --- | --- | ---: | --- |
| `47545048039` | 2026-12-05 | `fc281861` | #559 `fix(markdown,web): 列表内块级公式不再 panic/丢缩进...` | 否（13s） | **254s（4m 14s）** | `backend (integration 5/6)` 244s / `race 1/2` 244s |
| `47208084819` | 2026-12-03 | `f53fa707` | #558 `docs: 全仓文档治理、ADR 压缩至 26 篇并重写 README` | **是（264s）** | **367s（6m 07s）** | `backend (integration race 2/2)` 356s |
| `46851399828` | 2026-12-02 | `6ee1f93f` | #557 `feat(ai): 后台可配置 PageAgent 页面操作能力矩阵...` | 否（11s） | **259s（4m 19s）** | `backend (integration 4/6)` 245s |
| `47773118043` | 2026-12-07 | `c08f4461` | #581 `feat(verification): 四阶段工程治理...`（T1 合入后初始基线） | 否（14s） | **279s（4m 39s）** | `backend (integration 6/6)` 269s |

#### 各 Job 耗时明细（单位：秒，按 `completedAt - startedAt`）

| Job 显示名（后 20 项均为 `main` 分支保护必过检查） | `47545048039` | `47208084819` | `46851399828` | `47773118043` | 3 次历史均值 |
| --- | ---: | ---: | ---: | ---: | ---: |
| `precheck（是否需要跑 CI）` | 3 | 2 | 5 | 3 | 3.3 |
| `backend (build / vet / test)` | 140 | 173 | 142 | 198 | 151.7 |
| `backend (archcheck)` | 19 | 28 | 27 | 20 | 24.7 |
| `backend (contract up-to-date)` | 51 | 52 | 65 | 44 | 56.0 |
| `backend (integration 1/6)` | 237 | 253 | 232 | 264 | 240.7 |
| `backend (integration 2/6)` | 157 | 202 | 229 | 180 | 196.0 |
| `backend (integration 3/6)` | 222 | 264 | 226 | 191 | 237.3 |
| `backend (integration 4/6)` | 241 | 246 | 245 | 191 | 244.0 |
| `backend (integration 5/6)` | 244 | 304 | 210 | 250 | 252.7 |
| `backend (integration 6/6)` | 198 | 228 | 219 | 269 | 215.0 |
| `backend (integration race 1/2)` | 244 | 209 | 225 | 189 | 226.0 |
| `backend (integration race 2/2)` | 229 | 356 | 200 | 264 | 261.7 |
| `frontend (lint)` | 95 | 103 | 76 | 91 | 91.3 |
| `frontend (typecheck)` | 37 | 44 | 39 | 48 | 40.0 |
| `frontend (test)` | 96 | 141 | 88 | 92 | 108.3 |
| `frontend (contract types up-to-date)` | 23 | 32 | 28 | 21 | 27.7 |
| `frontend_admin (lint)` | 36 | 47 | 36 | 46 | 39.7 |
| `frontend_admin (typecheck)` | 49 | 40 | 52 | 42 | 47.0 |
| `frontend_admin (test)` | 85 | 71 | 86 | 86 | 80.7 |
| `frontend_admin (contract types up-to-date)` | 34 | 29 | 30 | 30 | 31.0 |
| `gates canary (must fail)` | 13 | 264 | 11 | 14 | 96.0 |
| **整轮总墙钟（run `updatedAt - startedAt`）** | **254** | **367** | **259** | **279** | **293.3** |

#### 关键路径步骤拆解（以 `47545048039` 与 `47208084819` 日志为准）

| Job（Run） | 容器初始化 | `go mod` 冷下载 | Go 冷编译 | 真实 `go test` 累计 | 步总耗时 |
| --- | ---: | ---: | ---: | ---: | ---: |
| `backend (build / vet / test)` (`47545048039`) | 0s | ~8s（184 个模块） | ~102s + vet 18s | — | 140s |
| `backend (integration 2/6)` (`47545048039`) | 44s（MySQL+ES） | ~9s（212 个模块） | ~90s | **0.54s**（19 包） | 157s |
| `backend (integration 5/6)` (`47545048039`) | 57s（MySQL+ES） | ~9s（214 个模块） | ~125s | **40.79s**（23 包） | 244s |
| `backend (integration race 1/2)` (`47545048039`) | 53s（MySQL+ES） | ~8s（213 个模块） | ~137s | **32.41s**（9 包） | 244s |
| `backend (integration race 2/2)` (`47545048039`) | 63s（MySQL+ES） | ~8s（213 个模块） | ~99s | **48.83s**（9 包） | 229s |
| `frontend (lint)` (`47545048039`) | 0s | pnpm 14s + lint 14s | **48s**（`generate-deco-parameters` 冷跑 `go test`） | — | 95s |
| `backend (contract up-to-date)` (`47545048039`) | 0s | 11s + `swag` 冷编 **21s** | — | 6s | 51s |
| `gates canary (must fail)` (`47208084819`) | 0s | `swag` **37s** + `go-mod` 12s + `pnpm`×2 **18s** | §7 路由对账冷编 **95s** | §11 覆盖率 39s + 其余 ~43s | 264s |

### 1.3 实证定位的 6 项核心根因

1. **`refs/heads/main` 缓存数为 0（最深根因）**：GitHub Actions 缓存按 git ref 隔离，PR 分支只能读取自身与 `main` 的缓存，不能跨 PR 互读。由于 `ci.yml` 的 `precheck` 会跳过 `main` 的 squash merge 提交，`gh cache list --ref main` 返回 **0 条**，导致每个新 PR 承受 100% 冷下载与冷编译（~100–145s/runner）。
2. **`setup-go@v5` 7.1 KiB 空缓存投毒 + 10 GiB 配额驱逐**：
   - 11 个 Go job 共用 `setup-go-Linux-x64-ubuntu26-go-1.25.14-<sha256(go.sum)>` 主键。`gates canary` 在判定改动前就执行 `setup-go@v5`，常规 PR 13s 退出时未执行任何 `go` 命令，却抢先写入 **`7.12–7.18 KiB` 空归档**（实测 cache ID `11631335077` / `11694285540`）。后续所有 integration/race job 全部「primary key cache hit (~0 MB)」并重新下载 212+ 个 Go 模块，即使**同一 PR 第二次 push 依然冷下**。
   - `gobuild-*` 近似回退命中了 `contract` 先保存的 **32.6 MiB**（仅含 `swag`）缓存，而非后端编译产物。
   - 每个 PR 写 9 份 ~200–265 MiB 的重复分片 `gobuild-*`（~1.95 GiB）+ 2 份 `node-cache-pnpm-*`（296 + 314 = 611 MiB）= **~2.57 GiB/PR**。实测仓库活跃缓存总量已达 **`10,494,173,411` bytes（~9.77 GiB，59 条）**，约每 4 个 PR 就会撞上 GitHub 10 GiB 上限并互相驱逐。
3. **8 个后端 runner 全部静态阻塞拉起 Elasticsearch（39–69s）**：经 `go list -tags integration -json ./...` 传递依赖分析，全仓 189 个包中**仅有 `myblogx/app` 1 个包**使用 `escontainer`（MySQL 19 个、ClickHouse 3 个、Redis 1 个）。GitHub Actions `services:` 串行拉取 `mysql:8.0`（~7s，健康耗时 26s）再拉取 `elasticsearch:8.15.3`（~12s，10s 轮询间隔健康耗时 **+32s**），阻塞 `checkout` / `cache` / Go 编译长达 **39–69s**。
4. **Naive 轮询分片造成 66× 测试耗时偏斜**：

| 分片（旧 `i % total == idx`） | `47545048039` 测试和 | `47208084819` 测试和 | `46851399828` 测试和 | 均值 | 旧分片内最重包 |
| --- | ---: | ---: | ---: | ---: | --- |
| `integration 1/6` | 23.2s | 36.5s | 30.6s | 30.1s | `log/writer` (~20.4s), `comment/mysql` (~4.0s), `app` (~2.0s) |
| `integration 2/6` | **0.5s** | **0.5s** | **0.9s** | **0.6s** | 无重包（全为纯单测） |
| `integration 3/6` | 9.1s | 10.5s | 10.7s | 10.1s | `redis_ai_run` (~5.3s), `cmd/cli` (~3.2s) |
| `integration 4/6` | 24.9s | 20.5s | 23.1s | 22.8s | `article/http` (~10.4s), `mysql/ddl` (~5.5s) |
| `integration 5/6` | **40.8s** | **36.6s** | **41.5s** | **39.6s** | **`analytics/clickhouse` (~21.1s) + `article/mysql` (~16.7s) 双重堆叠** |
| `integration 6/6` | 17.4s | 21.5s | 22.5s | 20.5s | `log/persist` (~17.3s), `user/mysql` (~1.8s) |
| `integration race 1/2` | 32.4s | 31.6s | 40.5s | 34.8s | `log/writer` (~25.8s) |
| `integration race 2/2` | 48.8s | 42.7s | 32.5s | 41.3s | `log/persist` (~27.8s), `llm` (~3.5s), `app` (~2.3s) |

5. **前端/工具链无缓存与冗余安装**：
   - `frontend (lint)` 中 `node scripts/generate-deco-parameters.mjs --check` 内部调用 `go test -count=1 ./internal/site/adapter/http/`，但该 job 未配置 `setup-go` 与 Go 缓存，每次冷下冷编耗 **38–63s**。
   - `frontend_admin (contract types up-to-date)` 仅运行 `openapi-typescript ../backend/docs/swagger.json`，却多余安装了 `frontend` 全部依赖（浪费 5–9s）。
   - `contract` 与 `gates-canary` 未缓存 `~/go/bin/swag`（每次冷 `go install` 耗 **20–37s**）；`gates-canary` 也未配置 `pnpm` 缓存。
   - 说明：`backend (archcheck)` 在冷缓存下仅 19–28s（`go run ./tools/archcheck` 两遍之间 Go 1.25 已复用 `GOCACHE` 编译产物），且为避免与 T2 并发修改 `scripts/gates/gates.json` / `scripts/tool-versions.env` 冲突，本票不改动这两份文件。
6. **本地 `scripts/check.sh` 重复运行整套前端 Vitest**：`check.sh frontend` 先对两端执行 `pnpm test`（`vitest run`），随后又执行 `pnpm test:coverage`（`vitest run --coverage`，严格超集），每次白跑约 **75–90s**；且 `nuxt prepare` 固定写 `/tmp/nuxt-prepare.log`，阻碍两端并行。

### 1.4 已落地优化与零假绿保障

| 优化项 | 修改文件 | 零假绿 / 单一来源保障 | 预期收益 |
| --- | --- | --- | --- |
| 禁用 `setup-go` 内置缓存（`cache: false`），拆分为 `gomod-v1` / `gobuild-v1-(nonrace\|race)` / `gotools-v1-swag` | `.github/workflows/ci.yml` | 消除 7 KiB 空缓存投毒；`swag` 命中缓存后仍由 `check-contract-freshness.mjs` 调 `go version -m` 核验精确版本，不一致即 `TOOL_VERSION_MISMATCH` | 热缓存下消除 ~8–9s 模块冷下 + ~90–140s Go 冷编 + ~20–37s `swag` 冷编 |
| 新增 `main` 分支异步缓存预热 workflow（仅依赖/源码变更触发） | `.github/workflows/cache-warm.yml` | 不改动 `ci.yml` 在 `main` 上的 6s 跳过语义；不阻塞 PR；`main` 命中 `-full-` 后 PR 不再回写 8 份分片缓存（单次全仓预热 ~1.06 GiB 替代每 PR ~2.57 GiB） | 每个新 PR **首次 push** 即可命中热缓存，彻底解除 10 GiB 驱逐循环 |
| 统一两端 `pnpm-store-v1` 内容寻址缓存 + 移除 `contract-types` 冗余 `frontend` 安装 | `.github/workflows/ci.yml` | 仍经唯一入口 `scripts/gates/install.mjs pnpm` 执行；`lint`/`typecheck`/`test` 保留 `frontend_admin` 所需的读者站依赖 | pnpm 缓存减半（~611 MiB → ~320 MiB），消除 8 路抢锁与 admin `contract-types` 5–9s 冗余安装 |
| 耗时加权 LPT 装箱分片器 + 按需并行后台容器启动（与纯单测/预编译重叠） | `scripts/ci/shard.mjs`、`scripts/ci/run-backend-shard.sh`、`ci.yml` | **100% 保留 20 项分支保护必过 job 原名**（零分支保护变更风险）；动态解析 Go 传递 `import` 识别容器依赖；仅单片恰有 1 个 CH/Redis 包时共享容器避免并发 `TRUNCATE` 竞争；任一容器拉取/健康检查失败立即 `exit 1`（**比原先 `testcontainers` 的 `t.Skipf` 更严格**）；末尾断言 `executed == selected` | 集成片测试权重极差 **0.2s**（27.8–28.0s）；**5/6 集成片与 1/2 竞态片完全跳过 ES 拉起**；健康检查轮询 10s/5s → 1s；容器拉取与 Go 编译重叠省 ~35–55s |
| `frontend (lint)` 为 `generate-deco-parameters.mjs --check` 恢复只读 Go 缓存 | `.github/workflows/ci.yml` | 校验脚本与测试不变，仅复用 `gomod-v1` + `gobuild-v1-nonrace` | `frontend (lint)` 省 ~35–55s（95s → ~40s） |
| `gates-canary` 先做 `gate-changes` 判定再按需安装工具链并恢复全套缓存 | `.github/workflows/ci.yml` | 保留 PR 标题 `[canary]`（通过 `env` 传入防注入）与路径正则触发条件，全量执行 `scripts/verify-gates.sh` | 常规 PR 13s → ~6s；触及门禁 PR 264s → ~65–85s（热缓存） |
| 本地 `scripts/check.sh` 去除重复 `pnpm test`、支持按步耗时输出 + 可选 `BLOGX_PARALLEL=1` / `BLOGX_RACE_SCOPE=ci` | `scripts/check.sh` | 默认 `BLOGX_RACE_SCOPE=all` 与全量 `test:coverage` 不削弱任何本地检查；`/tmp/nuxt-prepare-$$-*.log` 进程隔离 | 本地前端门禁默认省 **~75–90s**；`BLOGX_PARALLEL=1` 额外省 ~35–45% |
| 接入 `scripts/ci` 行为与契约单测（15 条 `node --test`） | `scripts/ci/shard.test.mjs`、`scripts/ci/workflow.test.mjs` | 由 `ci.yml`（`frontend-lint`）与 `check.sh gates` 自动执行，守住 20 项必过检查名与防缓存投毒约束 | 防止未来改动静默破坏分片完整性和必过检查名 |

#### 优化后真实分片均衡度（`c08f4461`，189 个后端包 + 18 个竞态包）

由 `bash scripts/ci/run-backend-shard.sh --dry-run` 实测：

| 分片 | 包数 | LPT 预估权重 | `unit` / `fastService` / `esService` | 按需启动服务 |
| --- | ---: | ---: | :---: | --- |
| `backend (integration 1/6)` | 35 | 27.9s | 31 / 4 / 0 | `mysql` (3), `clickhouse` (1) |
| `backend (integration 2/6)` | 28 | 28.0s | 25 / 3 / 0 | `mysql` (2), `clickhouse` (1) |
| `backend (integration 3/6)` | 31 | 28.0s | 28 / 2 / 1 | `mysql` (3), **`elasticsearch` (1)** |
| `backend (integration 4/6)` | 28 | 27.9s | 24 / 4 / 0 | `mysql` (3), `clickhouse` (1) |
| `backend (integration 5/6)` | 31 | 27.8s | 27 / 4 / 0 | `mysql` (4) |
| `backend (integration 6/6)` | 36 | 27.8s | 31 / 5 / 0 | `mysql` (4), `redis` (1) |
| **合计（集成）** | **189** | **极差 0.2s** | **166 / 22 / 1** | ES 仅 1/6 片、CH 3 片各 1 个（零冲突） |
| `backend (integration race 1/2)` | 15 | 37.8s | 12 / 3 / 0 | `mysql` (2), `clickhouse` (1) |
| `backend (integration race 2/2)` | 3 | 38.0s | 1 / 1 / 1 | `mysql` (1), **`elasticsearch` (1)**, `clickhouse` (1) |
| **合计（竞态）** | **18** | **极差 0.2s** | **13 / 4 / 1** | ES 仅 1/2 片、CH 2 片各 1 个（零冲突） |

### 1.5 优化后实测结果（PR #581 真实 GitHub Actions Runs，合入后补测 `main` 预热）

> 采集命令：
> ```bash
> gh run view 47846829438 --repo Jenlybein/NewblogX --json databaseId,startedAt,updatedAt,conclusion,headSha,jobs
> gh api repos/Jenlybein/NewblogX/actions/cache/usage
> gh cache list --repo Jenlybein/NewblogX --ref main --limit 20
> ```

| 场景 | Run ID | Commit SHA | 总墙钟时间 | 最慢 Job（耗时） | `gates canary` | `frontend (lint)` | 对比基线均值（293s） |
| --- | --- | --- | ---: | --- | ---: | ---: | --- |
| 优化前均值（3 次历史 PR） | `47545048039` / `47208084819` / `46851399828` | — | **293s（254–367s）** | `race 2/2` 356s / `int 5/6` 244s | 11–264s | 76–103s | 1.00×（基线） |
| PR #581 阶段②首绿（冷缓存 + 新分片/并行容器 + 含全量 canary） | [`47789328338`](https://github.com/Jenlybein/NewblogX/actions/runs/47789328338) | `69e4bc6d` | **311s（5m 11s）** *(非 canary 263s)* | `gates canary` 300s / `int 6/6` 252s | **300s（真跑）** | 105s | 1.18× 对比历史 canary `367s`（冷缓存） |
| **PR #581 阶段①②终验（热缓存 + LPT 分片 + 并行按需容器，21/21 全绿）** | [`47846829438`](https://github.com/Jenlybein/NewblogX/actions/runs/47846829438) | `26565436` | **164s（2m 44s）** *(非 canary 最慢 job 111s = 1m 51s，墙钟 +121s)* | `gates canary` **153s** / 非 canary：`frontend (test)` **111s**、`race 2/2` **89s** | **153s（真跑，比基线 264s 降 42%）** | **75s** | **1.79× 提速**（对比 canary 基线 `367s` **2.24× 提速**；非 canary 对比 `254s` **2.10× 提速**） |
| `main` 合入触发 `cache-warm.yml` 后首个新 PR（热缓存） | _TBD（合入后回填）_ | _TBD_ | _TBD_ | _TBD_ | _TBD_ | _TBD_ | _TBD_ |

> **`47846829438`（`26565436`，21/21 全绿）关键分项实测**：
> - 后端单测编译 `backend (build / vet / test)`：**36s**（优化前均值 151.7s，**4.2× 提速**）；`backend (contract up-to-date)`：**28s**（均值 56.0s，**2.0×**）；`backend (archcheck)`：**31s**（含 `skills-format` + `verification --tla --strict-bugs` 9 份 TLC 全量检验！）。
> - 后端 6 个集成片：**49s–74s**（`1/6` 49s、`6/6` 55s、`5/6` 58s、`2/6` 63s、`4/6` 65s、`3/6` 含 ES 74s，对比优化前 157–304s）；2 个竞态片：`race 1/2` **53s**、`race 2/2`（含 ES）**89s**（对比优化前 200–356s）。
> - 随着后端热缓存压进 49–89s，非 canary 关键路径已按 §1.1 预测正式转移至 **`frontend (test)` 111s（1m 51s）**（`frontend_admin (test)` 70s）。
> - 采集时仓库缓存快照（`main` 尚未合入预热）：`active_caches_count: 65`、`active_caches_size_in_bytes: 12,853,209,542`（合入 `main` 后由 `cache-warm.yml` 接管全量单份缓存）。

---

## 赛道 2：生产镜像构建与部署（T17 / #577）

_待 T17 落地后补充构建耗时、镜像体积与 3.6G 主机内存峰值对比。_

## 赛道 3：后端核心 HTTP 读路径与纯计算热点（T18 / #578）

### 3.1 测量口径、环境与物理下限声明

- **实测环境**：`windows/amd64`、`AMD Ryzen 9 5900HS with Radeon Graphics`（16 逻辑核），每项微基准在**优化前（未改业务代码）**与**优化后**同机运行 `go test -run='^$' -bench='.' -benchmem -count=5`，取 5 次样本中位数（`ns/op`、`B/op`、`allocs/op` 与自定义查询/字节计数）。
- **复现命令**：
  ```bash
  cd backend
  go test -run='^$' -bench='.' -benchmem -count=5 \
    ./utils/markdown \
    ./internal/platform/es/articlesync \
    ./internal/platform/contentfilter \
    ./internal/article/app \
    ./internal/article/adapter/http \
    ./internal/search/app \
    ./internal/comment/app
  ```
- **零语义变更红线**：不弱化或改变鉴权、验证码、AI 每日配额、Outbox、点赞/收藏权威写、CountLedger、合规审查链与敏感词匹配语义；保留 `github.com/yihleego/trie`（[ADR-0032](../adr/0032-content-filter.md)）；OpenAPI 契约（`backend/docs/swagger.json`）与 `backend/go.mod`（`go 1.25.1`）零漂移；零破坏性 DDL（A1）。
- **物理下限与本机 Docker 状态说明**：
  - 后端读路径的不可压缩下限在于外部存储 RTT（MySQL InnoDB 页读 + Redis 批次网络往返 + Elasticsearch Lucene 倒排检索与高亮），以及 `goldmark` 单遍 Markdown 解析与 `yihleego/trie` AC 自动机扫描的线性扫描成本。
  - **本会话中本机 Docker Desktop 守护进程未启动**，因此本节实测数据由 Go `testing.B`（纯计算微基准 + `apptest`/stub 读路径 CPU 与查询次数计数基准）现场采集；本地真依赖（`deploy/compose/local`：真 MySQL + Redis + ES）固定种子 HTTP 压测脚本 [`scripts/perf/backend-load.mjs`](../../scripts/perf/backend-load.mjs) 已落地并通过 `--self-test`（含 localhost 防线、确定性 SQL 生成、百分位计算及本地 127.0.0.1 6 端点端到端压测）与 `--dry-run` 校验，待本地 Docker 启动后可直接复现真容器 P50/P95/P99 与 QPS 对比。

### 3.2 纯计算热点优化前后实测（`-count=5` 中位数）

| 包与基准项 | 优化前 `ns/op` | 优化后 `ns/op` | 提速倍数 | 优化前 → 优化后 `B/op` | 优化前 → 优化后 `allocs/op` | 核心根因与零语义变更优化 |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| `utils/markdown` / `BenchmarkExtractText_LongArticle` | 100,892 | **342.1** | **294.92×** | 82,336 → **0** (-100.0%) | 2 → **0** (-100.0%) | 按 UTF-8 `DecodeRuneInString` 计数截断替代整篇 `[]rune(s)` 分配 |
| `utils/markdown` / `BenchmarkMdToSafe_InlineSVG` | 3,949,415 | **182,623** | **21.63×** | 3,995,741 → **208,978** (-94.8%) | 19,085 → **1,474** (-92.3%) | 提升 `bluemonday` 策略为包级只读单例（`init` 预热 + `-race` 并发验证） |
| `utils/markdown` / `BenchmarkSanitizeRichTextHTML` | 272,992 | **13,097** | **20.84×** | 250,776 → **9,347** (-96.3%) | 993 → **140** (-85.9%) | 复用 `userContentPolicy` 单例，消除每次调用编译正则与策略树 |
| `utils/markdown` / `BenchmarkMdToContentParts_Article` | 540,465 | **242,192** | **2.23×** | 561,014 → **327,459** (-41.6%) | 3,195 → **1,590** (-50.2%) | 单遍 AST 分桶渲染替代每节重解析，同步派生 `content_head` |
| `utils/markdown` / `BenchmarkMdToSafe_Math` | 76,048 | **56,389** | **1.35×** | 82,356 → **68,194** (-17.2%) | 486 → **461** (-5.1%) | 字节扫描替换行切片分配 + 单遍 `strings.Builder` 还原公式块 |
| `utils/markdown` / `BenchmarkMdToSafe_Plain` | 304,759 | **256,328** | **1.19×** | 233,279 → **209,325** (-10.3%) | 1,616 → **1,589** (-1.7%) | `!strings.Contains(source, "$$")` 与 `](#` 快速路径跳过无公式/锚点扫描 |
| `utils/markdown` / `BenchmarkMdToText_Article` | 102,497 | **92,878** | **1.10×** | 77,987 → **61,323** (-21.4%) | 861 → **834** (-3.1%) | 复用 `strictTextPolicy` 单例 + 单遍 `collapseWhitespace` |
| `utils/markdown` / `BenchmarkMdToPlainText_Article` | 419,258 | **393,656** | **1.07×** | 282,998 → **242,176** (-14.4%) | 3,927 → **3,677** (-6.4%) | 单遍 `normalizePlainTextLines` + 复用策略与 `htmlEscapeReplacer` |
| `es/articlesync` / `BenchmarkBuildArticleESDocument_10Sections` | 683,909 | **218,844** | **3.13×** | 673,415 → **321,608** (-52.2%) | 4,424 → **1,549** (-65.0%) | `MdToContentPartsAndHead` 消除每篇 `2H+2` 次重复全篇 Markdown 解析 |
| `es/articlesync` / `BenchmarkBuildArticleESDocument_20Sections` | 1,358,057 | **424,487** | **3.20×** | 1,312,858 → **632,465** (-51.8%) | 8,761 → **3,081** (-64.8%) | 同上（20 节长文降幅稳定 ~3.2×，ES 投影文档逐字节一致） |
| `contentfilter` / `BenchmarkEngineFilter_CleanArticle` | 227,559 | **97,518** | **2.33×** | 125,520 → **16,498** (-86.9%) | 7 → **2** (-71.4%) | 单遍折叠阴影 UTF-8 缓冲池化 + 延迟 `[]rune(text)` 至真正命中 |
| `contentfilter` / `BenchmarkEngineFilter_CleanShort` | 2,798 | **1,294** | **2.16×** | 1,456 → **272** (-81.3%) | 7 → **2** (-71.4%) | 同上 + ASCII/CJK 快速路径（全码位与 `unicode` 等价单测兜底） |
| `contentfilter` / `BenchmarkEngineFilter_HitArticle` | 158,149 | **105,183** | **1.50×** | 87,168 → **34,222** (-60.7%) | 36 → **31** (-13.9%) | 排序白名单早退 + 原地 `replaceRunesInPlace` + 无白名单跳过匹配 |

### 3.3 HTTP / 用例读路径优化前后实测（CPU + 查询/往返次数消减）

| 包与基准项 | 优化前 `ns/op` | 优化后 `ns/op` | 提速倍数 | 内存 `B/op`（`allocs/op`） | 外部 I/O / 查询计数消减 | 落地优化说明 |
| --- | ---: | ---: | ---: | ---: | --- | --- |
| `search/app` / `BenchmarkSearchRegular_20HitsHasMore` | 2,383,617 | **492,298** | **4.84×** | 1,056,489 → **147,583** (-86.0%)<br>8,102 → **894** (-89.0%) | ES `_source` 响应：**185,950 → 20,932 B/op (-88.7%)**<br>Redis 计数 ID：**21 → 20/op** | 常规搜索 `_source` 剔除 `json:"-"` 的 `content_parts`（仅 `ai/app.SearchForAnswer` 置 `IncludeContentParts=true`）；先截断 `limit+1` 再查计数；强类型 `SearchBodyInto` 替代 `map[string]any` |
| `article/app` / `BenchmarkServiceList_20Articles` | 30,966 | **18,865** | **1.64×** | 46,264 → **32,336** (-30.1%)<br>284 → **162** (-43.0%) | 分类查询：**20 → 1/op (-95%)**<br>事务 `BEGIN/COMMIT`：**1 → 0/op** | `Categories().FindMany` 消除 N+1；纯读切 `ReadOnly` 免事务；MySQL `List`/`listByAuthor` 加 `.Omit("content")` 免扫 `LONGTEXT` 正文 |
| `article/app` / `BenchmarkServiceDetail` | 8,231 | **1,596** | **5.16×** *(注)* | 10,904 → **2,408** (-77.9%)<br>93 → **18** (-80.6%) | 事务 `BEGIN/COMMIT`：**1 → 0/op (-100%)** | 纯读切 `ReadOnly` 免 `BEGIN`/`COMMIT`；`Detail`、`ListHotTopCards` 等 14 处纯读方法统一走只读路径，全部写路径保留 `WithinTx` |
| `article/app` / `BenchmarkServiceListHotTopCards` | 7,148 | **1,343** | **5.32×** *(注)* | 10,256 → **1,760** (-82.8%)<br>86 → **11** (-87.2%) | 事务 `BEGIN/COMMIT`：**1 → 0/op (-100%)** | 同上 |
| `article/adapter/http` / `BenchmarkHandlerDetail_WithInlineImages` | 27,288 | **25,254** | **1.08×** *(内存)* | 24,616 → **21,106** (-14.3%)<br>171 → **123** (-28.1%) | `image_models` 查询：**4 → 1/op (-75%)**<br>事务 `BEGIN/COMMIT`：**1 → 0/op** | 封面 + 作者头像 + 正文内联图片合并为单次 `MustResolveWithMeta`（`SELECT id, url, status FROM image_models WHERE url IN ?`），省去 3 次串行 SQL 往返；顺带优化 `siteImageResolver.IDsByURLs` 为单批 `IN` |
| `comment/app` / `BenchmarkServiceListReplies_20_Anonymous` | 4,552 | **4,205** | **1.08×** *(内存)* | 6,304 → **5,472** (-13.2%)<br>23 → **16** (-30.4%) | Redis 批次：**2 → 1/op (-50%)**<br>匿名点赞查询：**1 → 0/op (-100%)** | `ListReplies` 将 `rootID` 并入同一批 `counterBatch`；匿名读者 `viewerID == 0` 跳过 `diggedSet` 查询；`redis_article.setHistoryCache` 改 Pipeline 合并 `HSet`+`ExpireAt` |

> *(注)*：`BenchmarkServiceDetail` 与 `BenchmarkServiceListHotTopCards` 在 `apptest` 内存伪造仓储下因免去了 16 仓快照呈现 `5.16× / 5.32×`；在真实 MySQL 生产链路上，其实际收益为每次纯读请求消除 2 次 SQL 往返（`BEGIN` + `COMMIT`）与事务句柄分配，同样零语义变化。

### 3.4 零破坏性 DDL 增量二级索引（10 张表、16 条索引）

全部新增索引均满足 **A1 零破坏性 DDL**：同步登记于 [`backend/internal/platform/mysql/ddl/schema.sql`](../../backend/internal/platform/mysql/ddl/schema.sql) 与 [`backend/internal/platform/mysql/ddl/migrate.go`](../../backend/internal/platform/mysql/ddl/migrate.go) 的 `indexAdditions`，`ddl.Apply(db)`（`-db` 部署步骤）通过查 `information_schema.STATISTICS` 幂等补齐，并由静态单测 `index_additions_test.go` 与真 MySQL 集成测试 `TestIndexAdditionsMatchSchemaSQL` 双重兜底：

| 表名 | 索引名 | 列定义 | 服务的读/扫描热点 |
| --- | --- | --- | --- |
| `article_models` | `idx_article_public_created` | `(publish_status, visibility_status, deleted_at, created_at DESC, id DESC)` | 公开列表/归档与 Sitemap 排序扫描 |
| `article_models` | `idx_article_author_created` | `(author_id, deleted_at, created_at DESC, id DESC)` | 作者文章列表与主页按时间排序 |
| `article_models` | `idx_article_author_views` | `(author_id, deleted_at, view_count DESC, id DESC)` | 作者热门文章排行 |
| `article_models` | `idx_article_status_updated` | `(publish_status, deleted_at, updated_at)` | 已发布文章增量同步与状态巡检 |
| `outbox_event_models` | `idx_outbox_status_available` | `(status, available_at, id)` | Outbox Relay 轮询待投递事件 |
| `outbox_event_models` | `idx_outbox_status_updated` | `(status, updated_at, id)` | Outbox 过期/完成事件清理 |
| `comment_models` | `idx_comment_article_root_del_status_created` | `(article_id, root_id, deleted_at, status, created_at, id)` | 一级评论与二级回复分页（消除 filesort） |
| `article_ai_score_record_models` | `idx_ai_score_article_created` | `(article_id, created_at DESC, id DESC)` | 按文章查最新 AI 质量评分记录 |
| `article_review_task_models` | `idx_review_task_status_created` | `(status, deleted_at, created_at DESC, id DESC)` | 后台待审队列分页排序 |
| `article_review_task_models` | `idx_review_task_article_status` | `(article_id, status, deleted_at, id)` | 按文章定位活跃人工审核任务 |
| `article_message_models` | `idx_msg_receiver_read_ts` | `(receiver_id, is_read, deleted_at, created_at DESC, id DESC)` | 站内未读/已读通知分页 |
| `user_article_favor_models` | `idx_favor_user_folder_created` | `(user_id, favor_id, deleted_at, created_at DESC, id DESC)` | 用户收藏夹内文章分页 |
| `user_article_view_history_models` | `idx_view_history_user_updated` | `(user_id, deleted_at, updated_at DESC, id DESC)` | 用户浏览历史按最近访问分页 |
| `user_global_notif_models` | `idx_user_global_notif_user_flags` | `(user_id, deleted_at, is_delete, is_read, notif_id)` | 用户全局公告未读计数与列表 |
| `image_models` | `idx_image_models_url` | `(url(255))` | `imagedisplay` / `media` 按 URL 批量查可见性与 ID（消除全表扫） |
| `image_models` | `idx_image_models_status_created` | `(status, deleted_at, created_at DESC, id DESC)` | 后台图片审核与状态筛选列表 |

### 3.5 本地 Docker 真依赖固定种子压测复现指引

脚本位置：[`scripts/perf/backend-load.mjs`](../../scripts/perf/backend-load.mjs)（零第三方依赖 Node ESM；**内置 localhost 强校验，拒绝一切非 `localhost` / `127.0.0.1` / `[::1]` 目标**，杜绝误打生产站）：

```bash
# 1. 零依赖全链路自检（含 localhost 防线、固定种子 SQL、百分位统计与 6 端点 loopback 端到端）
node scripts/perf/backend-load.mjs --self-test

# 2. 查看固定种子压测计划（不发网络请求）
node scripts/perf/backend-load.mjs --dry-run

# 3. 本地 Docker 启动 deploy/compose/local 后执行固定种子真依赖压测（本机 Docker 当前未启动，待启用后回填下表）
cd deploy/compose/local && docker compose up -d
docker compose exec blogx_server /app/server -f config/settings.yaml -db
cd ../../..
node scripts/perf/backend-load.mjs --emit-seed-sql /tmp/blogx-bench-seed-560.sql --dry-run
# 将 /tmp/blogx-bench-seed-560.sql 导入本地 mysql-master 并等待 CDC/ES 同步后运行：
node scripts/perf/backend-load.mjs --base http://127.0.0.1 --seed 560 --concurrency 8 --requests 200
```

| 真依赖场景（`deploy/compose/local`，`seed=560`，并发 8 × 200 请求） | 端点 | QPS | P50 (ms) | P95 (ms) | P99 (ms) | 状态 |
| --- | --- | ---: | ---: | ---: | ---: | --- |
| 公开文章列表 / 搜索 / 热门置顶 / 详情 / 一级评论 / 二级回复 | 见 `backend-load.mjs --dry-run` | _TBD_ | _TBD_ | _TBD_ | _TBD_ | _本会话本机 Docker Desktop 未启动；脚本已 `--self-test` / `--dry-run` 验收通过，启动本地栈即可复现采集_ |

### 3.6 候选过期读缓存 ADR 提案（仅登记，未直接实现）

按 Spec #560 决策（Q14 / Q21），以下**可能引入有界陈旧（bounded staleness）读语义**的后端缓存方案本票**不直接实现**，整理为独立 ADR 候选供维护者按业务容忍度决定是否立项：

| 候选 ADR | 目标端点 / 读面 | 建议方案 | 预估收益 | 陈旧窗口与失效策略 | 风险与取舍 |
| --- | --- | --- | --- | --- | --- |
| **ADR 候选 A**：热点公开文章详情短 TTL 读穿缓存 | `GET /api/articles/:id`（仅匿名访问已发布且 `visible` 文章） | Redis（或进程内 LRU + `singleflight`）缓存文章正文/元信息投影 30–60s；实时计数器仍直读 Redis `CountLedger` | 热点文章突发流量下 MySQL 读 QPS 降 **70–90%**，P95 从 ~15–25ms 降至 **< 5ms** | 30–60s TTL + 文章更新/强退草稿/删除/可见性变更时主动 `DEL`；仅匿名且公开可见命中，作者看草稿与管理员审核直穿 | 后台改文章状态或改图审状态后若主动失效失败，匿名读者最多可见 30–60s 旧快照（合规撤稿需保证同步 `DEL` 不可丢失） |
| **ADR 候选 B**：首页低频运营位微缓存 | `GET /api/articles/hot-top`、`GET /api/banners`、`GET /api/site/sidebar-cards`、`GET /api/articles/tags` | 进程内 15–60s TTL + `singleflight` 合并击穿 + 后台对应写接口触发本地/Redis PubSub 失效 | 首页 SSR 首屏并行的 4–5 个辅助接口 DB 查询降 **> 95%**，降低小内存生产机 MySQL CPU 抖动 | 15–60s TTL；运营后台修改置顶/Banner/标签/侧栏卡时广播失效 | 多副本部署下需 Redis PubSub 广播失效（当前单机 3.6G 部署可直接进程内失效） |
| **ADR 候选 C**：零陈旧请求合并（`singleflight`） | `GET /api/articles/:id`、`GET /api/search/articles`（热首页第 1 页） | 仅对**同时在飞（in-flight）的完全相同匿名请求**做 `golang.org/x/sync/singleflight` 合并，**请求结束即销毁结果（0 TTL）** | 热点文章或爬虫突发并发时将惊群 DB/ES 查询压为 1 次，且**零陈旧窗口** | 0s（无缓存驻留，仅合并并发窗口内的重复查询） | 需注意下游 `context.Context` 取消隔离（单个客户端断连不应取消共享查询） |

## 赛道 4：读者站 Nuxt SSR 首屏渲染与客户端水合（T19 / #579）

_待 T19 落地后补充 Playwright 性能探测对比。_

## 赛道 5：异步 CDC 与日志管道（T20 / #580）

### 5.1 测量口径、环境与物理下限声明

- **实测环境**：`windows/amd64`、`AMD Ryzen 9 5900HS with Radeon Graphics`（16 逻辑核），优化前（未改业务代码）与优化后均在同一套基准代码上运行 `go test -run='^$' -bench='.' -benchmem -count=5`，取 5 次样本中位数（`ns/op`、`B/op`、`allocs/op` 与自定义 SQL/ES/批次计数）。
- **复现命令**：
  ```bash
  cd backend
  go test -run='^$' -bench='.' -benchmem -count=5 \
    ./internal/platform/log \
    ./internal/platform/log/persist \
    ./internal/platform/log/writer \
    ./internal/platform/cdc/river \
    ./internal/platform/cdc/imageref \
    ./internal/platform/cdc/outboxrelay
  ```
- **零语义变更与可靠性红线**：
  - **日志硬约束（`docs/architecture/overview.md` §六 C1–C4 / D8）**：字段保持封闭、禁 `any`（`archcheck R9` = 0 违规）；请求路径零 `json.Marshal` / 零落盘 / 零雪花 ID；`AICallEvent` 在 `MarshalJSON` 与 `AppendJSON` 双路径均严格省略 `ip` 键；断库时不可丢类别仍原子落 WAL（`.tmp` → `fsync` → `rename`），仅在整组 `WriteBatch` 成功后按序删除；`internal/platform/log` 单测覆盖率提升至 **94.9%**（满足 D8 ≥ 90%）。
  - **CDC 与 Outbox 不变量（Stage 1 T4：`outbox_dlq.tla` / `media_audit_imageref.tla`）**：完整保留 `outboxrelay` 的 `(attempts, status, available_at/updated_at)` CAS 领取、`markDone/markFailed/markScheduled` 租约围栏、原子 `reapExhausted`（`dead` + `cdc_dead_letter` 同事务）、`*RescheduleError` 短路后续订阅者与 `SkipEventNames` 隔离；完整保留 `imageref` 对软删文章立即硬删账本行与批量失败逐行回退重试 + DLQ 的语义。
- **物理下限与本机 Docker 状态说明**：
  - **本会话中本机 Docker Desktop 守护进程未启动**，因此本节实测数据由 Go `testing.B` 微基准（含真实本地磁盘 `fsync` WAL 读写、SQLite 内存库 SQL 次数计数及 `httptest` mock ES 请求计数）现场采集；在真实 MySQL/ES/ClickHouse 容器链路中，WAL `fsync`（单批 ~1.5ms）与外部网络往返仍为不可压缩的物理下限，而减少 98%–100% 冗余 SQL/ES/ClickHouse 批次往返在真实网络 RTT 下收益将更显著。
  - 待本地 Docker 启动 `deploy/compose/local` 后，可直接执行 `go test -tags integration -race -count=1 ./internal/platform/log/... ./internal/platform/cdc/...` 验收真 MySQL/ClickHouse 集成链路。

### 5.2 有界异步日志管道优化前后实测（`-count=5` 中位数）

| 包与基准项 | 优化前 `ns/op` | 优化后 `ns/op` | 提速倍数 | 优化前 → 优化后 `B/op` | 优化前 → 优化后 `allocs/op` | 核心根因与零语义变更优化 |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| `platform/log` / `BenchmarkEncodeEvent` | 1,168 | **477.6** | **2.45×** | 24 → **0** (-100.0%) | 1 → **0** (-100.0%) | 消除 `encodeEvent` 闭包与 `TS.Format` 分配，改用 `AppendFormat` + 分段拷贝 `quote` |
| `platform/log` / `BenchmarkEmitterEmitHotPath` | 71.45 | **53.79** | **1.33×** | 0 → **0** (0%) | 0 → **0** (0%) | `buffered.Add(sz)` 原子预占消除 Load+Add TOCTOU 竞争与额外原子读 |
| `platform/log` / `BenchmarkEmitterFlush500` | 627,170 | **244,609** | **2.56×** | 277,361 → **436** (-99.8%) | 1,007 → **4** (-99.6%) | 单写协程复用平铺字节竞技场 `flushArena`（≤512KiB 回收上限）+ `flushSpans/flushLines`，仅余 `context.WithTimeout` 分配 |
| `platform/log` / `BenchmarkWriterSinkWriteBatch500` | 55,098 | **6,346** | **8.68×** | 458,752 → **1** (-100.0%) | 3 → **0** (-100.0%) | 精确求和预分配 + 互斥锁内复用有界拼接缓冲（≤512KiB） |
| `platform/log/persist` / `BenchmarkWALSinkAppendBatch500` | 1,626,475 | **1,503,189** | **1.08×** *(注1)* | 132,891 → **1,512** (-98.9%) | 13 → **10** (-23.1%) | 缓存 `dirReady` 免去每次 `os.MkdirAll`（删目录自动重建）+ 复用有界写缓冲（≤512KiB）；保留完整 `fsync` 崩溃安全 |
| `platform/log/persist` / `BenchmarkReplayWAL_200SmallFiles` | 206,194,767 | **191,967,200** | **1.07×** *(注2)* | 423,829 → 474,289 (+11.9%) | 2,416 → **2,221** (-8.1%) | 连续小 WAL 文件按 `≤2000 行 / ≤4MiB` 合并重放，**下游 `WriteBatch`（ClickHouse `INSERT`）由 200 → 1 次/op（-99.5%）**，整组成功后再删文件；`ClickHouseSink` 精确 `Grow` |
| `platform/log/writer` / `BenchmarkEmitActionAudit_HotPath` | 16,273 | **619.7** | **26.26×** | 1,865 → **537** (-71.2%) | 13 → **4** (-69.2%) | 缓存 `os.Hostname()` + `LineEncoder` 延迟编码至写协程（请求路径零 `json.Marshal`）+ 无反射 `Extra` 编码 |
| `platform/log/writer` / `BenchmarkEmitAICallLog_HotPath` | 18,549 | **656.0** | **28.28×** | 3,771 → **553** (-85.3%) | 21 → **5** (-76.2%) | 同上 + 消除 `map[string]any` 拷贝与双重 `json.Marshal`，严格保留省略 `"ip"` 契约 |
| `platform/log/writer` / `BenchmarkEmitRuntimeLog_HotPath` | 2,831 | **622.1** | **4.55×** | 1,935 → **500** (-74.2%) | 11 → **6** (-45.5%) | 惰性分配 `leftover` map + `LineEncoder` 延迟编码至写协程；启动 `ReplayWAL` 设 30s 超时防启动卡死 |

> *(注1)*：`BenchmarkWALSinkAppendBatch500` 的耗时主要受物理磁盘 `f.Sync()` 下限支配，优化体现在消除 98.9% 堆内存分配与冗余目录检查。  
> *(注2)*：`BenchmarkReplayWAL_200SmallFiles` 的本地耗时受 200 次文件读取与 `os.Remove` 系统调用支配；在真实 ClickHouse 断库恢复场景中，**200 → 1 次 `INSERT`**（-99.5%）直接消除 199 次网络 RTT 并防止 `Too many parts`。

### 5.3 异步 CDC（`river` / `imageref` / `outboxrelay`）优化前后实测（`-count=5` 中位数）

| 包与基准项 | 优化前 `ns/op` | 优化后 `ns/op` | 提速倍数 | 外部 I/O 消减 | 内存 `B/op`（`allocs/op`） | 落地优化说明 |
| --- | ---: | ---: | ---: | --- | ---: | --- |
| `cdc/river` / `BenchmarkUserUpdate_UnchangedProjectedCols` | 248,362 | **181.8** | **1,366.1×** | ES：**1 → 0/op (-100%)**<br>SQL：**2 → 0/op (-100%)** | 52,043 → **0** (-100.0%)<br>641 → **0** (-100.0%) | `user_models` UPDATE 仅当 `nickname`/`avatar`/`role`/`deleted_at` 变更时才重算 ES，登录刷 `ip`/`addr`/`token_version`/`updated_at` 零开销跳过 |
| `cdc/river` / `BenchmarkUserUpdate_ChangedNickname` *(对照)* | 248,775 | 253,792 | 0.98× *(持平)* | ES：1 → 1/op<br>SQL：2 → 2/op | 52,085 → 52,239<br>641 → 641 | 对照项：投影列确实变更时 100% 触发 ES 同步（零漏同步） |
| `cdc/river` / `BenchmarkCategoryUpdate_UnchangedProjectedCols` | 242,097 | **79.14** | **3,059.1×** | ES：**1 → 0/op (-100%)**<br>SQL：**2 → 0/op (-100%)** | 50,734 → **0** (-100.0%)<br>608 → **0** (-100.0%) | `category_models` UPDATE 仅关注 `title`/`deleted_at` |
| `cdc/river` / `BenchmarkTagUpdate_UnchangedProjectedCols` | 395,648 | **98.43** | **4,019.6×** | ES：**1 → 0/op (-100%)**<br>SQL：**4 → 0/op (-100%)** | 86,418 → **0** (-100.0%)<br>988 → **0** (-100.0%) | `tag_models` UPDATE 仅关注 `title`/`sort`/`deleted_at` |
| `cdc/river` / `BenchmarkCollectArticleModelDeltas_50Rows` | 28,426 | **12,020** | **2.36×** | — | 19,280 → 19,568<br>151 → 152 | 强类型 `binlogValuesEqual` 替代 `reflect.DeepEqual` + 预归一化列名；另修复 `syncLoop` 死代码 `hasPending`、补齐定时刷盘与停机 `SaveForce` |
| `cdc/imageref` / `BenchmarkParseMarkdownImageURLs_CleanLongArticle` | 15,803 | **5,304** | **2.98×** | — | 12,288 → **0** (-100.0%)<br>1 → **0** (-100.0%) | 零分配 ASCII 扫描 `<img` 替代整文 `strings.ToLower` 拷贝 |
| `cdc/imageref` / `BenchmarkParseMarkdownImageURLs_ArticleWith10Images` | 28,521 | **22,363** | **1.28×** | — | 30,169 → **11,326** (-62.5%)<br>208 → **94** (-54.8%) | 复用包级只读 `goldmark` Parser + 按需跳过 AST/正则路径 |
| `cdc/imageref` / `BenchmarkOnRow_InsertBatch50Articles` | 9,943,511 | **1,281,486** | **7.76×** | SQL：**150 → 3/op (-98.0%)** | 2,396,310 → **566,666** (-76.4%)<br>23,013 → **5,787** (-74.9%) | 有界分批（≤100 owner / ≤200 refs）合并对象键反查 + 批量删插 + 单遍 `extractObjectKey`（批量失败退回逐行重试与 DLQ）；新增 `image_ref_master.yaml` 位点持久化消除重启全量 `mysqldump` |
| `cdc/imageref` / `BenchmarkOnRow_DeleteBatch50Articles` | 2,787,412 | **51,754** | **53.86×** | SQL：**50 → 1/op (-98.0%)** | 426,503 → **19,301** (-95.5%)<br>4,308 → **280** (-93.5%) | `DeleteOwnersRefs` 合并为单条 `WHERE ref_type = ? AND owner_id IN ?`（≤100/批，失败退回逐行 DLQ） |
| `cdc/outboxrelay` / `BenchmarkRelayDispatch_SingleEvent` | 145,755 | 146,078 | 1.00× *(持平)* | SQL：3 → 3/op | 28,821 → 28,774<br>397 → 395 | CDC 单条直投保留完整 `Take` → CAS `claim` → 租约围栏 `markDone`；订阅者读路径写时复制零分配 |
| `cdc/outboxrelay` / `BenchmarkRelayDispatch_AlreadyDone` | 79,098 | **26,378** | **3.00×** | SQL：**2 → 1/op (-50.0%)** | 18,484 → **6,938** (-62.5%)<br>275 → **127** (-53.8%) | `done`/`dead` 终态行短路跳过无效条件 `UPDATE` |
| `cdc/outboxrelay` / `BenchmarkRelayDispatch_SkippedEvent` | 84,139 | **23,009** | **3.66×** | SQL：**2 → 1/op (-50.0%)** | 19,093 → **6,939** (-63.7%)<br>290 → **127** (-56.2%) | `SkipEventNames` O(1) 集合命中后短路跳过无效条件 `UPDATE` |
| `cdc/outboxrelay` / `BenchmarkRelaySweepAndDispatch_50Events` | 8,583,782 | **6,413,779** | **1.34×** | SQL：**151 → 104/op (-31.1%)** | 1,524,992 → **1,292,232** (-15.3%)<br>21,102 → **15,939** (-24.5%) | `Sweep`/`reapExhausted` 拆分 `OR` 命中 T18 复合索引 `idx_outbox_status_available`/`idx_outbox_status_updated`；`Sweep` 预取小载荷行（≤8KiB）入队使 worker 跳过 `Take`（3→2 RTT），`purge` 复用 ID 切片 |

### 5.4 3.6G 单机内存预算与并发边界核查

| 组件 | 关键上限参数 | 最坏常驻内存估算 | 防 OOM / 防连接池打满保障 |
| --- | --- | ---: | --- |
| `platform/log`（6 条管道） | `BufferEntries=8192`、`MaxBytes=8MiB`、`BatchSize=500`、`maxRetainedArenaBytes=512KiB` | 队列硬顶 6×8MiB（实际仅突发占满）+ 竞技场常驻 ≤ **3MiB** | 原子 `buffered.Add` 严控字节预算；超 512KiB 临时批处理完毕立即释放回 GC；每条管道仅 1 个写协程 |
| `log/persist` & `dailyFileSink` | `maxRetainedWALBufBytes=512KiB`、`maxRetainedDailyBufBytes=512KiB`、`maxReplayLines=2000`、`maxReplayBytes=4MiB` | 稳态复用 ≤ **3MiB**；启动 WAL 重放单批峰值 ≤ **4MiB** | 串行逐类重放 + 30s 启动超时上限，不会把 ClickHouse 写连接打满或撑爆堆 |
| `cdc/imageref` | `maxRefBatchOwners=100`、`maxRefInsertRows=200`、`maxRefLookupKeys=500`、`syncCh=4096` | 单批解析与写入 < **2MiB** | 持久化 `image_ref_master.yaml` 避免重启全量 `mysqldump` 冲击内存与 MySQL I/O |
| `cdc/outboxrelay` | `Workers=2`、`QueueSize=1024`、`SweepLimit=100`、`maxQueuedPayloadBytes=8KiB` | 预取行队列上限 ≤ **8MiB** | 超过 8KiB 的大载荷仅入队 `ctype.ID` 按需回查；固定 2 worker 不会放大 MySQL 连接占用 |
| `cdc/river` | `syncCh=4096`、`flushInterval=3s` | 常驻 < **1MiB** | 修复 `hasPending` 停机强制刷盘 + 定时刷盘，重启不再重放大量历史 binlog |
