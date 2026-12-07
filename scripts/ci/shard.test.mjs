// CI 后端分片器与服务探测器的行为用例（node --test，零外部依赖）。
// 接缝：scripts/ci/shard.mjs 的 CLI（stdin 包列表 → stdout 文本 / --json）。
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = join(here, "..", "..");
const shardBin = join(here, "shard.mjs");

function runShard(args, stdin = "") {
  return spawnSync(process.execPath, [shardBin, ...args], {
    cwd: repoRoot,
    input: stdin,
    encoding: "utf8",
    timeout: 15000,
  });
}

test("全部分片并集严格等于去重输入集合且两两不交、忽略注释与空行", () => {
  const input = [
    "# 注释行应被忽略",
    "",
    "myblogx/pkg/z",
    "myblogx/pkg/a",
    "myblogx/pkg/m",
    "myblogx/pkg/a", // 重复项应去重
    "myblogx/pkg/b",
    "myblogx/pkg/c",
    "myblogx/pkg/d",
    "myblogx/pkg/e",
  ].join("\n");

  const expected = [
    "myblogx/pkg/a",
    "myblogx/pkg/b",
    "myblogx/pkg/c",
    "myblogx/pkg/d",
    "myblogx/pkg/e",
    "myblogx/pkg/m",
    "myblogx/pkg/z",
  ];

  const seen = new Set();
  for (let s = 1; s <= 3; s++) {
    const r = runShard(["--shard", String(s), "--total", "3"], input);
    assert.equal(r.status, 0, r.stderr);
    const lines = r.stdout.trim().split(/\r?\n/).filter(Boolean);
    assert.ok(lines.length > 0, `分片 ${s} 不应为空`);
    for (const pkg of lines) {
      assert.equal(seen.has(pkg), false, `包 ${pkg} 重复出现在多个分片`);
      seen.add(pkg);
    }
  }
  assert.deepEqual([...seen].sort(), expected);
});

test("输入顺序打乱后每个分片输出完全一致（确定性）", () => {
  const a = ["myblogx/p1", "myblogx/p2", "myblogx/p3", "myblogx/p4", "myblogx/p5", "myblogx/p6"];
  const b = [...a].reverse();
  for (let s = 1; s <= 3; s++) {
    const r1 = runShard(["--shard", String(s), "--total", "3"], a.join("\n"));
    const r2 = runShard(["--shard", String(s), "--total", "3"], b.join("\n"));
    assert.equal(r1.status, 0, r1.stderr);
    assert.equal(r2.status, 0, r2.stderr);
    assert.equal(r1.stdout, r2.stdout);
  }
});

test("非法参数、空输入与分片数大于包数必须非零失败（不静默通过）", () => {
  assert.notEqual(runShard(["--shard", "1", "--total", "2"], "").status, 0);
  assert.notEqual(runShard(["--shard", "1", "--total", "2"], "# only comment\n\n").status, 0);
  assert.notEqual(runShard(["--shard", "0", "--total", "2"], "myblogx/a\nmyblogx/b\n").status, 0);
  assert.notEqual(runShard(["--shard", "3", "--total", "2"], "myblogx/a\nmyblogx/b\n").status, 0);
  assert.notEqual(runShard(["--shard", "2", "--total", "3"], "myblogx/a\nmyblogx/b\n").status, 0);
  assert.notEqual(runShard(["--shard", "3", "--total", "3"], "myblogx/a\nmyblogx/b\n").status, 0);
  assert.notEqual(runShard(["--unknown"], "myblogx/a\n").status, 0);
});

