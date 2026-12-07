#!/usr/bin/env node
// 前端契约派生类型门禁（ADR-0003，CI / 本地 check.sh / verify-gates.sh §6 三处共用）。
//
// 两端 app/types/openapi.d.ts 改由构建期从 backend/docs/swagger.json 派生并移出 git。
// 本脚本验证（任一项失败即非零退出，并输出机器可判 [reason] 标记）：
//   1. backend/docs/swagger.json 存在、合法且含非空 paths / components.schemas；
//   2. <app>/app/types/openapi.d.ts 未被 git 追踪或暂存（TRACKED_IN_GIT）；
//   3. <app>/app/types/openapi.d.ts 已被 .gitignore 忽略（NOT_GITIGNORED）；
//   4. 重新调用 openapi-typescript 写到临时文件：
//      - 退出码非 0 → COMMAND_FAILED
//      - 退出码 0 但未落盘 → SILENT_SKIP（防静默跳过假绿）
//      - 产物为空或纯空白 → EMPTY_OUTPUT
//      - 缺少 export interface paths / export interface components / schemas → STRUCTURE_MISSING
//      - paths / schemas 数量低于 swagger.json 或 minimumEntries 基线、或缺失条目 → ENTRY_COUNT_DROPPED
//
// 用法：
//   node scripts/check-contract-types.mjs --app frontend
//   node scripts/check-contract-types.mjs --app frontend_admin
//   node scripts/check-contract-types.mjs --all
//   node scripts/check-contract-types.mjs --self-test
import { spawnSync } from 'node:child_process';
import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const SELF = fileURLToPath(import.meta.url);
const DEFAULT_ROOT = path.resolve(here, '..');
const VALID_APPS = ['frontend', 'frontend_admin'];
const KNOWN_FLAGS = new Set([
  '--app',
  '--all',
  '--root',
  '--swagger',
  '--manifest',
  '--no-manifest',
  '--generator',
  '--self-test',
]);

function report(reason, detail) {
  console.log(`[reason] ${reason}`);
  console.log(detail);
  process.exit(reason === 'OK' ? 0 : 1);
}

function fail(reason, detail) {
  report(reason, `✗ 前端契约类型门禁失败：${detail}`);
}

function parseArgs(argv) {
  const opts = {
    apps: [],
    root: DEFAULT_ROOT,
    swagger: null,
    manifest: null,
    useManifest: true,
    manifestExplicit: false,
    generator: null,
    selfTest: false,
  };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--self-test') {
      opts.selfTest = true;
    } else if (arg === '--all') {
      opts.apps = [...VALID_APPS];
    } else if (arg === '--app') {
      const app = argv[++i];
      if (!app || !VALID_APPS.includes(app)) {
        fail('BAD_ARGS', `--app 仅接受 ${VALID_APPS.join(' / ')}，收到：${app ?? '空'}`);
      }
      if (!opts.apps.includes(app)) opts.apps.push(app);
    } else if (arg === '--root') {
      const dir = argv[++i];
      if (!dir) fail('BAD_ARGS', '--root 需要目录参数');
      opts.root = path.resolve(dir);
    } else if (arg === '--swagger') {
      const file = argv[++i];
      if (!file) fail('BAD_ARGS', '--swagger 需要文件路径');
      opts.swagger = path.resolve(file);
    } else if (arg === '--manifest') {
      const file = argv[++i];
      if (!file) fail('BAD_ARGS', '--manifest 需要文件路径');
      opts.manifest = path.resolve(file);
      opts.manifestExplicit = true;
      opts.useManifest = true;
    } else if (arg === '--no-manifest') {
      opts.useManifest = false;
    } else if (arg === '--generator') {
      opts.generator = [];
      while (i + 1 < argv.length && argv[i + 1] !== '--' && !KNOWN_FLAGS.has(argv[i + 1])) {
        opts.generator.push(argv[++i]);
      }
      if (argv[i + 1] === '--') i += 1;
      if (opts.generator.length === 0) fail('BAD_ARGS', '--generator 至少需要一个命令参数');
    } else {
      fail('BAD_ARGS', `未知参数：${arg}`);
    }
  }
  if (opts.apps.length === 0) opts.apps = [...VALID_APPS];
  if (!opts.swagger) opts.swagger = path.join(opts.root, 'backend', 'docs', 'swagger.json');
  if (opts.useManifest && !opts.manifest) {
    opts.manifest = path.join(opts.root, 'scripts', 'contract-structures.json');
  }
  return opts;
}

