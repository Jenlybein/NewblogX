#!/usr/bin/env node
// 可复现的全仓减码双口径统计脚本（零外部依赖 Node ESM）。
//
// 口径定义（对齐 GLOSSARY.md「减码双口径」与 docs/verification/README.md）：
//   - 严格排除二进制文件（按已知二进制后缀如 .xdb / 图片 / 字体，叠加前 8KiB 零字节检测）
//   - 严格排除 JS/Node lockfile（pnpm-lock.yaml / package-lock.json / yarn.lock），另行在脚注列示
//   - 主口径（Full tracked text LOC）：全仓 git 追踪文本总行数，按顶层目录完全划分，各桶之和严格等于总计
//   - 辅口径（Dual-metric role breakdown）：将全仓追踪文本完全划分为互斥桶，各桶之和严格等于主口径总计：
//       * 手写生产代码（backend Go 非测试、frontend 非测试非生成、frontend_admin 非测试非生成、scripts 非测试）
//       * 测试代码（含 backend *_test.go / test/ / testkit / apptest / testdata、前端 test/、scripts 测试与 verify-gates.sh）
//       * 自动生成契约（backend/docs/swagger.json 与两端 app/types/openapi.d.ts）
//       * 验证产物（docs/verification/**）
//       * 文档 / 部署 / 其他（其余 docs/、deploy/、.github/、config/、skills/、根文件与非源码配置）
//
// 用法：
//   node scripts/measure-loc.mjs                                    # 统计 HEAD（Markdown）
//   node scripts/measure-loc.mjs --ref 921b68c7 --ref 26565436 --ref HEAD
//   node scripts/measure-loc.mjs --ref HEAD --json
//   node scripts/measure-loc.mjs --working-tree                     # 统计工作区已追踪文件
//   node scripts/measure-loc.mjs --self-test                        # 运行自检断言
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const DEFAULT_REPO_ROOT = resolve(HERE, "..");

const BINARY_EXTENSIONS = new Set([
  ".xdb",
  ".png",
  ".jpg",
  ".jpeg",
  ".gif",
  ".webp",
  ".ico",
  ".bmp",
  ".tiff",
  ".avif",
  ".pdf",
  ".zip",
  ".gz",
  ".tgz",
  ".tar",
  ".bz2",
  ".xz",
  ".7z",
  ".jar",
  ".wasm",
  ".woff",
  ".woff2",
  ".ttf",
  ".otf",
  ".eot",
  ".mp3",
  ".mp4",
  ".mov",
  ".avi",
  ".webm",
  ".ogg",
  ".wav",
  ".exe",
  ".dll",
  ".so",
  ".dylib",
  ".bin",
  ".class",
  ".o",
  ".a",
  ".pyc",
]);

const LOCKFILE_BASENAMES = new Set(["pnpm-lock.yaml", "package-lock.json", "yarn.lock"]);

const GENERATED_CONTRACT_PATHS = new Set([
  "backend/docs/swagger.json",
  "backend/docs/swagger.yaml",
  "frontend/app/types/openapi.d.ts",
  "frontend_admin/app/types/openapi.d.ts",
]);

const FRONTEND_CODE_RE = /\.(ts|tsx|vue|js|mjs|cjs|css|scss)$/i;
const SCRIPT_CODE_RE = /\.(mjs|js|cjs|ts|sh|ps1|py)$/i;
const TEST_FILENAME_RE = /\.(test|spec)\.[^/]+$/i;

export const PRIMARY_BUCKET_ORDER = [
  ["backend", "backend/"],
  ["frontend", "frontend/"],
  ["frontend_admin", "frontend_admin/"],
  ["scripts", "scripts/"],
  ["deploy", "deploy/"],
  ["docs", "docs/"],
  [".github", ".github/"],
  ["root_other", "root / config / skills"],
];

export const SECONDARY_BUCKET_ORDER = [
  ["prod_backend_go", "手写生产代码 · backend (Go 非测试)"],
  ["prod_frontend", "手写生产代码 · frontend (非测试非生成)"],
  ["prod_frontend_admin", "手写生产代码 · frontend_admin (非测试非生成)"],
  ["prod_scripts", "手写生产代码 · scripts (非测试)"],
  ["test_code", "测试代码（含 testkit / apptest / testdata / canary）"],
  ["generated_contracts", "自动生成契约（swagger.json / openapi.d.ts）"],
  ["verification_artifacts", "形式化与验证产物（docs/verification/）"],
  ["docs_deploy_other", "文档 / 部署 / 配置 / 其他"],
];

