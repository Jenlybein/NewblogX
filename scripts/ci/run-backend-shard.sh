#!/usr/bin/env bash
# 执行单个 CI 后端测试分片：
#   1. 调用 scripts/ci/shard.mjs 按历史实测权重做 LPT 装箱，避免 66× 偏斜；
#   2. 动态探测本片实际需要的容器服务（MySQL / ClickHouse / Redis / Elasticsearch），
#      只拉起本片真正用到的服务（例如 6 个集成片里仅含 myblogx/app 的 1 片拉起 ES），
#      并让多镜像拉取与容器初始化并行执行；
#   3. 容器在后台启动期间先跑纯单测批次、并预编译服务测试包，把容器冷启动尽量隐藏在编译后；
#   4. 任一所需容器拉取或就绪失败立即非零退出并打印日志，绝不回退到 t.Skipf 假绿。
#
# 用法：
#   bash scripts/ci/run-backend-shard.sh --shard 1 --total 6 --mode integration [--dry-run]
#   bash scripts/ci/run-backend-shard.sh --shard 1 --total 2 --mode race [--race-list ../scripts/ci-race-packages.txt] [--dry-run]
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
SHARD_MJS="$SCRIPT_DIR/shard.mjs"

SHARD=""
TOTAL=""
MODE=""
RACE_LIST="$REPO_ROOT/scripts/ci-race-packages.txt"
DRY_RUN=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --shard)     SHARD="${2:-}"; shift 2 ;;
    --total)     TOTAL="${2:-}"; shift 2 ;;
    --mode)      MODE="${2:-}"; shift 2 ;;
    --race-list) RACE_LIST="${2:-}"; shift 2 ;;
    --dry-run)   DRY_RUN=1; shift ;;
    *)
      echo "✗ run-backend-shard: 未知参数 $1" >&2
      exit 2 ;;
  esac
done

if [ -z "$SHARD" ] || [ -z "$TOTAL" ] || [ -z "$MODE" ]; then
  echo "✗ run-backend-shard: 必须提供 --shard / --total / --mode" >&2
  exit 2
fi
if [ "$MODE" != "integration" ] && [ "$MODE" != "race" ]; then
  echo "✗ run-backend-shard: --mode 仅支持 integration 或 race（收到 $MODE）" >&2
  exit 2
fi

cd "$REPO_ROOT/backend"

TMP_DIR="/tmp/blogx-ci-shard-$$"
rm -rf "$TMP_DIR"
mkdir -p "$TMP_DIR"

BG_PIDS=()
CONTAINERS=()

cleanup() {
  local pid ctr
  for pid in "${BG_PIDS[@]:-}"; do
    [ -n "$pid" ] && kill "$pid" >/dev/null 2>&1 || true
  done
  for ctr in "${CONTAINERS[@]:-}"; do
    [ -n "$ctr" ] && docker rm -f "$ctr" >/dev/null 2>&1 || true
  done
  rm -rf "$TMP_DIR" >/dev/null 2>&1 || true
}
trap cleanup EXIT

ALL_PKGS_FILE="$TMP_DIR/all-pkgs.txt"
if [ "$MODE" = "race" ]; then
  test -f "$RACE_LIST" || { echo "✗ 缺少竞态包名单：$RACE_LIST" >&2; exit 1; }
  grep -vE '^\s*(#|$)' "$RACE_LIST" | tr -d '\r' > "$ALL_PKGS_FILE" || true
  if [ ! -s "$ALL_PKGS_FILE" ]; then
    echo "✗ 竞态包名单为空：要么文件写坏了，要么被误清空，不能静默通过" >&2
    exit 1
  fi
  if [ "$DRY_RUN" -eq 0 ]; then
    mapfile -t verify_pkgs < "$ALL_PKGS_FILE"
    echo "带 -race 的包：${#verify_pkgs[@]} 个"
    # 确认每个包都存在：路径写错时 go list 立即失败，避免 go test 静默少跑。
    go list "${verify_pkgs[@]}" > /dev/null
  fi
else
  go list ./... | tr -d '\r' | sort > "$ALL_PKGS_FILE"
fi

PLAN_JSON="$TMP_DIR/plan.json"
node "$SHARD_MJS" \
  --shard "$SHARD" \
  --total "$TOTAL" \
  --mode "$MODE" \
  --backend-dir "$REPO_ROOT/backend" \
  --json < "$ALL_PKGS_FILE" > "$PLAN_JSON"