test("按 --weights 权重执行 LPT 装箱：重包分散到不同分片，总权重均衡", () => {
  const dir = mkdtempSync(join(tmpdir(), "blogx-ci-shard-"));
  try {
    const wf = join(dir, "weights.json");
    writeFileSync(
      wf,
      JSON.stringify({
        "myblogx/heavy1": 21,
        "myblogx/heavy2": 20,
        "myblogx/heavy3": 18,
        "myblogx/mid1": 10,
        "myblogx/mid2": 9,
        "myblogx/mid3": 8,
      }),
    );
    const input = [
      "myblogx/heavy1",
      "myblogx/heavy2",
      "myblogx/heavy3",
      "myblogx/mid1",
      "myblogx/mid2",
      "myblogx/mid3",
    ].join("\n");

    const shards = [1, 2, 3].map((s) => {
      const r = runShard(["--shard", String(s), "--total", "3", "--weights", wf, "--json"], input);
      assert.equal(r.status, 0, r.stderr);
      return JSON.parse(r.stdout);
    });

    // 3 个重包必须落在 3 个不同分片：21+8=29, 20+9=29, 18+10=28
    const heavyBins = ["myblogx/heavy1", "myblogx/heavy2", "myblogx/heavy3"].map((h) =>
      shards.findIndex((s) => s.selected.includes(h)),
    );
    assert.equal(new Set(heavyBins).size, 3, `重包未分散：${JSON.stringify(shards)}`);
    assert.deepEqual(
      shards.map((s) => s.estimatedWeightSec).sort((a, b) => a - b),
      [28, 29, 29],
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("内置默认权重将真实仓库 3 个 ClickHouse 包分散到 3 个不同集成片，2 个竞态 CH 包分散到 2 个不同竞态片", () => {
  const chPkgs = [
    "myblogx/internal/analytics/adapter/clickhouse",
    "myblogx/internal/platform/log/writer",
    "myblogx/internal/platform/log/persist",
  ];
  const intInput = [
    ...chPkgs,
    "myblogx/internal/article/adapter/mysql",
    "myblogx/internal/article/adapter/http",
    "myblogx/app",
    "myblogx/internal/platform/mysql/ddl",
    "myblogx/internal/platform/redis/redis_ai_run",
  ].join("\n");

  const intShards = [1, 2, 3, 4, 5, 6].map((s) => {
    const r = runShard(["--shard", String(s), "--total", "6", "--mode", "integration", "--json"], intInput);
    assert.equal(r.status, 0, r.stderr);
    return JSON.parse(r.stdout);
  });
  const chBins = chPkgs.map((p) => intShards.findIndex((s) => s.selected.includes(p)));
  assert.equal(new Set(chBins).size, 3, "3 个 ClickHouse 包必须分到不同分片，避免并发 TRUNCATE 冲突与串行拉镜");

  // myblogx/app 与 article/mysql 也各自独立，不与 CH 包堆在同一片
  const appBin = intShards.findIndex((s) => s.selected.includes("myblogx/app"));
  assert.equal(chBins.includes(appBin), false, "myblogx/app（ES）不应与 ClickHouse 包堆在同一片");

  const raceList = spawnSync("node", ["-e", "process.stdout.write(require('fs').readFileSync('scripts/ci-race-packages.txt','utf8'))"], {
    cwd: repoRoot,
    encoding: "utf8",
  }).stdout;
  const raceShards = [1, 2].map((s) => {
    const r = runShard(["--shard", String(s), "--total", "2", "--mode", "race", "--json"], raceList);
    assert.equal(r.status, 0, r.stderr);
    return JSON.parse(r.stdout);
  });
  const writerBin = raceShards.findIndex((s) => s.selected.includes("myblogx/internal/platform/log/writer"));
  const persistBin = raceShards.findIndex((s) => s.selected.includes("myblogx/internal/platform/log/persist"));
  assert.notEqual(writerBin, persistBin, "竞态分片中 writer 与 persist（均用 ClickHouse）必须分片隔离");
});

test("--backend-dir 精确识别直连与传递容器依赖、忽略注释，并把 selected 无漏无重切为 unit / fastService / esService", () => {
  const dir = mkdtempSync(join(tmpdir(), "blogx-ci-svc-"));
  try {
    mkdirSync(join(dir, "pkg", "unit"), { recursive: true });
    mkdirSync(join(dir, "pkg", "commentonly"), { recursive: true });
    mkdirSync(join(dir, "pkg", "helper"), { recursive: true });
    mkdirSync(join(dir, "pkg", "indirect"), { recursive: true });
    mkdirSync(join(dir, "pkg", "esapp"), { recursive: true });
    mkdirSync(join(dir, "pkg", "chpkg"), { recursive: true });
    mkdirSync(join(dir, "pkg", "redispkg"), { recursive: true });
    mkdirSync(join(dir, "internal", "testkit", "mysqlcontainer"), { recursive: true });

    writeFileSync(join(dir, "go.mod"), "module myblogx\n\ngo 1.25.1\n");
    writeFileSync(join(dir, "pkg", "unit", "a_test.go"), 'package unit\nimport "testing"\nfunc TestA(t *testing.T) {}\n');
    writeFileSync(
      join(dir, "pkg", "commentonly", "c_test.go"),
      'package commentonly\n// 注释里提到 myblogx/internal/testkit/mysqlcontainer 不算依赖\n/* 块注释 "myblogx/internal/testkit/escontainer" */\nimport "testing"\n',
    );
    writeFileSync(
      join(dir, "pkg", "helper", "h.go"),
      'package helper\nimport (\n  _ "myblogx/internal/testkit/mysqlcontainer"\n)\n',
    );
    writeFileSync(
      join(dir, "pkg", "indirect", "i_test.go"),
      'package indirect\nimport "myblogx/pkg/helper"\nvar _ = 1\n',
    );
    writeFileSync(
      join(dir, "pkg", "esapp", "e_test.go"),
      'package esapp\nimport (\n  "myblogx/internal/testkit/mysqlcontainer"\n  "myblogx/internal/testkit/escontainer"\n)\n',
    );
    writeFileSync(
      join(dir, "pkg", "chpkg", "ch_test.go"),
      'package chpkg\nimport ch "myblogx/internal/testkit/chcontainer"\n',
    );
    writeFileSync(
      join(dir, "pkg", "redispkg", "r_test.go"),
      'package redispkg\nimport "myblogx/internal/testkit/rediscontainer"\n',
    );
    writeFileSync(
      join(dir, "internal", "testkit", "mysqlcontainer", "m_test.go"),
      'package mysqlcontainer\nimport "testing"\n',
    );

    const pkgs = [
      "myblogx/pkg/unit",
      "myblogx/pkg/commentonly",
      "myblogx/pkg/helper",
      "myblogx/pkg/indirect",
      "myblogx/pkg/esapp",
      "myblogx/pkg/chpkg",
      "myblogx/pkg/redispkg",
      "myblogx/internal/testkit/mysqlcontainer",
    ];
    const r = runShard(["--shard", "1", "--total", "1", "--backend-dir", dir, "--json"], pkgs.join("\n"));
    assert.equal(r.status, 0, r.stderr);
    const out = JSON.parse(r.stdout);

    assert.deepEqual(out.services.mysql, [
      "myblogx/internal/testkit/mysqlcontainer",
      "myblogx/pkg/esapp",
      "myblogx/pkg/indirect",
    ]);
    assert.deepEqual(out.services.elasticsearch, ["myblogx/pkg/esapp"]);
    assert.deepEqual(out.services.clickhouse, ["myblogx/pkg/chpkg"]);
    assert.deepEqual(out.services.redis, ["myblogx/pkg/redispkg"]);

    assert.deepEqual(out.batches.unit, [
      "myblogx/pkg/commentonly",
      "myblogx/pkg/helper",
      "myblogx/pkg/unit",
    ]);
    assert.deepEqual(out.batches.fastService, [
      "myblogx/internal/testkit/mysqlcontainer",
      "myblogx/pkg/chpkg",
      "myblogx/pkg/indirect",
      "myblogx/pkg/redispkg",
    ]);
    assert.deepEqual(out.batches.esService, ["myblogx/pkg/esapp"]);

    const union = [...out.batches.unit, ...out.batches.fastService, ...out.batches.esService];
    assert.equal(union.length, out.selected.length, "批次间不得重复");
    assert.deepEqual(union.sort(), out.selected);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("真实仓库 backend/ 服务探测：仅 myblogx/app 需要 Elasticsearch，仅 3 个包需要 ClickHouse，仅 1 个包需要 Redis", () => {
  const sample = [
    "myblogx/app",
    "myblogx/internal/platform/mysql",
    "myblogx/internal/platform/mysql/ddl",
    "myblogx/internal/analytics/adapter/clickhouse",
    "myblogx/internal/platform/log/persist",
    "myblogx/internal/platform/log/writer",
    "myblogx/internal/platform/redis/redis_ai_run",
    "myblogx/internal/testkit/mysqlcontainer",
  ];
  const r = runShard(
    ["--shard", "1", "--total", "1", "--backend-dir", join(repoRoot, "backend"), "--json"],
    sample.join("\n"),
  );
  assert.equal(r.status, 0, r.stderr);
  const out = JSON.parse(r.stdout);
  assert.deepEqual(out.services.elasticsearch, ["myblogx/app"]);
  assert.deepEqual(out.services.clickhouse, [
    "myblogx/internal/analytics/adapter/clickhouse",
    "myblogx/internal/platform/log/persist",
    "myblogx/internal/platform/log/writer",
  ]);
  assert.deepEqual(out.services.redis, ["myblogx/internal/platform/redis/redis_ai_run"]);
  assert.deepEqual(out.services.mysql, [
    "myblogx/app",
    "myblogx/internal/platform/mysql/ddl",
    "myblogx/internal/testkit/mysqlcontainer",
  ]);
});
