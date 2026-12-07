// 工具版本与公共安装步骤的唯一实现。
//
// 版本本体是 scripts/tool-versions.env（#273 建立的单一来源），本模块只读它，
// 不写第二份字面版本；棘轮阈值同理只读 scripts/arch-baseline.env。
//
// 消费方：scripts/gates/run.mjs（跑门禁）、scripts/gates/install.mjs（装工具）、
// scripts/check-verification.mjs（校验已缓存 tla2tools.jar 的 SHA256）、
// .github/workflows/ci.yml（CI 只调 install.mjs），以及门禁自检的版本演练。
import { createHash } from 'node:crypto';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { ROOT } from './registry.mjs';

export const DEFAULT_VERSIONS_FILE = path.join(ROOT, 'scripts', 'tool-versions.env');
export const DEFAULT_BASELINE_FILE = path.join(ROOT, 'scripts', 'arch-baseline.env');

const SHA256_HEX_RE = /^[0-9a-f]{64}$/i;

function readEnvFile(file) {
  const abs = path.resolve(file);
  if (!fs.existsSync(abs)) throw new Error(`环境文件不存在：${abs}`);
  const values = {};
  for (const line of fs.readFileSync(abs, 'utf8').split(/\r?\n/)) {
    const m = line.match(/^\s*([A-Z0-9_]+)\s*=\s*(.*?)\s*$/);
    if (m && !line.trim().startsWith('#')) values[m[1]] = m[2];
  }
  return { file: abs, values };
}

function parseTlaFromValues(abs, values) {
  const version = values.TLA_VERSION;
  const url = values.TLA_JAR_URL;
  const sha256 = values.TLA_SHA256;
  if (!version || !url || !sha256) {
    throw new Error(`${abs} 缺少 TLA_VERSION / TLA_JAR_URL / TLA_SHA256（TLA+ 工具版本只从这一处读）`);
  }
  if (!SHA256_HEX_RE.test(sha256)) {
    throw new Error(`${abs} 中的 TLA_SHA256 不是合法的 64 位十六进制摘要：${sha256}`);
  }
  return { version, url, sha256: sha256.toLowerCase() };
}

// readToolVersions 返回 { file, swag: { module, version }, tla?: { version, url, sha256 } }。
// SWAG_* 必填；TLA_* 只要出现任一键就必须三键齐全（避免半残配置静默通过）。
export function readToolVersions(file = DEFAULT_VERSIONS_FILE) {
  const { file: abs, values } = readEnvFile(file);
  const module = values.SWAG_MODULE;
  const version = values.SWAG_VERSION;
  if (!module || !version) {
    throw new Error(`${abs} 缺少 SWAG_MODULE / SWAG_VERSION（版本只从这一处读）`);
  }
  const hasAnyTla = values.TLA_VERSION !== undefined
    || values.TLA_JAR_URL !== undefined
    || values.TLA_SHA256 !== undefined;
  const result = { file: abs, swag: { module, version } };
  if (hasAnyTla) {
    result.tla = parseTlaFromValues(abs, values);
  }
  return result;
}

// readTlaVersion 严格读取 TLA_VERSION / TLA_JAR_URL / TLA_SHA256；缺任一键或摘要格式错误即抛。
export function readTlaVersion(file = DEFAULT_VERSIONS_FILE) {
  const { file: abs, values } = readEnvFile(file);
  return { file: abs, ...parseTlaFromValues(abs, values) };
}

// resolveToolsCacheDir 返回工具缓存根目录（默认 <repo>/.cache/blogx-tools，已被 .gitignore 忽略）。
export function resolveToolsCacheDir(env = process.env) {
  const override = (env.BLOGX_TOOLS_CACHE || '').trim();
  if (override) return path.resolve(override);
  return path.join(ROOT, '.cache', 'blogx-tools');
}

// tlaJarPath 返回指定版本 tla2tools.jar 的本地缓存路径。
export function tlaJarPath(version, cacheDir = resolveToolsCacheDir()) {
  return path.join(cacheDir, 'tla', version, 'tla2tools.jar');
}

// sha256File 计算本地文件的小写 SHA256 十六进制摘要。
export function sha256File(filePath) {
  const hash = createHash('sha256');
  hash.update(fs.readFileSync(filePath));
  return hash.digest('hex').toLowerCase();
}

