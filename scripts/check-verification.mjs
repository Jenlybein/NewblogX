#!/usr/bin/env node
// 形式化验证台账与有界 TLA+ 模型检验门禁（#562 / ADR-0040）。
//
// 职责：
//   1. 校验 docs/verification/invariants.yaml 完整性：
//      - 非空台账（禁止空台账假绿）；
//      - 唯一 ID、10 个必填字段封闭契约（拦截拼写错误）；
//      - tier 封闭枚举（tla / deductive+property / static）；
//      - status 三态封闭枚举（已证明 / 已证伪 / 不可判定）；
//      - assumptions 非空列表、bounds 非空字符串或映射；
//      - evidence_ref 全部存在且禁止绝对路径 / `..` 越界；
//        `tier: tla` 且 `status: 已证明` 至少引用一份 `.tla`，带 `#Symbol` 时校验符号真实定义；
//      - counterexample_ref：仅 `已证伪` 必填且路径必须真实存在；`已证明` 禁止残留非空反例引用；
//      - resolution：`已证伪` 与 `不可判定` 必填非空说明。
//   2. 若 docs/verification/bug-ledger.yaml 存在（或显式传入 --bug-ledger），同步校验其字段契约：
//      id / batch / module / summary / sources / classification / non_property_reason / test_ref / status；
//      默认允许 status=pending（待办批次 T8–T11，test_ref 必须为 null），status=bound 强制校验
//      文件存在与 #Symbol 锚点；传 `--strict-bugs` 时任何 pending 均判红（T11 合闸用）。
//   3. `--tla` / `--tla-nightly`：从 scripts/tool-versions.env 单一来源读取 TLA+ 版本与 SHA256，校验已缓存的
//      tla2tools.jar 摘要与 `java` 运行时，并对 docs/verification/tla/*.cfg（或 `--tla-nightly` 下的
//      docs/verification/tla/nightly/*.cfg 扩界配置，同时校验与全部 PR 配置一一对应且非等价拷贝）逐一执行
//      确定性有界 TLC（`-workers 1 -seed 1 -fp 0 -cleanup -metadir <tmp>`），断言 0 错误 / 0 违例。
//   4. `--self-test`：在临时目录注入人造违规样本与对照样本，证明门禁本身真的会红（杜绝假绿）；
//      叠加 `--tla` 时额外用违例/合规/nightly 扩界 TLA+ 规约验证 TLC runner 自身会红且真正加载扩界配置。
//
// 零外部 npm 依赖，纯 Node ESM（兼容 Node 20/22，Windows 与 Linux CI 同口径）。
//
// 用法：
//   node scripts/check-verification.mjs                      # 校验台账
//   node scripts/check-verification.mjs --strict-bugs        # 校验台账且禁止 bug-ledger 存在 pending
//   node scripts/check-verification.mjs --tla                # 校验台账 + 跑全量 PR 有界 TLC
//   node scripts/check-verification.mjs --tla-nightly        # 校验台账 + 跑全量 Nightly 扩界 TLC
//   node scripts/check-verification.mjs --tla-only           # 仅跑 PR 有界 TLC
//   node scripts/check-verification.mjs --self-test          # 台账、nightly 配对与 SHA256 人造违规自检
//   node scripts/check-verification.mjs --self-test --tla    # 含合成 TLA+ 违例与 nightly 扩界演练自检
// 退出码：0 = 通过；1 = 违规 / 检验失败；2 = 用法错误
import { spawnSync } from 'node:child_process';
import {
  existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  DEFAULT_VERSIONS_FILE, readTlaVersion, resolveToolsCacheDir, sha256File, tlaJarPath,
} from './gates/tools.mjs';

const HERE = dirname(fileURLToPath(import.meta.url));
export const DEFAULT_REPO_ROOT = resolve(HERE, '..');
export const DEFAULT_INVARIANTS_REL = 'docs/verification/invariants.yaml';
export const DEFAULT_BUG_LEDGER_REL = 'docs/verification/bug-ledger.yaml';
export const DEFAULT_TLA_DIR_REL = 'docs/verification/tla';
export const DEFAULT_TLA_NIGHTLY_DIR_REL = 'docs/verification/tla/nightly';

export const ALLOWED_TIERS = new Set(['tla', 'deductive+property', 'static']);
export const ALLOWED_STATUSES = new Set(['已证明', '已证伪', '不可判定']);
export const REQUIRED_INVARIANT_KEYS = [
  'id',
  'module',
  'statement',
  'tier',
  'status',
  'assumptions',
  'bounds',
  'evidence_ref',
  'counterexample_ref',
  'resolution',
];
const ALLOWED_INVARIANT_KEY_SET = new Set(REQUIRED_INVARIANT_KEYS);
const INVARIANT_ID_RE = /^INV-[A-Z0-9]+(?:-[A-Z0-9]+)*$/;

export const ALLOWED_BUG_BATCHES = new Set(['T8', 'T9', 'T10', 'T11']);
export const ALLOWED_BUG_STATUSES = new Set(['bound', 'pending']);
export const ALLOWED_BUG_CLASSIFICATIONS = new Set([
  'property',
  'fuzz',
  'deterministic_regression',
  'gate_canary',
]);
const NON_PROPERTY_CLASSIFICATIONS = new Set(['deterministic_regression', 'gate_canary']);
export const REQUIRED_BUG_KEYS = [
  'id',
  'batch',
  'module',
  'summary',
  'sources',
  'classification',
  'non_property_reason',
  'test_ref',
  'status',
];
const ALLOWED_BUG_KEY_SET = new Set(REQUIRED_BUG_KEYS);
const BUG_ID_RE = /^BUG-[A-Z0-9]+(?:-[A-Z0-9]+)*$/;

// ── 零依赖 YAML 子集解析器 ─────────────────────────────────────────────
// 支持：注释（引号外 `#`）、文档头 `---`、映射、块/行内序列、双/单引号字符串、
// 字面/折叠多行块（`|` / `|-` / `>` / `>-`）、null/`~`、布尔与数字。
// 拒绝：Tab 缩进、同级重复键、无法识别的缩进与行形状（绝不静默吞错）。

function stripYamlComment(line) {
  let quote = null;
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i];
    if (quote === '"') {
      if (ch === '\\') { i += 1; continue; }
      if (ch === '"') quote = null;
      continue;
    }
    if (quote === "'") {
      if (ch === "'" && line[i + 1] === "'") { i += 1; continue; }
      if (ch === "'") quote = null;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      continue;
    }
    if (ch === '#' && (i === 0 || /\s/.test(line[i - 1]))) {
      return line.slice(0, i);
    }
  }
  return line;
}

function splitInlineItems(inner, lineNo) {
  const items = [];
  let cur = '';
  let quote = null;
  let depth = 0;
  for (let i = 0; i < inner.length; i += 1) {
    const ch = inner[i];
    if (quote === '"') {
      cur += ch;
      if (ch === '\\' && i + 1 < inner.length) { cur += inner[(i += 1)]; continue; }
      if (ch === '"') quote = null;
      continue;
    }
    if (quote === "'") {
      cur += ch;
      if (ch === "'" && inner[i + 1] === "'") { cur += inner[(i += 1)]; continue; }
      if (ch === "'") quote = null;
      continue;
    }
    if (ch === '"' || ch === "'") { quote = ch; cur += ch; continue; }
    if (ch === '[' || ch === '{') { depth += 1; cur += ch; continue; }
    if (ch === ']' || ch === '}') { depth -= 1; cur += ch; continue; }
    if (ch === ',' && depth === 0) {
      items.push(cur.trim());
      cur = '';
      continue;
    }
    cur += ch;
  }
  if (quote !== null || depth !== 0) {
    throw new Error(`第 ${lineNo} 行行内集合括号或引号未闭合`);
  }
  if (cur.trim() !== '') items.push(cur.trim());
  return items;
}

function splitKeyValue(text) {
  let quote = null;
  for (let i = 0; i < text.length; i += 1) {
    const ch = text[i];
    if (quote === '"') {
      if (ch === '\\') { i += 1; continue; }
      if (ch === '"') quote = null;
      continue;
    }
    if (quote === "'") {
      if (ch === "'" && text[i + 1] === "'") { i += 1; continue; }
      if (ch === "'") quote = null;
      continue;
    }
    if (ch === '"' || ch === "'") { quote = ch; continue; }
    if (ch === ':' && (i + 1 === text.length || text[i + 1] === ' ')) {
      return { key: text.slice(0, i).trim(), rest: text.slice(i + 1).trim() };
    }
  }
  return null;
}

function unquoteKey(raw, lineNo) {
  if ((raw.startsWith('"') && raw.endsWith('"')) || (raw.startsWith("'") && raw.endsWith("'"))) {
    return parseYamlScalar(raw, lineNo);
  }
  if (raw === '') throw new Error(`第 ${lineNo} 行键名不能为空`);
  return raw;
}