read_plan_list() {
  local expr="$1"
  node -e "
    const fs = require('fs');
    const p = JSON.parse(fs.readFileSync(process.argv[1], 'utf8'));
    const list = (${expr}) || [];
    if (list.length) process.stdout.write(list.join('\n') + '\n');
  " "$PLAN_JSON" | tr -d '\r'
}

mapfile -t SELECTED_PKGS < <(read_plan_list "p.selected")
mapfile -t UNIT_PKGS     < <(read_plan_list "p.batches.unit")
mapfile -t FAST_PKGS     < <(read_plan_list "p.batches.fastService")
mapfile -t ES_PKGS       < <(read_plan_list "p.batches.esService")
mapfile -t MYSQL_PKGS    < <(read_plan_list "p.services.mysql")
mapfile -t CH_PKGS       < <(read_plan_list "p.services.clickhouse")
mapfile -t REDIS_PKGS    < <(read_plan_list "p.services.redis")
mapfile -t ES_SVC_PKGS   < <(read_plan_list "p.services.elasticsearch")

TOTAL_PKGS="$(node -e "const p=JSON.parse(require('fs').readFileSync(process.argv[1],'utf8')); console.log(p.totalPackages);" "$PLAN_JSON" | tr -d '\r')"
EST_WEIGHT="$(node -e "const p=JSON.parse(require('fs').readFileSync(process.argv[1],'utf8')); console.log(p.estimatedWeightSec);" "$PLAN_JSON" | tr -d '\r')"

if [ "${#SELECTED_PKGS[@]}" -eq 0 ]; then
  echo "✗ 本片没有分到包（shard=${SHARD}/${TOTAL} mode=${MODE}），拒绝静默通过" >&2
  exit 1
fi

echo "本片 ${#SELECTED_PKGS[@]} / ${TOTAL_PKGS} 个包（mode=${MODE} shard=${SHARD}/${TOTAL} 预估权重=${EST_WEIGHT}s）"
echo "  批次：unit=${#UNIT_PKGS[@]} fastService=${#FAST_PKGS[@]} esService=${#ES_PKGS[@]}"
echo "  按需服务：mysql=${#MYSQL_PKGS[@]} clickhouse=${#CH_PKGS[@]} redis=${#REDIS_PKGS[@]} elasticsearch=${#ES_SVC_PKGS[@]}"

if [ "$DRY_RUN" -eq 1 ]; then
  echo "dry-run: 跳过容器启动与 go test"
  exit 0
fi

NEED_DOCKER=0
if [ "${#MYSQL_PKGS[@]}" -gt 0 ] || [ "${#CH_PKGS[@]}" -gt 0 ] || [ "${#REDIS_PKGS[@]}" -gt 0 ] || [ "${#ES_SVC_PKGS[@]}" -gt 0 ]; then
  NEED_DOCKER=1
fi
if [ "$NEED_DOCKER" -eq 1 ]; then
  docker info >/dev/null || { echo "✗ Docker 不可用，无法运行容器集成测试" >&2; exit 1; }
fi

# ── 并行启动本片真正需要的容器服务 ──────────────────────────────────────
MYSQL_CTR=""
MYSQL_PID=""
CH_CTR=""
CH_PID=""
CH_PULL_PID=""
REDIS_CTR=""
REDIS_PID=""
REDIS_PULL_PID=""
ES_CTR=""
ES_PID=""

if [ "${#MYSQL_PKGS[@]}" -gt 0 ]; then
  MYSQL_CTR="blogx-ci-mysql-$$"
  CONTAINERS+=("$MYSQL_CTR")
  (
    docker run -d --name "$MYSQL_CTR" \
      -p 127.0.0.1:3306:3306 \
      -e MYSQL_ROOT_PASSWORD=root \
      -e TZ=Asia/Shanghai \
      mysql:8.0
  ) >"$TMP_DIR/mysql.launch.log" 2>&1 &
  MYSQL_PID=$!
  BG_PIDS+=("$MYSQL_PID")
fi

