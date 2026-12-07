// CI workflow、缓存预热与本地门禁脚本契约用例（node --test，零外部依赖）。
// 接缝：.github/workflows/ci.yml、.github/workflows/cache-warm.yml、scripts/check.sh 与 scripts/ci/run-backend-shard.sh --dry-run。
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = join(here, "..", "..");
const ciPath = join(repoRoot, ".github", "workflows", "ci.yml");
const warmPath = join(repoRoot, ".github", "workflows", "cache-warm.yml");
const checkShPath = join(repoRoot, "scripts", "check.sh");
const shardRunnerPath = join(repoRoot, "scripts", "ci", "run-backend-shard.sh");

const GIT_BASH = "C:\\Users\\Jen\\scoop\\apps\\git\\current\\bin\\bash.exe";
const BASH = process.env.BLOGX_BASH || (process.platform === "win32" && existsSync(GIT_BASH) ? GIT_BASH : "bash");

// main 分支保护必过的 20 项状态检查（来自 gh api .../branches/main/protection/required_status_checks）。
const REQUIRED_CHECKS = [
  "backend (build / vet / test)",
  "backend (archcheck)",
  "backend (contract up-to-date)",
  "frontend (lint)",
  "frontend (typecheck)",
  "frontend (test)",
  "frontend (contract types up-to-date)",
  "frontend_admin (lint)",
  "frontend_admin (typecheck)",
  "frontend_admin (test)",
  "frontend_admin (contract types up-to-date)",
  "gates canary (must fail)",
  "backend (integration 1/6)",
  "backend (integration 2/6)",
  "backend (integration 3/6)",
  "backend (integration 4/6)",
  "backend (integration 5/6)",
  "backend (integration 6/6)",
  "backend (integration race 1/2)",
  "backend (integration race 2/2)",
];

function splitTopLevelJobs(yamlText) {
  const lines = yamlText.split(/\r?\n/);
  const jobsStart = lines.findIndex((l) => /^jobs:\s*$/.test(l));
  assert.ok(jobsStart >= 0, "workflow 缺少顶层 jobs:");
  const jobs = new Map();
  let curId = null;
  let curLines = [];
  for (let i = jobsStart + 1; i < lines.length; i++) {
    const line = lines[i];
    if (/^[A-Za-z0-9_-]+:/.test(line)) break;
    const m = line.match(/^  ([A-Za-z0-9_-]+):\s*$/);
    if (m) {
      if (curId) jobs.set(curId, curLines.join("\n"));
      curId = m[1];
      curLines = [];
    } else if (curId) {
      curLines.push(line);
    }
  }
  if (curId) jobs.set(curId, curLines.join("\n"));
  return jobs;
}

function expandJobDisplayNames(jobBody) {
  const nameMatch = jobBody.match(/^    name:\s*(.+?)\s*$/m);
  if (!nameMatch) return [];
  const template = nameMatch[1].replace(/^['"]|['"]$/g, "");
  const shardMatch = jobBody.match(/^        shard:\s*\[([^\]]+)\]/m);
  if (shardMatch) {
    const items = shardMatch[1].split(",").map((s) => s.trim()).filter(Boolean);
    return items.map((s) =>
      template
        .replace(/\$\{\{\s*matrix\.shard\s*\}\}/g, s)
        .replace(/\$\{\{\s*strategy\.job-total\s*\}\}/g, String(items.length)),
    );
  }
  const appMatch = jobBody.match(/^        app:\s*\[([^\]]+)\]/m);
  if (appMatch) {
    const items = appMatch[1].split(",").map((s) => s.trim()).filter(Boolean);
    return items.map((a) => template.replace(/\$\{\{\s*matrix\.app\s*\}\}/g, a));
  }
  return [template];
}

function extractSteps(jobBody) {
  const lines = jobBody.split(/\r?\n/);
  const start = lines.findIndex((l) => /^    steps:\s*$/.test(l));
  if (start < 0) return [];
  const steps = [];
  let cur = null;
  for (let i = start + 1; i < lines.length; i++) {
    const line = lines[i];
    if (/^    [A-Za-z0-9_-]+:/.test(line)) break;
    if (/^      - /.test(line)) {
      if (cur) steps.push(cur.join("\n"));
      cur = [line];
    } else if (cur) {
      cur.push(line);
    }
  }
  if (cur) steps.push(cur.join("\n"));
  return steps;
}

