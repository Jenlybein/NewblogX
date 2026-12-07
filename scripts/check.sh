#!/usr/bin/env bash
# 本地一键跑 M1 的全部门禁，与 .github/workflows/ci.yml 保持一致。
#
# 为什么需要它：CI 只在你 push 之后才跑，而重构期要频繁验证。
# 这个脚本让"本地跑过"和"CI 绿"是同一件事，避免出现
# "本地随便过、推上去全红"或者反过来"CI 根本没在跑"。
#
# 门禁清单 / 工具版本 / 契约未过期判定 / 公共安装步骤只有一处定义：
# scripts/gates/gates.json + scripts/gates/（run.mjs / install.mjs / tools.mjs）。
# 本地、CI、门禁自检三处都经 scripts/gates/run.mjs 调同一批命令，
# 加一道门禁只需改 gates.json 那一处清单。
#
# 但本脚本里确实写着两类命令，它们是**真实实现**，不是第二份清单：
#   1. 清单里「只有演练节号、没有 steps」的门禁（后端单测、typecheck、契约类型、
#      路由对账、admin 鉴权、菜单对账、lint、覆盖率）：真门禁就是下面这些步骤；
#   2. 生成式装饰参数校验（#286）：按 #287 AC4 清单只收「清单 / 版本 / 判定 /
#      重复安装」四件，参数脚本不进清单，因此在 gates 段直接调用。
# runner 会点名每条「只有演练节号」的门禁由谁执行；`--check-coverage` 会把
# 第 2 类作为 notGates 显式列出来 —— 豁免是登记过的，不是漏登记。
#
# 用法：
#   ./scripts/check.sh              # 全量
#   ./scripts/check.sh backend      # 只跑后端
#   ./scripts/check.sh frontend     # 只跑两个前端
#   ./scripts/check.sh gates        # 只做门禁自检（证明门禁会红）
#
# 注意：这里没有"跳过门禁"的开关。BLOGX_SKIP_INTEGRATION 只跳过集成用例，
# 且会打印醒目警告；它不会跳过任何门禁自检。
#
# 环境变量（默认值就是推荐值，只在需要时覆盖）：
#   BLOGX_FAST=1              跳过 -race。快约 12 秒，但不做数据竞争检测；提交前别用。
#   BLOGX_RACE_SCOPE=ci       与 CI 保持同一拆分：全量 189 包无 race + scripts/ci-race-packages.txt 带 -race（默认 all 全量带 -race）。
#   BLOGX_PARALLEL=1          并行执行 frontend 与 frontend_admin 检查（输出按端缓冲；内存充足时提速 ~35-45%）。
#   BLOGX_NO_CACHE=1          不复用 Go 测试缓存，强制全量真跑（CI 用这个语义）。
#   BLOGX_SKIP_INTEGRATION=1  只跑单元测试，不跑 golden 与容器契约。
#   BLOGX_MYSQL_ADDR=h:p      复用已有 MySQL 实例，省掉每次起临时容器（约 10 秒）。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

# Go 不在 PATH 时尝试常见位置（本项目通过 scoop 安装）
if ! command -v go >/dev/null 2>&1; then
  for candidate in "$HOME/scoop/apps/go/current/bin" "$HOME/scoop/apps/go/1.27.3/bin" "/c/Program Files/Go/bin"; do
    if [ -x "$candidate/go" ] || [ -x "$candidate/go.exe" ]; then
      export PATH="$candidate:$PATH"
      break
    fi
  done
fi

# sqlite 测试需要 CGO，cgo 需要 gcc（本项目通过 scoop mingw 提供）
if ! command -v gcc >/dev/null 2>&1; then
  candidate="$HOME/scoop/apps/mingw/current/bin"
  [ -x "$candidate/gcc.exe" ] && export PATH="$candidate:$PATH"
fi

export GOTOOLCHAIN=local
export CGO_ENABLED=1

# 架构违规棘轮：当前存量与演进历史见 scripts/arch-baseline.env。
# 阈值不再由本脚本读：门禁清单（scripts/gates/gates.json）里的 archcheck 门禁
# 由 runner 从那一份文件读并替换占位符，本地 / CI / 门禁自检共用同一个入口。
# nuxt typecheck 在 Windows 上默认堆不够，需要抬高上限
export NODE_OPTIONS="${NODE_OPTIONS:---max-old-space-size=8192}"