function normalizePath(filePath) {
  return filePath.replace(/\\/g, "/").replace(/^\.\//, "");
}

export function countLines(buf) {
  if (!buf || buf.length === 0) return 0;
  let count = 0;
  for (let i = 0; i < buf.length; i += 1) {
    if (buf[i] === 0x0a) count += 1;
  }
  if (buf[buf.length - 1] !== 0x0a) count += 1;
  return count;
}

export function isBinaryFile(filePath, buf) {
  const norm = normalizePath(filePath);
  const base = norm.slice(norm.lastIndexOf("/") + 1);
  const dot = base.lastIndexOf(".");
  if (dot > 0) {
    const ext = base.slice(dot).toLowerCase();
    if (BINARY_EXTENSIONS.has(ext)) return true;
  }
  if (!buf || buf.length === 0) return false;
  const probeLen = Math.min(buf.length, 8192);
  for (let i = 0; i < probeLen; i += 1) {
    if (buf[i] === 0x00) return true;
  }
  return false;
}

export function isLockfile(filePath) {
  const norm = normalizePath(filePath);
  const base = norm.slice(norm.lastIndexOf("/") + 1);
  return LOCKFILE_BASENAMES.has(base);
}

export function classifyPrimaryBucket(filePath) {
  const norm = normalizePath(filePath);
  const slash = norm.indexOf("/");
  if (slash < 0) return "root_other";
  const top = norm.slice(0, slash);
  switch (top) {
    case "backend":
    case "frontend":
    case "frontend_admin":
    case "scripts":
    case "deploy":
    case "docs":
    case ".github":
      return top;
    default:
      return "root_other";
  }
}

export function classifySecondaryBucket(filePath) {
  const norm = normalizePath(filePath);

  if (GENERATED_CONTRACT_PATHS.has(norm)) {
    return "generated_contracts";
  }
  if (norm.startsWith("docs/verification/")) {
    return "verification_artifacts";
  }

  if (norm.startsWith("backend/")) {
    if (
      norm.endsWith("_test.go") ||
      norm.startsWith("backend/test/") ||
      norm.startsWith("backend/internal/testkit/") ||
      norm.includes("/apptest/") ||
      norm.includes("/testdata/")
    ) {
      return "test_code";
    }
    if (norm.endsWith(".go")) {
      return "prod_backend_go";
    }
    return "docs_deploy_other";
  }

  if (norm.startsWith("frontend/")) {
    if (norm.startsWith("frontend/test/") || TEST_FILENAME_RE.test(norm)) {
      return "test_code";
    }
    if (FRONTEND_CODE_RE.test(norm)) {
      return "prod_frontend";
    }
    return "docs_deploy_other";
  }

  if (norm.startsWith("frontend_admin/")) {
    if (norm.startsWith("frontend_admin/test/") || TEST_FILENAME_RE.test(norm)) {
      return "test_code";
    }
    if (FRONTEND_CODE_RE.test(norm)) {
      return "prod_frontend_admin";
    }
    return "docs_deploy_other";
  }

  if (norm.startsWith("scripts/")) {
    if (
      TEST_FILENAME_RE.test(norm) ||
      norm.startsWith("scripts/test-") ||
      norm.startsWith("scripts/fixtures/") ||
      norm === "scripts/verify-gates.sh"
    ) {
      return "test_code";
    }
    if (SCRIPT_CODE_RE.test(norm)) {
      return "prod_scripts";
    }
    return "docs_deploy_other";
  }

  return "docs_deploy_other";
}

function makeEmptyBucketMap(order) {
  const map = {};
  for (const [key] of order) {
    map[key] = { files: 0, lines: 0 };
  }
  return map;
}

export function aggregateEntries(entries, meta = {}) {
  const primary = makeEmptyBucketMap(PRIMARY_BUCKET_ORDER);
  const secondary = makeEmptyBucketMap(SECONDARY_BUCKET_ORDER);
  const testBreakdown = {
    backend: { files: 0, lines: 0 },
    frontend: { files: 0, lines: 0 },
    frontend_admin: { files: 0, lines: 0 },
    scripts: { files: 0, lines: 0 },
  };
  const excluded = {
    binary: { files: 0, bytes: 0, paths: [] },
    lockfiles: { files: 0, lines: 0, breakdown: {} },
  };

  let totalFiles = 0;
  let totalLines = 0;

  for (const entry of entries) {
    const filePath = normalizePath(entry.path);
    const content = entry.content;

    if (isBinaryFile(filePath, content)) {
      excluded.binary.files += 1;
      excluded.binary.bytes += content.length;
      excluded.binary.paths.push(filePath);
      continue;
    }

    const lines = countLines(content);

    if (isLockfile(filePath)) {
      excluded.lockfiles.files += 1;
      excluded.lockfiles.lines += lines;
      excluded.lockfiles.breakdown[filePath] = lines;
      continue;
    }

    const pKey = classifyPrimaryBucket(filePath);
    const sKey = classifySecondaryBucket(filePath);

    primary[pKey].files += 1;
    primary[pKey].lines += lines;

    secondary[sKey].files += 1;
    secondary[sKey].lines += lines;

    if (sKey === "test_code") {
      const tbKey = pKey in testBreakdown ? pKey : "scripts";
      testBreakdown[tbKey].files += 1;
      testBreakdown[tbKey].lines += lines;
    }

    totalFiles += 1;
    totalLines += lines;
  }

  const primarySum = Object.values(primary).reduce((acc, b) => acc + b.lines, 0);
  const secondarySum = Object.values(secondary).reduce((acc, b) => acc + b.lines, 0);
  assert.equal(primarySum, totalLines, "internal invariant failed: primary bucket sum != totalLines");
  assert.equal(secondarySum, totalLines, "internal invariant failed: secondary bucket sum != totalLines");

  const handwrittenProdFiles =
    secondary.prod_backend_go.files +
    secondary.prod_frontend.files +
    secondary.prod_frontend_admin.files +
    secondary.prod_scripts.files;
  const handwrittenProdLines =
    secondary.prod_backend_go.lines +
    secondary.prod_frontend.lines +
    secondary.prod_frontend_admin.lines +
    secondary.prod_scripts.lines;

  return {
    ...meta,
    totalFiles,
    totalLines,
    handwrittenProdFiles,
    handwrittenProdLines,
    primary,
    secondary,
    testBreakdown,
    excluded,
  };
}

function readGitTreeEntries(repoRoot, ref) {
  const sha = execFileSync("git", ["rev-parse", "--short=8", `${ref}^{commit}`], {
    cwd: repoRoot,
    encoding: "utf8",
  }).trim();

  const lsOut = execFileSync("git", ["ls-tree", "-r", "-z", ref], {
    cwd: repoRoot,
    maxBuffer: 64 * 1024 * 1024,
  });

  const blobs = [];
  let cursor = 0;
  while (cursor < lsOut.length) {
    const nul = lsOut.indexOf(0x00, cursor);
    if (nul < 0) break;
    const record = lsOut.subarray(cursor, nul).toString("utf8");
    cursor = nul + 1;
    const tab = record.indexOf("\t");
    if (tab < 0) continue;
    const headerParts = record.slice(0, tab).split(" ");
    const objType = headerParts[1];
    const objHash = headerParts[2];
    const filePath = record.slice(tab + 1);
    if (objType === "blob") {
      blobs.push({ hash: objHash, path: filePath });
    }
  }

  if (blobs.length === 0) {
    return { sha, entries: [] };
  }

  const batchInput = `${blobs.map((b) => b.hash).join("\n")}\n`;
  const batchOut = execFileSync("git", ["cat-file", "--batch"], {
    cwd: repoRoot,
    input: batchInput,
    maxBuffer: 512 * 1024 * 1024,
  });

  const entries = [];
  let pos = 0;
  for (const blob of blobs) {
    const nl = batchOut.indexOf(0x0a, pos);
    if (nl < 0) {
      throw new Error(`unexpected EOF reading git cat-file --batch header for ${blob.path}`);
    }
    const header = batchOut.subarray(pos, nl).toString("utf8").split(" ");
    if (header[1] === "missing") {
      throw new Error(`git object missing for ${blob.path} (${blob.hash})`);
    }
    const size = Number.parseInt(header[2], 10);
    pos = nl + 1;
    const content = batchOut.subarray(pos, pos + size);
    pos += size + 1; // trailing LF delimiter from cat-file --batch
    entries.push({ path: blob.path, content });
  }

  return { sha, entries };
}

export function measureRef(repoRoot, ref) {
  const { sha, entries } = readGitTreeEntries(repoRoot, ref);
  return aggregateEntries(entries, { mode: "ref", ref, sha });
}

export function measureWorkingTree(repoRoot) {
  const sha = execFileSync("git", ["rev-parse", "--short=8", "HEAD"], {
    cwd: repoRoot,
    encoding: "utf8",
  }).trim();
  const lsOut = execFileSync("git", ["ls-files", "-z"], {
    cwd: repoRoot,
    maxBuffer: 64 * 1024 * 1024,
  });

  const entries = [];
  let cursor = 0;
  while (cursor < lsOut.length) {
    const nul = lsOut.indexOf(0x00, cursor);
    if (nul < 0) break;
    const filePath = lsOut.subarray(cursor, nul).toString("utf8");
    cursor = nul + 1;
    if (!filePath) continue;
    const abs = join(repoRoot, filePath);
    if (!existsSync(abs)) continue;
    entries.push({ path: filePath, content: readFileSync(abs) });
  }

  return aggregateEntries(entries, { mode: "working-tree", ref: "WORKTREE", sha });
}

function fmtNum(n) {
  return Number(n).toLocaleString("en-US");
}

function fmtDelta(a, b) {
  const d = b - a;
  const sign = d > 0 ? "+" : "";
  const pct = a === 0 ? "—" : `${sign}${((d / a) * 100).toFixed(2)}%`;
  return `${sign}${fmtNum(d)} (${pct})`;
}

export function formatMarkdown(reports) {
  const out = [];
  const multi = reports.length > 1;
  const labels = reports.map((r) => {
    if (r.mode === "working-tree") return `WORKTREE (\`${r.sha}\`)`;
    if (r.ref === r.sha) return `\`${r.sha}\``;
    return `${r.ref} (\`${r.sha}\`)`;
  });
  const showPrevDelta = reports.length >= 3;

  out.push("# 减码双口径统计报告");
  out.push("");

  // Primary table
  out.push("## 一、主口径：全仓追踪文本行数（按顶层目录划分，各桶之和 = 总计）");
  out.push("");
  if (!multi) {
    const r = reports[0];
    out.push(`> 口径对象：${labels[0]}（排除二进制文件与 JS lockfile）`);
    out.push("");
    out.push("| 目录桶 | 文件数 | 行数 | 占比 |");
    out.push("| --- | ---: | ---: | ---: |");
    for (const [key, label] of PRIMARY_BUCKET_ORDER) {
      const b = r.primary[key];
      const pct = r.totalLines === 0 ? "0.00%" : `${((b.lines / r.totalLines) * 100).toFixed(2)}%`;
      out.push(`| \`${label}\` | ${fmtNum(b.files)} | ${fmtNum(b.lines)} | ${pct} |`);
    }
    out.push(`| **全仓追踪文本合计（主口径）** | **${fmtNum(r.totalFiles)}** | **${fmtNum(r.totalLines)}** | **100.00%** |`);
  } else {
    const first = reports[0];
    const prev = reports[reports.length - 2];
    const last = reports[reports.length - 1];
    const deltaHeaders = showPrevDelta ? ["前→末变化", "首→末净变化"] : ["首→末净变化"];
    out.push(`| 目录桶 | ${labels.join(" | ")} | ${deltaHeaders.join(" | ")} |`);
    out.push(`| --- | ${labels.map(() => "---:").join(" | ")} | ${deltaHeaders.map(() => "---:").join(" | ")} |`);
    for (const [key, label] of PRIMARY_BUCKET_ORDER) {
      const cells = reports.map((r) => fmtNum(r.primary[key].lines));
      const deltas = showPrevDelta
        ? [fmtDelta(prev.primary[key].lines, last.primary[key].lines), fmtDelta(first.primary[key].lines, last.primary[key].lines)]
        : [fmtDelta(first.primary[key].lines, last.primary[key].lines)];
      out.push(`| \`${label}\` | ${cells.join(" | ")} | ${deltas.join(" | ")} |`);
    }
    const totals = reports.map((r) => `**${fmtNum(r.totalLines)}**`);
    const totalDeltas = showPrevDelta
      ? [`**${fmtDelta(prev.totalLines, last.totalLines)}**`, `**${fmtDelta(first.totalLines, last.totalLines)}**`]
      : [`**${fmtDelta(first.totalLines, last.totalLines)}**`];
    out.push(`| **全仓追踪文本合计（主口径）** | ${totals.join(" | ")} | ${totalDeltas.join(" | ")} |`);
  }

  out.push("");
  out.push("## 二、辅口径：手写生产代码与全仓角色划分（各桶之和 = 主口径总计）");
  out.push("");
  if (!multi) {
    const r = reports[0];
    out.push("| 角色桶 | 文件数 | 行数 | 占全仓比例 |");
    out.push("| --- | ---: | ---: | ---: |");
    for (const [key, label] of SECONDARY_BUCKET_ORDER) {
      const b = r.secondary[key];
      const pct = r.totalLines === 0 ? "0.00%" : `${((b.lines / r.totalLines) * 100).toFixed(2)}%`;
      out.push(`| ${label} | ${fmtNum(b.files)} | ${fmtNum(b.lines)} | ${pct} |`);
      if (key === "prod_scripts") {
        const prodPct = r.totalLines === 0 ? "0.00%" : `${((r.handwrittenProdLines / r.totalLines) * 100).toFixed(2)}%`;
        out.push(`| **手写生产代码小计（辅口径）** | **${fmtNum(r.handwrittenProdFiles)}** | **${fmtNum(r.handwrittenProdLines)}** | **${prodPct}** |`);
      }
    }
    out.push(`| **全仓角色合计（校验 = 主口径）** | **${fmtNum(r.totalFiles)}** | **${fmtNum(r.totalLines)}** | **100.00%** |`);
  } else {
    const first = reports[0];
    const prev = reports[reports.length - 2];
    const last = reports[reports.length - 1];
    const deltaHeaders = showPrevDelta ? ["前→末变化", "首→末净变化"] : ["首→末净变化"];
    out.push(`| 角色桶 | ${labels.join(" | ")} | ${deltaHeaders.join(" | ")} |`);
    out.push(`| --- | ${labels.map(() => "---:").join(" | ")} | ${deltaHeaders.map(() => "---:").join(" | ")} |`);
    for (const [key, label] of SECONDARY_BUCKET_ORDER) {
      const cells = reports.map((r) => fmtNum(r.secondary[key].lines));
      const deltas = showPrevDelta
        ? [fmtDelta(prev.secondary[key].lines, last.secondary[key].lines), fmtDelta(first.secondary[key].lines, last.secondary[key].lines)]
        : [fmtDelta(first.secondary[key].lines, last.secondary[key].lines)];
      out.push(`| ${label} | ${cells.join(" | ")} | ${deltas.join(" | ")} |`);
      if (key === "prod_scripts") {
        const prodCells = reports.map((r) => `**${fmtNum(r.handwrittenProdLines)}**`);
        const prodDeltas = showPrevDelta
          ? [`**${fmtDelta(prev.handwrittenProdLines, last.handwrittenProdLines)}**`, `**${fmtDelta(first.handwrittenProdLines, last.handwrittenProdLines)}**`]
          : [`**${fmtDelta(first.handwrittenProdLines, last.handwrittenProdLines)}**`];
        out.push(`| **手写生产代码小计（辅口径）** | ${prodCells.join(" | ")} | ${prodDeltas.join(" | ")} |`);
      }
    }
    const totals = reports.map((r) => `**${fmtNum(r.totalLines)}**`);
    const totalDeltas = showPrevDelta
      ? [`**${fmtDelta(prev.totalLines, last.totalLines)}**`, `**${fmtDelta(first.totalLines, last.totalLines)}**`]
      : [`**${fmtDelta(first.totalLines, last.totalLines)}**`];
    out.push(`| **全仓角色合计（校验 = 主口径）** | ${totals.join(" | ")} | ${totalDeltas.join(" | ")} |`);
  }

  out.push("");
  out.push("## 三、排除项脚注（不计入主/辅口径）");
  out.push("");
  out.push("| 统计对象 | 已排除 Lockfile（文件 / 行数） | 已排除二进制文件（文件 / 体积） |");
  out.push("| --- | --- | --- |");
  for (let i = 0; i < reports.length; i += 1) {
    const r = reports[i];
    const mb = (r.excluded.binary.bytes / (1024 * 1024)).toFixed(2);
    const lockDetail = Object.entries(r.excluded.lockfiles.breakdown)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([p, l]) => `\`${p}\`: ${fmtNum(l)}`)
      .join(", ");
    out.push(
      `| ${labels[i]} | ${r.excluded.lockfiles.files} 文件 / ${fmtNum(r.excluded.lockfiles.lines)} 行${lockDetail ? `（${lockDetail}）` : ""} | ${r.excluded.binary.files} 文件 / ${mb} MiB |`,
    );
  }
  out.push("");

  return out.join("\n");
}

