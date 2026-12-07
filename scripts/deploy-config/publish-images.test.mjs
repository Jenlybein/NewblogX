// CI 预构建生产镜像发布 workflow（ADR-0041）与生产编排配置的源码/行为断言。
//
// 为什么需要这组用例：
//   1. publish-images.yml 仅在 push main / workflow_dispatch 时运行，PR 上不会自动执行；
//      若路径过滤漏掉 backend/docs/swagger.json（影响 ADR-0003 构建期派生 openapi.d.ts）或 skills/**
//      （api/Dockerfile 打包进镜像），合并后会出现静默陈旧镜像。
//   2. 仓库 Secrets 尚未配置或漏配时必须显式非零退出并点名缺失项，禁止静默跳过。
//   3. 代码中零硬编码云厂商域名/凭据，目标平台固定 linux/amd64，双标签 sha-<7位> + production。
//   4. 保留 docker-compose.yml 的 build: 块与三份 Dockerfile 作为离线兜底。
//
// 与 nginx-gzip.test.mjs 同一处置：零第三方依赖（node --test），由 ci.yml 的
// frontend-lint job 与 scripts/check.sh 的 gates 段自动发现并执行。
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const repoRoot = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const workflowPath = join(repoRoot, ".github", "workflows", "publish-images.yml");
const composePath = join(repoRoot, "deploy", "compose", "production", "docker-compose.yml");
const envExamplePath = join(repoRoot, "deploy", "compose", "production", "env.example");

function readUtf8(filePath) {
  return readFileSync(filePath, "utf8").replace(/\r\n/g, "\n");
}