# ClickHouse 仅在本片恰有 1 个 CH 包时共享外部实例（避免多包并发 TRUNCATE 同一日志表）；
# 若未来某片出现 >=2 个 CH 包，仅后台预拉镜像并交由 testcontainers 分包隔离。
if [ "${#CH_PKGS[@]}" -eq 1 ]; then
  CH_CTR="blogx-ci-ch-$$"
  CONTAINERS+=("$CH_CTR")
  # ClickHouse 25.3 在 default 无密码时会写 default-user.xml 把网络访问锁死在容器内 localhost，
  # 导致宿主机 127.0.0.1 端口转发进容器 bridge 后被拒；挂载按字典序排在末尾的 users.d XML
  # 放开容器端口（宿主机仍仅绑定 127.0.0.1），与 testcontainers 无密码 default 行为一致。
  CH_NET_XML="$TMP_DIR/zz-ci-allow-default.xml"
  cat >"$CH_NET_XML" <<'XML'
<clickhouse>
  <users>
    <default>
      <password></password>
      <networks replace="replace">
        <ip>::/0</ip>
      </networks>
    </default>
  </users>
</clickhouse>
XML
  chmod 644 "$CH_NET_XML"
  (
    docker run -d --name "$CH_CTR" \
      -p 127.0.0.1:8123:8123 \
      -p 127.0.0.1:9000:9000 \
      -e CLICKHOUSE_USER=default \
      -e CLICKHOUSE_PASSWORD= \
      -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 \
      -e CLICKHOUSE_DB=blogx_logs \
      -v "$CH_NET_XML:/etc/clickhouse-server/users.d/zz-ci-allow-default.xml:ro" \
      -v "$REPO_ROOT/deploy/docker/clickhouse/init/01-logs.sql:/docker-entrypoint-initdb.d/01-logs.sql:ro" \
      clickhouse/clickhouse-server:25.3
  ) >"$TMP_DIR/ch.launch.log" 2>&1 &
  CH_PID=$!
  BG_PIDS+=("$CH_PID")
elif [ "${#CH_PKGS[@]}" -gt 1 ]; then
  docker pull clickhouse/clickhouse-server:25.3 >"$TMP_DIR/ch.launch.log" 2>&1 &
  CH_PULL_PID=$!
  BG_PIDS+=("$CH_PULL_PID")
fi

if [ "${#REDIS_PKGS[@]}" -eq 1 ]; then
  REDIS_CTR="blogx-ci-redis-$$"
  CONTAINERS+=("$REDIS_CTR")
  (
    docker run -d --name "$REDIS_CTR" \
      -p 127.0.0.1:6379:6379 \
      redis:7.4-alpine
  ) >"$TMP_DIR/redis.launch.log" 2>&1 &
  REDIS_PID=$!
  BG_PIDS+=("$REDIS_PID")
elif [ "${#REDIS_PKGS[@]}" -gt 1 ]; then
  docker pull redis:7.4-alpine >"$TMP_DIR/redis.launch.log" 2>&1 &
  REDIS_PULL_PID=$!
  BG_PIDS+=("$REDIS_PULL_PID")
fi

if [ "${#ES_SVC_PKGS[@]}" -gt 0 ]; then
  ES_CTR="blogx-ci-es-$$"
  CONTAINERS+=("$ES_CTR")
  (
    docker run -d --name "$ES_CTR" \
      -p 127.0.0.1:9200:9200 \
      -e discovery.type=single-node \
      -e xpack.security.enabled=false \
      -e "ES_JAVA_OPTS=-Xms512m -Xmx512m" \
      docker.elastic.co/elasticsearch/elasticsearch:8.15.3
  ) >"$TMP_DIR/es.launch.log" 2>&1 &
  ES_PID=$!
  BG_PIDS+=("$ES_PID")
fi

wait_launch() {
  local name="$1" pid="$2" logf="$3"
  [ -z "$pid" ] && return 0
  if ! wait "$pid"; then
    echo "✗ ${name} 容器启动/拉取失败：" >&2
    cat "$logf" >&2 || true
    exit 1
  fi
}

check_container_alive() {
  local name="$1" ctr="$2"
  local running
  running="$(docker inspect -f '{{.State.Running}}' "$ctr" 2>/dev/null || echo false)"
  if [ "$running" != "true" ]; then
    echo "✗ ${name} 容器异常退出：" >&2
    docker logs --tail 80 "$ctr" >&2 || true
    exit 1
  fi
}

MYSQL_READY=0
CH_READY=0
REDIS_READY=0
ES_READY=0

