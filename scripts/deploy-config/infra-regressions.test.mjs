// 运维 / 容器打包 / 部署编排 / 门禁接线历史事故回归断言（T11 / #571 / ADR-0040）。
//
// 为什么需要这组用例：
//   这些历史事故没有有意义的随机业务输入域（容器权限、基础镜像包差异、XML 标签约束、
//   nginx 缓存头顺序、.gitignore 路径锚定、CI workflow 接线等），严禁硬套 forAll 造假属性测试。
//   每条用例直接绑定 docs/verification/bug-ledger.yaml（BUG-231..BUG-273）中的具体事故，
//   并在涉及 shell 逻辑时（mysqldump wrapper、nginx render-config.sh、entrypoint.sh）直接
//   在临时沙箱里执行真实脚本片段验证外部行为。
//
// 零第三方依赖（node --test），由 .github/workflows/ci.yml 的 frontend-lint job 与
// scripts/check.sh 的 gates 段自动发现并执行。
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const repoRoot = join(dirname(fileURLToPath(import.meta.url)), "..", "..");

function readUtf8(...relParts) {
  return readFileSync(join(repoRoot, ...relParts), "utf8").replace(/\r\n/g, "\n");
}

function stripXmlComments(xml) {
  return xml.replace(/<!--[\s\S]*?-->/g, "");
}

