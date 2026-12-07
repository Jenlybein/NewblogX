#!/usr/bin/env node
// CI 后端测试分片器与按需容器服务探测器（零外部依赖）。
//
// 按历史实测耗时权重执行确定性 LPT（Longest Processing Time first）贪心装箱，
// 替代原有 `i % total == idx` 轮询切分（原切分在 47545048039 等 PR run 上导致
// shard 2/6 仅 0.5s 测试耗时、shard 5/6 高达 40.8s 的 66× 偏斜）。
//
// 用法：
//   go list ./... | node scripts/ci/shard.mjs --shard 1 --total 6 [--mode integration|race] [--weights file.json] [--backend-dir backend] [--json]
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const SERVICE_CONTAINERS = {
  mysql: "/internal/testkit/mysqlcontainer",
  elasticsearch: "/internal/testkit/escontainer",
  clickhouse: "/internal/testkit/chcontainer",
  redis: "/internal/testkit/rediscontainer",
};

const SERVICE_ENV_PATTERNS = {
  mysql: /"BLOGX_MYSQL_(?:ADDR|DSN)"/,
  elasticsearch: /"BLOGX_ES_ADDR"/,
  clickhouse: /"BLOGX_CH_ADDR"/,
  redis: /"BLOGX_REDIS_ADDR"/,
};

// 基于 GitHub Actions 3 次基线成功 PR run（47545048039 / 47208084819 / 46851399828）
// 实测均值（秒）与容器冷启动权重：
// - 3 个 ClickHouse 包（21.1 / 20.4 / 17.3s）保证分散在 3 个不同集成片、2 个不同竞态片；
// - myblogx/app 实测用例 ~2.0s，但它是全仓唯一依赖 Elasticsearch（冷启动 ~30-35s）的包，
//   赋予调度权重 18.0（integration）/ 12.0（race），避免与 ClickHouse 或 article/mysql 堆叠。
export const DEFAULT_WEIGHTS = {
  integration: {
    "myblogx/internal/analytics/adapter/clickhouse": 21.1,
    "myblogx/internal/platform/log/writer": 20.4,
    "myblogx/app": 18.0,
    "myblogx/internal/platform/log/persist": 17.3,
    "myblogx/internal/article/adapter/mysql": 16.7,
    "myblogx/internal/article/adapter/http": 10.4,
    "myblogx/internal/platform/mysql/ddl": 5.5,
    "myblogx/internal/platform/redis/redis_ai_run": 5.3,
    "myblogx/internal/comment/adapter/mysql": 4.0,
    "myblogx/cmd/cli": 3.2,
    "myblogx/internal/testkit/schema": 2.6,
    "myblogx/internal/platform/llm": 2.4,
    "myblogx/internal/chat/adapter/mysql": 2.4,
    "myblogx/internal/user/adapter/mysql": 1.8,
    "myblogx/internal/analytics/adapter/mysql": 1.5,
  },
  race: {
    "myblogx/internal/platform/log/persist": 27.8,
    "myblogx/internal/platform/log/writer": 25.8,
    "myblogx/app": 12.0,
    "myblogx/internal/platform/llm": 3.5,
    "myblogx/internal/platform/cdc/outboxrelay": 1.8,
    "myblogx/internal/ai/agent": 1.5,
    "myblogx/internal/testkit/mysqlcontainer": 1.2,
  },
};

function die(msg) {
  console.error(`✗ ci-shard: ${msg}`);
  process.exit(2);
}

export function parsePackageLines(text) {
  const seen = new Set();
  for (const raw of String(text).split(/\r?\n/)) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    seen.add(line);
  }
  return [...seen].sort();
}