FAILED=0
# run 执行一条门禁命令。
#
# 两个坑都在这里堵掉，否则门禁会"撒谎"：
#   1. 必须 return 1：只设置 FAILED 而不返回非 0，调用方无从判断失败；
#   2. 调用方若在子 shell ( ... ) 里跑，子 shell 的退出码只等于**最后一条**命令，
#      前面某步失败会被吞掉。所以每个子 shell 末尾必须显式 exit "$FAILED"
#      （见下面 backend / frontend 两处）。
run() {
  local name="$1"
  shift
  local t0=$SECONDS
  echo ""
  echo "──── $name ────"
  if "$@"; then
    echo "✓ $name ($((SECONDS - t0))s)"
    return 0
  fi
  echo "✗ $name ($((SECONDS - t0))s)"
  FAILED=1
  return 1
}

# nuxt prepare 会重写 .nuxt/ 下的生成文件。Windows 上偶发被其他进程
# （杀软/索引/编辑器）短暂占用，报 EPERM: open '.nuxt/eslint.config.mjs'。
# 这不是代码问题，重试即可；Linux CI 上不会出现。
run_prepare() {
  local name="$1"
  shift
  local t0=$SECONDS
  local safe_name
  safe_name="$(printf '%s' "$name" | tr -cs 'A-Za-z0-9_-' '_')"
  local logf="/tmp/nuxt-prepare-$$-${safe_name}.log"
  echo ""
  echo "──── $name ────"
  local attempt
  for attempt in 1 2 3; do
    if "$@" >"$logf" 2>&1; then
      rm -f "$logf"
      echo "✓ $name ($((SECONDS - t0))s)"
      return 0
    fi
    if grep -q "EPERM" "$logf"; then
      echo "  (第 $attempt 次遇到文件占用，重试)"
      sleep 1
      continue
    fi
    break
  done
  echo "✗ $name ($((SECONDS - t0))s)"
  tail -15 "$logf"
  rm -f "$logf"
  FAILED=1
  return 1
}

# local_groups_cover_registry 核对「清单里的分组，本地门禁都跑到」。
#
# 判据是**在本脚本自身里找 `--group <分组>`**，而不是再抄一份分组清单：
# 抄一份的话，清单新增分组时两边一起忘，这项检查就永远绿 —— 那正是以前
# 「守卫检查的符号根本不存在」那类失效。分组归属仍然只在 gates.json 里。
local_groups_cover_registry() {
  local missing="" g listed
  listed="$(node "$ROOT/scripts/gates/run.mjs" --groups)" || return 1
  for g in $listed; do
    grep -q -- "--group[ =]$g" "$0" || missing="$missing $g"
  done
  if [ -n "$missing" ]; then
    echo "✗ 清单里有分组没在本地门禁里跑到：$missing"
    echo "  在 scripts/check.sh 对应目标里加一次 run.mjs --group <分组>；否则那道门禁只在 CI 上跑，本地永远是绿的但没验。"
    return 1
  fi
  echo "✓ 清单里的分组都在本地跑到：$listed"
}