wait_mysql() {
  [ -z "$MYSQL_CTR" ] || [ "$MYSQL_READY" -eq 1 ] && return 0
  local t0=$SECONDS
  wait_launch "mysql" "$MYSQL_PID" "$TMP_DIR/mysql.launch.log"
  MYSQL_PID=""
  local i
  for i in $(seq 1 180); do
    check_container_alive "mysql" "$MYSQL_CTR"
    if docker exec "$MYSQL_CTR" mysqladmin ping -h 127.0.0.1 -P 3306 -uroot -proot --silent >/dev/null 2>&1 \
        && (exec 3<>/dev/tcp/127.0.0.1/3306) 2>/dev/null; then
      export BLOGX_MYSQL_ADDR="127.0.0.1:3306"
      MYSQL_READY=1
      echo "✓ mysql 就绪（额外等待 $((SECONDS - t0))s）"
      return 0
    fi
    sleep 1
  done
  echo "✗ mysql 等待超时（180s）：" >&2
  docker logs --tail 80 "$MYSQL_CTR" >&2 || true
  exit 1
}

wait_clickhouse() {
  [ "$CH_READY" -eq 1 ] && return 0
  if [ -n "$CH_PULL_PID" ]; then
    wait_launch "clickhouse pull" "$CH_PULL_PID" "$TMP_DIR/ch.launch.log"
    CH_PULL_PID=""
    CH_READY=1
    return 0
  fi
  [ -z "$CH_CTR" ] && return 0
  local t0=$SECONDS
  wait_launch "clickhouse" "$CH_PID" "$TMP_DIR/ch.launch.log"
  CH_PID=""
  local i exists
  for i in $(seq 1 180); do
    check_container_alive "clickhouse" "$CH_CTR"
    exists="$(curl -sf 'http://127.0.0.1:8123/?user=default&database=blogx_logs&query=EXISTS+TABLE+blogx_logs.ai_call_logs' 2>/dev/null | tr -d '[:space:]' || true)"
    if [ "$exists" = "1" ] && (exec 3<>/dev/tcp/127.0.0.1/9000) 2>/dev/null; then
      export BLOGX_CH_ADDR="127.0.0.1:9000"
      CH_READY=1
      echo "✓ clickhouse 就绪（额外等待 $((SECONDS - t0))s）"
      return 0
    fi
    sleep 1
  done
  echo "✗ clickhouse 等待超时（180s）：" >&2
  docker logs --tail 80 "$CH_CTR" >&2 || true
  exit 1
}

wait_redis() {
  [ "$REDIS_READY" -eq 1 ] && return 0
  if [ -n "$REDIS_PULL_PID" ]; then
    wait_launch "redis pull" "$REDIS_PULL_PID" "$TMP_DIR/redis.launch.log"
    REDIS_PULL_PID=""
    REDIS_READY=1
    return 0
  fi
  [ -z "$REDIS_CTR" ] && return 0
  local t0=$SECONDS
  wait_launch "redis" "$REDIS_PID" "$TMP_DIR/redis.launch.log"
  REDIS_PID=""
  local i pong
  for i in $(seq 1 90); do
    check_container_alive "redis" "$REDIS_CTR"
    pong="$(docker exec "$REDIS_CTR" redis-cli ping 2>/dev/null | tr -d '[:space:]' || true)"
    if [ "$pong" = "PONG" ] && (exec 3<>/dev/tcp/127.0.0.1/6379) 2>/dev/null; then
      export BLOGX_REDIS_ADDR="127.0.0.1:6379"
      REDIS_READY=1
      echo "✓ redis 就绪（额外等待 $((SECONDS - t0))s）"
      return 0
    fi
    sleep 1
  done
  echo "✗ redis 等待超时（90s）：" >&2
  docker logs --tail 80 "$REDIS_CTR" >&2 || true
  exit 1
}

wait_elasticsearch() {
  [ -z "$ES_CTR" ] || [ "$ES_READY" -eq 1 ] && return 0
  local t0=$SECONDS
  wait_launch "elasticsearch" "$ES_PID" "$TMP_DIR/es.launch.log"
  ES_PID=""
  local i
  for i in $(seq 1 240); do
    check_container_alive "elasticsearch" "$ES_CTR"
    if curl -sf http://127.0.0.1:9200/_cluster/health >/dev/null 2>&1; then
      export BLOGX_ES_ADDR="http://127.0.0.1:9200"
      ES_READY=1
      echo "✓ elasticsearch 就绪（额外等待 $((SECONDS - t0))s）"
      return 0
    fi
    sleep 1
  done
  echo "✗ elasticsearch 等待超时（240s）：" >&2
  docker logs --tail 80 "$ES_CTR" >&2 || true
  exit 1
}