function stripHashComments(text) {
  return text
    .split("\n")
    .filter((line) => !/^\s*#/.test(line))
    .join("\n");
}

// 提取 compose 文件中 `services:` 下某个 2-space 缩进服务块（仅保留非注释行）。
function extractComposeService(composeText, serviceName) {
  const lines = composeText.split("\n");
  const start = lines.findIndex((l) => new RegExp(`^  ${serviceName}:\\s*$`).test(l));
  assert.notEqual(start, -1, `compose 中缺少服务 ${serviceName}`);
  const out = [];
  for (let i = start + 1; i < lines.length; i += 1) {
    const line = lines[i];
    if (/^[A-Za-z0-9_-]+:/.test(line) || /^  [A-Za-z0-9_-]+:\s*$/.test(line)) break;
    if (/^\s*#/.test(line)) continue;
    out.push(line);
  }
  return out.join("\n");
}

// 提取 GitHub Actions workflow 中 `jobs:` 下某个 2-space 缩进 job 块。
function extractWorkflowJob(yamlText, jobId) {
  const lines = yamlText.split("\n");
  const jobsStart = lines.findIndex((l) => /^jobs:\s*$/.test(l));
  assert.notEqual(jobsStart, -1, "workflow 缺少顶层 jobs:");
  const start = lines.findIndex((l, idx) => idx > jobsStart && new RegExp(`^  ${jobId}:\\s*$`).test(l));
  assert.notEqual(start, -1, `workflow 缺少 job ${jobId}`);
  const out = [];
  for (let i = start + 1; i < lines.length; i += 1) {
    const line = lines[i];
    if (/^[A-Za-z0-9_-]+:/.test(line) || /^  [A-Za-z0-9_-]+:\s*$/.test(line)) break;
    out.push(line);
  }
  return out.join("\n");
}

// 解析真实 GNU bash（Windows 上避免命中 System32 WSL 占位符）。
function resolveBash() {
  if (process.platform !== "win32") return "bash";
  const gitExec = spawnSync("git", ["--exec-path"], { encoding: "utf8" });
  const candidates = [];
  if (gitExec.status === 0 && gitExec.stdout.trim()) {
    const base = gitExec.stdout.trim();
    candidates.push(
      resolve(base, "..", "..", "..", "bin", "bash.exe"),
      resolve(base, "..", "..", "..", "usr", "bin", "bash.exe"),
    );
  }
  candidates.push("C:\\Program Files\\Git\\bin\\bash.exe", "C:\\Program Files\\Git\\usr\\bin\\bash.exe");
  const found = candidates.find((p) => existsSync(p));
  assert.ok(found, `Windows 环境下未找到 Git Bash（已检查：${candidates.join(", ")}）`);
  return found;
}

function toPosixPath(p) {
  return process.platform === "win32" ? p.replace(/\\/g, "/") : p;
}

// ── infra_ops（BUG-231..BUG-250） ────────────────────────────────────────

test("BUG-231 MySQL 主从均固定 mysql:8.0 并经 cp + chmod 644 包装 my.cnf", () => {
  for (const rel of [
    ["deploy", "compose", "production", "docker-compose.yml"],
    ["deploy", "compose", "local", "docker-compose.yml"],
  ]) {
    const compose = readUtf8(...rel);
    for (const svc of ["mysql-master", "mysql-slave"]) {
      const block = extractComposeService(compose, svc);
      assert.match(block, /image:\s*['"]?mysql:8\.0['"]?\s*$/m, `${rel.join("/")} ${svc} 必须固定 mysql:8.0`);
      assert.doesNotMatch(block, /mysql:5\./, `${rel.join("/")} ${svc} 禁止混用 MySQL 5.x`);
      assert.match(block, /my\.cnf:\/etc\/mysql\/my\.cnf\.from-host:ro/, `${svc} 必须只读挂载为 my.cnf.from-host`);
      assert.doesNotMatch(block, /my\.cnf:\/etc\/mysql\/my\.cnf(?::ro)?\s*$/m, `${svc} 不得直接挂载 /etc/mysql/my.cnf`);
      assert.match(block, /cp \/etc\/mysql\/my\.cnf\.from-host \/etc\/mysql\/my\.cnf/);
      assert.match(block, /chmod 644 \/etc\/mysql\/my\.cnf/);
      assert.match(block, /exec docker-entrypoint\.sh mysqld/);
    }
  }
});

test("BUG-232 env.example 监听 0.0.0.0、无变量嵌套、Redis 用户名为空且 CDC 密码与主库一致", () => {
  const raw = readUtf8("deploy", "compose", "production", "env.example");
  const kv = new Map();
  for (const line of raw.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const eq = trimmed.indexOf("=");
    assert.notEqual(eq, -1, `env.example 存在非法非注释行：${trimmed}`);
    const key = trimmed.slice(0, eq).trim();
    const rawVal = trimmed.slice(eq + 1).trim();
    const unquoted = rawVal.replace(/^'(.*)'$/, "$1").replace(/^"(.*)"$/, "$1");
    // .env 不会做变量嵌套展开：值里禁止出现 $VAR / ${VAR}。
    assert.doesNotMatch(unquoted, /\$(?:\{[A-Za-z_][A-Za-z0-9_]*\}|[A-Za-z_][A-Za-z0-9_]*)/, `${key} 不得嵌套变量引用`);
    kv.set(key, unquoted);
  }
  assert.equal(kv.get("BLOGX_APP_HOST"), "0.0.0.0", "容器内必须监听 0.0.0.0，否则 nginx 报 502");
  assert.equal(kv.get("BLOGX_REDIS_USERNAME"), "", "Redis 仅配 requirepass，用户名必须为空");
  assert.equal(kv.get("BLOGX_RIVER_MYSQL_PASSWORD"), kv.get("BLOGX_DB_PASSWORD"), "ES river 密码必须与主库一致");
  assert.equal(
    kv.get("BLOGX_IMAGE_REF_RIVER_MYSQL_PASSWORD"),
    kv.get("BLOGX_DB_PASSWORD"),
    "image-ref river 密码必须与主库一致",
  );
  for (const forbiddenAlias of ["MYSQL_ROOT_PASSWORD", "ELASTIC_PASSWORD", "CLICKHOUSE_DB"]) {
    assert.equal(kv.has(forbiddenAlias), false, `env.example 不应保留未展开别名 ${forbiddenAlias}`);
  }
});

test("BUG-233 MySQL healthcheck 使用 --ssl-mode=DISABLED 且不含已移除的 --skip-ssl", () => {
  for (const rel of [
    ["deploy", "compose", "production", "docker-compose.yml"],
    ["deploy", "compose", "local", "docker-compose.yml"],
  ]) {
    const compose = readUtf8(...rel);
    for (const svc of ["mysql-master", "mysql-slave"]) {
      const block = extractComposeService(compose, svc);
      assert.match(block, /--ssl-mode=DISABLED/, `${rel.join("/")} ${svc} 必须使用 --ssl-mode=DISABLED`);
      assert.doesNotMatch(block, /--skip-ssl\b/, `${rel.join("/")} ${svc} 禁止使用 mysql 8.0.46 已移除的 --skip-ssl`);
    }
  }
});

test("BUG-234 ES 服务启用 TAKE_FILE_OWNERSHIP 自愈且保留 pull_policy never", () => {
  for (const rel of [
    ["deploy", "compose", "production", "docker-compose.yml"],
    ["deploy", "compose", "local", "docker-compose.yml"],
  ]) {
    const es = extractComposeService(readUtf8(...rel), "es");
    assert.match(es, /TAKE_FILE_OWNERSHIP:\s*['"]true['"]/, `${rel.join("/")} es 必须启用 TAKE_FILE_OWNERSHIP`);
    assert.match(es, /pull_policy:\s*never\b/, `${rel.join("/")} es 必须保留 pull_policy: never`);
  }
});

test("BUG-235 生产 ES 单节点探针使用 yellow 且 blogx_server 探针间隔不超过 15s", () => {
  const compose = readUtf8("deploy", "compose", "production", "docker-compose.yml");
  const es = extractComposeService(compose, "es");
  assert.match(es, /wait_for_status=yellow\b/, "单节点 ES healthcheck 必须用 wait_for_status=yellow");
  assert.doesNotMatch(es, /wait_for_status=green\b/, "单节点 ES healthcheck 禁止写 wait_for_status=green");

  const server = extractComposeService(compose, "blogx_server");
  const hcIdx = server.indexOf("healthcheck:");
  assert.notEqual(hcIdx, -1, "blogx_server 缺少 healthcheck");
  const intervalMatch = server.slice(hcIdx).match(/interval:\s*(\d+)s/);
  assert.ok(intervalMatch, "blogx_server healthcheck 缺少 interval");
  const intervalSec = Number(intervalMatch[1]);
  assert.ok(intervalSec > 0 && intervalSec <= 15, `blogx_server healthcheck interval 应 ≤15s，实际 ${intervalSec}s`);
});

test("BUG-236 entrypoint wait_for_es 带超时并拉起 es-watch.sh 看门狗", () => {
  const entrypoint = stripHashComments(readUtf8("deploy", "docker", "api", "entrypoint.sh"));
  assert.match(entrypoint, /wget\s+-q\s+-T\s+15\b[^\n]*_cluster\/health\?wait_for_status=yellow/);
  assert.match(entrypoint, /\/bin\/sh\s+\/app\/es-watch\.sh\s*&/);

  const watch = stripHashComments(readUtf8("deploy", "docker", "api", "es-watch.sh"));
  assert.match(watch, /wget\s+-q\s+-T\s+10\b/);
  assert.match(watch, /uptime_in_millis/);

  for (const rel of [
    ["deploy", "compose", "production", "docker-compose.yml"],
    ["deploy", "compose", "local", "docker-compose.yml"],
  ]) {
    const server = extractComposeService(readUtf8(...rel), "blogx_server");
    assert.match(server, /es-watch\.sh:\/app\/es-watch\.sh:ro/, `${rel.join("/")} 必须只读挂载 es-watch.sh`);
  }
});

test("BUG-237 api Dockerfile mysqldump wrapper 摘除 --skip-opt 且 river 保留 skip_master_data false", () => {
  const dockerfile = readUtf8("deploy", "docker", "api", "Dockerfile");
  const match = dockerfile.match(
    /RUN printf '%s\\n'\s*\\\n([\s\S]*?)\n\s*>\s*\/usr\/local\/bin\/mariadb-dump-wrapper/,
  );
  assert.ok(match, "Dockerfile 缺少 mariadb-dump-wrapper 生成段");
  assert.match(dockerfile, /cp \/usr\/local\/bin\/mariadb-dump-wrapper \/usr\/local\/bin\/mysqldump/);
  assert.match(dockerfile, /chmod \+x \/usr\/local\/bin\/mysqldump/);

  // 逐行还原 wrapper 真实脚本并在临时目录中用 stub mariadb-dump 执行行为校验。
  const wrapperLines = match[1].split("\n").map((line) => {
    const m = line.match(/^\s*'(.*)'\s*\\?$/);
    assert.ok(m, `无法解析 wrapper 行：${line}`);
    return m[1];
  });
  const wrapperSrc = `${wrapperLines.join("\n")}\n`;
  assert.match(wrapperSrc, /--skip-opt/);
  assert.match(wrapperSrc, /--skip-ssl-verify-server-cert/);

  const dir = mkdtempSync(join(tmpdir(), "blogx-dump-wrap-"));
  try {
    const fakeDump = join(dir, "fake-mariadb-dump.sh");
    const wrapperFile = join(dir, "mysqldump-wrapper.sh");
    writeFileSync(fakeDump, "#!/bin/sh\nprintf '%s\\n' \"$@\"\n", "utf8");
    chmodSync(fakeDump, 0o755);
    const patched = wrapperSrc.replace(
      "/usr/bin/mariadb-dump /usr/bin/mysqldump",
      `"${toPosixPath(fakeDump)}"`,
    );
    writeFileSync(wrapperFile, patched, "utf8");
    chmodSync(wrapperFile, 0o755);

    const res = spawnSync(
      resolveBash(),
      [
        toPosixPath(wrapperFile),
        "--master-data=2",
        "--skip-opt",
        "--single-transaction",
        "blogx",
        "article_models",
        "--skip-opt",
      ],
      { encoding: "utf8" },
    );
    assert.equal(res.status, 0, `wrapper 执行失败：${res.stderr}`);
    const forwarded = res.stdout.trim().split(/\r?\n/);
    assert.deepEqual(forwarded, [
      "--skip-ssl-verify-server-cert",
      "--master-data=2",
      "--single-transaction",
      "blogx",
      "article_models",
    ]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }

  // 两套 CDC river 均不得跳过 master-data（否则缺 binlog 坐标报 1236）。
  const settings = stripHashComments(readUtf8("backend", "config", "settings.yaml"));
  const skipMatches = [...settings.matchAll(/^\s*skip_master_data:\s*(true|false)\s*$/gm)].map((m) => m[1]);
  assert.equal(skipMatches.length, 2, "settings.yaml 应为两套 river 显式声明 skip_master_data");
  assert.deepEqual(skipMatches, ["false", "false"], "两套 river 的 skip_master_data 必须为 false");
});

test("BUG-238 api Dockerfile 仅编译 main 包 ./cmd/server 不单独编译 ./cmd/cli", () => {
  const dockerfile = stripHashComments(readUtf8("deploy", "docker", "api", "Dockerfile"));
  const builds = [...dockerfile.matchAll(/^\s*RUN\s+[^\n]*go build[^\n]*$/gm)].map((m) => m[0]);
  assert.equal(builds.length, 1, `预期仅 1 条 go build，实际：${builds.join("; ")}`);
  assert.match(builds[0], /go build -o \/build\/out\/server \.\/cmd\/server\b/);
  assert.doesNotMatch(dockerfile, /go build[^\n]*cmd\/cli/);
});

test("BUG-239 nginx 模板对 _nuxt 长缓存 immutable 且对 HTML 入口设 no-cache", () => {
  const tmpl = stripHashComments(readUtf8("deploy", "docker", "nginx", "nginx.conf.tmpl"));
  const adminAssets = tmpl.indexOf("location ^~ /admin/_nuxt/ {");
  const adminRoot = tmpl.indexOf("location ^~ /admin/ {");
  const webAssets = tmpl.indexOf("location ^~ /_nuxt/ {");
  const webRoot = tmpl.indexOf("location / {");

  assert.ok(adminAssets >= 0 && adminRoot > adminAssets, "/admin/_nuxt/ 必须排在 /admin/ 之前");
  assert.ok(webAssets >= 0 && webRoot > webAssets, "/_nuxt/ 必须排在 / 之前");

  const blockAt = (start) => {
    const close = tmpl.indexOf("\n     }", start);
    assert.notEqual(close, -1);
    return tmpl.slice(start, close);
  };
  for (const [label, start] of [["/admin/_nuxt/", adminAssets], ["/_nuxt/", webAssets]]) {
    const blk = blockAt(start);
    assert.match(blk, /proxy_hide_header Cache-Control;/, `${label} 必须先清理上游 Cache-Control`);
    assert.match(blk, /add_header Cache-Control "public, max-age=31536000, immutable" always;/, `${label} 必须长缓存 immutable`);
  }
  for (const [label, start] of [["/admin/", adminRoot], ["/", webRoot]]) {
    const blk = blockAt(start);
    assert.match(blk, /proxy_hide_header Cache-Control;/, `${label} 必须先清理上游 Cache-Control`);
    assert.match(blk, /add_header Cache-Control "no-cache" always;/, `${label} 入口 HTML 必须 no-cache`);
  }
});

test("BUG-240 nginx 模板暴露 /health 存活代理且不对外暴露 /health/ready", () => {
  const tmpl = stripHashComments(readUtf8("deploy", "docker", "nginx", "nginx.conf.tmpl"));
  assert.match(tmpl, /location = \/health \{[\s\S]*?proxy_pass http:\/\/blogx_api_upstream\/health;/);
  assert.doesNotMatch(tmpl, /\/health\/ready/, "nginx 禁止对外暴露 /health/ready");
});

test("BUG-241 生产 compose 全服务声明内存上限且 OCI 预构建规避 3.6G 主机 OOM", () => {
  const compose = readUtf8("deploy", "compose", "production", "docker-compose.yml");
  for (const svc of ["mysql-master", "mysql-slave", "es", "redis", "clickhouse", "blogx_server", "blogx_web", "blogx_admin", "nginx"]) {
    const blk = extractComposeService(compose, svc);
    assert.match(blk, /resources:\s*\n\s+limits:\s*\n[\s\S]*?memory:\s*\d+[MG]\b/, `生产服务 ${svc} 必须声明内存上限`);
  }
  const agents = readUtf8("AGENTS.md");
  assert.match(agents, /docker compose stop es clickhouse/, "离线兜底手册必须提示先停 es/clickhouse 腾内存");
  assert.match(agents, /NODE_OPTIONS=--max-old-space-size=(?:768|1024)/, "离线兜底手册必须限制 Node 堆内存");
});

test("BUG-242 ClickHouse XML 遵守 TTL 无 engine、线程池下限与 profiler 位置且忽略 default-user.xml", () => {
  const loggingXml = stripXmlComments(readUtf8("deploy", "docker", "clickhouse", "config", "logging.xml"));
  assert.match(loggingXml, /<level>warning<\/level>/);
  assert.match(loggingXml, /<log>\/var\/log\/clickhouse-server\/clickhouse-server\.log<\/log>/);
  assert.match(loggingXml, /<errorlog>\/var\/log\/clickhouse-server\/clickhouse-server\.err\.log<\/errorlog>/);
  assert.match(loggingXml, /<size>\d+M<\/size>/);
  assert.match(loggingXml, /<count>\d+<\/count>/);

  const ttlXml = stripXmlComments(readUtf8("deploy", "docker", "clickhouse", "config", "system-log-ttl.xml"));
  assert.doesNotMatch(ttlXml, /<engine>/, "system-log-ttl.xml 禁止写 <engine>（与 <ttl> 冲突报 Code 36）");
  assert.doesNotMatch(ttlXml, /<opentelemetry_span_log>/, "禁止给自带 <engine> 的 opentelemetry_span_log 加独立 <ttl>");
  for (const tbl of ["query_log", "trace_log", "text_log", "metric_log", "asynchronous_metric_log"]) {
    assert.match(ttlXml, new RegExp(`<${tbl}>[\\s\\S]*?<ttl>[^<]+INTERVAL \\d+ DAY<\\/ttl>[\\s\\S]*?<\\/${tbl}>`), `${tbl} 缺少 TTL`);
  }
  const asyncBlk = ttlXml.match(/<asynchronous_metric_log>[\s\S]*?<\/asynchronous_metric_log>/);
  assert.ok(asyncBlk);
  assert.doesNotMatch(asyncBlk[0], /collect_interval_milliseconds/, "asynchronous_metric_log 不支持 collect_interval_milliseconds");

  const poolMatch = ttlXml.match(/<background_pool_size>(\d+)<\/background_pool_size>/);
  assert.ok(poolMatch, "缺少 background_pool_size");
  assert.ok(Number(poolMatch[1]) >= 25, `background_pool_size 必须 >= 25（Code 36），实际 ${poolMatch[1]}`);

  const periodMatch = ttlXml.match(/<asynchronous_metrics_update_period_s>(\d+)<\/asynchronous_metrics_update_period_s>/);
  assert.ok(periodMatch, "缺少 asynchronous_metrics_update_period_s");
  assert.ok(Number(periodMatch[1]) >= 5, `asynchronous_metrics_update_period_s 应降频至 >= 5s，实际 ${periodMatch[1]}`);

  for (const cfg of ["logging.xml", "low-memory.xml", "system-log-ttl.xml"]) {
    const content = stripXmlComments(readUtf8("deploy", "docker", "clickhouse", "config", cfg));
    assert.doesNotMatch(content, /<profiles>/, `config.d/${cfg} 禁止放 <profiles>（会被静默忽略）`);
  }

  const profXml = stripXmlComments(readUtf8("deploy", "docker", "clickhouse", "users.d", "profiler-off.xml"));
  assert.match(profXml, /<profiles>[\s\S]*?<default>[\s\S]*?<query_profiler_real_time_period_ns>0<\/query_profiler_real_time_period_ns>/);
  assert.match(profXml, /<query_profiler_cpu_time_period_ns>0<\/query_profiler_cpu_time_period_ns>/);
  assert.match(profXml, /<memory_profiler_step>0<\/memory_profiler_step>/);
  assert.doesNotMatch(profXml, /total_memory_profiler_step/, "CH 25.3 不支持 total_memory_profiler_step（Code 115）");

  const userLowMem = stripXmlComments(readUtf8("deploy", "docker", "clickhouse", "users.d", "low-memory.xml"));
  assert.match(userLowMem, /<profiles>[\s\S]*?<default>[\s\S]*?<max_memory_usage>\d+<\/max_memory_usage>/);

  const rootGitignore = stripHashComments(readUtf8(".gitignore"));
  assert.match(rootGitignore, /^deploy\/docker\/clickhouse\/users\.d\/default-user\.xml$/m);
});

test("BUG-243 ClickHouse 逐文件挂载 config.d 且 users.d 保持可写不加 ro", () => {
  for (const rel of [
    ["deploy", "compose", "production", "docker-compose.yml"],
    ["deploy", "compose", "local", "docker-compose.yml"],
  ]) {
    const ch = extractComposeService(readUtf8(...rel), "clickhouse");
    assert.doesNotMatch(ch, /:\/etc\/clickhouse-server\/config\.d(?::ro)?\s*$/m, `${rel.join("/")} 禁止整目录挂载 config.d`);
    for (const file of ["logging.xml", "low-memory.xml", "system-log-ttl.xml"]) {
      assert.match(ch, new RegExp(`clickhouse/config/${file.replace(".", "\\.")}:/etc/clickhouse-server/config\\.d/${file.replace(".", "\\.")}:ro`));
    }
    assert.match(ch, /clickhouse\/users\.d:\/etc\/clickhouse-server\/users\.d\s*$/m, `${rel.join("/")} users.d 必须可写挂载`);
    assert.doesNotMatch(ch, /\/etc\/clickhouse-server\/users\.d:ro/, `${rel.join("/")} users.d 禁止加 :ro`);
  }
});

test("BUG-244 前端双端 Dockerfile 基础镜像 Node 主版本与 CI NODE_VERSION 对齐", () => {
  const ci = readUtf8(".github", "workflows", "ci.yml");
  const verMatch = ci.match(/^\s*NODE_VERSION:\s*["']?(\d+)["']?\s*$/m);
  assert.ok(verMatch, "ci.yml 缺少 NODE_VERSION");
  const major = verMatch[1];

  for (const app of ["web", "admin"]) {
    const df = stripHashComments(readUtf8("deploy", "docker", app, "Dockerfile"));
    const froms = [...df.matchAll(/^FROM\s+node:(\d+)-alpine\b/gm)].map((m) => m[1]);
    assert.equal(froms.length, 2, `${app}/Dockerfile 应包含 builder 与 runner 两段 node:<major>-alpine`);
    for (const got of froms) {
      assert.equal(got, major, `${app}/Dockerfile Node 版本 (${got}) 必须与 CI NODE_VERSION (${major}) 一致`);
    }
  }
});

test("BUG-245 生产部署流程先 down 再 up 刷新 nginx upstream 解析且 nginx 等待三服务 healthy", () => {
  const compose = readUtf8("deploy", "compose", "production", "docker-compose.yml");
  assert.match(compose, /docker compose pull blogx_server blogx_web blogx_admin && docker compose down && docker compose up -d/);
  const nginx = extractComposeService(compose, "nginx");
  for (const dep of ["blogx_server", "blogx_web", "blogx_admin"]) {
    assert.match(nginx, new RegExp(`${dep}:\\s*\\n\\s+condition:\\s*service_healthy`), `nginx 必须等待 ${dep} service_healthy`);
  }
  const agents = readUtf8("AGENTS.md");
  const downIdx = agents.indexOf("docker compose down");
  const upIdx = agents.indexOf("docker compose up -d");
  assert.ok(downIdx >= 0 && upIdx > downIdx, "AGENTS.md 主部署流程必须先 down 再 up -d");
});

test("BUG-246 数据库迁移命令在 up -d 后通过 exec 执行而不使用 run --no-deps", () => {
  for (const docPath of [["AGENTS.md"], ["README.md"]]) {
    const doc = readUtf8(...docPath);
    assert.match(doc, /docker compose exec blogx_server \/app\/server -f config\/settings\.yaml -db/);
    const nonCommentLines = doc.split("\n").filter((l) => !/^\s*#/.test(l));
    for (const line of nonCommentLines) {
      assert.doesNotMatch(
        line,
        /docker compose run\s+--rm\s+--no-deps[^\n]*-db/,
        `${docPath.join("/")} 不应给出 docker compose run --rm --no-deps ... -db 命令`,
      );
    }
  }
});

test("BUG-247 production compose 将 BLOGX_CONFIG_SECRET_KEY 透传给 blogx_server", () => {
  const envExample = stripHashComments(readUtf8("deploy", "compose", "production", "env.example"));
  assert.match(envExample, /^BLOGX_CONFIG_SECRET_KEY=/m);
  const server = extractComposeService(readUtf8("deploy", "compose", "production", "docker-compose.yml"), "blogx_server");
  assert.match(server, /^\s*BLOGX_CONFIG_SECRET_KEY:\s*\$\{BLOGX_CONFIG_SECRET_KEY:-\}\s*$/m);
});

test("BUG-248 nginx render-config.sh 对 TLS 形态生成合法 HTTP 跳 HTTPS 重定向且右花括号正确转义", () => {
  const tmpl = stripHashComments(readUtf8("deploy", "docker", "nginx", "nginx.conf.tmpl"));
  assert.match(tmpl, /server\s*\{[\s\S]*?\$\{BLOGX_NGINX_HTTP_REDIRECT\}/);

  const renderSrc = readUtf8("deploy", "docker", "nginx", "render-config.sh");
  const cutoff = renderSrc.search(/^envsubst\s/m);
  assert.notEqual(cutoff, -1, "render-config.sh 缺少 envsubst 调用");
  const evalScript = `${renderSrc.slice(0, cutoff)}\nprintf '%s' "$BLOGX_NGINX_HTTP_REDIRECT"\n`;
  const bash = resolveBash();

  const expectedRedirect = "if ($scheme = http) { return 301 https://$server_name$request_uri; }";
  for (const [profile, want] of [
    ["local", ""],
    ["test", expectedRedirect],
    ["production", expectedRedirect],
    ["api-only", expectedRedirect],
  ]) {
    const r = spawnSync(bash, ["-s"], {
      input: evalScript,
      encoding: "utf8",
      env: { PATH: process.env.PATH, BLOGX_NGINX_ENV: profile },
    });
    assert.equal(r.status, 0, `profile=${profile} 失败：${r.stderr}`);
    assert.equal(r.stdout, want, `profile=${profile} 重定向渲染结果异常`);
  }
});

test("BUG-249 api Dockerfile 在 go mod download 前设置 GODEBUG=http2client=0", () => {
  const df = stripHashComments(readUtf8("deploy", "docker", "api", "Dockerfile"));
  const envIdx = df.indexOf("ENV GODEBUG=http2client=0");
  const dlIdx = df.indexOf("RUN go mod download");
  assert.ok(envIdx >= 0, "api/Dockerfile 缺少 ENV GODEBUG=http2client=0");
  assert.ok(dlIdx > envIdx, "GODEBUG=http2client=0 必须位于 RUN go mod download 之前");
});

test("BUG-250 entrypoint 仅在空库自举建表，升级补列由 -db 幂等通道与文档守卫", () => {
  const entrypoint = readUtf8("deploy", "docker", "api", "entrypoint.sh");
  const fnMatch = entrypoint.match(/should_wrap_server_start\(\)\s*\{[\s\S]*?\n\}/);
  assert.ok(fnMatch, "entrypoint.sh 缺少 should_wrap_server_start");
  const bash = resolveBash();

  const checkWrap = (args) =>
    spawnSync(bash, ["-c", `${fnMatch[0]}\nshould_wrap_server_start ${args}`], { encoding: "utf8" }).status;

  assert.equal(checkWrap("/app/server -f config/settings.yaml -db"), 1, "-db 子命令必须绕过 entrypoint 自举直接 exec");
  assert.equal(checkWrap("/app/server -f config/settings.yaml -role=all"), 0, "常规 -role=all 应经过 entrypoint 包装");

  const agents = readUtf8("AGENTS.md");
  assert.match(agents, /ddl\.columnAdditions/);
  assert.match(agents, /docker compose exec blogx_server \/app\/server -f config\/settings\.yaml -db/);
});

// ── gates_contract（补齐现有测试未直接覆盖的接线与配置断言） ────────────

test("BUG-252 archcheck 基线单一来源且 gates.json 执行含测试文件的两遍扫描", () => {
  const baseline = stripHashComments(readUtf8("scripts", "arch-baseline.env")).trim();
  assert.match(baseline, /^ARCH_MAX_VIOLATIONS=0$/);

  const registry = JSON.parse(readUtf8("scripts", "gates", "gates.json"));
  const archGate = registry.gates.find((g) => g.id === "archcheck");
  assert.ok(archGate && Array.isArray(archGate.steps), "gates.json 缺少 archcheck 门禁");
  const cmds = archGate.steps.map((s) => s.command.join(" "));
  assert.ok(cmds.some((c) => c.includes("--max-violations=__ARCH_MAX_VIOLATIONS__") && !c.includes("--skip-tests=false")));
  assert.ok(cmds.some((c) => c.includes("--skip-tests=false") && c.includes("--max-violations=__ARCH_MAX_VIOLATIONS__")));

  const verify = stripHashComments(readUtf8("scripts", "verify-gates.sh"));
  assert.match(verify, /\.\s+"\$ROOT\/scripts\/arch-baseline\.env"/);
  assert.match(verify, /--max-violations=\$ARCH_MAX_VIOLATIONS/);
});

test("BUG-253 集成测试通过 BLOGX_MYSQL_ADDR 复用共享 MySQL 实例", () => {
  const shard = stripHashComments(readUtf8("scripts", "ci", "run-backend-shard.sh"));
  assert.match(shard, /export BLOGX_MYSQL_ADDR="127\.0\.0\.1:3306"/);
  const mc = readUtf8("backend", "internal", "testkit", "mysqlcontainer", "mysqlcontainer.go");
  assert.match(mc, /os\.Getenv\("BLOGX_MYSQL_ADDR"\)/);
});

test("BUG-256 双端 vitest 显式关闭 passWithNoTests 且配置覆盖率门槛", () => {
  for (const app of ["frontend", "frontend_admin"]) {
    const cfg = readUtf8(app, "vitest.config.ts");
    assert.match(cfg, /^\s*passWithNoTests:\s*false,/m, `${app}/vitest.config.ts 必须显式写 passWithNoTests: false`);
    assert.match(cfg, /thresholds:\s*\{[\s\S]*?statements:\s*\d+,/, `${app}/vitest.config.ts 缺少覆盖率阈值`);
  }
  const ci = readUtf8(".github", "workflows", "ci.yml");
  const ft = extractWorkflowJob(ci, "frontend-test");
  assert.match(ft, /matrix:[\s\S]*?app:\s*\[frontend,\s*frontend_admin\]/);
  assert.match(ft, /pnpm test:coverage/);
});

test("BUG-257 CI gates-canary 统一调用 scripts/verify-gates.sh", () => {
  const ci = readUtf8(".github", "workflows", "ci.yml");
  const canary = extractWorkflowJob(ci, "gates-canary");
  assert.match(canary, /^\s*bash scripts\/verify-gates\.sh\s*$/m);
});

test("BUG-258 CI 前端固定 Asia/Shanghai 时区且 contract 先下载 Go 依赖", () => {
  const ci = readUtf8(".github", "workflows", "ci.yml");
  for (const jobId of ["frontend-lint", "frontend-typecheck", "contract-types", "frontend-test"]) {
    const job = extractWorkflowJob(ci, jobId);
    assert.match(job, /TZ:\s*Asia\/Shanghai/, `${jobId} 必须固定 TZ: Asia/Shanghai`);
  }
  const contract = extractWorkflowJob(ci, "contract");
  const modIdx = contract.indexOf("install.mjs go-mod --dir backend");
  const runIdx = contract.indexOf("run.mjs --group contract");
  assert.ok(modIdx >= 0 && runIdx > modIdx, "contract job 必须在校验契约前先下载 Go 依赖");
});

test("BUG-259 gates-canary 按路径改动自动触发且 §11 临时抬阈值到 100", () => {
  const ci = readUtf8(".github", "workflows", "ci.yml");
  const canary = extractWorkflowJob(ci, "gates-canary");
  assert.match(canary, /grep -Eq '\^\(scripts\/\|\\\.github\/workflows\/\)\|vitest\\\.config\\\.ts\$'/);
  assert.match(canary, /\[canary\]/);

  const verify = stripHashComments(readUtf8("scripts", "verify-gates.sh"));
  assert.match(verify, /statements: 100,/);
  assert.match(verify, /branches: 100,/);
  assert.match(verify, /functions: 100,/);
  assert.match(verify, /lines: 100,/);
});

test("BUG-262 后台零跨包 import 读者站且 CI 后台 job 不再安装读者站依赖", () => {
  const ci = readUtf8(".github", "workflows", "ci.yml");
  for (const jobId of ["frontend-lint", "frontend-typecheck", "frontend-test", "contract-types"]) {
    const job = extractWorkflowJob(ci, jobId);
    assert.doesNotMatch(
      job,
      /working-directory:\s*frontend\b/,
      `${jobId} 不应再为 frontend_admin 安装读者站依赖`,
    );
  }

  const vitestCfg = readUtf8("frontend_admin", "vitest.config.ts");
  assert.doesNotMatch(vitestCfg, /\.\.\/frontend\b/, "frontend_admin/vitest.config.ts 不应残留 ../frontend 别名");

  const importRe = /^\s*(?:import|export)\b[^'"\n]*['"](?:\.\.\/)+frontend(?:\/|['"])/mu;
  const walk = (relDir) => {
    const out = [];
    for (const ent of readdirSync(join(repoRoot, relDir), { withFileTypes: true })) {
      const rel = `${relDir}/${ent.name}`;
      if (ent.isDirectory()) out.push(...walk(rel));
      else if (/\.(?:ts|mts|js|mjs|vue)$/u.test(ent.name)) out.push(rel);
    }
    return out;
  };
  for (const rel of [...walk("frontend_admin/app"), ...walk("frontend_admin/test")]) {
    assert.doesNotMatch(readUtf8(rel), importRe, `发现跨包 import 读者站：${rel}`);
  }
});

test("BUG-267 contract-structures minimumEntries 为正且不超过当前 swagger 规模", () => {
  const cs = JSON.parse(readUtf8("scripts", "contract-structures.json"));
  const sw = JSON.parse(readUtf8("backend", "docs", "swagger.json"));
  const actualPaths = Object.keys(sw.paths || {}).length;
  const actualSchemas = Object.keys(sw.components?.schemas || {}).length;
  let actualOps = 0;
  for (const methods of Object.values(sw.paths || {})) {
    for (const k of Object.keys(methods || {})) {
      if (["get", "post", "put", "patch", "delete", "head", "options"].includes(k.toLowerCase())) {
        actualOps += 1;
      }
    }
  }
  assert.ok(cs.minimumEntries.paths > 0 && cs.minimumEntries.paths <= actualPaths);
  assert.ok(cs.minimumEntries.operations > 0 && cs.minimumEntries.operations <= actualOps);
  assert.ok(cs.minimumEntries.schemas > 0 && cs.minimumEntries.schemas <= actualSchemas);
});

test("BUG-268 schema.sql 每条 CREATE TABLE 间保留空行分隔", () => {
  const raw = readFileSync(join(repoRoot, "backend", "internal", "platform", "mysql", "ddl", "schema.sql"), "utf8");
  assert.equal(raw.includes("\r"), false, "schema.sql 必须使用纯 LF（ddl.Statements 按 \\n\\n 拆分）");
  const blocks = raw.split("\n\n");
  let tableCount = 0;
  for (const block of blocks) {
    const nonComment = block
      .split("\n")
      .filter((l) => !l.trim().startsWith("--"))
      .join("\n")
      .trim();
    if (!nonComment) continue;
    const creates = nonComment.match(/\bCREATE\s+TABLE\b/gi) || [];
    assert.ok(creates.length <= 1, `schema.sql 存在漏空行拼接的多条 CREATE TABLE：\n${nonComment.slice(0, 160)}`);
    tableCount += creates.length;
  }
  assert.ok(tableCount >= 40, `预期 schema.sql 至少 40 张表，实际 ${tableCount}`);
});

test("BUG-269 scripts 下 content-filter/deploy-config/ci 单测均接入 CI 与 check.sh", () => {
  const ci = readUtf8(".github", "workflows", "ci.yml");
  const fl = extractWorkflowJob(ci, "frontend-lint");
  const checkSh = stripHashComments(readUtf8("scripts", "check.sh"));
  for (const dir of ["scripts/content-filter", "scripts/deploy-config", "scripts/ci"]) {
    assert.match(fl, new RegExp(`working-directory:\\s*${dir.replace("/", "\\/")}\\s*\\n\\s*run:\\s*node --test`), `ci.yml frontend-lint 未接入 ${dir}`);
    assert.match(checkSh, new RegExp(`${dir.replace("/", "\\/")}'\\s*&&\\s*node --test`), `scripts/check.sh 未接入 ${dir}`);
  }
});

test("BUG-272 frontend_admin gitignore 使用锚定 /logs 而非裸 logs", () => {
  const lines = readUtf8("frontend_admin", ".gitignore")
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith("#"));
  assert.ok(lines.includes("/logs"), "frontend_admin/.gitignore 必须包含锚定规则 /logs");
  assert.equal(lines.includes("logs"), false, "frontend_admin/.gitignore 禁止裸写 logs（会静默忽略 app/pages/logs/）");
  assert.equal(lines.includes("logs/"), false, "frontend_admin/.gitignore 禁止裸写 logs/");
});

test("BUG-273 check.sh 子 shell 透传失败码且 verify-gates.sh 不使用 git checkout 恢复", () => {
  const checkSh = stripHashComments(readUtf8("scripts", "check.sh"));
  const subshellExits = checkSh.match(/exit "\$FAILED"/g) || [];
  assert.ok(subshellExits.length >= 4, `check.sh 各子 shell 必须显式 exit "$FAILED"（实际 ${subshellExits.length} 处）`);
  assert.match(checkSh, /FAILED=1\s*\n\s*return 1/, "check.sh run() 失败时必须同时设 FAILED=1 并 return 1");

  const verify = stripHashComments(readUtf8("scripts", "verify-gates.sh"));
  assert.doesNotMatch(verify, /\bgit\s+checkout\b/, "verify-gates.sh 禁止使用 git checkout 恢复（会冲掉工作区改动）");
  assert.match(verify, /trap restore_all EXIT/);
});