# 集成测试（-tags integration）需要 Docker：testcontainers 会起 MySQL / ClickHouse。
# 关键在于"跳过"不能是静默的 —— 静默跳过正是当年门禁撒谎的老毛病。
# 三种情形分开处理：
#   1. BLOGX_SKIP_INTEGRATION=1：显式跳过，打印警告（本地临时调试用）；
#   2. Docker 不可用：跳过 + 醒目警告；若同时设 BLOGX_REQUIRE_INTEGRATION=1 则直接失败（CI 用）；
#   3. 正常：跑，失败即门禁失败。
#
# 这些测试覆盖 golden（20 篇 × 12 接口逐字节）、article/user 仓储真实 SQL、
# outbox 中继、日志管道 —— 都是只跑 -short 验证不到的东西。
run_integration() {
  local name="backend: go test (integration)"
  echo ""
  echo "──── $name ────"

  if [ "${BLOGX_SKIP_INTEGRATION:-0}" = "1" ]; then
    echo "⚠ 已跳过：BLOGX_SKIP_INTEGRATION=1（golden 与容器契约本次未验证）"
    return 0
  fi

  if ! docker info >/dev/null 2>&1; then
    if [ "${BLOGX_REQUIRE_INTEGRATION:-0}" = "1" ]; then
      echo "✗ $name：Docker 不可用，但设置了 BLOGX_REQUIRE_INTEGRATION=1"
      FAILED=1
      return 1
    fi
    echo "⚠ 已跳过：Docker 不可用（golden 与容器契约本次未验证）"
    echo "  本机启动 Docker Desktop 即可；CI 上这个步骤是强制的"
    return 0
  fi

  # 起一个临时 MySQL 供所有测试包共用。
  #
  # 为什么必须共用：testkit 的 sync.Once 是**包级**的，而 go test ./... 每个包
  # 编译成独立进程 —— 于是 12 个容器测试包会各起一个 MySQL。并行时它们互相抢
  # 资源（Windows 的 Docker Desktop 上实测约五成概率把就绪检测拖到超时），
  # 串行时又要为每个包重复付 12-15 秒启动开销（实测全量 10 分钟）。
  # 共用一个实例后：每个测试仍各建各的独立 schema，实测 1 分 40 秒且稳定。
  local started="" shared_ok=0
  if [ -n "${BLOGX_MYSQL_ADDR:-}" ]; then
    echo "  使用外部 MySQL：$BLOGX_MYSQL_ADDR"
    shared_ok=1
  else
    local ctr="blogx-it-mysql-$$" port=""
    if docker run -d --name "$ctr" -p 0:3306 \
        -e MYSQL_ROOT_PASSWORD=root -e TZ=Asia/Shanghai mysql:8.0 >/dev/null 2>&1; then
      port="$(docker port "$ctr" 3306/tcp 2>/dev/null | head -1 | sed 's/.*://')"
    fi
    if [ -n "$port" ]; then
      local i
      for i in $(seq 1 60); do
        # 容器"已启动"不等于"可连接"，必须等 ping 通。
        if docker exec "$ctr" mysqladmin ping -uroot -proot --silent >/dev/null 2>&1; then
          export BLOGX_MYSQL_ADDR="127.0.0.1:$port"
          started="$ctr"
          shared_ok=1
          echo "  临时 MySQL：$BLOGX_MYSQL_ADDR（跑完自动删除）"
          break
        fi
        sleep 1
      done
    fi
    if [ "$shared_ok" != 1 ]; then
      [ -n "$ctr" ] && docker rm -f "$ctr" >/dev/null 2>&1
      echo "  临时 MySQL 未就绪，回退为每包自起容器（会明显变慢，且包级串行）"
    fi
  fi

  # 没有共享实例时必须 -p 1：否则多个 MySQL 容器并发启动互相拖垮。
  local parallel=""
  [ "$shared_ok" != 1 ] && parallel="-p 1"

  # race 开关。
  #
  # 默认开：race 能抓数据竞争，关掉等于少一类真实缺陷的防线。
  # 但它让整轮慢一倍以上（实测无 race 93s / 带 race 215s），
  # 迭代时可设 BLOGX_FAST=1 跳过，提交前再完整跑一次。
  local race=""
  if [ "${BLOGX_FAST:-0}" = "1" ]; then
    echo "  ⚠ BLOGX_FAST=1：本次未启用 -race（提交前请完整跑一次）"
  else
    race="-race"
  fi

  # Go 会缓存"代码与测试都没变、且上次通过"的包，直接复用结果。
  #
  # 默认开着它，这是本地最快的一档：改一个包时只有那个包真跑，其余瞬间返回
  # （实测全量 93s → 7.5s，带 race 173s → 26s）。
  #
  # 代价必须说清楚：**命中缓存意味着这次没有真正执行那批测试**，结论来自上次真跑。
  # 所以下面把命中数打出来，让"这次到底跑没跑"可见 —— 否则门禁又会变成"看着绿"。
  # 要强制全量真跑用 BLOGX_NO_CACHE=1；CI 上必须用它。
  local count_flag=""
  if [ "${BLOGX_NO_CACHE:-0}" = "1" ]; then
    count_flag="-count=1"
    echo "  BLOGX_NO_CACHE=1：强制全量真跑，不复用测试缓存"
  fi

  local logf="/tmp/blogx-it-$$.log"
  local t0=$SECONDS
  local ok=0
  local race_scope="${BLOGX_RACE_SCOPE:-all}"
  if [ "${BLOGX_FAST:-0}" != "1" ] && [ "$race_scope" = "ci" ]; then
    local race_list="$ROOT/scripts/ci-race-packages.txt"
    echo "  BLOGX_RACE_SCOPE=ci：全量包无 race + scripts/ci-race-packages.txt 并发包带 -race"
    mapfile -t race_pkgs < <(grep -vE '^\s*(#|$)' "$race_list" | tr -d '\r')
    if [ "${#race_pkgs[@]}" -eq 0 ]; then
      echo "✗ $name：$race_list 为空"
      [ -n "$started" ] && docker rm -f "$started" >/dev/null 2>&1
      FAILED=1
      return 1
    fi
    # shellcheck disable=SC2086
    if go test -tags integration $count_flag -timeout 25m $parallel ./... >"$logf" 2>&1 \
        && go list "${race_pkgs[@]}" >/dev/null 2>>"$logf" \
        && go test -race -tags integration $count_flag -timeout 25m $parallel "${race_pkgs[@]}" >>"$logf" 2>&1; then
      ok=1
    fi
  else
    # shellcheck disable=SC2086
    if go test $race -tags integration $count_flag -timeout 25m $parallel ./... >"$logf" 2>&1; then ok=1; fi
  fi
  [ -n "$started" ] && docker rm -f "$started" >/dev/null 2>&1

  if [ "$ok" = 1 ]; then
    local cached
    cached="$(grep -c '(cached)' "$logf" 2>/dev/null || true)"
    cached="${cached:-0}"
    if [ "$cached" -gt 0 ]; then
      echo "  其中 $cached 个包命中缓存（未重新执行），改动过的包已真跑"
      echo "  要全部真跑：BLOGX_NO_CACHE=1"
    fi
    rm -f "$logf"
    echo "✓ $name ($((SECONDS - t0))s)"
    return 0
  fi
  echo "✗ $name ($((SECONDS - t0))s)"
  # 失败时把关键行打出来，别让人去猜 /tmp 里翻。
  grep -E "^(FAIL|---|panic:)|_test\.go:[0-9]+:|WARNING: DATA RACE" "$logf" | head -30
  rm -f "$logf"
  FAILED=1
  return 1
}

