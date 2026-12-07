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

_待 T18 落地后补充 Go `testing.B` + `benchstat` 对比。_

## 赛道 4：读者站 Nuxt SSR 首屏渲染与客户端水合（T19 / #579）

_待 T19 落地后补充 Playwright 性能探测对比。_

## 赛道 5：异步 CDC 与日志管道（T20 / #580）

_待 T20 落地后补充本地真 MySQL/ES/ClickHouse 固定种子压测对比。_