function parseYamlScalar(raw, lineNo) {
  const s = raw.trim();
  if (s === '' || s === 'null' || s === '~') return null;
  if (s === 'true') return true;
  if (s === 'false') return false;
  if (s === '[]') return [];
  if (s === '{}') return {};
  if (s.startsWith('[') && s.endsWith(']')) {
    return splitInlineItems(s.slice(1, -1), lineNo).map(item => parseYamlScalar(item, lineNo));
  }
  if (s.startsWith('{') && s.endsWith('}')) {
    const obj = {};
    for (const part of splitInlineItems(s.slice(1, -1), lineNo)) {
      const kv = splitKeyValue(part);
      if (!kv) throw new Error(`第 ${lineNo} 行行内映射项缺少冒号：${part}`);
      const k = unquoteKey(kv.key, lineNo);
      if (Object.prototype.hasOwnProperty.call(obj, k)) {
        throw new Error(`第 ${lineNo} 行重复键：${k}`);
      }
      obj[k] = parseYamlScalar(kv.rest, lineNo);
    }
    return obj;
  }
  if (s.startsWith('"')) {
    if (!s.endsWith('"') || s.length < 2) throw new Error(`第 ${lineNo} 行双引号字符串未闭合`);
    try {
      return JSON.parse(s);
    } catch {
      throw new Error(`第 ${lineNo} 行双引号字符串转义非法：${s}`);
    }
  }
  if (s.startsWith("'")) {
    if (!s.endsWith("'") || s.length < 2) throw new Error(`第 ${lineNo} 行单引号字符串未闭合`);
    return s.slice(1, -1).replace(/''/g, "'");
  }
  if (/^-?(?:0|[1-9]\d*)(?:\.\d+)?$/.test(s)) {
    return Number(s);
  }
  return s;
}

export function parseSimpleYaml(text) {
  const rawLines = String(text).replace(/^\uFEFF/, '').split(/\r?\n/);
  const lines = [];
  for (let idx = 0; idx < rawLines.length; idx += 1) {
    const lineNo = idx + 1;
    const raw = rawLines[idx];
    const leading = raw.match(/^[ \t]*/)[0];
    if (leading.includes('\t')) {
      throw new Error(`第 ${lineNo} 行禁止使用 Tab 缩进`);
    }
    lines.push({ lineNo, raw, indent: leading.length, cleaned: stripYamlComment(raw).trimEnd() });
  }

  let pos = 0;

  function skipEmpty() {
    while (pos < lines.length) {
      const t = lines[pos].cleaned.trim();
      if (t === '' || (lines[pos].indent === 0 && (t === '---' || t === '...'))) {
        pos += 1;
        continue;
      }
      break;
    }
  }

  function parseBlockScalar(style, parentIndent) {
    const folded = style.startsWith('>');
    const chompStrip = style.endsWith('-');
    const collected = [];
    let blockIndent = null;
    while (pos < lines.length) {
      const entry = lines[pos];
      if (entry.raw.trim() === '') {
        collected.push('');
        pos += 1;
        continue;
      }
      if (entry.indent <= parentIndent) break;
      if (blockIndent === null) blockIndent = entry.indent;
      if (entry.indent < blockIndent) break;
      collected.push(entry.raw.slice(blockIndent));
      pos += 1;
    }
    while (collected.length > 0 && collected[collected.length - 1] === '' && chompStrip) {
      collected.pop();
    }
    if (folded) {
      return collected.join(' ').replace(/\s+/g, ' ').trim();
    }
    return collected.join('\n').trimEnd();
  }

  function parseNode(expectedIndent) {
    skipEmpty();
    if (pos >= lines.length) return null;
    const cur = lines[pos];
    if (cur.indent < expectedIndent) return null;
    const trimmed = cur.cleaned.trim();
    if (trimmed === '-' || trimmed.startsWith('- ')) {
      return parseSequence(cur.indent);
    }
    return parseMapping(cur.indent);
  }

  function parseSequence(seqIndent) {
    const arr = [];
    while (pos < lines.length) {
      skipEmpty();
      if (pos >= lines.length) break;
      const cur = lines[pos];
      if (cur.indent < seqIndent) break;
      if (cur.indent > seqIndent) {
        throw new Error(`第 ${cur.lineNo} 行列表缩进不一致（期望 ${seqIndent}，实际 ${cur.indent}）`);
      }
      const trimmed = cur.cleaned.trim();
      if (trimmed !== '-' && !trimmed.startsWith('- ')) break;
      const afterDash = trimmed === '-' ? '' : trimmed.slice(2).trim();
      pos += 1;

      if (afterDash === '') {
        arr.push(parseNode(seqIndent + 1));
        continue;
      }
      if (/^[|>][+-]?$/.test(afterDash)) {
        arr.push(parseBlockScalar(afterDash, seqIndent));
        continue;
      }
      const kv = splitKeyValue(afterDash);
      if (kv) {
        const obj = {};
        const key = unquoteKey(kv.key, cur.lineNo);
        const itemIndent = seqIndent + 2;
        if (kv.rest === '') {
          skipEmpty();
          if (pos < lines.length && lines[pos].indent >= itemIndent) {
            const nextTrim = lines[pos].cleaned.trim();
            if (lines[pos].indent > itemIndent || nextTrim === '-' || nextTrim.startsWith('- ')) {
              obj[key] = parseNode(lines[pos].indent);
            } else {
              obj[key] = null;
            }
          } else {
            obj[key] = null;
          }
        } else if (/^[|>][+-]?$/.test(kv.rest)) {
          obj[key] = parseBlockScalar(kv.rest, itemIndent);
        } else {
          obj[key] = parseYamlScalar(kv.rest, cur.lineNo);
        }
        parseMappingInto(obj, itemIndent);
        arr.push(obj);
        continue;
      }
      arr.push(parseYamlScalar(afterDash, cur.lineNo));
    }
    return arr;
  }

  function parseMapping(mapIndent) {
    const obj = {};
    parseMappingInto(obj, mapIndent);
    return obj;
  }

  function parseMappingInto(obj, mapIndent) {
    while (pos < lines.length) {
      skipEmpty();
      if (pos >= lines.length) break;
      const cur = lines[pos];
      if (cur.indent < mapIndent) break;
      if (cur.indent > mapIndent) {
        throw new Error(`第 ${cur.lineNo} 行映射缩进不一致（期望 ${mapIndent}，实际 ${cur.indent}）`);
      }
      const trimmed = cur.cleaned.trim();
      if (trimmed === '-' || trimmed.startsWith('- ')) break;
      const kv = splitKeyValue(trimmed);
      if (!kv) {
        throw new Error(`第 ${cur.lineNo} 行不是合法的 key: value：${trimmed}`);
      }
      const key = unquoteKey(kv.key, cur.lineNo);
      if (Object.prototype.hasOwnProperty.call(obj, key)) {
        throw new Error(`第 ${cur.lineNo} 行重复键：${key}`);
      }
      pos += 1;
      if (kv.rest === '') {
        skipEmpty();
        if (pos < lines.length && lines[pos].indent > mapIndent) {
          obj[key] = parseNode(lines[pos].indent);
        } else if (pos < lines.length && lines[pos].indent === mapIndent) {
          const nextTrim = lines[pos].cleaned.trim();
          if (nextTrim === '-' || nextTrim.startsWith('- ')) {
            obj[key] = parseSequence(mapIndent);
          } else {
            obj[key] = null;
          }
        } else {
          obj[key] = null;
        }
      } else if (/^[|>][+-]?$/.test(kv.rest)) {
        obj[key] = parseBlockScalar(kv.rest, mapIndent);
      } else {
        obj[key] = parseYamlScalar(kv.rest, cur.lineNo);
      }
    }
  }

  skipEmpty();
  if (pos >= lines.length) {
    throw new Error('YAML 文件为空');
  }
  const root = parseNode(lines[pos].indent);
  skipEmpty();
  if (pos < lines.length) {
    throw new Error(`第 ${lines[pos].lineNo} 行存在未解析的多余内容：${lines[pos].cleaned.trim()}`);
  }
  return root;
}

// ── 路径与符号引用校验 ─────────────────────────────────────────────────

function isPlainObject(v) {
  return v !== null && typeof v === 'object' && !Array.isArray(v);
}

function isNonEmptyString(v) {
  return typeof v === 'string' && v.trim() !== '';
}

function normalizeRefList(value) {
  if (value === null || value === undefined || value === '') return [];
  if (typeof value === 'string') return [value.trim()];
  if (Array.isArray(value)) return value;
  return null;
}