TARGET="${1:-all}"

if [ "$TARGET" = "all" ] || [ "$TARGET" = "backend" ]; then
  (
    cd backend
    run "backend: go build"     go build ./...
    run "backend: go vet"       go vet ./...
    # 规则自检 + 棘轮两遍都登记在门禁清单里（scripts/gates/gates.json），
    # 本地 / CI / 门禁自检读同一份；加一道门禁只改那一处。
    #
    # 第二遍把 _test.go 也算进来，专门盯依赖方向（R10/R11）：
    # 默认的 --skip-tests 会跳过测试文件，而测试里 import models 会把 M6 的
    # "删 models" 卡住 —— 那种违规不会在别处报警。
    # R1/R7/R8 标了 ProductionOnly，在测试文件上本来就不报，所以这一遍
    # 实际只多出依赖方向的约束，不会因为"测试里造数据用了 *gorm.DB"变红。
    run "backend: archcheck（规则自检 + 棘轮两遍）" \
      node "$ROOT/scripts/gates/run.mjs" --group backend
    # 测试只跑一遍。
    #
    # 项目里**没有任何测试**使用 testing.Short()，所以过去"先 -race -short 跑一遍、
    # 再 -tags integration 跑一遍"是重复劳动：后者是前者的超集（多编译 integration
    # 测试文件）。实测 193s + 98s，其中 193s 全是重复。
    # 现在合成一次：-tags integration 已包含全部非 integration 测试。
    #
    # 显式跳过集成时，退回"仅单元测试"，免得一个测试都不跑。
    if [ "${BLOGX_SKIP_INTEGRATION:-0}" = "1" ]; then
      run "backend: go test (race, 仅单元)" go test -race -short -count=1 ./...
      echo "⚠ BLOGX_SKIP_INTEGRATION=1：golden 与容器契约本次未验证"
    else
      run_integration
    fi
    # 关键：把子 shell 内累积的 FAILED 作为退出码带出去，
    # 否则只有最后一条命令的成败能传出去，中间步骤失败会被吞掉。
    exit "$FAILED"
  ) || FAILED=1
fi