function skipString(text, start) {
  const quote = text[start];
  let i = start + 1;
  while (i < text.length) {
    if (text[i] === '\\') {
      i += 2;
      continue;
    }
    if (text[i] === quote) return i + 1;
    i += 1;
  }
  return text.length;
}

function skipTrivia(text, start) {
  let i = start;
  while (i < text.length) {
    const ch = text[i];
    if (ch === ' ' || ch === '\t' || ch === '\r' || ch === '\n') {
      i += 1;
    } else if (ch === '/' && text[i + 1] === '/') {
      i += 2;
      while (i < text.length && text[i] !== '\n') i += 1;
    } else if (ch === '/' && text[i + 1] === '*') {
      i += 2;
      while (i + 1 < text.length && !(text[i] === '*' && text[i + 1] === '/')) i += 1;
      i = Math.min(i + 2, text.length);
    } else {
      break;
    }
  }
  return i;
}

function findBlockBody(text, openBraceIdx) {
  if (openBraceIdx < 0 || text[openBraceIdx] !== '{') return null;
  let depth = 0;
  let i = openBraceIdx;
  while (i < text.length) {
    const ch = text[i];
    if (ch === '"' || ch === "'" || ch === '`') {
      i = skipString(text, i);
      continue;
    }
    if (ch === '/' && (text[i + 1] === '/' || text[i + 1] === '*')) {
      i = skipTrivia(text, i);
      continue;
    }
    if (ch === '{') {
      depth += 1;
    } else if (ch === '}') {
      depth -= 1;
      if (depth === 0) return text.slice(openBraceIdx + 1, i);
    }
    i += 1;
  }
  return null;
}

function extractTopLevelKeys(blockBody) {
  const keys = new Set();
  let brace = 0;
  let paren = 0;
  let bracket = 0;
  let expectKey = true;
  let i = 0;

  while (i < blockBody.length) {
    i = skipTrivia(blockBody, i);
    if (i >= blockBody.length) break;

    if (brace === 0 && paren === 0 && bracket === 0 && expectKey) {
      if (blockBody.startsWith('readonly', i) && /\s/.test(blockBody[i + 8] || '')) {
        i = skipTrivia(blockBody, i + 8);
      }
      let key = null;
      let nextIdx = i;
      const ch = blockBody[i];
      if (ch === '"' || ch === "'") {
        nextIdx = skipString(blockBody, i);
        const raw = blockBody.slice(i, nextIdx);
        if (ch === '"') {
          try { key = JSON.parse(raw); } catch { key = raw.slice(1, -1); }
        } else {
          key = raw.slice(1, -1).replace(/\\(.)/g, '$1');
        }
      } else if (/[A-Za-z_$]/.test(ch)) {
        const m = blockBody.slice(i).match(/^[A-Za-z_$][A-Za-z0-9_$]*/);
        if (m) {
          key = m[0];
          nextIdx = i + m[0].length;
        }
      }
      if (key !== null) {
        let colonIdx = skipTrivia(blockBody, nextIdx);
        if (blockBody[colonIdx] === '?') colonIdx = skipTrivia(blockBody, colonIdx + 1);
        if (blockBody[colonIdx] === ':') {
          keys.add(key);
          expectKey = false;
          i = colonIdx + 1;
          continue;
        }
      }
      expectKey = false;
    }

    const ch = blockBody[i];
    if (ch === '"' || ch === "'" || ch === '`') {
      i = skipString(blockBody, i);
      continue;
    }
    if (ch === '{') brace += 1;
    else if (ch === '}') {
      brace -= 1;
      if (brace === 0 && paren === 0 && bracket === 0) {
        let look = i + 1;
        while (look < blockBody.length && (blockBody[look] === ' ' || blockBody[look] === '\t')) look += 1;
        if (blockBody[look] === ';' || blockBody[look] === ',') {
          expectKey = true;
          i = look + 1;
          continue;
        }
        if (blockBody[look] === '\r' || blockBody[look] === '\n') {
          const after = skipTrivia(blockBody, look);
          if (blockBody[after] !== '|' && blockBody[after] !== '&') {
            expectKey = true;
          }
        }
      }
    } else if (ch === '(') paren += 1;
    else if (ch === ')') paren -= 1;
    else if (ch === '[') bracket += 1;
    else if (ch === ']') bracket -= 1;
    else if ((ch === ';' || ch === ',') && brace === 0 && paren === 0 && bracket === 0) {
      expectKey = true;
    }
    i += 1;
  }
  return keys;
}