GO_BASE_FLAGS=(-tags integration)
if [ "$MODE" = "race" ]; then
  GO_BASE_FLAGS=(-race -tags integration)
fi
GO_RUN_FLAGS=("${GO_BASE_FLAGS[@]}" -count=1 -timeout 25m)

EXECUTED=0

# 1. 容器后台启动期间先跑纯单测包
if [ "${#UNIT_PKGS[@]}" -gt 0 ]; then
  echo "── 阶段 1/3：纯单测包（${#UNIT_PKGS[@]} 个，与容器启动并行）──"
  go test "${GO_RUN_FLAGS[@]}" "${UNIT_PKGS[@]}"
  EXECUTED=$((EXECUTED + ${#UNIT_PKGS[@]}))
fi

# 2. 若服务容器仍在启动，先预编译服务包（-exec=true 只填 GOCACHE、不执行测试），
#    把依赖编译与容器冷启动重叠。
any_service_pending() {
  [ -n "$MYSQL_PID" ] && kill -0 "$MYSQL_PID" 2>/dev/null && return 0
  [ -n "$CH_PID" ] && kill -0 "$CH_PID" 2>/dev/null && return 0
  [ -n "$REDIS_PID" ] && kill -0 "$REDIS_PID" 2>/dev/null && return 0
  [ -n "$ES_PID" ] && kill -0 "$ES_PID" 2>/dev/null && return 0
  [ -n "$MYSQL_CTR" ] && ! (exec 3<>/dev/tcp/127.0.0.1/3306) 2>/dev/null && return 0
  [ -n "$CH_CTR" ] && ! curl -sf 'http://127.0.0.1:8123/ping' >/dev/null 2>&1 && return 0
  [ -n "$ES_CTR" ] && ! curl -sf 'http://127.0.0.1:9200/_cluster/health' >/dev/null 2>&1 && return 0
  return 1
}

PENDING_SVC_PKGS=()
[ "${#FAST_PKGS[@]}" -gt 0 ] && PENDING_SVC_PKGS+=("${FAST_PKGS[@]}")
[ "${#ES_PKGS[@]}" -gt 0 ] && PENDING_SVC_PKGS+=("${ES_PKGS[@]}")
if [ "${#PENDING_SVC_PKGS[@]}" -gt 0 ] && any_service_pending; then
  echo "── 预编译服务测试包（${#PENDING_SVC_PKGS[@]} 个，与容器启动并行）──"
  go test "${GO_BASE_FLAGS[@]}" -exec=true "${PENDING_SVC_PKGS[@]}" >/dev/null
fi

# 3. 等待 MySQL / ClickHouse / Redis 后运行 fastService 批次
if [ "${#FAST_PKGS[@]}" -gt 0 ]; then
  wait_mysql
  wait_clickhouse
  wait_redis
  echo "── 阶段 2/3：MySQL/CH/Redis 集成包（${#FAST_PKGS[@]} 个）──"
  go test "${GO_RUN_FLAGS[@]}" "${FAST_PKGS[@]}"
  EXECUTED=$((EXECUTED + ${#FAST_PKGS[@]}))
fi

# 4. 等待 Elasticsearch（及 myblogx/app 所需的其他服务）后运行 esService 批次
if [ "${#ES_PKGS[@]}" -gt 0 ]; then
  wait_mysql
  wait_clickhouse
  wait_redis
  wait_elasticsearch
  echo "── 阶段 3/3：Elasticsearch 集成包（${#ES_PKGS[@]} 个）──"
  go test "${GO_RUN_FLAGS[@]}" "${ES_PKGS[@]}"
  EXECUTED=$((EXECUTED + ${#ES_PKGS[@]}))
fi

if [ "$EXECUTED" -ne "${#SELECTED_PKGS[@]}" ]; then
  echo "✗ 内部一致性断言失败：已执行 ${EXECUTED} 个包 != 选中 ${#SELECTED_PKGS[@]} 个包" >&2
  exit 1
fi

echo "✓ 分片 ${SHARD}/${TOTAL}（${MODE}）全部 ${EXECUTED} 个包通过"