# 契约 → 前端派生类型必须同步。
#
# CI 的 contract job 只保证 swagger.json 与 Go 注解一致；这一步保证两个 app 的
# app/types/openapi.d.ts 也确实是从这份 swagger.json 重新生成的。
#
# 为什么必须分开做：少了这一步，"改了注解 → 生成契约 → 忘了 pnpm openapi:types"
# 会全绿通过，而前端仍按旧类型编译。那正是契约门禁要拦的失效模式，只是下移了一层。
#
# 实现上**重新生成到临时文件再比对**，而不是生成到原地再 `git diff`：
# 后者把结论绑在"工作区干净"上，改完还没提交时会一直红，人会习惯性忽略它。
run_contract_types() {
  local app="$1"
  local t0=$SECONDS
  local logf="/tmp/openapi-types-$$-$app.log"
  local tmpf="/tmp/openapi-types-$$-$app.d.ts"
  echo ""
  echo "──── $app: 契约类型未过期 ────"
  if ! ( cd "$ROOT/$app" && corepack pnpm exec openapi-typescript \
        ../backend/docs/swagger.json -o "$tmpf" ) >"$logf" 2>&1; then
    echo "✗ $app: 生成契约类型失败 ($((SECONDS - t0))s)"
    tail -15 "$logf"
    rm -f "$logf" "$tmpf"
    FAILED=1
    return 1
  fi
  if ! diff -q "$tmpf" "$ROOT/$app/app/types/openapi.d.ts" >/dev/null 2>&1; then
    echo "✗ $app: app/types/openapi.d.ts 与 backend/docs/swagger.json 不一致 ($((SECONDS - t0))s)"
    echo "  差异（重新生成 vs 已提交）如下，确认无误后重新生成并提交："
    diff -u "$ROOT/$app/app/types/openapi.d.ts" "$tmpf" | head -20 | sed 's/^/  /'
    rm -f "$logf" "$tmpf"
    FAILED=1
    return 1
  fi
  rm -f "$logf" "$tmpf"
  echo "✓ $app: 契约类型未过期 ($((SECONDS - t0))s)"
}

if [ "$TARGET" = "all" ] || [ "$TARGET" = "backend" ]; then
  # 契约（开放接口契约）未过期：与 CI 的 contract job、门禁自检第 5 节
  # 共用 scripts/check-contract-freshness.mjs 这一份判定，不在本地另写一份。
  # 命令与工具版本登记在门禁清单里（runner 从 scripts/tool-versions.env 读 ref），
  # 这里只按分组调用，不拼字面版本、也不复制命令。
  # gates 段不在这里重复跑：verify-gates.sh 第 5 节已经调用同一个门禁并注入失效形态。
  run "契约门禁（未过期判定 + 判定行为用例）" \
    node "$ROOT/scripts/gates/run.mjs" --group contract
fi

if [ "$TARGET" = "all" ] || [ "$TARGET" = "frontend" ]; then
  run_frontend_app() {
    local app="$1"
    (
      cd "$ROOT/$app"
      # .nuxt 是生成产物，typecheck / lint 都依赖它先存在
      run_prepare "$app: nuxt prepare" corepack pnpm exec nuxt prepare
      # 模板里的自定义组件能不能解析到（见 #200 教训）
      run "$app: 组件解析"       corepack pnpm check:components
      # 设计 token 漂移门禁（baseline = 0）
      run "$app: token 漂移"     corepack pnpm check:tokens
      run "$app: lint"         corepack pnpm lint
      run "$app: typecheck"    corepack pnpm typecheck
      # 只跑一遍 test:coverage（vitest run --coverage 是 vitest run 的严格超集），
      # 消除原先先跑 `pnpm test` 再跑 `pnpm test:coverage` 的重复执行（本地省 ~75-90s），
      # 与 CI frontend-test job 保持完全一致口径。
      run "$app: test + coverage 门槛" corepack pnpm test:coverage
      exit "$FAILED"
    )
  }

  # 仓库级判据（两端 tokens.css / 同源副本），与 CI frontend-lint 共用 runner。
  run "仓库级门禁（两端 token / 同源副本）" \
    node "$ROOT/scripts/gates/run.mjs" --group frontend

  if [ "${BLOGX_PARALLEL:-0}" = "1" ]; then
    echo "  BLOGX_PARALLEL=1：并行执行 frontend 与 frontend_admin（输出按端缓冲）"
    log_web="/tmp/blogx-fe-$$-frontend.log"
    log_adm="/tmp/blogx-fe-$$-frontend_admin.log"
    (
      FAILED=0
      run_contract_types frontend
      run_frontend_app frontend || FAILED=1
      exit "$FAILED"
    ) >"$log_web" 2>&1 &
    pid_web=$!
    (
      FAILED=0
      run_contract_types frontend_admin
      run_frontend_app frontend_admin || FAILED=1
      exit "$FAILED"
    ) >"$log_adm" 2>&1 &
    pid_adm=$!
    rc_web=0; rc_adm=0
    wait "$pid_web" || rc_web=$?
    wait "$pid_adm" || rc_adm=$?
    cat "$log_web"; rm -f "$log_web"
    cat "$log_adm"; rm -f "$log_adm"
    if [ "$rc_web" -ne 0 ] || [ "$rc_adm" -ne 0 ]; then
      FAILED=1
    fi
  else
    for app in frontend frontend_admin; do
      run_contract_types "$app"
    done
    for app in frontend frontend_admin; do
      run_frontend_app "$app" || FAILED=1
    done
  fi