test("ci.yml 逐字保留 main 分支保护要求的全部 20 项必过检查名", () => {
  const ci = readFileSync(ciPath, "utf8");
  const jobs = splitTopLevelJobs(ci);
  const actual = [];
  for (const body of jobs.values()) {
    actual.push(...expandJobDisplayNames(body));
  }
  for (const req of REQUIRED_CHECKS) {
    assert.ok(actual.includes(req), `缺少必过状态检查名：${req}\n实际列表：${actual.join(", ")}`);
  }
  const nonPrecheck = actual.filter((n) => !n.startsWith("precheck"));
  assert.equal(nonPrecheck.length, REQUIRED_CHECKS.length, `检查数量变化：${nonPrecheck.join(", ")}`);
});

test("ci.yml 启用 concurrency cancel-in-progress 且禁用所有 setup-go 内置缓存（防止 7KiB 空缓存投毒）", () => {
  const ci = readFileSync(ciPath, "utf8");
  assert.match(ci, /^concurrency:\s*\r?\n\s+group:.*\r?\n\s+cancel-in-progress:\s*true/m);
  const jobs = splitTopLevelJobs(ci);
  let setupGoCount = 0;
  for (const [id, body] of jobs.entries()) {
    for (const step of extractSteps(body)) {
      if (/uses:\s*actions\/setup-go@/.test(step)) {
        setupGoCount += 1;
        assert.match(step, /\bcache:\s*false\b/, `job ${id} 的 setup-go 必须显式设置 cache: false`);
      }
    }
  }
  assert.ok(setupGoCount >= 6, `预期至少 6 处 setup-go，实际 ${setupGoCount}`);
});

test("gates-canary 仅在命中门禁改动或 [canary] 时才安装 Go/Node/pnpm，避免常规 PR 空转", () => {
  const jobs = splitTopLevelJobs(readFileSync(ciPath, "utf8"));
  const canary = jobs.get("gates-canary");
  assert.ok(canary, "缺少 gates-canary job");
  const steps = extractSteps(canary);
  const gateIdx = steps.findIndex((s) => /\bid:\s*gate-changes\b/.test(s));
  assert.ok(gateIdx >= 0, "gates-canary 缺少 gate-changes 判定步骤");
  for (let i = 0; i < steps.length; i++) {
    const step = steps[i];
    if (/uses:\s*(actions\/setup-go|actions\/setup-node|pnpm\/action-setup)@/.test(step)) {
      assert.ok(i > gateIdx, "gates-canary 必须先执行 gate-changes 再安装工具链");
      assert.match(step, /steps\.gate-changes\.outputs\.should_run\s*==\s*'true'/, "工具链步骤必须受 gate-changes 条件保护");
    }
  }
});

test("backend-integration 与 backend-integration-race 不再在全部 8 个 runner 上静态拉起 Elasticsearch，并调用 run-backend-shard.sh", () => {
  const jobs = splitTopLevelJobs(readFileSync(ciPath, "utf8"));
  for (const id of ["backend-integration", "backend-integration-race"]) {
    const body = jobs.get(id);
    assert.ok(body, `缺少 ${id} job`);
    assert.doesNotMatch(body, /^    services:\s*$/m, `${id} 不应使用阻塞式静态 services:`);
    assert.match(body, /run-backend-shard\.sh/, `${id} 必须委托 scripts/ci/run-backend-shard.sh 执行`);
  }
});

test("frontend_admin CI job 不再为跨包 import 多余安装读者站依赖；frontend-lint 为 deco 校验提供 Go 缓存", () => {
  const jobs = splitTopLevelJobs(readFileSync(ciPath, "utf8"));
  for (const jobId of ["frontend-lint", "frontend-typecheck", "frontend-test", "contract-types"]) {
    const body = jobs.get(jobId);
    assert.ok(body, `缺少 ${jobId} job`);
    assert.doesNotMatch(
      body,
      /working-directory:\s*frontend\b/,
      `${jobId} 不应再为 frontend_admin 安装 frontend 依赖`,
    );
  }

  const fl = jobs.get("frontend-lint");
  assert.ok(fl);
  assert.match(fl, /actions\/setup-go@/, "frontend-lint 应启用 setup-go 供 generate-deco-parameters.mjs --check 复用");
  assert.match(fl, /gomod-v1-/, "frontend-lint 应恢复 gomod 缓存");
  assert.match(fl, /gobuild-v1-/, "frontend-lint 应恢复 gobuild 缓存");
});

