// 按环境 profile 启动 Nuxt（读者站）
// 用法：node scripts/run-env.mjs <profile> [nuxt-command] [...args]
// profile 对应 env/<profile>.env，具体读取逻辑在 nuxt.config.ts 里。
import { spawn, spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { resolve } from "node:path";

const [profile, command = "dev", ...args] = process.argv.slice(2);

if (!profile) {
  console.error("Usage: node scripts/run-env.mjs <profile> [nuxt-command] [...args]");
  process.exit(1);
}

// 构建期强制从 backend/docs/swagger.json 派生 openapi.d.ts（ADR-0003）；
// 不依赖 pnpm v10 默认关闭的 pre* 钩子，契约缺失即非零退出。
const swaggerPath = resolve(process.cwd(), "../backend/docs/swagger.json");
if (!existsSync(swaggerPath)) {
  console.error(`Missing OpenAPI contract: ${swaggerPath}`);
  process.exit(1);
}
const openapiCli = resolve(process.cwd(), "node_modules/openapi-typescript/bin/cli.js");
const gen = spawnSync(
  process.execPath,
  [openapiCli, "../backend/docs/swagger.json", "-o", "app/types/openapi.d.ts"],
  { cwd: process.cwd(), stdio: "inherit" },
);
if (gen.error || gen.status !== 0) {
  if (gen.error) console.error(gen.error.message);
  process.exit(gen.status ?? 1);
}

const runner = process.platform === "win32" ? "pnpm.cmd" : "pnpm";
const nodeOptions = [
  process.env.NODE_OPTIONS,
  // Nuxt/Nitro 4.4.x 打包的错误模板会抛 DEP0155 上游告警。
  // 只在 build 时抑制，dev 仍保留告警信号。
  command === "build" ? "--disable-warning=DEP0155" : "",
]
  .filter(Boolean)
  .join(" ");

const child = spawn(runner, ["exec", "nuxt", command, ...args], {
  cwd: process.cwd(),
  stdio: "inherit",
  shell: process.platform === "win32",
  env: {
    ...process.env,
    BLOGX_WEB_ENV_PROFILE: profile,
    ...(nodeOptions ? { NODE_OPTIONS: nodeOptions } : {}),
  },
});

child.on("exit", (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal);
    return;
  }
  process.exit(code ?? 0);
});