function findNamedInterfaceBody(text, name) {
  const re = new RegExp(`^export\\s+interface\\s+${name}\\s*\\{`, 'm');
  const m = re.exec(text);
  if (!m) return null;
  const braceIdx = m.index + m[0].lastIndexOf('{');
  return findBlockBody(text, braceIdx);
}

function findSchemasBlockBody(componentsBody) {
  let brace = 0;
  let paren = 0;
  let bracket = 0;
  let i = 0;
  while (i < componentsBody.length) {
    i = skipTrivia(componentsBody, i);
    if (i >= componentsBody.length) break;
    if (brace === 0 && paren === 0 && bracket === 0) {
      const m = componentsBody.slice(i).match(/^(?:"schemas"|'schemas'|schemas)\s*:\s*\{/);
      if (m) {
        return findBlockBody(componentsBody, i + m[0].lastIndexOf('{'));
      }
    }
    const ch = componentsBody[i];
    if (ch === '"' || ch === "'" || ch === '`') {
      i = skipString(componentsBody, i);
      continue;
    }
    if (ch === '{') brace += 1;
    else if (ch === '}') brace -= 1;
    else if (ch === '(') paren += 1;
    else if (ch === ')') paren -= 1;
    else if (ch === '[') bracket += 1;
    else if (ch === ']') bracket -= 1;
    i += 1;
  }
  return null;
}

function inspectGeneratedDts(text) {
  if (!text || text.trim().length === 0) {
    return { reason: 'EMPTY_OUTPUT', detail: '生成的 openapi.d.ts 为空或仅含空白字符' };
  }
  const pathsBody = findNamedInterfaceBody(text, 'paths');
  if (pathsBody === null) {
    return { reason: 'STRUCTURE_MISSING', detail: '生成的 openapi.d.ts 缺少 export interface paths { ... }' };
  }
  const componentsBody = findNamedInterfaceBody(text, 'components');
  if (componentsBody === null) {
    return { reason: 'STRUCTURE_MISSING', detail: '生成的 openapi.d.ts 缺少 export interface components { ... }' };
  }
  const schemasBody = findSchemasBlockBody(componentsBody);
  if (schemasBody === null) {
    return { reason: 'STRUCTURE_MISSING', detail: '生成的 openapi.d.ts 在 components 中缺少 schemas: { ... }' };
  }
  return {
    reason: 'OK',
    paths: extractTopLevelKeys(pathsBody),
    schemas: extractTopLevelKeys(schemasBody),
  };
}

function loadSwagger(swaggerPath) {
  if (!fs.existsSync(swaggerPath)) {
    return { ok: false, reason: 'CONTRACT_MISSING', detail: `后端契约不存在：${swaggerPath}` };
  }
  let doc;
  try {
    doc = JSON.parse(fs.readFileSync(swaggerPath, 'utf8'));
  } catch (err) {
    return { ok: false, reason: 'CONTRACT_INVALID', detail: `后端契约不是合法 JSON：${err.message}` };
  }
  if (!doc || typeof doc !== 'object' || Array.isArray(doc)) {
    return { ok: false, reason: 'CONTRACT_INVALID', detail: '后端契约顶层必须是 JSON 对象' };
  }
  const pathKeys = Object.keys(doc.paths && typeof doc.paths === 'object' ? doc.paths : {});
  const schemaKeys = Object.keys(
    doc.components?.schemas && typeof doc.components.schemas === 'object' ? doc.components.schemas : {},
  );
  if (pathKeys.length === 0 || schemaKeys.length === 0) {
    return {
      ok: false,
      reason: 'CONTRACT_INVALID',
      detail: `后端契约 paths(${pathKeys.length}) 或 components.schemas(${schemaKeys.length}) 为空`,
    };
  }
  return { ok: true, pathKeys, schemaKeys };
}

function loadBaseline(opts) {
  if (!opts.useManifest) return { ok: true, baseline: null };
  if (!fs.existsSync(opts.manifest)) {
    if (opts.manifestExplicit || opts.root === DEFAULT_ROOT) {
      return { ok: false, reason: 'BAD_ARGS', detail: `基线清单不存在：${opts.manifest}` };
    }
    return { ok: true, baseline: null };
  }
  try {
    const data = JSON.parse(fs.readFileSync(opts.manifest, 'utf8'));
    if (!data.minimumEntries || typeof data.minimumEntries.paths !== 'number' || typeof data.minimumEntries.schemas !== 'number') {
      return { ok: false, reason: 'BAD_ARGS', detail: `基线清单缺少 minimumEntries.paths / schemas：${opts.manifest}` };
    }
    return { ok: true, baseline: data.minimumEntries };
  } catch (err) {
    return { ok: false, reason: 'BAD_ARGS', detail: `基线清单 JSON 解析失败：${err.message}` };
  }
}

function checkGitUntrackedAndIgnored(root, relPosix) {
  const ls = spawnSync('git', ['ls-files', '--error-unmatch', '--', relPosix], {
    cwd: root,
    encoding: 'utf8',
    env: process.env,
  });
  if (ls.error || (ls.status !== 0 && ls.status !== 1)) {
    return {
      ok: false,
      reason: 'GIT_CHECK_FAILED',
      detail: `无法执行 git ls-files 检查 ${relPosix}：${ls.error?.message || (ls.stderr || '').trim() || `exit ${ls.status}`}`,
    };
  }
  if (ls.status === 0) {
    return {
      ok: false,
      reason: 'TRACKED_IN_GIT',
      detail: `${relPosix} 已被 git 追踪或暂存（ADR-0003 禁止派生类型入库）。请执行 git rm --cached ${relPosix}`,
    };
  }

  const ign = spawnSync('git', ['check-ignore', '-q', '--no-index', '--', relPosix], {
    cwd: root,
    encoding: 'utf8',
    env: process.env,
  });
  if (ign.error || (ign.status !== 0 && ign.status !== 1)) {
    return {
      ok: false,
      reason: 'GIT_CHECK_FAILED',
      detail: `无法执行 git check-ignore 检查 ${relPosix}：${ign.error?.message || (ign.stderr || '').trim() || `exit ${ign.status}`}`,
    };
  }
  if (ign.status === 1) {
    return {
      ok: false,
      reason: 'NOT_GITIGNORED',
      detail: `${relPosix} 未被 .gitignore 忽略（请在仓库根 .gitignore 加入 ${relPosix}）`,
    };
  }
  return { ok: true };
}

function checkSingleApp(app, opts, swagger, baseline) {
  const relPosix = `${app}/app/types/openapi.d.ts`;
  const gitCheck = checkGitUntrackedAndIgnored(opts.root, relPosix);
  if (!gitCheck.ok) return gitCheck;

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), `blogx-contract-types-${app}-`));
  const tmpOut = path.join(tmpDir, 'openapi.d.ts');
  try {
    let cmd;
    let args;
    const appDir = path.join(opts.root, app);
    if (opts.generator) {
      const repl = {
        __SWAGGER__: opts.swagger,
        __OUTPUT__: tmpOut,
        __APP__: app,
        __ROOT__: opts.root,
      };
      const expanded = opts.generator.map((tok) => repl[tok] ?? tok);
      cmd = expanded[0];
      args = expanded.slice(1);
    } else {
      const cli = path.join(appDir, 'node_modules', 'openapi-typescript', 'bin', 'cli.js');
      if (!fs.existsSync(cli)) {
        return {
          ok: false,
          reason: 'COMMAND_FAILED',
          detail: `${app}: 未找到 ${cli}，请先执行 pnpm install --frozen-lockfile`,
        };
      }
      cmd = process.execPath;
      args = [cli, opts.swagger, '-o', tmpOut];
    }

    const gen = spawnSync(cmd, args, {
      cwd: fs.existsSync(appDir) ? appDir : opts.root,
      encoding: 'utf8',
      maxBuffer: 20 * 1024 * 1024,
      env: process.env,
    });
    if (gen.error || gen.status !== 0) {
      const tail = `${gen.stderr || ''}${gen.stdout || ''}`.trim().split(/\r?\n/).slice(-6).join('\n');
      return {
        ok: false,
        reason: 'COMMAND_FAILED',
        detail: `${app}: 生成命令失败（exit ${gen.status ?? 'spawn error'}）${gen.error ? `: ${gen.error.message}` : ''}${tail ? `\n${tail}` : ''}`,
      };
    }

    if (!fs.existsSync(tmpOut)) {
      return {
        ok: false,
        reason: 'SILENT_SKIP',
        detail: `${app}: 生成命令退出码 0，但临时产物未写入（静默跳过假绿）`,
      };
    }

    const raw = fs.readFileSync(tmpOut);
    const parsed = inspectGeneratedDts(raw.toString('utf8'));
    if (parsed.reason !== 'OK') {
      return { ok: false, reason: parsed.reason, detail: `${app}: ${parsed.detail}` };
    }

    const missingPaths = swagger.pathKeys.filter((k) => !parsed.paths.has(k));
    if (parsed.paths.size < swagger.pathKeys.length || missingPaths.length > 0) {
      return {
        ok: false,
        reason: 'ENTRY_COUNT_DROPPED',
        detail: `${app}: 派生 paths 条目不足（swagger=${swagger.pathKeys.length}，生成=${parsed.paths.size}，缺失示例：${missingPaths.slice(0, 5).join(', ')}）`,
      };
    }

    const missingSchemas = swagger.schemaKeys.filter((k) => !parsed.schemas.has(k));
    if (parsed.schemas.size < swagger.schemaKeys.length || missingSchemas.length > 0) {
      return {
        ok: false,
        reason: 'ENTRY_COUNT_DROPPED',
        detail: `${app}: 派生 schemas 条目不足（swagger=${swagger.schemaKeys.length}，生成=${parsed.schemas.size}，缺失示例：${missingSchemas.slice(0, 5).join(', ')}）`,
      };
    }

    if (baseline) {
      if (parsed.paths.size < baseline.paths) {
        return {
          ok: false,
          reason: 'ENTRY_COUNT_DROPPED',
          detail: `${app}: 派生 paths(${parsed.paths.size}) 低于基线 minimumEntries.paths(${baseline.paths})`,
        };
      }
      if (parsed.schemas.size < baseline.schemas) {
        return {
          ok: false,
          reason: 'ENTRY_COUNT_DROPPED',
          detail: `${app}: 派生 schemas(${parsed.schemas.size}) 低于基线 minimumEntries.schemas(${baseline.schemas})`,
        };
      }
    }

    return {
      ok: true,
      app,
      paths: parsed.paths.size,
      schemas: parsed.schemas.size,
      bytes: raw.length,
    };
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

function runSelfTest() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'blogx-contract-types-selftest-'));
  let pass = 0;
  let failed = 0;
  const git = (...args) => {
    const r = spawnSync('git', args, { cwd: root, encoding: 'utf8' });
    if (r.status !== 0) throw new Error(`git ${args.join(' ')} failed: ${r.stderr}`);
  };
  const runCase = (name, args, wantStatus, wantReason) => {
    const r = spawnSync(process.execPath, [SELF, ...args], { cwd: root, encoding: 'utf8' });
    const combined = `${r.stdout || ''}${r.stderr || ''}`;
    const gotReason = combined.match(/\[reason\] ([A-Z_]+)/)?.[1] || 'NONE';
    if (r.status === wantStatus && gotReason === wantReason) {
      console.log(`✓ ${name} (${gotReason})`);
      pass += 1;
    } else {
      console.error(`✗ ${name}: 期望 exit=${wantStatus} reason=${wantReason}，实得 exit=${r.status} reason=${gotReason}`);
      console.error(combined.trim().split(/\r?\n/).slice(0, 8).map((l) => `    ${l}`).join('\n'));
      failed += 1;
    }
  };

  try {
    git('init', '-b', 'main');
    fs.mkdirSync(path.join(root, 'backend', 'docs'), { recursive: true });
    fs.mkdirSync(path.join(root, 'scripts'), { recursive: true });
    fs.mkdirSync(path.join(root, 'frontend', 'app', 'types'), { recursive: true });
    fs.mkdirSync(path.join(root, 'frontend_admin', 'app', 'types'), { recursive: true });

    const gitignorePath = path.join(root, '.gitignore');
    fs.writeFileSync(
      gitignorePath,
      'frontend/app/types/openapi.d.ts\nfrontend_admin/app/types/openapi.d.ts\n',
      'utf8',
    );
    const swaggerPath = path.join(root, 'backend', 'docs', 'swagger.json');
    fs.writeFileSync(
      swaggerPath,
      JSON.stringify({
        openapi: '3.1.0',
        paths: { '/ping': { get: {} }, '/articles/{id}': { get: {} } },
        components: { schemas: { 'conf.Site': { type: 'object' }, ArticleItem: { type: 'object' } } },
      }),
      'utf8',
    );
    const manifestPath = path.join(root, 'scripts', 'contract-structures.json');
    fs.writeFileSync(manifestPath, JSON.stringify({ minimumEntries: { paths: 2, schemas: 2 } }), 'utf8');

    const writer = (content) => [
      process.execPath,
      '-e',
      'require("node:fs").writeFileSync(process.argv[1], process.argv[2], "utf8")',
      '__OUTPUT__',
      content,
    ];
    const validDts = [
      'export interface paths {',
      '    "/ping": { get: { responses: { 200: never } }; };',
      '    "/articles/{id}": { get: { responses: { 200: never } }; };',
      '}',
      'export interface components {',
      '    schemas: {',
      '        "conf.Site": { title?: string; };',
      '        ArticleItem: { id?: string; };',
      '    };',
      '    responses: never;',
      '}',
    ].join('\n');

    runCase(
      '合法派生 + 未追踪 + 已忽略',
      ['--root', root, '--app', 'frontend', '--generator', ...writer(validDts)],
      0,
      'OK',
    );
    runCase(
      '生成器命令失败',
      ['--root', root, '--app', 'frontend', '--generator', process.execPath, '-e', 'process.exit(9)'],
      1,
      'COMMAND_FAILED',
    );
    runCase(
      '生成器静默跳过（exit 0 未写产物）',
      ['--root', root, '--app', 'frontend', '--generator', process.execPath, '-e', 'process.exit(0)'],
      1,
      'SILENT_SKIP',
    );
    runCase(
      '生成产物为空',
      ['--root', root, '--app', 'frontend', '--generator', ...writer('   \n  ')],
      1,
      'EMPTY_OUTPUT',
    );
    runCase(
      '缺少 export interface components',
      ['--root', root, '--app', 'frontend', '--generator', ...writer('export interface paths { "/ping": {}; }\n')],
      1,
      'STRUCTURE_MISSING',
    );
    runCase(
      'paths 数量少于 swagger.json',
      [
        '--root', root, '--app', 'frontend', '--generator',
        ...writer('export interface paths { "/ping": {}; }\nexport interface components { schemas: { "conf.Site": {}; ArticleItem: {}; }; }\n'),
      ],
      1,
      'ENTRY_COUNT_DROPPED',
    );
    runCase(
      'schemas 数量少于 swagger.json',
      [
        '--root', root, '--app', 'frontend', '--generator',
        ...writer('export interface paths { "/ping": {}; "/articles/{id}": {}; }\nexport interface components { schemas: { "conf.Site": {}; }; }\n'),
      ],
      1,
      'ENTRY_COUNT_DROPPED',
    );

    const highManifest = path.join(root, 'scripts', 'high-manifest.json');
    fs.writeFileSync(highManifest, JSON.stringify({ minimumEntries: { paths: 5, schemas: 2 } }), 'utf8');
    runCase(
      '条目低于 minimumEntries 基线',
      ['--root', root, '--app', 'frontend', '--manifest', highManifest, '--generator', ...writer(validDts)],
      1,
      'ENTRY_COUNT_DROPPED',
    );

    const emptySwagger = path.join(root, 'backend', 'docs', 'empty.json');
    fs.writeFileSync(emptySwagger, JSON.stringify({ openapi: '3.1.0', paths: {}, components: { schemas: {} } }), 'utf8');
    runCase(
      '空 swagger.json 必拒',
      ['--root', root, '--app', 'frontend', '--swagger', emptySwagger, '--generator', ...writer(validDts)],
      1,
      'CONTRACT_INVALID',
    );
    runCase(
      '缺失 swagger.json 必拒',
      ['--root', root, '--app', 'frontend', '--swagger', path.join(root, 'missing.json'), '--generator', ...writer(validDts)],
      1,
      'CONTRACT_MISSING',
    );

    // 移除忽略规则 → NOT_GITIGNORED
    fs.writeFileSync(gitignorePath, 'frontend_admin/app/types/openapi.d.ts\n', 'utf8');
    runCase(
      '未写入 .gitignore 必拒',
      ['--root', root, '--app', 'frontend', '--generator', ...writer(validDts)],
      1,
      'NOT_GITIGNORED',
    );
    fs.writeFileSync(
      gitignorePath,
      'frontend/app/types/openapi.d.ts\nfrontend_admin/app/types/openapi.d.ts\n',
      'utf8',
    );

    // 强行 git add -f → TRACKED_IN_GIT
    const trackedDts = path.join(root, 'frontend', 'app', 'types', 'openapi.d.ts');
    fs.writeFileSync(trackedDts, validDts, 'utf8');
    git('add', '-f', 'frontend/app/types/openapi.d.ts');
    runCase(
      '强行 git add -f 追踪 openapi.d.ts 必拒',
      ['--root', root, '--app', 'frontend', '--generator', ...writer(validDts)],
      1,
      'TRACKED_IN_GIT',
    );
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }

  console.log(`check-contract-types --self-test: 通过 ${pass}，失败 ${failed}`);
  process.exit(failed === 0 ? 0 : 1);
}

const opts = parseArgs(process.argv.slice(2));
if (opts.selfTest) runSelfTest();

const swagger = loadSwagger(opts.swagger);
if (!swagger.ok) fail(swagger.reason, swagger.detail);

const baselineRes = loadBaseline(opts);
if (!baselineRes.ok) fail(baselineRes.reason, baselineRes.detail);

const results = [];
for (const app of opts.apps) {
  const res = checkSingleApp(app, opts, swagger, baselineRes.baseline);
  if (!res.ok) fail(res.reason, res.detail);
  results.push(res);
}

const summary = results
  .map((r) => `${r.app}(paths=${r.paths}, schemas=${r.schemas}, bytes=${r.bytes})`)
  .join(', ');
report('OK', `✓ 前端契约类型门禁通过（未追踪、已忽略、可复现派生且条目完整）：${summary}`);