export function assignShards(packages, totalShards, weights = {}, defaultWeight = 0.2) {
  if (!Number.isInteger(totalShards) || totalShards < 1) {
    throw new Error(`totalShards 必须是正整数，收到：${totalShards}`);
  }
  const unique = [...new Set(packages)].sort();
  if (unique.length === 0) {
    throw new Error("包列表为空：拒绝静默通过");
  }
  if (unique.length < totalShards) {
    throw new Error(`包数（${unique.length}）少于分片数（${totalShards}），存在空分片`);
  }

  const weightOf = (pkg) => {
    const w = weights[pkg];
    return typeof w === "number" && Number.isFinite(w) && w > 0 ? w : defaultWeight;
  };

  // LPT：按权重降序；同权重按包名字典序，保证完全确定性。
  const ordered = [...unique].sort((a, b) => {
    const diff = weightOf(b) - weightOf(a);
    if (Math.abs(diff) > 1e-9) return diff;
    return a < b ? -1 : a > b ? 1 : 0;
  });

  const bins = Array.from({ length: totalShards }, (_, index) => ({
    index,
    weight: 0,
    packages: [],
  }));

  for (const pkg of ordered) {
    let best = bins[0];
    for (let i = 1; i < bins.length; i++) {
      const cand = bins[i];
      if (cand.weight < best.weight - 1e-9) {
        best = cand;
      } else if (Math.abs(cand.weight - best.weight) <= 1e-9) {
        if (cand.packages.length < best.packages.length) best = cand;
        else if (cand.packages.length === best.packages.length && cand.index < best.index) best = cand;
      }
    }
    best.packages.push(pkg);
    best.weight += weightOf(pkg);
  }

  for (const bin of bins) {
    bin.packages.sort();
    bin.weight = Math.round(bin.weight * 100) / 100;
  }
  return bins;
}

function parseArgs(argv) {
  const opts = {
    shard: null,
    total: null,
    mode: "integration",
    weightsFile: null,
    backendDir: null,
    json: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "--shard") opts.shard = Number(argv[++i]);
    else if (arg === "--total") opts.total = Number(argv[++i]);
    else if (arg === "--mode") opts.mode = argv[++i];
    else if (arg === "--weights") opts.weightsFile = argv[++i];
    else if (arg === "--backend-dir") opts.backendDir = argv[++i];
    else if (arg === "--json") opts.json = true;
    else die(`未知参数：${arg}`);
  }
  if (!Number.isInteger(opts.total) || opts.total < 1) die("--total 必须是正整数");
  if (!Number.isInteger(opts.shard) || opts.shard < 1 || opts.shard > opts.total) {
    die(`--shard 必须在 1..${opts.total} 之间`);
  }
  if (opts.mode !== "integration" && opts.mode !== "race") {
    die(`--mode 仅支持 integration 或 race，收到：${opts.mode}`);
  }
  return opts;
}

function stripGoComments(src) {
  let out = "";
  let i = 0;
  const n = src.length;
  while (i < n) {
    const ch = src[i];
    const next = src[i + 1];
    if (ch === "/" && next === "/") {
      i += 2;
      while (i < n && src[i] !== "\n") i++;
      continue;
    }
    if (ch === "/" && next === "*") {
      i += 2;
      while (i < n && !(src[i] === "*" && src[i + 1] === "/")) i++;
      i += 2;
      out += " ";
      continue;
    }
    if (ch === '"') {
      out += ch;
      i++;
      while (i < n) {
        if (src[i] === "\\" && i + 1 < n) {
          out += src[i] + src[i + 1];
          i += 2;
        } else if (src[i] === '"') {
          out += '"';
          i++;
          break;
        } else {
          out += src[i++];
        }
      }
      continue;
    }
    if (ch === "`") {
      out += ch;
      i++;
      while (i < n && src[i] !== "`") out += src[i++];
      if (i < n) out += src[i++];
      continue;
    }
    out += ch;
    i++;
  }
  return out;
}

function extractGoImports(cleanSrc) {
  const imports = [];
  const blockRe = /\bimport\s*\(([\s\S]*?)\)/g;
  for (const m of cleanSrc.matchAll(blockRe)) {
    for (const q of m[1].matchAll(/"([^"]+)"/g)) imports.push(q[1]);
  }
  const singleRe = /\bimport\s+(?:[A-Za-z_][A-Za-z0-9_]*|\.|_)?\s*"([^"]+)"/g;
  for (const m of cleanSrc.matchAll(singleRe)) imports.push(m[1]);
  return imports;
}

function readModulePath(backendDir) {
  const goMod = join(backendDir, "go.mod");
  if (!existsSync(goMod)) {
    throw new Error(`找不到 go.mod：${goMod}`);
  }
  const text = readFileSync(goMod, "utf8");
  const m = text.match(/^\s*module\s+(\S+)\s*$/m);
  if (!m) throw new Error(`go.mod 缺少 module 声明：${goMod}`);
  return m[1];
}