// 从 workflow YAML 中按步骤 id 提取 `run: |` 的脚本正文（保留相对缩进）。
function extractStepRun(yamlText, stepId) {
  const lines = yamlText.split("\n");
  const idPattern = new RegExp(`^(\\s*)(?:-\\s+)?id:\\s*${stepId}\\s*$`);
  const idIdx = lines.findIndex((line) => idPattern.test(line));
  assert.notEqual(idIdx, -1, `workflow 中找不到 id: ${stepId} 的步骤`);

  const idIndent = lines[idIdx].match(/^(\s*)/)[1].length;
  let runIdx = -1;
  for (let i = idIdx + 1; i < lines.length; i += 1) {
    const line = lines[i];
    if (/^\s*$/.test(line) || /^\s*#/.test(line)) continue;
    const indent = line.match(/^(\s*)/)[1].length;
    if (indent < idIndent || (indent === idIndent && /^\s*-\s+/.test(line))) break;
    if (/^\s*run:\s*\|-?\s*$/.test(line)) {
      runIdx = i;
      break;
    }
  }
  assert.notEqual(runIdx, -1, `步骤 id: ${stepId} 缺少 \`run: |\``);

  const runIndent = lines[runIdx].match(/^(\s*)/)[1].length;
  const body = [];
  let blockIndent = null;
  for (let i = runIdx + 1; i < lines.length; i += 1) {
    const line = lines[i];
    if (/^\s*$/.test(line)) {
      body.push("");
      continue;
    }
    const indent = line.match(/^(\s*)/)[1].length;
    if (indent <= runIndent) break;
    if (blockIndent === null) blockIndent = indent;
    body.push(line.slice(blockIndent));
  }
  return `${body.join("\n")}\n`;
}

// 解析真实的 GNU bash（Windows 上避免命中 C:\Windows\System32\bash.exe 的 WSL 占位符）。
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

function parseKeyValueFile(filePath) {
  const result = {};
  if (!existsSync(filePath)) return result;
  for (const line of readUtf8(filePath).split("\n")) {
    if (!line) continue;
    const eq = line.indexOf("=");
    if (eq === -1) continue;
    result[line.slice(0, eq)] = line.slice(eq + 1);
  }
  return result;
}

function toPosixPath(p) {
  return process.platform === "win32" ? p.replace(/\\/g, "/") : p;
}

test("publish-images.yml 存在且配置主分支 push 与 workflow_dispatch 三服务布尔开关", () => {
  assert.ok(existsSync(workflowPath), "缺少 .github/workflows/publish-images.yml");
  const wf = readUtf8(workflowPath);

  assert.match(wf, /^\s*push:\s*$/m);
  assert.match(wf, /branches:\s*\[\s*main\s*\]/);
  assert.match(wf, /^\s*workflow_dispatch:\s*$/m);
  for (const input of ["build_server", "build_web", "build_admin"]) {
    const re = new RegExp(`${input}:[\\s\\S]*?type:\\s*boolean[\\s\\S]*?default:\\s*true`);
    assert.match(wf, re, `workflow_dispatch 缺少默认 true 的布尔输入 ${input}`);
  }
  assert.match(wf, /cancel-in-progress:\s*false/, "主分支镜像发布禁止中途取消在途构建");
  assert.match(wf, /contents:\s*read/, "workflow 应声明最小权限 contents: read");
});

test("publish-images.yml 固定 linux/amd64、启用 GHA Buildx 缓存并推送双标签", () => {
  const wf = readUtf8(workflowPath);

  assert.match(wf, /platforms:\s*linux\/amd64\b/);
  assert.doesNotMatch(wf, /linux\/arm64/, "按 ADR-0041 不构建 linux/arm64 多架构镜像");
  assert.match(wf, /uses:\s*docker\/setup-buildx-action@v\d+/);
  assert.match(wf, /uses:\s*docker\/login-action@v\d+/);
  assert.match(wf, /uses:\s*docker\/build-push-action@v\d+/);
  assert.match(wf, /push:\s*true/);
  assert.match(wf, /provenance:\s*false/, "关闭 provenance 以兼容国内个人版 OCI 仓库");
  assert.match(wf, /cache-from:\s*type=gha,scope=/);
  assert.match(wf, /cache-to:\s*type=gha,mode=max,scope=/);
  assert.match(wf, /:sha-\$\{\{/, "必须推送不可变 sha-<7位> 回滚标签");
  assert.match(wf, /:production\b/, "必须推送滚动 production 标签");
});

test("publish-images.yml 通过 4 个 Secrets 参数化且零硬编码云厂商镜像域名", () => {
  const wf = readUtf8(workflowPath);

  for (const secret of [
    "BLOGX_REGISTRY_HOST",
    "BLOGX_REGISTRY_NAMESPACE",
    "BLOGX_REGISTRY_USERNAME",
    "BLOGX_REGISTRY_PASSWORD",
  ]) {
    assert.match(wf, new RegExp(`secrets\\.${secret}\\b`), `缺少 secrets.${secret} 引用`);
  }

  const forbiddenDomains = [
    /ccr\.ccs\.tencentyun\.com/i,
    /tencentyun\.com/i,
    /myqcloud\.com/i,
    /aliyuncs\.com/i,
    /ghcr\.io/i,
    /hub\.docker\.com/i,
    /registry-1\.docker\.io/i,
    /swr\.[a-z0-9-]+\.myhuaweicloud\.com/i,
    /cr-[a-z0-9-]+\.volces\.com/i,
  ];
  for (const re of forbiddenDomains) {
    assert.doesNotMatch(wf, re, `publish-images.yml 禁止硬编码云厂商/公共镜像域名：${re}`);
  }
});

test("publish-images.yml 覆盖三个服务及各自 Dockerfile 且监听 swagger.json", () => {
  const wf = readUtf8(workflowPath);

  for (const [svc, dockerfile] of [
    ["blogx-server", "deploy/docker/api/Dockerfile"],
    ["blogx-web", "deploy/docker/web/Dockerfile"],
    ["blogx-admin", "deploy/docker/admin/Dockerfile"],
  ]) {
    assert.match(wf, new RegExp(svc), `workflow 缺少服务 ${svc}`);
    assert.match(wf, new RegExp(dockerfile.replace(/\//g, "\\/")), `workflow 缺少 ${dockerfile}`);
    assert.ok(existsSync(join(repoRoot, dockerfile)), `离线兜底 Dockerfile 不存在：${dockerfile}`);
  }
  assert.match(wf, /backend\/docs\/swagger\.json/, "workflow 必须监听 backend/docs/swagger.json");
  assert.match(wf, /skills\//, "blogx-server 必须监听 skills/（api/Dockerfile 执行 COPY skills）");
});

test("validate-secrets 步骤：缺参时非零退出并点名所有缺失 Secret 与配置指引", () => {
  const bash = resolveBash();
  const script = extractStepRun(readUtf8(workflowPath), "validate-secrets");
  const dir = mkdtempSync(join(tmpdir(), "blogx-secrets-test-"));
  try {
    const envFile = join(dir, "github_env");

    // 1) 全部缺失
    writeFileSync(envFile, "", "utf8");
    const allMissing = spawnSync(bash, ["-s"], {
      input: script,
      encoding: "utf8",
      env: {
        PATH: process.env.PATH,
        GITHUB_ENV: toPosixPath(envFile),
        BLOGX_REGISTRY_HOST: "",
        BLOGX_REGISTRY_NAMESPACE: "",
        BLOGX_REGISTRY_USERNAME: "",
        BLOGX_REGISTRY_PASSWORD: "",
      },
    });
    assert.notEqual(allMissing.status, 0, "全缺 Secrets 时必须非零退出");
    const allOut = `${allMissing.stdout}\n${allMissing.stderr}`;
    for (const name of [
      "BLOGX_REGISTRY_HOST",
      "BLOGX_REGISTRY_NAMESPACE",
      "BLOGX_REGISTRY_USERNAME",
      "BLOGX_REGISTRY_PASSWORD",
    ]) {
      assert.match(allOut, new RegExp(name), `报错输出缺少缺失项名：${name}`);
    }
    assert.match(allOut, /TCR/i, "报错输出应指引 TCR 配置文档");
    assert.match(allOut, /ACR/i, "报错输出应指引 ACR 配置文档");
    assert.match(allOut, /README\.md|0041/, "报错输出应指向仓库内配置文档");

    // 2) 仅缺密码
    writeFileSync(envFile, "", "utf8");
    const oneMissing = spawnSync(bash, ["-s"], {
      input: script,
      encoding: "utf8",
      env: {
        PATH: process.env.PATH,
        GITHUB_ENV: toPosixPath(envFile),
        BLOGX_REGISTRY_HOST: "registry.example.invalid",
        BLOGX_REGISTRY_NAMESPACE: "blogx",
        BLOGX_REGISTRY_USERNAME: "ci-bot",
        BLOGX_REGISTRY_PASSWORD: "",
      },
    });
    assert.notEqual(oneMissing.status, 0, "缺单个 Secret 时必须非零退出");
    const oneOut = `${oneMissing.stdout}\n${oneMissing.stderr}`;
    assert.match(oneOut, /BLOGX_REGISTRY_PASSWORD/);
    assert.doesNotMatch(oneOut, /- BLOGX_REGISTRY_HOST\b/);

    // 3) HOST 误带协议头 https://
    writeFileSync(envFile, "", "utf8");
    const badHost = spawnSync(bash, ["-s"], {
      input: script,
      encoding: "utf8",
      env: {
        PATH: process.env.PATH,
        GITHUB_ENV: toPosixPath(envFile),
        BLOGX_REGISTRY_HOST: "https://registry.example.invalid",
        BLOGX_REGISTRY_NAMESPACE: "blogx",
        BLOGX_REGISTRY_USERNAME: "ci-bot",
        BLOGX_REGISTRY_PASSWORD: "secret-value",
      },
    });
    assert.notEqual(badHost.status, 0, "HOST 含 https:// 协议头时必须非零退出");

    // 3b) HOST 或 NAMESPACE 含换行符（防止污染 GITHUB_ENV）
    writeFileSync(envFile, "", "utf8");
    const newlineHost = spawnSync(bash, ["-s"], {
      input: script,
      encoding: "utf8",
      env: {
        PATH: process.env.PATH,
        GITHUB_ENV: toPosixPath(envFile),
        BLOGX_REGISTRY_HOST: "registry.example.invalid\nEVIL=1",
        BLOGX_REGISTRY_NAMESPACE: "blogx",
        BLOGX_REGISTRY_USERNAME: "ci-bot",
        BLOGX_REGISTRY_PASSWORD: "secret-value",
      },
    });
    assert.notEqual(newlineHost.status, 0, "HOST 含换行符时必须非零退出");

    // 4) 四个 Secret 齐全（含偶发首尾斜杠，自动规范化）
    writeFileSync(envFile, "", "utf8");
    const ok = spawnSync(bash, ["-s"], {
      input: script,
      encoding: "utf8",
      env: {
        PATH: process.env.PATH,
        GITHUB_ENV: toPosixPath(envFile),
        BLOGX_REGISTRY_HOST: "registry.example.invalid:5000/",
        BLOGX_REGISTRY_NAMESPACE: "/my-org/blogx/",
        BLOGX_REGISTRY_USERNAME: "ci-bot",
        BLOGX_REGISTRY_PASSWORD: "secret value",
      },
    });
    assert.equal(ok.status, 0, `有效 Secrets 应通过：${ok.stderr}`);
    const exported = parseKeyValueFile(envFile);
    assert.equal(exported.OCI_REGISTRY_HOST, "registry.example.invalid:5000");
    assert.equal(exported.OCI_REGISTRY_NAMESPACE, "my-org/blogx");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("detect 步骤：按服务路径过滤、swagger.json 联动双端、处理初始/强推/合并提交与手动触发", () => {
  const bash = resolveBash();
  const script = extractStepRun(readUtf8(workflowPath), "detect");
  const root = mkdtempSync(join(tmpdir(), "blogx-detect-test-"));
  const repo = join(root, "repo");
  const outFile = join(root, "github_output");
  mkdirSync(repo, { recursive: true });

  const git = (...args) => {
    const r = spawnSync("git", args, { cwd: repo, encoding: "utf8" });
    assert.equal(r.status, 0, `git ${args.join(" ")} 失败：${r.stderr}`);
    return r.stdout.trim();
  };
  const commitFiles = (files, msg) => {
    for (const [rel, content] of Object.entries(files)) {
      const full = join(repo, rel);
      mkdirSync(dirname(full), { recursive: true });
      writeFileSync(full, content, "utf8");
    }
    git("add", "-A");
    git("-c", "user.name=tester", "-c", "user.email=tester@example.invalid", "commit", "-m", msg);
    return git("rev-parse", "HEAD");
  };
  const runDetect = (envOverrides) => {
    writeFileSync(outFile, "", "utf8");
    const r = spawnSync(bash, ["-s"], {
      cwd: repo,
      input: script,
      encoding: "utf8",
      env: {
        PATH: process.env.PATH,
        GITHUB_OUTPUT: toPosixPath(outFile),
        GITHUB_EVENT_NAME: "push",
        INPUT_BUILD_SERVER: "true",
        INPUT_BUILD_WEB: "true",
        INPUT_BUILD_ADMIN: "true",
        ...envOverrides,
      },
    });
    assert.equal(r.status, 0, `detect 脚本失败：\nstdout=${r.stdout}\nstderr=${r.stderr}`);
    const kv = parseKeyValueFile(outFile);
    return {
      ...kv,
      images: JSON.parse(kv.matrix).include.map((item) => item.image),
      entries: JSON.parse(kv.matrix).include,
    };
  };

  try {
    git("init", "-b", "main");
    git("config", "core.autocrlf", "false");

    const c0 = commitFiles(
      {
        "README.md": "init\n",
        "backend/main.go": "package main\n",
        "backend/docs/swagger.json": "{}\n",
        "skills/scoring/SKILL.md": "v1\n",
        "deploy/docker/api/Dockerfile": "FROM scratch\n",
        "frontend/app/app.vue": "<template/>\n",
        "deploy/docker/web/Dockerfile": "FROM scratch\n",
        "frontend_admin/app/app.vue": "<template/>\n",
        "deploy/docker/admin/Dockerfile": "FROM scratch\n",
      },
      "initial",
    );

    // 初始分支推送（all-zeros before）
    const initPush = runDetect({
      BEFORE_SHA: "0000000000000000000000000000000000000000",
      HEAD_SHA: c0,
    });
    assert.deepEqual(initPush.images, ["blogx-server", "blogx-web", "blogx-admin"]);
    assert.equal(initPush.has_any, "true");
    assert.equal(initPush.short_sha, c0.slice(0, 7));

    // 纯文档改动
    const cDoc = commitFiles({ "README.md": "updated\n" }, "docs");
    const docRes = runDetect({ BEFORE_SHA: c0, HEAD_SHA: cDoc });
    assert.deepEqual(docRes.images, []);
    assert.equal(docRes.has_any, "false");

    // 仅后端源码（不含 swagger.json）
    const cBackend = commitFiles({ "backend/main.go": "package main // v2\n" }, "backend");
    assert.deepEqual(runDetect({ BEFORE_SHA: cDoc, HEAD_SHA: cBackend }).images, ["blogx-server"]);

    // 仅 skills/**（api/Dockerfile COPY skills）
    const cSkills = commitFiles({ "skills/scoring/SKILL.md": "v2\n" }, "skills");
    assert.deepEqual(runDetect({ BEFORE_SHA: cBackend, HEAD_SHA: cSkills }).images, ["blogx-server"]);

    // 仅 api Dockerfile
    const cApiDocker = commitFiles({ "deploy/docker/api/Dockerfile": "FROM alpine\n" }, "api-docker");
    assert.deepEqual(runDetect({ BEFORE_SHA: cSkills, HEAD_SHA: cApiDocker }).images, ["blogx-server"]);

    // 仅 backend/docs/swagger.json → 必须同时触发 server + web + admin（兼容 T12）
    const cSwagger = commitFiles({ "backend/docs/swagger.json": "{\"swagger\":\"2.0\"}\n" }, "swagger");
    assert.deepEqual(runDetect({ BEFORE_SHA: cApiDocker, HEAD_SHA: cSwagger }).images, [
      "blogx-server",
      "blogx-web",
      "blogx-admin",
    ]);

    // 仅读者站源码 / web Dockerfile
    const cWeb = commitFiles({ "frontend/app/app.vue": "<template>hi</template>\n" }, "web");
    assert.deepEqual(runDetect({ BEFORE_SHA: cSwagger, HEAD_SHA: cWeb }).images, ["blogx-web"]);
    const cWebDocker = commitFiles({ "deploy/docker/web/Dockerfile": "FROM node:22\n" }, "web-docker");
    assert.deepEqual(runDetect({ BEFORE_SHA: cWeb, HEAD_SHA: cWebDocker }).images, ["blogx-web"]);

    // 仅后台源码 / admin Dockerfile
    const cAdmin = commitFiles({ "frontend_admin/app/app.vue": "<template>admin</template>\n" }, "admin");
    assert.deepEqual(runDetect({ BEFORE_SHA: cWebDocker, HEAD_SHA: cAdmin }).images, ["blogx-admin"]);
    const cAdminDocker = commitFiles({ "deploy/docker/admin/Dockerfile": "FROM node:22\n" }, "admin-docker");
    assert.deepEqual(runDetect({ BEFORE_SHA: cAdmin, HEAD_SHA: cAdminDocker }).images, ["blogx-admin"]);

    // 强推导致 BEFORE_SHA 不存在于历史 → 保守全量构建三服务
    const forcePush = runDetect({
      BEFORE_SHA: "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
      HEAD_SHA: cAdminDocker,
    });
    assert.deepEqual(forcePush.images, ["blogx-server", "blogx-web", "blogx-admin"]);

    // 非 squash 合并提交（--no-ff）仅改读者站
    git("checkout", "-b", "feat-web");
    commitFiles({ "frontend/app/app.vue": "<template>merged</template>\n" }, "feat web");
    git("checkout", "main");
    git("-c", "user.name=tester", "-c", "user.email=tester@example.invalid", "merge", "--no-ff", "feat-web", "-m", "merge feat-web");
    const cMerge = git("rev-parse", "HEAD");
    assert.deepEqual(runDetect({ BEFORE_SHA: cAdminDocker, HEAD_SHA: cMerge }).images, ["blogx-web"]);

    // 文件从 frontend_admin 移出到 docs/（rename）：--no-renames 确保旧目录仍命中重建
    mkdirSync(join(repo, "docs"), { recursive: true });
    git("mv", "frontend_admin/app/app.vue", "docs/moved.vue");
    git("-c", "user.name=tester", "-c", "user.email=tester@example.invalid", "commit", "-m", "move out");
    const cMove = git("rev-parse", "HEAD");
    assert.deepEqual(runDetect({ BEFORE_SHA: cMerge, HEAD_SHA: cMove }).images, ["blogx-admin"]);

    // 含中文 UTF-8 文件名：core.quotepath=false 确保 git 不加双引号导致前缀漏匹配
    const cUtf8 = commitFiles({ "frontend/app/中文说明.txt": "hello\n" }, "utf8 path");
    assert.deepEqual(runDetect({ BEFORE_SHA: cMove, HEAD_SHA: cUtf8 }).images, ["blogx-web"]);

    // workflow_dispatch：单选 web
    const manualWeb = runDetect({
      GITHUB_EVENT_NAME: "workflow_dispatch",
      HEAD_SHA: cUtf8,
      INPUT_BUILD_SERVER: "false",
      INPUT_BUILD_WEB: "true",
      INPUT_BUILD_ADMIN: "false",
    });
    assert.deepEqual(manualWeb.images, ["blogx-web"]);
    assert.equal(manualWeb.entries[0].dockerfile, "deploy/docker/web/Dockerfile");
    assert.equal(manualWeb.has_any, "true");

    // workflow_dispatch：全不选
    const manualNone = runDetect({
      GITHUB_EVENT_NAME: "workflow_dispatch",
      HEAD_SHA: cMove,
      INPUT_BUILD_SERVER: "false",
      INPUT_BUILD_WEB: "false",
      INPUT_BUILD_ADMIN: "false",
    });
    assert.deepEqual(manualNone.images, []);
    assert.equal(manualNone.has_any, "false");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("production docker-compose.yml 支持 BLOGX_*_IMAGE 覆盖并保留离线 build 块", () => {
  const compose = readUtf8(composePath);

  assert.match(compose, /image:\s*\$\{BLOGX_SERVER_IMAGE:-blogx-server:production\}/);
  assert.match(compose, /image:\s*\$\{BLOGX_WEB_IMAGE:-blogx-web:production\}/);
  assert.match(compose, /image:\s*\$\{BLOGX_ADMIN_IMAGE:-blogx-admin:production\}/);
  assert.match(compose, /dockerfile:\s*deploy\/docker\/api\/Dockerfile/);
  assert.match(compose, /dockerfile:\s*deploy\/docker\/web\/Dockerfile/);
  assert.match(compose, /dockerfile:\s*deploy\/docker\/admin\/Dockerfile/);
});

test("production env.example 声明 BLOGX_*_IMAGE 并附 TCR 默认示例、ACR 切换与 sha 回滚说明", () => {
  const envExample = readUtf8(envExamplePath);

  assert.match(envExample, /^BLOGX_SERVER_IMAGE='blogx-server:production'$/m);
  assert.match(envExample, /^BLOGX_WEB_IMAGE='blogx-web:production'$/m);
  assert.match(envExample, /^BLOGX_ADMIN_IMAGE='blogx-admin:production'$/m);
  assert.match(envExample, /ccr\.ccs\.tencentyun\.com/, "env.example 应给腾讯云 TCR 默认示例");
  assert.match(envExample, /registry\.cn-[a-z0-9<>-]+\.aliyuncs\.com/, "env.example 应给阿里云 ACR 切换示例");
  assert.match(envExample, /:sha-/, "env.example 应给 sha-<7位> 精确回滚标签示例");
});

test("web/admin Dockerfile 在 pnpm install 之后、nuxt build 之前复制 swagger.json 并派生 openapi.d.ts（ADR-0003）", () => {
  const dockerignore = readUtf8(join(repoRoot, ".dockerignore"))
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith("#"));
  for (const forbidden of ["backend", "backend/", "backend/docs", "backend/docs/", "backend/docs/swagger.json", "swagger.json", "*.json"]) {
    assert.equal(
      dockerignore.includes(forbidden),
      false,
      `.dockerignore 禁止忽略 ${forbidden}（前端 Docker 构建需要 COPY backend/docs/swagger.json）`,
    );
  }

  for (const [app, rel] of [
    ["frontend", "deploy/docker/web/Dockerfile"],
    ["frontend_admin", "deploy/docker/admin/Dockerfile"],
  ]) {
    const content = readUtf8(join(repoRoot, rel));
    const lines = content
      .split("\n")
      .map((line) => line.trim())
      .filter((line) => line && !line.startsWith("#"))
      .join("\n");

    const copyManifestIdx = lines.indexOf(`COPY ${app}/package.json ${app}/pnpm-lock.yaml ./`);
    const installIdx = lines.indexOf("pnpm install --frozen-lockfile");
    const copyAppIdx = lines.indexOf(`COPY ${app} ./`);
    const copySwaggerIdx = lines.indexOf("COPY backend/docs/swagger.json /build/backend/docs/swagger.json");
    const genTypesIdx = lines.indexOf("RUN pnpm openapi:types");
    const buildIdx = lines.indexOf("RUN pnpm exec nuxt build");

    assert.ok(copyManifestIdx >= 0, `${rel} 缺少依赖清单 COPY`);
    assert.ok(installIdx > copyManifestIdx, `${rel} 必须先 COPY 依赖清单再 pnpm install`);
    assert.ok(copyAppIdx > installIdx, `${rel} 的全量源码 COPY 必须在 pnpm install 之后以保护依赖缓存层`);
    assert.ok(copySwaggerIdx > installIdx, `${rel} 的 COPY backend/docs/swagger.json 必须在 pnpm install 之后以保护依赖缓存层`);
    assert.ok(genTypesIdx > copySwaggerIdx, `${rel} 的 RUN pnpm openapi:types 必须在 COPY swagger.json 之后`);
    assert.ok(genTypesIdx > copyAppIdx, `${rel} 的 RUN pnpm openapi:types 必须在 COPY ${app} ./ 之后（避免被源码覆盖）`);
    assert.ok(buildIdx > genTypesIdx, `${rel} 的 RUN pnpm exec nuxt build 必须在 RUN pnpm openapi:types 之后`);
  }
});

test("双端 postinstall 在缺失 swagger.json 时静默跳过（兼容 Docker 依赖层），开发/校验脚本显式强制派生", () => {
  const bash = resolveBash();
  const root = mkdtempSync(join(tmpdir(), "blogx-openapi-hook-test-"));
  try {
    const emptyAppDir = join(root, "app");
    mkdirSync(emptyAppDir, { recursive: true });

    const requiredExplicit = {
      frontend: ["typecheck", "lint", "lint:fix", "test", "test:coverage", "test:watch"],
      frontend_admin: ["typecheck", "lint", "lint:fix", "test", "test:coverage", "test:watch", "generate", "preview"],
    };

    for (const app of ["frontend", "frontend_admin"]) {
      const pkg = JSON.parse(readUtf8(join(repoRoot, app, "package.json")));
      const postinstall = pkg.scripts?.postinstall || "";
      assert.match(postinstall, /swagger\.json/, `${app} postinstall 必须按 ../backend/docs/swagger.json 条件派生`);
      assert.match(postinstall, /&&\s*nuxt prepare\s*$/, `${app} postinstall 末尾必须保留 && nuxt prepare`);

      const guardCmd = postinstall.replace(/\s*&&\s*nuxt prepare\s*$/, "");
      const skipped = spawnSync(bash, ["-c", guardCmd], {
        cwd: emptyAppDir,
        encoding: "utf8",
        env: { PATH: process.env.PATH },
      });
      assert.equal(
        skipped.status,
        0,
        `${app} postinstall 在无 ../backend/docs/swagger.json 与无 scripts/ 的 Docker 依赖层应退出 0：\nstdout=${skipped.stdout}\nstderr=${skipped.stderr}`,
      );

      for (const name of requiredExplicit[app]) {
        const script = pkg.scripts?.[name] || "";
        assert.match(
          script,
          /^openapi-typescript \.\.\/backend\/docs\/swagger\.json -o app\/types\/openapi\.d\.ts && /,
          `${app} scripts.${name} 必须显式前置派生 openapi.d.ts（不得依赖 pnpm v10 默认关闭的 pre* 钩子）`,
        );
      }

      const runEnv = join(repoRoot, app, "scripts", "run-env.mjs");
      const missingSwagger = spawnSync(process.execPath, [runEnv, "production", "build"], {
        cwd: emptyAppDir,
        encoding: "utf8",
      });
      assert.notEqual(
        missingSwagger.status,
        0,
        `${app}/scripts/run-env.mjs 在缺失 ../backend/docs/swagger.json 时必须立即非零失败`,
      );
      assert.match(
        `${missingSwagger.stdout}\n${missingSwagger.stderr}`,
        /swagger\.json/,
        `${app}/scripts/run-env.mjs 报错应明确指出缺少 swagger.json`,
      );
    }
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