export function runSelfTest() {
  // 1. Line counting edge cases (known-good independent literals)
  assert.equal(countLines(Buffer.from("")), 0, "empty buffer should be 0 lines");
  assert.equal(countLines(Buffer.from("hello")), 1, "single line without trailing LF should be 1");
  assert.equal(countLines(Buffer.from("hello\n")), 1, "single line with trailing LF should be 1");
  assert.equal(countLines(Buffer.from("a\nb\nc\n")), 3, "3 LF-terminated lines");
  assert.equal(countLines(Buffer.from("a\r\nb\r\n")), 2, "2 CRLF-terminated lines");
  assert.equal(countLines(Buffer.from("a\nb")), 2, "2 lines without trailing LF");

  // 2. Binary exclusion: extension (.xdb / images / fonts) AND null-byte check
  assert.equal(
    isBinaryFile("backend/resources/ipbase/ip2region_v4.xdb", Buffer.from("plain ascii pretending to be xdb\n")),
    true,
    ".xdb must be excluded by extension even without null bytes",
  );
  assert.equal(
    isBinaryFile("frontend/public/brand/logo.png", Buffer.from("PNG-text")),
    true,
    ".png must be excluded by extension",
  );
  assert.equal(
    isBinaryFile("scripts/perf/fixture/fonts/fixture.woff2", Buffer.from("wOF2")),
    true,
    ".woff2 must be excluded by extension",
  );
  assert.equal(
    isBinaryFile("data/custom.binlike", Buffer.from([0x41, 0x42, 0x00, 0x43])),
    true,
    "unknown extension containing NUL byte must be excluded as binary",
  );
  assert.equal(
    isBinaryFile("backend/internal/article/domain/article.go", Buffer.from("package domain\n")),
    false,
    "normal UTF-8 Go source must not be binary",
  );

  // 3. Lockfile exclusion
  assert.equal(isLockfile("frontend/pnpm-lock.yaml"), true);
  assert.equal(isLockfile("frontend_admin/pnpm-lock.yaml"), true);
  assert.equal(isLockfile("package-lock.json"), true);
  assert.equal(isLockfile("yarn.lock"), true);
  assert.equal(isLockfile("backend/go.sum"), false, "go.sum is tracked text, not JS lockfile");
  assert.equal(isLockfile("backend/config/settings.yaml"), false);

  // 4. Dual-metric partition sum invariant on synthetic multi-bucket fixture
  const syntheticEntries = [
    { path: "backend/internal/article/domain/article.go", content: Buffer.from("package domain\n\ntype A struct{}\n") }, // 3L prod_backend_go
    { path: "backend/internal/article/domain/article_test.go", content: Buffer.from("package domain\nfunc TestA() {}\n") }, // 2L test_code
    { path: "backend/internal/testkit/clock.go", content: Buffer.from("package testkit\n// line2\n// line3\n// line4\n") }, // 4L test_code
    { path: "backend/internal/article/apptest/fakes.go", content: Buffer.from("package apptest\n// fake\n") }, // 2L test_code
    { path: "backend/docs/swagger.json", content: Buffer.from("{\n  \"openapi\": \"3.1.0\"\n}\n") }, // 3L generated_contracts
    { path: "backend/resources/ipbase/ip2region_v4.xdb", content: Buffer.from("fake-xdb-no-nul\nline2\n") }, // EXCLUDED binary
    { path: "backend/resources/raw.dat", content: Buffer.from([0x61, 0x00, 0x0a, 0x62]) }, // EXCLUDED binary (NUL)
    { path: "frontend/app/pages/index.vue", content: Buffer.from("<template>\n  <div/>\n</template>\n") }, // 3L prod_frontend
    { path: "frontend/app/types/openapi.d.ts", content: Buffer.from("export interface paths {}\n") }, // 1L generated_contracts
    { path: "frontend/test/unit/a.test.ts", content: Buffer.from("it('a', () => {})\n") }, // 1L test_code
    { path: "frontend/pnpm-lock.yaml", content: Buffer.from("lockfileVersion: '9.0'\npackages:\n  a: {}\n") }, // EXCLUDED lockfile (3L)
    { path: "frontend_admin/app/utils/menu.ts", content: Buffer.from("export const m = 1\nexport const n = 2\n") }, // 2L prod_frontend_admin
    { path: "frontend_admin/test/unit/menu.test.ts", content: Buffer.from("it('m', () => {})\n") }, // 1L test_code
    { path: "frontend_admin/package-lock.json", content: Buffer.from("{\n  \"lockfileVersion\": 3\n}\n") }, // EXCLUDED lockfile (3L)
    { path: "scripts/measure-loc.mjs", content: Buffer.from("#!/usr/bin/env node\nconsole.log(1)\n") }, // 2L prod_scripts
    { path: "scripts/ci/shard.test.mjs", content: Buffer.from("test('s', () => {})\n") }, // 1L test_code
    { path: "deploy/docker/api/Dockerfile", content: Buffer.from("FROM golang:1.25\nRUN true\n") }, // 2L docs_deploy_other
    { path: "docs/verification/invariants.yaml", content: Buffer.from("version: 1\ninvariants: []\n") }, // 2L verification_artifacts
    { path: "docs/architecture/overview.md", content: Buffer.from("# Overview\n") }, // 1L docs_deploy_other
    { path: ".github/workflows/ci.yml", content: Buffer.from("name: CI\n") }, // 1L docs_deploy_other
    { path: "README.md", content: Buffer.from("# blogx\nLine 2\n") }, // 2L docs_deploy_other
    { path: "config/deco-charm-parameters.json", content: Buffer.from("{}\n") }, // 1L docs_deploy_other
  ];

  const report = aggregateEntries(syntheticEntries);
  assert.equal(report.totalLines, 34, "total tracked text lines must match independent hand calculation");
  assert.equal(report.totalFiles, 18, "total tracked text files must exclude 2 binaries + 2 lockfiles");
  assert.equal(report.excluded.binary.files, 2, "must report 2 excluded binary files");
  assert.equal(report.excluded.lockfiles.files, 2, "must report 2 excluded lockfiles");
  assert.equal(report.excluded.lockfiles.lines, 6, "must report 6 excluded lockfile lines");

  assert.equal(report.primary.backend.lines, 14);
  assert.equal(report.primary.frontend.lines, 5);
  assert.equal(report.primary.frontend_admin.lines, 3);
  assert.equal(report.primary.scripts.lines, 3);
  assert.equal(report.primary.deploy.lines, 2);
  assert.equal(report.primary.docs.lines, 3);
  assert.equal(report.primary[".github"].lines, 1);
  assert.equal(report.primary.root_other.lines, 3);
  const primarySum = Object.values(report.primary).reduce((acc, b) => acc + b.lines, 0);
  assert.equal(primarySum, report.totalLines, "sum of primary buckets must equal totalLines");

  assert.equal(report.secondary.prod_backend_go.lines, 3);
  assert.equal(report.secondary.prod_frontend.lines, 3);
  assert.equal(report.secondary.prod_frontend_admin.lines, 2);
  assert.equal(report.secondary.prod_scripts.lines, 2);
  assert.equal(report.handwrittenProdLines, 10, "handwritten prod sum = 3+3+2+2 = 10");
  assert.equal(report.secondary.test_code.lines, 11, "test code = 2+4+2+1+1+1 = 11");
  assert.equal(report.secondary.generated_contracts.lines, 4, "contracts = 3+1 = 4");
  assert.equal(report.secondary.verification_artifacts.lines, 2, "verification = 2");
  assert.equal(report.secondary.docs_deploy_other.lines, 7, "docs/deploy/other = 2+1+1+2+1 = 7");
  const secondarySum = Object.values(report.secondary).reduce((acc, b) => acc + b.lines, 0);
  assert.equal(secondarySum, report.totalLines, "sum of secondary buckets must equal totalLines");

  // 5. End-to-end git plumbing check (git ls-tree -r -z + git cat-file --batch vs working tree)
  const tmpRepo = mkdtempSync(join(tmpdir(), "blogx-measure-loc-test-"));
  try {
    execFileSync("git", ["init", "-q"], { cwd: tmpRepo });
    execFileSync("git", ["config", "core.autocrlf", "false"], { cwd: tmpRepo });
    execFileSync("git", ["config", "user.email", "test@example.com"], { cwd: tmpRepo });
    execFileSync("git", ["config", "user.name", "Test"], { cwd: tmpRepo });
    for (const entry of syntheticEntries) {
      const fullPath = join(tmpRepo, entry.path);
      mkdirSync(dirname(fullPath), { recursive: true });
      writeFileSync(fullPath, entry.content);
    }
    execFileSync("git", ["add", "-A"], { cwd: tmpRepo });
    execFileSync("git", ["commit", "-q", "-m", "fixture"], { cwd: tmpRepo });

    const fromRef = measureRef(tmpRepo, "HEAD");
    const fromWorktree = measureWorkingTree(tmpRepo);
    assert.equal(fromRef.totalLines, 34, "git ref measurement must equal 34");
    assert.equal(fromWorktree.totalLines, 34, "working tree measurement must equal 34");
    assert.equal(fromRef.handwrittenProdLines, 10);
    assert.equal(fromWorktree.handwrittenProdLines, 10);
    assert.equal(fromRef.excluded.binary.files, 2);
    assert.equal(fromRef.excluded.lockfiles.lines, 6);

    const md = formatMarkdown([fromRef]);
    assert.ok(md.includes("**34**"), "markdown output must render total lines");
    assert.ok(md.includes("**10**"), "markdown output must render handwritten prod lines");
  } finally {
    rmSync(tmpRepo, { recursive: true, force: true });
  }

  console.log("✓ measure-loc.mjs --self-test 全部通过（5 组用例：行数计数、二进制排除、lockfile 排除、双口径划分守恒、git ls-tree/cat-file 端到端）");
}