export function classifyServices(selectedPackages, backendDir) {
  const root = resolve(backendDir);
  const modPath = readModulePath(root);
  const pkgCache = new Map();

  const targetPaths = Object.fromEntries(
    Object.entries(SERVICE_CONTAINERS).map(([svc, suffix]) => [svc, `${modPath}${suffix}`]),
  );

  function pkgDir(importPath) {
    if (importPath === modPath) return root;
    if (!importPath.startsWith(`${modPath}/`)) return null;
    return join(root, ...importPath.slice(modPath.length + 1).split("/"));
  }

  function inspectPkg(importPath, includeTests) {
    const cacheKey = `${importPath}|${includeTests ? "t" : "p"}`;
    if (pkgCache.has(cacheKey)) return pkgCache.get(cacheKey);
    const dir = pkgDir(importPath);
    const info = { hasTests: false, imports: new Set(), directServices: new Set() };
    pkgCache.set(cacheKey, info);
    if (!dir || !existsSync(dir)) return info;

    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      if (!entry.isFile() || !entry.name.endsWith(".go")) continue;
      const isTest = entry.name.endsWith("_test.go");
      if (isTest) info.hasTests = true;
      if (isTest && !includeTests) continue;
      const clean = stripGoComments(readFileSync(join(dir, entry.name), "utf8"));
      for (const imp of extractGoImports(clean)) info.imports.add(imp);
      if (isTest) {
        for (const [svc, re] of Object.entries(SERVICE_ENV_PATTERNS)) {
          if (re.test(clean)) info.directServices.add(svc);
        }
      }
    }
    return info;
  }

  const services = { mysql: [], elasticsearch: [], clickhouse: [], redis: [] };
  const pkgServices = new Map();

  for (const pkg of [...selectedPackages].sort()) {
    const rootInfo = inspectPkg(pkg, true);
    const needs = new Set();
    if (rootInfo.hasTests) {
      for (const s of rootInfo.directServices) needs.add(s);
      const visited = new Set([pkg]);
      const queue = [...rootInfo.imports];
      for (const [svc, target] of Object.entries(targetPaths)) {
        if (pkg === target) needs.add(svc);
      }
      while (queue.length > 0) {
        const cur = queue.pop();
        if (visited.has(cur)) continue;
        visited.add(cur);
        for (const [svc, target] of Object.entries(targetPaths)) {
          if (cur === target) needs.add(svc);
        }
        if (cur === modPath || cur.startsWith(`${modPath}/`)) {
          for (const next of inspectPkg(cur, false).imports) {
            if (!visited.has(next)) queue.push(next);
          }
        }
      }
    }
    pkgServices.set(pkg, needs);
    for (const svc of needs) services[svc].push(pkg);
  }

  for (const svc of Object.keys(services)) services[svc].sort();

  const batches = { unit: [], fastService: [], esService: [] };
  for (const pkg of [...selectedPackages].sort()) {
    const needs = pkgServices.get(pkg);
    if (needs.has("elasticsearch")) batches.esService.push(pkg);
    else if (needs.size > 0) batches.fastService.push(pkg);
    else batches.unit.push(pkg);
  }

  return { services, batches };
}

function loadWeights(opts) {
  if (!opts.weightsFile) return DEFAULT_WEIGHTS[opts.mode];
  let parsed;
  try {
    parsed = JSON.parse(readFileSync(resolve(opts.weightsFile), "utf8"));
  } catch (err) {
    die(`读取权重文件失败（${opts.weightsFile}）：${err.message}`);
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    die(`权重文件格式无效（应为 JSON 对象）：${opts.weightsFile}`);
  }
  return parsed[opts.mode] && typeof parsed[opts.mode] === "object" ? parsed[opts.mode] : parsed;
}

function main() {
  const opts = parseArgs(process.argv.slice(2));
  const stdin = readFileSync(0, "utf8");
  const packages = parsePackageLines(stdin);
  const weights = loadWeights(opts);
  let bins;
  try {
    bins = assignShards(packages, opts.total, weights);
  } catch (err) {
    die(err.message);
  }
  const chosen = bins[opts.shard - 1];
  if (opts.json) {
    const payload = {
      shard: opts.shard,
      total: opts.total,
      mode: opts.mode,
      totalPackages: packages.length,
      estimatedWeightSec: chosen.weight,
      selected: chosen.packages,
    };
    if (opts.backendDir) {
      try {
        const { services, batches } = classifyServices(chosen.packages, opts.backendDir);
        payload.services = services;
        payload.batches = batches;
      } catch (err) {
        die(err.message);
      }
    }
    process.stdout.write(`${JSON.stringify(payload, null, 2)}\n`);
    return;
  }
  process.stdout.write(`${chosen.packages.join("\n")}\n`);
}

if (process.argv[1] && resolve(fileURLToPath(import.meta.url)) === resolve(process.argv[1])) {
  main();
}