fi

if [ "$TARGET" = "all" ] || [ "$TARGET" = "gates" ]; then
  # 门禁清单只有一个来源：scripts/gates/gates.json。
  # 加一道门禁只改那一处 —— 本地（这里）、CI（ci.yml 的 gates-canary 调同一个
  # runner）、门禁自检（verify-gates.sh 开头核对清单与演练一致）都自动看到。
  run "门禁清单（单一来源）" node "$ROOT/scripts/gates/run.mjs" --list
  # runner 自身的行为用例（跨 CLI 接缝，不读源码文本）。
  run "门禁 runner 行为用例" node "$ROOT/scripts/gates/test-gate-runner.mjs"
  # 清单里的每道门禁都必须有对应演练、每个演练都必须有门禁负责，否则新门禁
  # 会静默地不被自检验证（或自检在演一个清单里没有的门禁）。
  run "门禁演练覆盖（每道门禁都有演练，每个演练都有门禁）" node "$ROOT/scripts/gates/run.mjs" --check-coverage
  # 本地跑的分组必须覆盖清单里的全部分组：清单新增一个分组而本地忘了接，
  # 那道门禁就只在 CI 上跑，本地一直是"绿的但没验"。
  run "门禁分组覆盖（清单里的分组都在本地跑到）" local_groups_cover_registry
  # deco.charm 的 12 个数值参数只由 config/deco-charm-parameters.json 生成四端
  # 消费物并进入契约（开放接口契约）。一条校验同时验重新生成后四端无差异、
  # 契约中的 min/max/default 与 GET/PUT /site/deco 的运行时取值。
  # 它是参数生成脚本（#286），不属于「清单 / 版本 / 判定 / 重复安装」四件事，
  # 按 #287 AC4 留在门禁清单之外（gates.json 的 notGates 显式登记第 14 节），
  # 因此在这里与 ci.yml 的 frontend-lint、verify-gates.sh 第 14 节直接调用。
  run "生成式装饰参数校验" node scripts/generate-deco-parameters.mjs --check
  # 词表生成 / 主干推导脚本的用例。同一处置：不进 gates.json，在这里与
  # ci.yml 的 frontend-lint 各自直接调用（否则新写的用例永远不会失败）。
  run "词表脚本单测（content-filter）" bash -c "cd '$ROOT/scripts/content-filter' && node --test"
  # 部署配置的源码级断言（nginx gzip 覆盖 JSON 等）。同一处置：不进 gates.json。
  run "部署配置断言（deploy-config）" bash -c "cd '$ROOT/scripts/deploy-config' && node --test"
  # CI 分片器与 workflow 契约单测（含 20 项必过检查名守卫）。同一处置：不进 gates.json。
  run "CI 分片与 workflow 契约单测（scripts/ci）" bash -c "cd '$ROOT/scripts/ci' && node --test"
  run "门禁自检（证明门禁会红）" bash scripts/verify-gates.sh
fi

echo ""
if [ "$FAILED" -ne 0 ]; then
  echo "✗ 门禁未通过"
  exit 1
fi
echo "✓ 全部门禁通过"