// ensureTlaJar 幂等下载并校验 tla2tools.jar：
//   - 若本地缓存已存在且 SHA256 吻合，直接复用（零网络请求）；
//   - 若本地缓存损坏（SHA256 不一致），删除坏副本后重新下载；
//   - 先写临时文件、核验 SHA256 通过后再原子 rename，不留残缺或伪造文件。
export async function ensureTlaJar(opts = {}) {
  const tla = readTlaVersion(opts.versionsFile);
  const cacheDir = opts.cacheDir || resolveToolsCacheDir(opts.env || process.env);
  const dest = tlaJarPath(tla.version, cacheDir);

  if (fs.existsSync(dest)) {
    const existing = sha256File(dest);
    if (existing === tla.sha256) {
      return { dest, version: tla.version, sha256: tla.sha256, cached: true };
    }
    fs.rmSync(dest, { force: true });
  }

  fs.mkdirSync(path.dirname(dest), { recursive: true });
  const fetchFn = opts.fetchImpl || globalThis.fetch;
  if (typeof fetchFn !== 'function') {
    throw new Error('当前 Node 运行时缺少 fetch，无法下载 tla2tools.jar（需 Node 18+）');
  }

  const response = await fetchFn(tla.url, { redirect: 'follow' });
  if (!response.ok) {
    throw new Error(`下载 tla2tools.jar 失败：HTTP ${response.status} ${response.statusText}（${tla.url}）`);
  }
  const bytes = Buffer.from(await response.arrayBuffer());
  const tmpPath = `${dest}.tmp-${process.pid}-${Date.now()}`;
  try {
    fs.writeFileSync(tmpPath, bytes);
    const actual = sha256File(tmpPath);
    if (actual !== tla.sha256) {
      throw new Error(
        `[reason] TLA_SHA256_MISMATCH tla2tools.jar 摘要不一致（期望 ${tla.sha256}，实际 ${actual}，来源 ${tla.url}）`,
      );
    }
    fs.renameSync(tmpPath, dest);
  } catch (err) {
    fs.rmSync(tmpPath, { force: true });
    throw err;
  }
  return { dest, version: tla.version, sha256: tla.sha256, cached: false, size: bytes.length };
}

// readArchBaseline 返回棘轮阈值（唯一来源 scripts/arch-baseline.env）。
export function readArchBaseline(file = DEFAULT_BASELINE_FILE) {
  const { file: abs, values } = readEnvFile(file);
  if (values.ARCH_MAX_VIOLATIONS === undefined) {
    throw new Error(`${abs} 缺少 ARCH_MAX_VIOLATIONS（棘轮基线只从这一处读）`);
  }
  return { file: abs, maxViolations: values.ARCH_MAX_VIOLATIONS };
}

// stepCommand 把清单里的占位符换成单一来源里的值。
export function stepCommand(step) {
  const baseline = readArchBaseline();
  return step.command.map(arg =>
    String(arg).replace(/__ARCH_MAX_VIOLATIONS__/g, baseline.maxViolations));
}

const PNPM_INSTALL = ['pnpm', 'install', '--frozen-lockfile'];
const GO_MOD_DOWNLOAD = ['go', 'mod', 'download'];

// installSteps 返回某个安装套件的步骤（相对仓库根的工作目录 + 命令）。
//   swag   装契约生成工具：版本只从 tool-versions.env 读
//   go-mod 把 Go 依赖下全（swag 的 --parseDependency 会与下载并发，见 ci.yml 注释）
//   pnpm   前端依赖（两端都不是 workspace，一次只装一个目录）
//   tla    下载并核验 SHA256 的 tla2tools.jar（版本/URL/SHA256 只从 tool-versions.env 读）
export function installSteps(suite, opts = {}) {
  const dir = opts.dir || '.';
  if (suite === 'swag') {
    const { swag } = readToolVersions(opts.versionsFile);
    return {
      suite,
      steps: [{ cwd: '.', command: ['go', 'install', `${swag.module}@${swag.version}`] }],
      // go install 落在 $(go env GOPATH)/bin，CI 上默认不在 PATH。
      afterInstall: 'gopath-bin',
    };
  }
  if (suite === 'go-mod') {
    return { suite, steps: [{ cwd: dir, command: [...GO_MOD_DOWNLOAD] }] };
  }
  if (suite === 'pnpm') {
    return { suite, steps: [{ cwd: dir, command: [...PNPM_INSTALL] }] };
  }
  if (suite === 'tla') {
    const tla = readTlaVersion(opts.versionsFile);
    const dest = tlaJarPath(tla.version, opts.cacheDir);
    return {
      suite,
      kind: 'download-verify',
      artifact: tla,
      dest,
      steps: [{
        cwd: '.',
        command: ['download-verify', tla.url, '->', dest, `sha256=${tla.sha256}`],
      }],
    };
  }
  throw new Error(`未知安装套件：${suite}（可用：${INSTALL_SUITES.join(' / ')}）`);
}

export const INSTALL_SUITES = ['swag', 'go-mod', 'pnpm', 'tla'];