function escapeRegExp(str) {
  return str.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function parseRepoRef(rawRef) {
  const hashIdx = rawRef.indexOf('#');
  let base = hashIdx >= 0 ? rawRef.slice(0, hashIdx) : rawRef;
  const anchor = hashIdx >= 0 ? rawRef.slice(hashIdx + 1).trim() : '';
  const colonIdx = base.indexOf(':');
  if (colonIdx >= 0) {
    base = base.slice(0, colonIdx);
  }
  return { fileRel: base.trim(), anchor };
}

function validateRepoRef(rawRef, repoRoot, label, problems, opts = {}) {
  if (!isNonEmptyString(rawRef)) {
    problems.push(`${label} 包含空引用`);
    return null;
  }
  const trimmed = rawRef.trim();
  if (trimmed.includes('\\')) {
    problems.push(`${label} 必须使用 POSIX 斜杠 '/'：${trimmed}`);
    return null;
  }
  const { fileRel, anchor } = parseRepoRef(trimmed);
  if (!fileRel || fileRel.startsWith('/') || /^[A-Za-z]:/.test(fileRel)) {
    problems.push(`${label} 必须是仓库内相对路径：${trimmed}`);
    return null;
  }
  const parts = fileRel.split('/');
  if (parts.some(p => p === '..' || p === '')) {
    problems.push(`${label} 禁止路径越界或空段：${trimmed}`);
    return null;
  }
  const abs = resolve(repoRoot, fileRel);
  const rootPrefix = resolve(repoRoot);
  if (abs !== rootPrefix && !abs.startsWith(`${rootPrefix}${process.platform === 'win32' ? '\\' : '/'}`)) {
    problems.push(`${label} 解析后逃逸仓库根目录：${trimmed}`);
    return null;
  }
  if (!existsSync(abs) || !statSync(abs).isFile()) {
    problems.push(`${label} 悬空引用（文件不存在）：${fileRel}`);
    return null;
  }
  if (opts.checkTlaAnchor && fileRel.endsWith('.tla') && anchor) {
    const src = readFileSync(abs, 'utf8');
    const symRe = new RegExp(`^\\s*${escapeRegExp(anchor)}\\s*(?:\\([^)]*\\))?\\s*==`, 'm');
    if (!symRe.test(src)) {
      problems.push(`${label} 悬空 TLA+ 符号引用：${fileRel} 中未定义 ${anchor}`);
      return null;
    }
  }
  if (opts.checkSymbolAnchor && anchor) {
    const src = readFileSync(abs, 'utf8');
    const lineMatch = anchor.match(/^L(\d+)(?:-L?(\d+))?$/);
    if (lineMatch) {
      const start = Number(lineMatch[1]);
      const end = lineMatch[2] ? Number(lineMatch[2]) : start;
      const totalLines = src.split(/\r?\n/).length;
      if (start < 1 || end < start || end > totalLines) {
        problems.push(`${label} 悬空行号引用：${fileRel}#${anchor}（共 ${totalLines} 行）`);
        return null;
      }
    } else if (fileRel.endsWith('.tla')) {
      const symRe = new RegExp(`^\\s*${escapeRegExp(anchor)}\\s*(?:\\([^)]*\\))?\\s*==`, 'm');
      if (!symRe.test(src)) {
        problems.push(`${label} 悬空符号引用：${fileRel} 中未定义 ${anchor}`);
        return null;
      }
    } else if (fileRel.endsWith('.go')) {
      const escaped = escapeRegExp(anchor);
      const goRe = new RegExp(`^\\s*(?:func\\s+(?:\\([^)]*\\)\\s*)?|type\\s+|var\\s+|const\\s+)${escaped}(?![\\p{L}\\p{N}_])`, 'mu');
      if (!goRe.test(src)) {
        problems.push(`${label} 悬空符号引用：${fileRel} 中未定义 ${anchor}`);
        return null;
      }
    } else if (/\.(?:[cm]?[jt]s|tsx|jsx)$/.test(fileRel)) {
      const escaped = escapeRegExp(anchor);
      const declRe = new RegExp(`(?:^|\\s)(?:export\\s+)?(?:default\\s+)?(?:async\\s+)?(?:function|const|let|var|class|interface|type)\\s+${escaped}\\b`, 'm');
      const testRe = new RegExp(`\\b(?:describe|it|test)(?:\\.(?:each|only|skip|concurrent|todo))?\\s*\\(\\s*(['"\`])${escaped}\\1`);
      if (!declRe.test(src) && !testRe.test(src)) {
        problems.push(`${label} 悬空符号引用：${fileRel} 中未定义 ${anchor}`);
        return null;
      }
    } else if (fileRel.endsWith('.sh')) {
      const shRe = new RegExp(`^\\s*(?:function\\s+)?${escapeRegExp(anchor)}\\s*\\(\\)`, 'm');
      if (!shRe.test(src)) {
        problems.push(`${label} 悬空符号引用：${fileRel} 中未定义 ${anchor}`);
        return null;
      }
    } else if (!src.includes(anchor)) {
      problems.push(`${label} 悬空符号引用：${fileRel} 中未找到 ${anchor}`);
      return null;
    }
  }
  return { fileRel, anchor, abs };
}

// ── invariants.yaml 校验 ───────────────────────────────────────────────

export function checkInvariantsLedger({ file, repoRoot }) {
  const problems = [];
  if (!existsSync(file)) {
    return { ok: false, count: 0, byStatus: {}, problems: [`不变量台账不存在：${file}`] };
  }
  let doc;
  try {
    doc = parseSimpleYaml(readFileSync(file, 'utf8'));
  } catch (err) {
    return { ok: false, count: 0, byStatus: {}, problems: [`invariants.yaml 解析失败：${err.message}`] };
  }
  if (!isPlainObject(doc)) {
    return { ok: false, count: 0, byStatus: {}, problems: ['invariants.yaml 顶层必须是 YAML 映射'] };
  }
  if (!Array.isArray(doc.invariants) || doc.invariants.length === 0) {
    return {
      ok: false,
      count: 0,
      byStatus: {},
      problems: ['invariants 必须是非空列表（禁止空台账假绿）'],
    };
  }

  const seenIds = new Set();
  const byStatus = { 已证明: 0, 已证伪: 0, 不可判定: 0 };

  for (let i = 0; i < doc.invariants.length; i += 1) {
    const item = doc.invariants[i];
    const tag = `invariants[${i}]`;
    if (!isPlainObject(item)) {
      problems.push(`${tag} 必须是映射对象`);
      continue;
    }

    const id = isNonEmptyString(item.id) ? item.id.trim() : null;
    const label = id || tag;

    for (const key of Object.keys(item)) {
      if (!ALLOWED_INVARIANT_KEY_SET.has(key)) {
        problems.push(`${label}: 存在未知字段 ${key}（允许字段：${REQUIRED_INVARIANT_KEYS.join(', ')}）`);
      }
    }
    for (const key of REQUIRED_INVARIANT_KEYS) {
      if (!Object.prototype.hasOwnProperty.call(item, key)) {
        problems.push(`${label}: 缺少必填字段 ${key}`);
      }
    }

    if (!id) {
      problems.push(`${tag}: id 必须是非空字符串`);
    } else {
      if (!INVARIANT_ID_RE.test(id)) {
        problems.push(`${label}: id 格式非法（期望 INV-MODULE-001 风格的大写字母/数字/连字符）`);
      }
      if (seenIds.has(id)) {
        problems.push(`${label}: id 重复`);
      }
      seenIds.add(id);
    }

    if (!isNonEmptyString(item.module)) {
      problems.push(`${label}: module 必须是非空字符串`);
    }
    if (!isNonEmptyString(item.statement)) {
      problems.push(`${label}: statement 必须是非空字符串`);
    }

    if (!ALLOWED_TIERS.has(item.tier)) {
      problems.push(`${label}: tier 取值非法（收到 ${JSON.stringify(item.tier)}，允许：${[...ALLOWED_TIERS].join(' / ')}）`);
    }
    if (!ALLOWED_STATUSES.has(item.status)) {
      problems.push(`${label}: status 取值非法（收到 ${JSON.stringify(item.status)}，允许三态：${[...ALLOWED_STATUSES].join(' / ')}）`);
    } else {
      byStatus[item.status] += 1;
    }

    if (!Array.isArray(item.assumptions) || item.assumptions.length === 0 || !item.assumptions.every(isNonEmptyString)) {
      problems.push(`${label}: assumptions 必须是非空字符串列表（显式声明前置假设）`);
    }

    const boundsOk = isNonEmptyString(item.bounds)
      || (isPlainObject(item.bounds) && Object.keys(item.bounds).length > 0
        && Object.values(item.bounds).every(v => v !== null && v !== undefined && String(v).trim() !== ''));
    if (!boundsOk) {
      problems.push(`${label}: bounds 必须是非空字符串或非空键值映射（声明模型边界）`);
    }

    const evidenceRefs = normalizeRefList(item.evidence_ref);
    if (!evidenceRefs || evidenceRefs.length === 0) {
      problems.push(`${label}: evidence_ref 必须是非空路径字符串或路径列表`);
    } else {
      let hasTlaRef = false;
      for (const ref of evidenceRefs) {
        const checked = validateRepoRef(ref, repoRoot, `${label}.evidence_ref`, problems, { checkTlaAnchor: true });
        if (checked && checked.fileRel.startsWith('docs/verification/tla/') && checked.fileRel.endsWith('.tla')) {
          hasTlaRef = true;
        }
      }
      if (item.tier === 'tla' && item.status === '已证明' && !hasTlaRef) {
        problems.push(`${label}: tier=tla 且 status=已证明 时，evidence_ref 必须至少包含一个 docs/verification/tla/*.tla 引用`);
      }
    }

    const cexRefs = normalizeRefList(item.counterexample_ref);
    if (cexRefs === null) {
      problems.push(`${label}: counterexample_ref 必须是 null、字符串或字符串列表`);
    } else if (item.status === '已证伪') {
      if (cexRefs.length === 0) {
        problems.push(`${label}: status=已证伪 时必须填写 counterexample_ref（最小可复现反例引用）`);
      } else {
        for (const ref of cexRefs) {
          validateRepoRef(ref, repoRoot, `${label}.counterexample_ref`, problems, { checkTlaAnchor: true });
        }
      }
    } else if (item.status === '已证明' && cexRefs.length > 0) {
      problems.push(`${label}: status=已证明 时 counterexample_ref 必须为 null（避免状态与反例矛盾）`);
    } else if (cexRefs.length > 0) {
      for (const ref of cexRefs) {
        validateRepoRef(ref, repoRoot, `${label}.counterexample_ref`, problems, { checkTlaAnchor: true });
      }
    }

    if (item.status === '已证伪' || item.status === '不可判定') {
      if (!isNonEmptyString(item.resolution)) {
        problems.push(`${label}: status=${item.status} 时 resolution 必须为非空说明`);
      }
    } else if (item.resolution !== null && item.resolution !== undefined && typeof item.resolution !== 'string') {
      problems.push(`${label}: resolution 必须是字符串或 null`);
    }
  }

  return { ok: problems.length === 0, count: doc.invariants.length, byStatus, problems };
}

// ── bug-ledger.yaml 可选校验（阶段② T7 落盘后自动生效） ───────────────

export function checkBugLedger({ file, repoRoot, required = false, strict = false }) {
  const emptyStats = {
    byStatus: { bound: 0, pending: 0 },
    byBatch: { T8: 0, T9: 0, T10: 0, T11: 0 },
    byClass: { property: 0, fuzz: 0, deterministic_regression: 0, gate_canary: 0 },
  };
  if (!existsSync(file)) {
    if (required) {
      return { ok: false, skipped: false, count: 0, ...emptyStats, problems: [`历史缺陷台账不存在：${file}`] };
    }
    return { ok: true, skipped: true, count: 0, ...emptyStats, problems: [] };
  }
  const problems = [];
  let doc;
  try {
    doc = parseSimpleYaml(readFileSync(file, 'utf8'));
  } catch (err) {
    return { ok: false, skipped: false, count: 0, ...emptyStats, problems: [`bug-ledger.yaml 解析失败：${err.message}`] };
  }
  const list = isPlainObject(doc) ? (doc.bugs ?? doc.entries) : null;
  if (!Array.isArray(list) || list.length === 0) {
    return { ok: false, skipped: false, count: 0, ...emptyStats, problems: ['bug-ledger.yaml 必须包含非空 bugs 列表'] };
  }

  const seenIds = new Set();
  const byStatus = { bound: 0, pending: 0 };
  const byBatch = { T8: 0, T9: 0, T10: 0, T11: 0 };
  const byClass = { property: 0, fuzz: 0, deterministic_regression: 0, gate_canary: 0 };

  for (let i = 0; i < list.length; i += 1) {
    const item = list[i];
    const tag = `bugs[${i}]`;
    if (!isPlainObject(item)) {
      problems.push(`${tag} 必须是映射对象`);
      continue;
    }
    const id = isNonEmptyString(item.id) ? item.id.trim() : null;
    const label = id || tag;
    for (const key of Object.keys(item)) {
      if (!ALLOWED_BUG_KEY_SET.has(key)) {
        problems.push(`${label}: 存在未知字段 ${key}`);
      }
    }
    for (const key of REQUIRED_BUG_KEYS) {
      if (!Object.prototype.hasOwnProperty.call(item, key)) {
        problems.push(`${label}: 缺少必填字段 ${key}`);
      }
    }
    if (!id || !BUG_ID_RE.test(id)) {
      problems.push(`${label}: id 格式非法（期望 BUG-...）`);
    } else if (seenIds.has(id)) {
      problems.push(`${label}: id 重复`);
    } else {
      seenIds.add(id);
    }
    if (!ALLOWED_BUG_BATCHES.has(item.batch)) {
      problems.push(`${label}: batch 取值非法（收到 ${JSON.stringify(item.batch)}，允许：${[...ALLOWED_BUG_BATCHES].join(' / ')}）`);
    } else {
      byBatch[item.batch] += 1;
    }
    if (!Array.isArray(item.sources) || item.sources.length === 0 || !item.sources.every(isNonEmptyString)) {
      problems.push(`${label}: sources 必须是非空字符串列表`);
    }
    if (!isNonEmptyString(item.summary)) problems.push(`${label}: summary 必须是非空字符串`);
    if (!isNonEmptyString(item.module)) problems.push(`${label}: module 必须是非空字符串`);
    if (!ALLOWED_BUG_CLASSIFICATIONS.has(item.classification)) {
      problems.push(`${label}: classification 取值非法（允许：${[...ALLOWED_BUG_CLASSIFICATIONS].join(' / ')}）`);
    } else {
      byClass[item.classification] += 1;
      if (NON_PROPERTY_CLASSIFICATIONS.has(item.classification)) {
        if (!isNonEmptyString(item.non_property_reason)) {
          problems.push(`${label}: 非属性类缺陷（${item.classification}）必须填写 non_property_reason`);
        }
      } else if (item.non_property_reason !== null) {
        problems.push(`${label}: 属性/模糊类缺陷（${item.classification}）的 non_property_reason 必须为 null`);
      }
    }
    if (!ALLOWED_BUG_STATUSES.has(item.status)) {
      problems.push(`${label}: status 取值非法（收到 ${JSON.stringify(item.status)}，允许：${[...ALLOWED_BUG_STATUSES].join(' / ')}）`);
    } else {
      byStatus[item.status] += 1;
      if (strict && item.status === 'pending') {
        problems.push(`${label}: --strict-bugs 模式下不允许 status=pending（待办批次 ${item.batch}）`);
      }
    }
    const testRefs = normalizeRefList(item.test_ref);
    if (testRefs === null) {
      problems.push(`${label}: test_ref 必须是 null、路径字符串或路径列表`);
    } else if (item.status === 'bound') {
      if (testRefs.length === 0) {
        problems.push(`${label}: status=bound 时 test_ref 必须是非空路径或路径列表`);
      } else {
        for (const ref of testRefs) {
          validateRepoRef(ref, repoRoot, `${label}.test_ref`, problems, { checkSymbolAnchor: true });
        }
      }
    } else if (item.status === 'pending' && testRefs.length > 0) {
      problems.push(`${label}: status=pending 时 test_ref 必须为 null（已绑定请改为 bound）`);
    }
  }
  return { ok: problems.length === 0, skipped: false, count: list.length, byStatus, byBatch, byClass, problems };
}

// ── TLA+ / TLC 产物与模型检验 ──────────────────────────────────────────

export function verifyInstalledTlaJar({ versionsFile = DEFAULT_VERSIONS_FILE, cacheDir = resolveToolsCacheDir() } = {}) {
  let tla;
  try {
    tla = readTlaVersion(versionsFile);
  } catch (err) {
    return { ok: false, reason: 'TLA_VERSION_INVALID', message: err.message };
  }
  const jar = tlaJarPath(tla.version, cacheDir);
  if (!existsSync(jar)) {
    return {
      ok: false,
      reason: 'TLA_JAR_MISSING',
      message: `未找到 ${jar}（请先运行 node scripts/gates/install.mjs tla）`,
    };
  }
  const actual = sha256File(jar);
  if (actual !== tla.sha256) {
    return {
      ok: false,
      reason: 'TLA_SHA256_MISMATCH',
      message: `${jar} SHA256 不一致（期望 ${tla.sha256}，实际 ${actual}；请重新运行 node scripts/gates/install.mjs tla）`,
    };
  }
  return { ok: true, jar, version: tla.version, sha256: tla.sha256 };
}

export function parseTlcStats(output) {
  const m = output.match(
    /(\d+)\s+states generated,\s+(\d+)\s+distinct states found,\s+(\d+)\s+states left on queue/i,
  );
  const depthM = output.match(/The depth of the complete state graph search is (\d+)/i);
  return {
    generated: m ? Number(m[1]) : null,
    distinct: m ? Number(m[2]) : null,
    leftOnQueue: m ? Number(m[3]) : null,
    depth: depthM ? Number(depthM[1]) : null,
  };
}

export function runSingleTlc({ jarPath, tlaDir, cfgFile, tlaFile, timeoutMs = 120000 }) {
  const metaDir = mkdtempSync(join(tmpdir(), 'blogx-tlc-'));
  const start = Date.now();
  try {
    const r = spawnSync(
      'java',
      [
        '-XX:+UseParallelGC',
        '-cp',
        jarPath,
        'tlc2.TLC',
        '-workers',
        '1',
        '-seed',
        '1',
        '-fp',
        '0',
        '-cleanup',
        '-metadir',
        metaDir,
        '-config',
        resolve(cfgFile),
        basename(tlaFile),
      ],
      { cwd: tlaDir, encoding: 'utf8', timeout: timeoutMs },
    );
    const elapsedMs = Date.now() - start;
    const output = `${r.stdout || ''}${r.stderr || ''}`;
    if (r.error) {
      return {
        ok: false,
        spec: basename(cfgFile, '.cfg'),
        elapsedMs,
        stats: parseTlcStats(output),
        error: `无法执行 java：${r.error.message}`,
        output,
      };
    }
    const completedOk = output.includes('Model checking completed. No error has been found.');
    const hasViolation = /Error:\s+(?:Invariant|Temporal properties|Deadlock|Parsing|TLC threw)/i.test(output)
      || /is violated\./i.test(output);
    const stats = parseTlcStats(output);
    const ok = r.status === 0 && completedOk && !hasViolation && stats.leftOnQueue === 0;
    const summaryLine = output
      .split(/\r?\n/)
      .find(l => l.startsWith('Error:') || l.includes('is violated'))
      || `退出码 ${r.status === null ? '信号终止' : r.status}`;
    return {
      ok,
      spec: basename(cfgFile, '.cfg'),
      elapsedMs,
      stats,
      error: ok ? null : summaryLine.trim(),
      output,
    };
  } finally {
    rmSync(metaDir, { recursive: true, force: true });
  }
}

export function normalizeTlaCfgContent(text) {
  return text
    .replace(/\(\*[\s\S]*?\*\)/g, '')
    .split(/\r?\n/)
    .map(line => line.replace(/\\\*.*$/, '').trim().replace(/\s+/g, ' '))
    .filter(Boolean)
    .join('\n');
}

export function validateNightlyTlaConfigs({ tlaDir, cfgDir }) {
  const problems = [];
  if (!existsSync(tlaDir)) {
    return { ok: false, reason: 'TLA_DIR_MISSING', cfgs: [], problems: [`TLA+ 目录不存在：${tlaDir}`] };
  }
  if (!existsSync(cfgDir)) {
    return { ok: false, reason: 'TLA_NIGHTLY_DIR_MISSING', cfgs: [], problems: [`Nightly TLA+ 配置目录不存在：${cfgDir}`] };
  }
  const prCfgs = readdirSync(tlaDir)
    .filter(name => name.endsWith('.cfg'))
    .sort();
  if (prCfgs.length === 0) {
    return { ok: false, reason: 'NO_TLA_CONFIGS', cfgs: [], problems: [`${tlaDir} 下没有任何 PR .cfg 文件（禁止零规约假绿）`] };
  }
  const nightlyCfgs = readdirSync(cfgDir)
    .filter(name => name.endsWith('.cfg'))
    .sort();
  if (nightlyCfgs.length === 0) {
    return { ok: false, reason: 'NO_NIGHTLY_TLA_CONFIGS', cfgs: [], problems: [`${cfgDir} 下没有任何 nightly .cfg 文件（禁止零规约假绿）`] };
  }

  const nightlySet = new Set(nightlyCfgs);
  for (const prCfg of prCfgs) {
    if (!nightlySet.has(prCfg)) {
      problems.push(`缺少与 PR 配置 ${prCfg} 对应的 nightly 扩界配置：${join(cfgDir, prCfg)}`);
    }
  }

  for (const cfgName of nightlyCfgs) {
    const base = cfgName.slice(0, -4);
    const tlaName = `${base}.tla`;
    const tlaFile = join(tlaDir, tlaName);
    if (!existsSync(tlaFile)) {
      problems.push(`缺少与 nightly 配置 ${cfgName} 配对的规约文件 ${tlaName}`);
      continue;
    }
    const prCfgFile = join(tlaDir, cfgName);
    if (existsSync(prCfgFile)) {
      const prNorm = normalizeTlaCfgContent(readFileSync(prCfgFile, 'utf8'));
      const nightlyNorm = normalizeTlaCfgContent(readFileSync(join(cfgDir, cfgName), 'utf8'));
      if (prNorm === nightlyNorm) {
        problems.push(`nightly 配置 ${cfgName} 与 PR 配置完全等价，未扩大状态边界（禁止假扩界）`);
      }
    }
  }

  return {
    ok: problems.length === 0,
    reason: problems.length === 0 ? null : 'NIGHTLY_TLA_CONFIG_INVALID',
    cfgs: nightlyCfgs,
    problems,
  };
}

export function runTlaChecks({
  tlaDir,
  cfgDir = null,
  versionsFile = DEFAULT_VERSIONS_FILE,
  cacheDir = resolveToolsCacheDir(),
  jarPathOverride = null,
  timeoutMs = null,
} = {}) {
  let jarPath = jarPathOverride;
  let version = 'override';
  if (!jarPath) {
    const installed = verifyInstalledTlaJar({ versionsFile, cacheDir });
    if (!installed.ok) {
      return { ok: false, reason: installed.reason, results: [], totalMs: 0, problems: [installed.message] };
    }
    jarPath = installed.jar;
    version = installed.version;
  }

  const javaCheck = spawnSync('java', ['-version'], { encoding: 'utf8', timeout: 15000 });
  if (javaCheck.error || javaCheck.status !== 0) {
    return {
      ok: false,
      reason: 'JAVA_UNAVAILABLE',
      results: [],
      totalMs: 0,
      problems: [`java 运行时不可用：${javaCheck.error ? javaCheck.error.message : javaCheck.stderr}`],
    };
  }

  if (!existsSync(tlaDir)) {
    return { ok: false, reason: 'TLA_DIR_MISSING', results: [], totalMs: 0, problems: [`TLA+ 目录不存在：${tlaDir}`] };
  }

  const effectiveCfgDir = cfgDir || tlaDir;
  let cfgs;
  const problems = [];
  if (cfgDir) {
    const cfgCheck = validateNightlyTlaConfigs({ tlaDir, cfgDir });
    if (!cfgCheck.ok) {
      return { ok: false, reason: cfgCheck.reason, results: [], totalMs: 0, problems: cfgCheck.problems };
    }
    cfgs = cfgCheck.cfgs;
  } else {
    cfgs = readdirSync(tlaDir)
      .filter(name => name.endsWith('.cfg'))
      .sort();
    if (cfgs.length === 0) {
      return {
        ok: false,
        reason: 'NO_TLA_CONFIGS',
        results: [],
        totalMs: 0,
        problems: [`${tlaDir} 下没有任何 .cfg 文件（禁止零规约假绿）`],
      };
    }
  }

  const perSpecTimeoutMs = timeoutMs ?? (cfgDir ? 300000 : 120000);
  const results = [];
  const totalStart = Date.now();
  for (const cfgName of cfgs) {
    const base = cfgName.slice(0, -4);
    const tlaName = `${base}.tla`;
    const cfgFile = join(effectiveCfgDir, cfgName);
    const tlaFile = join(tlaDir, tlaName);
    if (!existsSync(tlaFile)) {
      problems.push(`缺少与 ${cfgName} 配对的规约文件 ${tlaName}`);
      continue;
    }
    const res = runSingleTlc({ jarPath, tlaDir, cfgFile, tlaFile, timeoutMs: perSpecTimeoutMs });
    results.push(res);
    if (!res.ok) {
      problems.push(`TLC 检验失败（${cfgName}）：${res.error}`);
    }
  }
  return { ok: problems.length === 0, version, results, totalMs: Date.now() - totalStart, problems };
}

// ── 自检：人造违规必须真的变红（杜绝假绿） ─────────────────────────────

const SAMPLE_TLA = `---- MODULE demo_spec ----
EXTENDS Naturals
VARIABLE x
Init == x = 0
Next == x' = x
SafeInv == x = 0
====
`;

const SAMPLE_INVARIANT_YAML = `version: 1
invariants:
  - id: INV-DEMO-001
    module: platform/demo
    statement: "示例已证明不变量"
    tier: tla
    status: 已证明
    assumptions:
      - "有限状态边界内执行"
    bounds:
      MaxVal: 1
    evidence_ref:
      - docs/verification/tla/demo_spec.tla#SafeInv
      - docs/verification/demo_note.md
    counterexample_ref: null
    resolution: "TLC 0 违例通过"
  - id: INV-DEMO-002
    module: chat
    statement: "示例已证伪不变量"
    tier: tla
    status: 已证伪
    assumptions:
      - "同毫秒并发到达"
    bounds: "MaxTime=2"
    evidence_ref: docs/verification/tla/demo_spec.tla
    counterexample_ref: docs/verification/counterexamples/demo_cex.md
    resolution: "已登记最小反例并修订规约前提假设"
  - id: INV-DEMO-003
    module: filter
    statement: "示例不可判定不变量"
    tier: deductive+property
    status: 不可判定
    assumptions:
      - "无界 Unicode 输入"
    bounds: "PR rapid 100 次固定 seed"
    evidence_ref: docs/verification/demo_note.md
    counterexample_ref: null
    resolution: "采用结构归纳与双档属性测试交叉守卫"
  - id: INV-DEMO-004
    module: kernel
    statement: "示例静态不变量"
    tier: static
    status: 已证明
    assumptions:
      - "archcheck 全量扫描含 _test.go"
    bounds: "全仓 Go AST"
    evidence_ref: docs/verification/demo_note.md
    counterexample_ref: null
    resolution: null
`;

const SAMPLE_BUG_LEDGER_YAML = `version: 1
bugs:
  - id: BUG-DEMO-001
    batch: T8
    module: chat
    summary: "示例属性化缺陷"
    sources:
      - commit:abc1234
    classification: property
    non_property_reason: null
    test_ref: backend/demo_test.go#TestDemoProp
    status: bound
  - id: BUG-DEMO-002
    batch: T10
    module: frontend
    summary: "示例不可属性化缺陷"
    sources:
      - issue:#999
    classification: deterministic_regression
    non_property_reason: "CSS 溢出无有意义随机输入域"
    test_ref:
      - "frontend/demo.test.ts#demo prop"
      - docs/verification/demo_note.md
    status: bound
  - id: BUG-DEMO-003
    batch: T11
    module: infra_ops
    summary: "示例待办批次缺陷"
    sources:
      - doc:docs/verification/demo_note.md
    classification: gate_canary
    non_property_reason: "容器启动脚本差异无随机输入域"
    test_ref: null
    status: pending
`;

const SAMPLE_BUG_LEDGER_ALL_BOUND_YAML = `version: 1
bugs:
  - id: BUG-DEMO-001
    batch: T8
    module: chat
    summary: "示例属性化缺陷"
    sources:
      - commit:abc1234
    classification: property
    non_property_reason: null
    test_ref:
      - backend/demo_test.go#TestDemoProp
      - backend/demo_test.go#TestR8_禁止中文错误
    status: bound
  - id: BUG-DEMO-002
    batch: T10
    module: frontend
    summary: "示例不可属性化缺陷"
    sources:
      - issue:#999
    classification: deterministic_regression
    non_property_reason: "CSS 溢出无有意义随机输入域"
    test_ref:
      - "frontend/demo.test.ts#demo prop"
    status: bound
`;

function makeTempFixtureRoot() {
  const root = mkdtempSync(join(tmpdir(), 'blogx-verify-gate-'));
  mkdirSync(join(root, 'docs', 'verification', 'tla'), { recursive: true });
  mkdirSync(join(root, 'docs', 'verification', 'counterexamples'), { recursive: true });
  mkdirSync(join(root, 'backend'), { recursive: true });
  mkdirSync(join(root, 'frontend'), { recursive: true });
  writeFileSync(join(root, 'docs', 'verification', 'tla', 'demo_spec.tla'), SAMPLE_TLA, 'utf8');
  writeFileSync(join(root, 'docs', 'verification', 'demo_note.md'), '# note\n', 'utf8');
  writeFileSync(join(root, 'docs', 'verification', 'counterexamples', 'demo_cex.md'), '# cex\n', 'utf8');
  writeFileSync(
    join(root, 'backend', 'demo_test.go'),
    'package demo\n\nfunc TestDemoProp() {}\nfunc TestR8_禁止中文错误() {}\n',
    'utf8',
  );
  writeFileSync(join(root, 'frontend', 'demo.test.ts'), 'it("demo prop", () => {});\n', 'utf8');
  return root;
}

const INVARIANT_FAIL_CASES = [
  {
    name: '空台账（禁止假绿）',
    yaml: 'version: 1\ninvariants: []\n',
    expect: '非空列表',
  },
  {
    name: '缺少必填字段 bounds',
    yaml: SAMPLE_INVARIANT_YAML.replace('    bounds: "MaxTime=2"\n', ''),
    expect: '缺少必填字段 bounds',
  },
  {
    name: '未知 status 枚举',
    yaml: SAMPLE_INVARIANT_YAML.replace('status: 已证明', 'status: 待定'),
    expect: 'status 取值非法',
  },
  {
    name: '未知 tier 枚举',
    yaml: SAMPLE_INVARIANT_YAML.replace('tier: static', 'tier: unit_only'),
    expect: 'tier 取值非法',
  },
  {
    name: '已证伪项缺少 counterexample_ref',
    yaml: SAMPLE_INVARIANT_YAML.replace(
      'counterexample_ref: docs/verification/counterexamples/demo_cex.md',
      'counterexample_ref: null',
    ),
    expect: 'counterexample_ref',
  },
  {
    name: '已证伪项 counterexample_ref 路径悬空',
    yaml: SAMPLE_INVARIANT_YAML.replace(
      'counterexample_ref: docs/verification/counterexamples/demo_cex.md',
      'counterexample_ref: docs/verification/counterexamples/missing.md',
    ),
    expect: '悬空引用',
  },
  {
    name: '已证伪项缺少 resolution',
    yaml: SAMPLE_INVARIANT_YAML.replace(
      'resolution: "已登记最小反例并修订规约前提假设"',
      'resolution: ""',
    ),
    expect: 'resolution',
  },
  {
    name: '已证明项残留非空 counterexample_ref',
    yaml: SAMPLE_INVARIANT_YAML.replace(
      '    counterexample_ref: null\n    resolution: "TLC 0 违例通过"',
      '    counterexample_ref: docs/verification/counterexamples/demo_cex.md\n    resolution: "TLC 0 违例通过"',
    ),
    expect: '必须为 null',
  },
  {
    name: 'evidence_ref 悬空文件路径',
    yaml: SAMPLE_INVARIANT_YAML.replace(
      '      - docs/verification/demo_note.md',
      '      - docs/verification/does_not_exist.md',
    ),
    expect: '悬空引用',
  },
  {
    name: 'evidence_ref 路径越界（..）',
    yaml: SAMPLE_INVARIANT_YAML.replace(
      '      - docs/verification/demo_note.md',
      '      - ../outside.md',
    ),
    expect: '越界',
  },
  {
    name: 'TLA+ 符号锚点悬空',
    yaml: SAMPLE_INVARIANT_YAML.replace('demo_spec.tla#SafeInv', 'demo_spec.tla#NoSuchInv'),
    expect: '悬空 TLA+ 符号引用',
  },
  {
    name: 'tier=tla 且已证明但未引用 .tla 文件',
    yaml: SAMPLE_INVARIANT_YAML.replace(
      '      - docs/verification/tla/demo_spec.tla#SafeInv\n',
      '',
    ),
    expect: 'docs/verification/tla/*.tla',
  },
  {
    name: '重复的不变量 id',
    yaml: SAMPLE_INVARIANT_YAML.replace('id: INV-DEMO-004', 'id: INV-DEMO-001'),
    expect: 'id 重复',
  },
  {
    name: '未知字段拼写错误',
    yaml: SAMPLE_INVARIANT_YAML.replace('    resolution: null', '    resolution: null\n    extra_typo: 1'),
    expect: '未知字段 extra_typo',
  },
  {
    name: 'Tab 缩进非法 YAML',
    yaml: 'version: 1\ninvariants:\n\t- id: INV-DEMO-001\n',
    expect: 'Tab',
  },
  {
    name: 'assumptions 为空列表',
    yaml: SAMPLE_INVARIANT_YAML.replace(
      '    assumptions:\n      - "有限状态边界内执行"',
      '    assumptions: []',
    ),
    expect: 'assumptions',
  },
];

const BUG_FAIL_CASES = [
  {
    name: 'bug-ledger 空列表（禁止假绿）',
    yaml: 'version: 1\nbugs: []\n',
    expect: '非空 bugs 列表',
  },
  {
    name: 'bug-ledger 非属性类缺 non_property_reason',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('CSS 溢出无有意义随机输入域', ''),
    expect: 'non_property_reason',
  },
  {
    name: 'bug-ledger 属性类残留非空 non_property_reason',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('non_property_reason: null', 'non_property_reason: "不应填写"'),
    expect: '必须为 null',
  },
  {
    name: 'bug-ledger 未知 classification',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('classification: property', 'classification: manual'),
    expect: 'classification 取值非法',
  },
  {
    name: 'bug-ledger 未知 batch',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('batch: T8', 'batch: T99'),
    expect: 'batch 取值非法',
  },
  {
    name: 'bug-ledger 未知 status',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('status: bound', 'status: covered'),
    expect: 'status 取值非法',
  },
  {
    name: 'bug-ledger 空 sources 列表',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('    sources:\n      - commit:abc1234', '    sources: []'),
    expect: 'sources',
  },
  {
    name: 'bug-ledger 重复 id',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('id: BUG-DEMO-003', 'id: BUG-DEMO-001'),
    expect: 'id 重复',
  },
  {
    name: 'bug-ledger bound 缺 test_ref',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('test_ref: backend/demo_test.go#TestDemoProp', 'test_ref: null'),
    expect: 'status=bound',
  },
  {
    name: 'bug-ledger --strict-bugs 删除 test_ref 字段',
    yaml: SAMPLE_BUG_LEDGER_ALL_BOUND_YAML.replace(
      '    test_ref:\n      - backend/demo_test.go#TestDemoProp\n      - backend/demo_test.go#TestR8_禁止中文错误\n',
      '',
    ),
    strict: true,
    expect: '缺少必填字段 test_ref',
  },
  {
    name: 'bug-ledger --strict-bugs 删除 non_property_reason 字段',
    yaml: SAMPLE_BUG_LEDGER_ALL_BOUND_YAML.replace(
      '    non_property_reason: "CSS 溢出无有意义随机输入域"\n',
      '',
    ),
    strict: true,
    expect: '缺少必填字段 non_property_reason',
  },
  {
    name: 'bug-ledger pending 残留 test_ref',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('    test_ref: null\n    status: pending', '    test_ref: docs/verification/demo_note.md\n    status: pending'),
    expect: 'status=pending',
  },
  {
    name: 'bug-ledger 悬空 test_ref 文件',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('test_ref: backend/demo_test.go#TestDemoProp', 'test_ref: docs/no.go'),
    expect: '悬空引用',
  },
  {
    name: 'bug-ledger 悬空 Go 符号引用',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('backend/demo_test.go#TestDemoProp', 'backend/demo_test.go#TestMissing'),
    expect: '悬空符号引用',
  },
  {
    name: 'bug-ledger Go 中文符号前缀误匹配拒绝',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('backend/demo_test.go#TestDemoProp', 'backend/demo_test.go#TestR8_禁止中文'),
    expect: '悬空符号引用',
  },
  {
    name: 'bug-ledger Go ASCII 符号前缀误匹配拒绝',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('backend/demo_test.go#TestDemoProp', 'backend/demo_test.go#TestDemo'),
    expect: '悬空符号引用',
  },
  {
    name: 'bug-ledger 悬空 TS 符号引用',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('frontend/demo.test.ts#demo prop', 'frontend/demo.test.ts#missing prop'),
    expect: '悬空符号引用',
  },
  {
    name: 'bug-ledger 未知字段拼写错误',
    yaml: SAMPLE_BUG_LEDGER_YAML.replace('    status: pending', '    status: pending\n    typo_field: 1'),
    expect: '未知字段 typo_field',
  },
  {
    name: 'bug-ledger --strict-bugs 拒绝 pending 条目',
    yaml: SAMPLE_BUG_LEDGER_YAML,
    strict: true,
    expect: '--strict-bugs',
  },
];

export function runSelfTest({ withTla = false, versionsFile = DEFAULT_VERSIONS_FILE, cacheDir = resolveToolsCacheDir() } = {}) {
  const lines = [];
  const root = makeTempFixtureRoot();
  try {
    const invFile = join(root, DEFAULT_INVARIANTS_REL);
    const bugFile = join(root, DEFAULT_BUG_LEDGER_REL);

    // 1. 不变量台账负向用例
    for (const tc of INVARIANT_FAIL_CASES) {
      writeFileSync(invFile, tc.yaml, 'utf8');
      const res = checkInvariantsLedger({ file: invFile, repoRoot: root });
      const msg = res.problems.join('\n');
      if (res.ok) {
        lines.push({ ok: false, text: `人造违规「${tc.name}」未被判红（门禁失效）` });
      } else if (!msg.includes(tc.expect)) {
        lines.push({ ok: false, text: `人造违规「${tc.name}」理由不对（期望含「${tc.expect}」）：${msg}` });
      } else {
        lines.push({ ok: true, text: `人造违规「${tc.name}」正确判红（含「${tc.expect}」）` });
      }
    }

    // 2. 不变量台账正向对照（覆盖三态与三层）
    writeFileSync(invFile, SAMPLE_INVARIANT_YAML, 'utf8');
    const passInv = checkInvariantsLedger({ file: invFile, repoRoot: root });
    if (!passInv.ok || passInv.count !== 4) {
      lines.push({ ok: false, text: `合规不变量台账被误杀：${passInv.problems.join('; ')}` });
    } else {
      lines.push({ ok: true, text: '合规不变量台账对照用例通过（覆盖 已证明 / 已证伪 / 不可判定）' });
    }

    // 3. bug-ledger.yaml 负向与正向对照
    for (const tc of BUG_FAIL_CASES) {
      writeFileSync(bugFile, tc.yaml, 'utf8');
      const res = checkBugLedger({ file: bugFile, repoRoot: root, required: true, strict: Boolean(tc.strict) });
      const msg = res.problems.join('\n');
      if (res.ok || !msg.includes(tc.expect)) {
        lines.push({ ok: false, text: `人造违规「${tc.name}」未按预期判红：${msg || '意外通过'}` });
      } else {
        lines.push({ ok: true, text: `人造违规「${tc.name}」正确判红（含「${tc.expect}」）` });
      }
    }
    writeFileSync(bugFile, SAMPLE_BUG_LEDGER_YAML, 'utf8');
    const passBug = checkBugLedger({ file: bugFile, repoRoot: root, required: true, strict: false });
    if (!passBug.ok || passBug.count !== 3 || passBug.byStatus?.bound !== 2 || passBug.byStatus?.pending !== 1) {
      lines.push({ ok: false, text: `合规 bug-ledger 对照用例被误杀：${passBug.problems.join('; ')}` });
    } else {
      lines.push({ ok: true, text: '合规 bug-ledger 对照用例通过（默认模式允许 pending）' });
    }
    writeFileSync(bugFile, SAMPLE_BUG_LEDGER_ALL_BOUND_YAML, 'utf8');
    const passBugStrict = checkBugLedger({ file: bugFile, repoRoot: root, required: true, strict: true });
    if (!passBugStrict.ok || passBugStrict.count !== 2) {
      lines.push({ ok: false, text: `全绑定 bug-ledger 在 --strict-bugs 下被误杀：${passBugStrict.problems.join('; ')}` });
    } else {
      lines.push({ ok: true, text: '合规 bug-ledger 对照用例通过（--strict-bugs 全绑定，含 Go 中文函数名）' });
    }
    const missingBugStrict = checkBugLedger({
      file: join(root, 'docs', 'verification', 'missing-bug-ledger.yaml'),
      repoRoot: root,
      required: true,
      strict: true,
    });
    if (missingBugStrict.ok || !missingBugStrict.problems.join('\n').includes('历史缺陷台账不存在')) {
      lines.push({ ok: false, text: `人造违规「--strict-bugs 缺失台账文件」未判红：${missingBugStrict.problems.join('; ') || '意外通过'}` });
    } else {
      lines.push({ ok: true, text: '人造违规「--strict-bugs 缺失台账文件」正确判红（含「历史缺陷台账不存在」）' });
    }

    // 4. TLA+ jar SHA256 篡改必红（无需联网）
    const fakeCache = join(root, 'fake-cache');
    const fakeEnv = join(root, 'tool-versions.env');
    writeFileSync(
      fakeEnv,
      'SWAG_MODULE=example.com/swag\nSWAG_VERSION=v0.0.1\n' +
      'TLA_VERSION=v0.0.1-test\nTLA_JAR_URL=https://example.invalid/tla.jar\n' +
      `TLA_SHA256=${'f'.repeat(64)}\n`,
      'utf8',
    );
    const missingCheck = verifyInstalledTlaJar({ versionsFile: fakeEnv, cacheDir: fakeCache });
    if (missingCheck.ok || missingCheck.reason !== 'TLA_JAR_MISSING') {
      lines.push({ ok: false, text: `缺失 jar 未报 TLA_JAR_MISSING：${JSON.stringify(missingCheck)}` });
    } else {
      lines.push({ ok: true, text: '人造违规「缺失 tla2tools.jar」正确判红（TLA_JAR_MISSING）' });
    }
    const fakeJar = tlaJarPath('v0.0.1-test', fakeCache);
    mkdirSync(dirname(fakeJar), { recursive: true });
    writeFileSync(fakeJar, 'corrupted-bytes', 'utf8');
    const badSha = verifyInstalledTlaJar({ versionsFile: fakeEnv, cacheDir: fakeCache });
    if (badSha.ok || badSha.reason !== 'TLA_SHA256_MISMATCH') {
      lines.push({ ok: false, text: `篡改 jar 未报 TLA_SHA256_MISMATCH：${JSON.stringify(badSha)}` });
    } else {
      lines.push({ ok: true, text: '人造违规「tla2tools.jar SHA256 被篡改」正确判红（TLA_SHA256_MISMATCH）' });
    }

    // 4b. Nightly TLA+ 扩界配置配对与非等价校验（缺失 / 等价拷贝必红）
    const nightlyPrDir = join(root, 'tla-nightly-pr');
    const nightlyMissingDir = join(root, 'tla-nightly-missing');
    const nightlyDupDir = join(root, 'tla-nightly-dup');
    const nightlyWideDir = join(root, 'tla-nightly-wide');
    mkdirSync(nightlyPrDir, { recursive: true });
    mkdirSync(nightlyMissingDir, { recursive: true });
    mkdirSync(nightlyDupDir, { recursive: true });
    mkdirSync(nightlyWideDir, { recursive: true });
    const boundedTla = '---- MODULE bounded ----\nEXTENDS Naturals\nCONSTANT MaxX\nVARIABLE x\nInit == x = 0\nNext == x\' = IF x < MaxX THEN x + 1 ELSE 0\nInRange == x \\in 0..MaxX\n====\n';
    const boundedPrCfg = 'INIT Init\nNEXT Next\nCONSTANT MaxX = 1\nINVARIANT InRange\n';
    const boundedNightlyCfg = 'INIT Init\nNEXT Next\nCONSTANT MaxX = 2\nINVARIANT InRange\n';
    writeFileSync(join(nightlyPrDir, 'bounded.tla'), boundedTla, 'utf8');
    writeFileSync(join(nightlyPrDir, 'bounded.cfg'), boundedPrCfg, 'utf8');
    writeFileSync(join(nightlyPrDir, 'other.tla'), SAMPLE_TLA, 'utf8');
    writeFileSync(join(nightlyPrDir, 'other.cfg'), 'INIT Init\nNEXT Next\nINVARIANT SafeInv\n', 'utf8');

    writeFileSync(join(nightlyMissingDir, 'bounded.cfg'), boundedNightlyCfg, 'utf8');
    const missingNightlyRes = validateNightlyTlaConfigs({ tlaDir: nightlyPrDir, cfgDir: nightlyMissingDir });
    if (missingNightlyRes.ok || !missingNightlyRes.problems.join('\n').includes('缺少与 PR 配置 other.cfg 对应的 nightly 扩界配置')) {
      lines.push({ ok: false, text: `人造违规「缺失 nightly .cfg」未按预期判红：${missingNightlyRes.problems.join('; ') || '意外通过'}` });
    } else {
      lines.push({ ok: true, text: '人造违规「缺失 nightly .cfg」正确判红（点明 other.cfg）' });
    }

    writeFileSync(join(nightlyDupDir, 'bounded.cfg'), `\\* 仅加注释未扩界\n${boundedPrCfg}`, 'utf8');
    writeFileSync(join(nightlyDupDir, 'other.cfg'), 'INIT Init\nNEXT Next\nINVARIANT SafeInv\n', 'utf8');
    const dupNightlyRes = validateNightlyTlaConfigs({ tlaDir: nightlyPrDir, cfgDir: nightlyDupDir });
    if (dupNightlyRes.ok || !dupNightlyRes.problems.join('\n').includes('未扩大状态边界')) {
      lines.push({ ok: false, text: `人造违规「nightly .cfg 与 PR 等价」未按预期判红：${dupNightlyRes.problems.join('; ') || '意外通过'}` });
    } else {
      lines.push({ ok: true, text: '人造违规「nightly .cfg 与 PR 等价（含注释伪装）」正确判红（未扩大状态边界）' });
    }

    writeFileSync(join(nightlyWideDir, 'bounded.cfg'), boundedNightlyCfg, 'utf8');
    writeFileSync(join(nightlyWideDir, 'other.cfg'), 'INIT Init\nNEXT Next\nCONSTANT Unused = 1\nINVARIANT SafeInv\n', 'utf8');
    const okNightlyCheck = validateNightlyTlaConfigs({ tlaDir: nightlyPrDir, cfgDir: nightlyWideDir });
    if (!okNightlyCheck.ok || okNightlyCheck.cfgs.length !== 2) {
      lines.push({ ok: false, text: `合规 nightly 配置配对被误杀：${okNightlyCheck.problems.join('; ')}` });
    } else {
      lines.push({ ok: true, text: '合规 nightly 配置配对校验通过' });
    }

    // 5. 可选：真跑 TLC 证明违例规约必红、合规规约与 nightly 扩界规约必绿
    if (withTla) {
      const brokenDir = join(root, 'tla-broken');
      mkdirSync(brokenDir, { recursive: true });
      writeFileSync(
        join(brokenDir, 'broken.tla'),
        '---- MODULE broken ----\nEXTENDS Naturals\nVARIABLE x\nInit == x = 0\nNext == x\' = 1\nMustBeZero == x = 0\n====\n',
        'utf8',
      );
      writeFileSync(join(brokenDir, 'broken.cfg'), 'INIT Init\nNEXT Next\nINVARIANT MustBeZero\n', 'utf8');
      const brokenRes = runTlaChecks({ tlaDir: brokenDir, versionsFile, cacheDir });
      const brokenMsg = brokenRes.problems.join('\n');
      if (brokenRes.ok || !brokenMsg.includes('MustBeZero')) {
        lines.push({ ok: false, text: `人造违规「TLC 违例规约」未按预期判红：${brokenMsg || '意外通过'}` });
      } else {
        lines.push({ ok: true, text: '人造违规「TLC 违例规约」正确判红（点明 MustBeZero）' });
      }

      const okDir = join(root, 'tla-ok');
      const okNightlyDir = join(okDir, 'nightly');
      mkdirSync(okNightlyDir, { recursive: true });
      writeFileSync(join(okDir, 'bounded.tla'), boundedTla, 'utf8');
      writeFileSync(join(okDir, 'bounded.cfg'), boundedPrCfg, 'utf8');
      writeFileSync(join(okNightlyDir, 'bounded.cfg'), boundedNightlyCfg, 'utf8');
      const okRes = runTlaChecks({ tlaDir: okDir, versionsFile, cacheDir });
      if (!okRes.ok || okRes.results.length !== 1 || okRes.results[0].stats.distinct !== 2) {
        lines.push({ ok: false, text: `合规 TLC 对照规约失败：${okRes.problems.join('; ')}` });
      } else {
        lines.push({ ok: true, text: `合规 TLC 对照规约通过（PR 2 distinct states，${okRes.totalMs}ms）` });
      }
      const okNightlyTlcRes = runTlaChecks({ tlaDir: okDir, cfgDir: okNightlyDir, versionsFile, cacheDir });
      if (!okNightlyTlcRes.ok || okNightlyTlcRes.results.length !== 1 || okNightlyTlcRes.results[0].stats.distinct !== 3) {
        lines.push({ ok: false, text: `合规 Nightly TLC 扩界规约失败：${okNightlyTlcRes.problems.join('; ')}` });
      } else {
        lines.push({ ok: true, text: `合规 Nightly TLC 扩界规约通过（3 distinct states > PR 2 states，${okNightlyTlcRes.totalMs}ms）` });
      }
    }
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
  return { ok: lines.every(l => l.ok), lines };
}

// ── CLI 入口 ───────────────────────────────────────────────────────────

function runCli(argv) {
  const opts = {
    selfTest: false,
    strictBugs: false,
    tla: false,
    tlaNightly: false,
    tlaOnly: false,
    repoRoot: DEFAULT_REPO_ROOT,
    invariantsFile: null,
    bugLedgerFile: null,
    bugLedgerExplicit: false,
    tlaDir: null,
    tlaNightlyDir: null,
    versionsFile: DEFAULT_VERSIONS_FILE,
    cacheDir: resolveToolsCacheDir(),
  };

  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--self-test') opts.selfTest = true;
    else if (arg === '--strict-bugs') opts.strictBugs = true;
    else if (arg === '--tla') opts.tla = true;
    else if (arg === '--tla-nightly') { opts.tla = true; opts.tlaNightly = true; }
    else if (arg === '--tla-only') { opts.tla = true; opts.tlaOnly = true; }
    else if (arg === '--root' && argv[i + 1]) opts.repoRoot = resolve(argv[(i += 1)]);
    else if (arg === '--invariants' && argv[i + 1]) opts.invariantsFile = resolve(argv[(i += 1)]);
    else if (arg === '--bug-ledger' && argv[i + 1]) {
      opts.bugLedgerFile = resolve(argv[(i += 1)]);
      opts.bugLedgerExplicit = true;
    } else if (arg === '--tla-dir' && argv[i + 1]) opts.tlaDir = resolve(argv[(i += 1)]);
    else if (arg === '--tla-nightly-dir' && argv[i + 1]) opts.tlaNightlyDir = resolve(argv[(i += 1)]);
    else if (arg === '--versions-file' && argv[i + 1]) opts.versionsFile = resolve(argv[(i += 1)]);
    else if (arg === '--cache-dir' && argv[i + 1]) opts.cacheDir = resolve(argv[(i += 1)]);
    else {
      console.error(
        `✗ 未知或不完整参数 ${arg}（用法：node scripts/check-verification.mjs [--self-test] [--strict-bugs] [--tla|--tla-nightly|--tla-only]）`,
      );
      return 2;
    }
  }

  if (opts.selfTest) {
    const res = runSelfTest({
      withTla: opts.tla,
      versionsFile: opts.versionsFile,
      cacheDir: opts.cacheDir,
    });
    for (const line of res.lines) {
      console[line.ok ? 'log' : 'error'](`${line.ok ? '✓' : '✗'} ${line.text}`);
    }
    if (!res.ok) {
      console.error('✗ 形式化验证门禁自检失败：未能按预期判红');
      return 1;
    }
    console.log(`✓ 形式化验证门禁自检通过（共 ${res.lines.length} 项${opts.tla ? '，含 TLC 违例演练' : ''}）`);
    return 0;
  }

  let failed = false;
  if (!opts.tlaOnly) {
    const invFile = opts.invariantsFile || join(opts.repoRoot, DEFAULT_INVARIANTS_REL);
    const invRes = checkInvariantsLedger({ file: invFile, repoRoot: opts.repoRoot });
    if (invRes.ok) {
      const s = invRes.byStatus;
      console.log(
        `✓ 不变量台账校验通过（${invRes.count} 条：已证明 ${s['已证明']} / 已证伪 ${s['已证伪']} / 不可判定 ${s['不可判定']}）`,
      );
    } else {
      console.error(`✗ 不变量台账校验失败（${invFile}）：`);
      for (const p of invRes.problems) console.error(`  - ${p}`);
      failed = true;
    }

    const bugFile = opts.bugLedgerFile || join(opts.repoRoot, DEFAULT_BUG_LEDGER_REL);
    const bugRes = checkBugLedger({
      file: bugFile,
      repoRoot: opts.repoRoot,
      required: opts.bugLedgerExplicit || opts.strictBugs,
      strict: opts.strictBugs,
    });
    if (bugRes.skipped) {
      console.log('· bug-ledger.yaml 尚未创建（阶段② T7 交付后自动纳入校验）');
    } else if (bugRes.ok) {
      const bs = bugRes.byStatus;
      const bb = bugRes.byBatch;
      console.log(
        `✓ 历史缺陷台账校验通过（${bugRes.count} 条：bound ${bs.bound} / pending ${bs.pending}；T8=${bb.T8} T9=${bb.T9} T10=${bb.T10} T11=${bb.T11}${opts.strictBugs ? '，strict' : ''}）`,
      );
    } else {
      console.error(`✗ 历史缺陷台账校验失败（${bugFile}）：`);
      for (const p of bugRes.problems) console.error(`  - ${p}`);
      failed = true;
    }
  }

  if (opts.tla) {
    const tlaDir = opts.tlaDir || join(opts.repoRoot, DEFAULT_TLA_DIR_REL);
    const cfgDir = opts.tlaNightly
      ? (opts.tlaNightlyDir || join(opts.repoRoot, DEFAULT_TLA_NIGHTLY_DIR_REL))
      : null;
    const modeLabel = opts.tlaNightly ? 'Nightly 扩界 TLA+' : '有界 TLA+';
    const tlaRes = runTlaChecks({
      tlaDir,
      cfgDir,
      versionsFile: opts.versionsFile,
      cacheDir: opts.cacheDir,
    });
    for (const r of tlaRes.results) {
      const st = r.stats;
      const statStr = st.generated !== null
        ? `${st.generated} generated / ${st.distinct} distinct / depth ${st.depth ?? '?'}`
        : 'stats unavailable';
      if (r.ok) {
        console.log(`✓ TLC${opts.tlaNightly ? ' [nightly]' : ''} ${r.spec}: 0 violations (${statStr}, ${(r.elapsedMs / 1000).toFixed(2)}s)`);
      } else {
        console.error(`✗ TLC${opts.tlaNightly ? ' [nightly]' : ''} ${r.spec}: ${r.error} (${statStr}, ${(r.elapsedMs / 1000).toFixed(2)}s)`);
      }
    }
    if (tlaRes.ok) {
      console.log(
        `✓ ${modeLabel} 检验全部通过（${tlaRes.results.length} 个模型，TLC ${tlaRes.version}，总耗时 ${(tlaRes.totalMs / 1000).toFixed(2)}s）`,
      );
    } else {
      if (tlaRes.reason) console.error(`[reason] ${tlaRes.reason}`);
      for (const p of tlaRes.problems) console.error(`  - ${p}`);
      failed = true;
    }
  }

  return failed ? 1 : 0;
}

if (process.argv[1] && resolve(process.argv[1]) === resolve(fileURLToPath(import.meta.url))) {
  process.exit(runCli(process.argv.slice(2)));
}