test("cache-warm.yml 存在并覆盖 main 分支预热（gomod / gotools / gobuild / pnpm-store）", () => {
  assert.ok(existsSync(warmPath), "缺少 .github/workflows/cache-warm.yml");
  const warm = readFileSync(warmPath, "utf8");
  assert.match(warm, /push:\s*\r?\n\s+branches:\s*\[main\]/);
  assert.match(warm, /workflow_dispatch:/);
  assert.match(warm, /cancel-in-progress:\s*true/);
  for (const prefix of ["gomod-v1-", "gotools-v1-", "gobuild-v1-", "pnpm-store-v1-"]) {
    assert.ok(warm.includes(prefix), `cache-warm.yml 缺少缓存前缀 ${prefix}`);
  }
});

test("scripts/check.sh 语法合法且不再对前端重复跑 pnpm test + pnpm test:coverage", () => {
  const syntax = spawnSync(BASH, ["-n", checkShPath], { encoding: "utf8" });
  assert.equal(syntax.status, 0, syntax.stderr);
  const src = readFileSync(checkShPath, "utf8");
  assert.doesNotMatch(src, /run\s+"\$app:\s*test"\s+corepack pnpm test\b/, "check.sh 不应重复跑无覆盖率的 pnpm test");
  assert.match(src, /corepack pnpm test:coverage\b/, "check.sh 必须保留 pnpm test:coverage");
});

test("scripts/ci/run-backend-shard.sh 语法合法且 --dry-run 可覆盖竞态分片并拒绝非法参数", () => {
  assert.ok(existsSync(shardRunnerPath), "缺少 scripts/ci/run-backend-shard.sh");
  const syntax = spawnSync(BASH, ["-n", shardRunnerPath], { encoding: "utf8" });
  assert.equal(syntax.status, 0, syntax.stderr);

  const dry = spawnSync(
    BASH,
    [shardRunnerPath, "--shard", "1", "--total", "2", "--mode", "race", "--dry-run"],
    { cwd: join(repoRoot, "backend"), encoding: "utf8", timeout: 20000 },
  );
  assert.equal(dry.status, 0, `${dry.stdout}\n${dry.stderr}`);
  assert.match(dry.stdout, /dry-run/i);

  const bad = spawnSync(BASH, [shardRunnerPath, "--shard", "9", "--total", "2", "--mode", "race", "--dry-run"], {
    cwd: join(repoRoot, "backend"),
    encoding: "utf8",
    timeout: 15000,
  });
  assert.notEqual(bad.status, 0);
});

test("contract-types 门禁三处（ci.yml / check.sh / verify-gates.sh）共用 scripts/check-contract-types.mjs 且 --self-test 通过", () => {
  const scriptPath = join(repoRoot, "scripts", "check-contract-types.mjs");
  assert.ok(existsSync(scriptPath), "缺少 scripts/check-contract-types.mjs");

  const selfTest = spawnSync(process.execPath, [scriptPath, "--self-test"], {
    cwd: repoRoot,
    encoding: "utf8",
    timeout: 30000,
  });
  assert.equal(selfTest.status, 0, `check-contract-types --self-test 失败：\n${selfTest.stdout}\n${selfTest.stderr}`);

  const jobs = splitTopLevelJobs(readFileSync(ciPath, "utf8"));
  const ct = jobs.get("contract-types");
  assert.ok(ct, "ci.yml 缺少 contract-types job");
  assert.match(ct, /check-contract-types\.mjs/, "ci.yml contract-types 必须调用 scripts/check-contract-types.mjs");
  assert.doesNotMatch(ct, /diff\s+-q\s+\/tmp\/openapi\.d\.ts/, "ci.yml contract-types 不应再比对已提交 openapi.d.ts");

  const checkSh = readFileSync(checkShPath, "utf8");
  assert.match(checkSh, /check-contract-types\.mjs/, "scripts/check.sh 必须调用 scripts/check-contract-types.mjs");
  assert.doesNotMatch(checkSh, /diff\s+-q\s+"\$tmpf"/, "scripts/check.sh 不应再比对已提交 openapi.d.ts");

  const verifySh = readFileSync(join(repoRoot, "scripts", "verify-gates.sh"), "utf8");
  assert.match(verifySh, /check-contract-types\.mjs/, "scripts/verify-gates.sh §6 必须调用 scripts/check-contract-types.mjs");
});