function parseArgs(argv) {
  const opts = {
    refs: [],
    workingTree: false,
    json: false,
    selfTest: false,
    help: false,
    repoRoot: DEFAULT_REPO_ROOT,
  };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === "--self-test") {
      opts.selfTest = true;
    } else if (arg === "--json") {
      opts.json = true;
    } else if (arg === "--working-tree") {
      opts.workingTree = true;
    } else if (arg === "--help" || arg === "-h") {
      opts.help = true;
    } else if (arg === "--ref") {
      const val = argv[++i];
      if (!val) throw new Error("--ref 需要 git ref 参数");
      opts.refs.push(val);
    } else if (arg === "--repo") {
      const val = argv[++i];
      if (!val) throw new Error("--repo 需要目录路径参数");
      opts.repoRoot = resolve(val);
    } else {
      throw new Error(`未知参数：${arg}`);
    }
  }
  return opts;
}

function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (opts.help) {
    console.log(
      [
        "用法：node scripts/measure-loc.mjs [选项]",
        "  --ref <git-ref>   统计指定 git ref（可重复传入多里程碑对比；默认 HEAD）",
        "  --working-tree    统计当前工作区已追踪文件（git ls-files -z）",
        "  --json            输出 JSON（默认输出 Markdown 表格）",
        "  --repo <dir>      指定仓库根目录（默认脚本所在仓库）",
        "  --self-test       运行内置自检用例",
      ].join("\n"),
    );
    return;
  }
  if (opts.selfTest) {
    runSelfTest();
    return;
  }

  const reports = [];
  for (const ref of opts.refs) {
    reports.push(measureRef(opts.repoRoot, ref));
  }
  if (opts.workingTree) {
    reports.push(measureWorkingTree(opts.repoRoot));
  }
  if (reports.length === 0) {
    reports.push(measureRef(opts.repoRoot, "HEAD"));
  }

  if (opts.json) {
    console.log(JSON.stringify(reports.length === 1 ? reports[0] : reports, null, 2));
  } else {
    console.log(formatMarkdown(reports));
  }
}

const isMain = process.argv[1] && resolve(process.argv[1]) === resolve(fileURLToPath(import.meta.url));
if (isMain) {
  try {
    main();
  } catch (err) {
    console.error(`✗ measure-loc.mjs 失败：${err instanceof Error ? err.message : String(err)}`);
    process.exit(1);
  }
}
