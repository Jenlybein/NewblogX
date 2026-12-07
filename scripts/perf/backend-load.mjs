#!/usr/bin/env node
/**
 * 后端核心 HTTP 读路径本地压测与固定种子夹具脚本（Spec #560 / T18 / #578）。
 *
 * 设计约束：
 * 1. 零第三方依赖（仅 Node 标准库），纯 ESM。
 * 2. 严格禁止任何非 localhost 目标（仅放行 localhost / 127.0.0.1 / [::1]），
 *    从机制上保证永远不会误打生产站或任意公网/局域网主机。
 * 3. 固定随机种子（默认 560）生成可复现夹具与幂等 SQL（匹配 schema.sql 真实列），
 *    用于 deploy/compose/local 真 MySQL + Redis + ES 压测。
 * 4. 支持 --self-test（零外部依赖全链路自检，含本地 loopback stub server）与 --dry-run。
 */

import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import { performance } from "node:perf_hooks";
import { fileURLToPath } from "node:url";

const ALLOWED_LOCAL_HOSTS = new Set(["localhost", "127.0.0.1", "::1", "[::1]"]);

const DEFAULT_CONFIG = Object.freeze({
  base: "http://127.0.0.1:8080",
  seed: 560,
  concurrency: 8,
  requests: 200,
  warmup: 16,
  timeoutMs: 10000,
  seedArticles: 50,
  seedRootComments: 8,
  seedRepliesPerRoot: 6,
  keyword: "",
  articleId: "",
  rootCommentId: "",
  outDir: "",
  emitSeedSql: "",
  dryRun: false,
  selfTest: false,
  help: false,
});

const TOPICS = Object.freeze([
  { slug: "go-runtime", title: "Go 调度器与内存分配器深潜", keyword: "Go 调度器", categoryIdx: 0 },
  { slug: "mysql-innodb", title: "MySQL InnoDB 联合索引与回表代价分析", keyword: "联合索引", categoryIdx: 1 },
  { slug: "redis-pipeline", title: "Redis Pipeline 与计数账本一致性实践", keyword: "Pipeline", categoryIdx: 2 },
  { slug: "es-projection", title: "Elasticsearch 搜索投影与高亮切片优化", keyword: "Elasticsearch", categoryIdx: 3 },
  { slug: "markdown-ast", title: "Goldmark AST 单遍遍历与安全清洗", keyword: "Goldmark", categoryIdx: 0 },
  { slug: "nuxt-hydration", title: "Nuxt SSR 水合与首屏关键路径拆解", keyword: "Nuxt SSR", categoryIdx: 4 },
]);

const CATEGORIES = Object.freeze([
  "后端架构",
  "数据库与存储",
  "缓存与并发",
  "搜索与检索",
  "前端工程",
]);

/**
 * 强校验目标 URL 必须为本机环回地址（localhost / 127.0.0.1 / ::1），
 * 禁止一切公网域名、子域名、0.0.0.0、内网段与非 HTTP(S) 协议。
 */
export function assertLocalhostTarget(rawUrl) {
  if (typeof rawUrl !== "string" || rawUrl.trim() === "") {
    throw new Error("Refused target URL: empty URL");
  }
  let parsed;
  try {
    parsed = new URL(rawUrl.trim());
  } catch {
    throw new Error(`Refused target URL: invalid URL "${rawUrl}"`);
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new Error(`Refused target URL: unsupported protocol "${parsed.protocol}" (only http/https allowed)`);
  }
  if (parsed.username !== "" || parsed.password !== "") {
    throw new Error("Refused target URL: embedded credentials are not allowed");
  }
  const host = parsed.hostname.toLowerCase();
  if (!ALLOWED_LOCAL_HOSTS.has(host)) {
    throw new Error(
      `Refused non-localhost target "${rawUrl}" (hostname="${host}"). ` +
        `This load harness ONLY targets localhost / 127.0.0.1 / [::1] and strictly refuses production or remote hosts.`
    );
  }
  return parsed.origin;
}

/**
 * Mulberry32 确定性伪随机数生成器，保证相同 seed 在任何机器生成逐字节一致的夹具。
 */
export function createSeededRng(seed) {
  let state = (Number(seed) >>> 0) || 1;
  return function nextFloat() {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function sqlEscape(value) {
  return String(value)
    .replaceAll("\\", "\\\\")
    .replaceAll("'", "\\'")
    .replaceAll("\n", "\\n")
    .replaceAll("\r", "\\r");
}

/**
 * 生成固定种子夹具数据集（ID 落在 950000000+ 独立测试号段，避免与正常业务 ID 冲突）。
 */
export function generateSeedDataset(options = {}) {
  const seed = Number.isInteger(options.seed) ? options.seed : DEFAULT_CONFIG.seed;
  const articleCount = Number.isInteger(options.articles) ? options.articles : DEFAULT_CONFIG.seedArticles;
  const rootCommentsPerTopArticle = Number.isInteger(options.rootComments)
    ? options.rootComments
    : DEFAULT_CONFIG.seedRootComments;
  const repliesPerRoot = Number.isInteger(options.repliesPerRoot)
    ? options.repliesPerRoot
    : DEFAULT_CONFIG.seedRepliesPerRoot;

  const rng = createSeededRng(seed);
  const idBase = 950_000_000n + BigInt((seed >>> 0) % 1000) * 100_000n;

  const authorId = idBase + 1n;
  const categories = CATEGORIES.map((title, idx) => ({
    id: idBase + 100n + BigInt(idx + 1),
    title: `${title}-bench-${seed}`,
    userId: authorId,
  }));

  const articles = [];
  const baseEpochMs = Date.UTC(2026, 0, 1, 0, 0, 0);
  for (let i = 0; i < articleCount; i++) {
    const topic = TOPICS[Math.floor(rng() * TOPICS.length)];
    const cat = categories[topic.categoryIdx % categories.length];
    const id = idBase + 1_000n + BigInt(i + 1);
    const createdAt = new Date(baseEpochMs + i * 3_600_000).toISOString().slice(0, 23).replace("T", " ");
    const viewCount = 50 + Math.floor(rng() * 5000);
    const diggCount = Math.floor(rng() * 300);
    const favorCount = Math.floor(rng() * 120);
    const sectionCount = 4 + Math.floor(rng() * 6);
    const sections = [];
    for (let s = 1; s <= sectionCount; s++) {
      sections.push(
        `## 第 ${s} 节：${topic.keyword} 关键路径拆解 (#${i + 1})\n\n` +
          `在固定种子 ${seed} 的基准文章中，我们记录了 ${topic.title} 在并发读场景下的延迟分布、分配次数与索引命中情况。\n\n` +
          "```go\n" +
          `func benchSample_${i + 1}_${s}(n int) int { return n * ${s + 1} }\n` +
          "```\n"
      );
    }
    const content = `# ${topic.title}（压测样本 #${i + 1}）\n\n` + sections.join("\n");
    articles.push({
      id,
      title: `[bench-${seed}] ${topic.title} #${i + 1}`,
      abstract: `固定种子 ${seed} 基准文章 #${i + 1}，主题：${topic.keyword}。`,
      content,
      categoryId: cat.id,
      cover: `/uploads/bench/cover-${(i % 5) + 1}.jpg`,
      authorId,
      viewCount,
      diggCount,
      commentCount: i < 5 ? rootCommentsPerTopArticle * (1 + repliesPerRoot) : 0,
      favorCount,
      createdAt,
      keyword: topic.keyword,
    });
  }

  const hotTops = articles.slice(0, Math.min(5, articles.length)).map((a, idx) => ({
    id: idBase + 5_000n + BigInt(idx + 1),
    articleId: a.id,
    sortOrder: idx + 1,
  }));

  const comments = [];
  let nextCommentSeq = 1n;
  for (let aIdx = 0; aIdx < Math.min(5, articles.length); aIdx++) {
    const art = articles[aIdx];
    for (let r = 0; r < rootCommentsPerTopArticle; r++) {
      const rootId = idBase + 10_000n + nextCommentSeq++;
      const rootTime = new Date(baseEpochMs + 86_400_000 + Number(nextCommentSeq) * 60_000)
        .toISOString()
        .slice(0, 23)
        .replace("T", " ");
      comments.push({
        id: rootId,
        articleId: art.id,
        userId: authorId,
        replyId: null,
        rootId: 0n,
        replyCount: repliesPerRoot,
        diggCount: Math.floor(rng() * 40),
        content: `固定种子 ${seed} 一级评论 #${r + 1}：实测 ${art.keyword} 读路径延迟。`,
        createdAt: rootTime,
      });
      for (let k = 0; k < repliesPerRoot; k++) {
        const replyId = idBase + 10_000n + nextCommentSeq++;
        const replyTime = new Date(baseEpochMs + 86_400_000 + Number(nextCommentSeq) * 60_000)
          .toISOString()
          .slice(0, 23)
          .replace("T", " ");
        comments.push({
          id: replyId,
          articleId: art.id,
          userId: authorId,
          replyId: rootId,
          rootId,
          replyCount: 0,
          diggCount: Math.floor(rng() * 15),
          content: `固定种子 ${seed} 二级回复 #${k + 1}：补充压测复现口径。`,
          createdAt: replyTime,
        });
      }
    }
  }

  return {
    seed,
    author: {
      id: authorId,
      username: `bench_author_${seed}`,
      nickname: `BenchAuthor${seed}`,
      avatar: "/uploads/bench/avatar.png",
      email: `bench_${seed}@localhost.invalid`,
    },
    categories,
    articles,
    hotTops,
    comments,
    defaultKeyword: TOPICS[0].keyword,
    primaryArticleId: articles[0]?.id.toString() ?? "",
    primaryRootCommentId: comments.find((c) => c.rootId === 0n)?.id.toString() ?? "",
  };
}

/**
 * 输出幂等 MySQL 种子 SQL（INSERT IGNORE，严格对齐 backend/internal/platform/mysql/ddl/schema.sql）。
 * 注意：根评论的 reply_id 必须为 NULL（fk_comment_models_parent_model 外键约束）。
 */
export function renderSeedSQL(dataset) {
  const lines = [
    `-- Auto-generated deterministic benchmark seed (seed=${dataset.seed})`,
    `-- Target: deploy/compose/local MySQL ONLY (idempotent INSERT IGNORE; zero destructive DDL/DML)`,
    `SET NAMES utf8mb4;`,
    ``,
    `INSERT IGNORE INTO \`user_models\` (\`id\`, \`created_at\`, \`updated_at\`, \`username\`, \`nickname\`, \`avatar\`, \`abstract\`, \`register_source\`, \`password\`, \`email\`, \`status\`, \`token_version\`, \`role\`) VALUES`,
    `  (${dataset.author.id}, '2026-01-01 00:00:00.000', '2026-01-01 00:00:00.000', '${sqlEscape(dataset.author.username)}', '${sqlEscape(dataset.author.nickname)}', '${sqlEscape(dataset.author.avatar)}', 'benchmark author', 1, '$2a$10$benchmarkplaceholderhash0000000000000000000000000000000', '${sqlEscape(dataset.author.email)}', 1, 1, 1);`,
    ``,
    `INSERT IGNORE INTO \`category_models\` (\`id\`, \`created_at\`, \`updated_at\`, \`title\`, \`user_id\`) VALUES`,
    ...dataset.categories.map(
      (c, idx) =>
        `  (${c.id}, '2026-01-01 00:00:00.000', '2026-01-01 00:00:00.000', '${sqlEscape(c.title)}', ${c.userId})${idx === dataset.categories.length - 1 ? ";" : ","}`
    ),
    ``,
    `INSERT IGNORE INTO \`article_models\` (\`id\`, \`created_at\`, \`updated_at\`, \`title\`, \`abstract\`, \`content\`, \`category_id\`, \`cover\`, \`author_id\`, \`view_count\`, \`digg_count\`, \`comment_count\`, \`favor_count\`, \`comments_toggle\`, \`publish_status\`, \`visibility_status\`) VALUES`,
    ...dataset.articles.map(
      (a, idx) =>
        `  (${a.id}, '${a.createdAt}', '${a.createdAt}', '${sqlEscape(a.title)}', '${sqlEscape(a.abstract)}', '${sqlEscape(a.content)}', ${a.categoryId}, '${sqlEscape(a.cover)}', ${a.authorId}, ${a.viewCount}, ${a.diggCount}, ${a.commentCount}, ${a.favorCount}, 1, 3, 'visible')${idx === dataset.articles.length - 1 ? ";" : ","}`
    ),
    ``,
    `INSERT IGNORE INTO \`article_hot_top_models\` (\`id\`, \`created_at\`, \`updated_at\`, \`article_id\`, \`sort_order\`) VALUES`,
    ...dataset.hotTops.map(
      (h, idx) =>
        `  (${h.id}, '2026-01-01 00:00:00.000', '2026-01-01 00:00:00.000', ${h.articleId}, ${h.sortOrder})${idx === dataset.hotTops.length - 1 ? ";" : ","}`
    ),
    ``,
    `INSERT IGNORE INTO \`comment_models\` (\`id\`, \`created_at\`, \`updated_at\`, \`content\`, \`user_id\`, \`user_nickname\`, \`user_avatar\`, \`article_id\`, \`reply_id\`, \`reply_user_id\`, \`reply_user_nickname\`, \`root_id\`, \`digg_count\`, \`reply_count\`, \`status\`) VALUES`,
    ...dataset.comments.map((c, idx) => {
      const replyIdSql = c.replyId === null ? "NULL" : c.replyId.toString();
      const replyUserIdSql = c.replyId === null ? "0" : dataset.author.id.toString();
      const replyNickSql = c.replyId === null ? "''" : `'${sqlEscape(dataset.author.nickname)}'`;
      return `  (${c.id}, '${c.createdAt}', '${c.createdAt}', '${sqlEscape(c.content)}', ${c.userId}, '${sqlEscape(dataset.author.nickname)}', '${sqlEscape(dataset.author.avatar)}', ${c.articleId}, ${replyIdSql}, ${replyUserIdSql}, ${replyNickSql}, ${c.rootId}, ${c.diggCount}, ${c.replyCount}, 2)${idx === dataset.comments.length - 1 ? ";" : ","}`;
    }),
    ``,
  ];
  return lines.join("\n");
}

/**
 * 最近秩百分位数（nearest-rank），输入不需要预排序。
 */
export function percentile(values, p) {
  if (!Array.isArray(values) || values.length === 0) {
    return 0;
  }
  const sorted = [...values].sort((a, b) => a - b);
  const rank = Math.min(sorted.length, Math.max(1, Math.ceil((p / 100) * sorted.length)));
  return sorted[rank - 1];
}

export function computeStats(latenciesMs, totalMs, succeeded, errors, totalBytes) {
  const totalRequests = succeeded + errors;
  const sorted = [...latenciesMs].sort((a, b) => a - b);
  const safeTotalMs = Math.max(totalMs, 0.001);
  return {
    requests: totalRequests,
    succeeded,
    errors,
    errorRatePct: totalRequests === 0 ? 0 : round2((errors / totalRequests) * 100),
    totalMs: round2(totalMs),
    qps: round2((succeeded / safeTotalMs) * 1000),
    minMs: sorted.length === 0 ? 0 : round2(sorted[0]),
    p50Ms: round2(percentile(sorted, 50)),
    p95Ms: round2(percentile(sorted, 95)),
    p99Ms: round2(percentile(sorted, 99)),
    maxMs: sorted.length === 0 ? 0 : round2(sorted[sorted.length - 1]),
    avgBytes: succeeded === 0 ? 0 : Math.round(totalBytes / succeeded),
  };
}

function round2(n) {
  return Math.round(n * 100) / 100;
}

async function fetchJsonChecked(url, timeoutMs) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  const started = performance.now();
  try {
    const resp = await fetch(url, {
      method: "GET",
      headers: { Accept: "application/json" },
      signal: controller.signal,
    });
    const text = await resp.text();
    const elapsedMs = performance.now() - started;
    const bytes = Buffer.byteLength(text, "utf8");
    if (resp.status !== 200) {
      return { ok: false, elapsedMs, bytes, reason: `HTTP ${resp.status}` };
    }
    let body;
    try {
      body = JSON.parse(text);
    } catch {
      return { ok: false, elapsedMs, bytes, reason: "invalid JSON" };
    }
    if (body && typeof body === "object" && "code" in body && body.code !== 0) {
      return { ok: false, elapsedMs, bytes, reason: `API code=${body.code}` };
    }
    return { ok: true, elapsedMs, bytes, body };
  } catch (err) {
    const elapsedMs = performance.now() - started;
    return { ok: false, elapsedMs, bytes: 0, reason: err instanceof Error ? err.message : String(err) };
  } finally {
    clearTimeout(timer);
  }
}

export async function runScenario(scenario, config) {
  const warmup = Math.max(0, config.warmup);
  const requests = Math.max(1, config.requests);
  const concurrency = Math.max(1, Math.min(config.concurrency, requests));

  for (let i = 0; i < warmup; i++) {
    await fetchJsonChecked(scenario.buildUrl(i), config.timeoutMs);
  }

  let cursor = 0;
  let succeeded = 0;
  let errors = 0;
  let totalBytes = 0;
  const latencies = [];
  const sampleErrors = [];

  const startedAt = performance.now();
  async function worker() {
    while (true) {
      const idx = cursor++;
      if (idx >= requests) {
        return;
      }
      const res = await fetchJsonChecked(scenario.buildUrl(idx), config.timeoutMs);
      if (res.ok) {
        succeeded++;
        totalBytes += res.bytes;
        latencies.push(res.elapsedMs);
      } else {
        errors++;
        if (sampleErrors.length < 3) {
          sampleErrors.push(res.reason);
        }
      }
    }
  }

  await Promise.all(Array.from({ length: concurrency }, () => worker()));
  const totalMs = performance.now() - startedAt;

  return {
    name: scenario.name,
    label: scenario.label,
    endpointTemplate: scenario.endpointTemplate,
    ...computeStats(latencies, totalMs, succeeded, errors, totalBytes),
    sampleErrors,
  };
}

export function buildScenarios(origin, targets) {
  const encodedKey = encodeURIComponent(targets.keyword);
  const scenarios = [
    {
      name: "article_list",
      label: "公开文章列表（ES）",
      endpointTemplate: "GET /api/search/articles?type=1&page=1&limit=20&sort=1",
      buildUrl: () => `${origin}/api/search/articles?type=1&page=1&limit=20&sort=1`,
    },
    {
      name: "article_search",
      label: "关键词全文搜索（ES）",
      endpointTemplate: `GET /api/search/articles?type=1&page=1&limit=20&key=${targets.keyword}`,
      buildUrl: () => `${origin}/api/search/articles?type=1&page=1&limit=20&key=${encodedKey}`,
    },
    {
      name: "article_hot_top",
      label: "首页热门置顶（MySQL+Redis）",
      endpointTemplate: "GET /api/articles/hot-top",
      buildUrl: () => `${origin}/api/articles/hot-top`,
    },
  ];

  if (targets.articleIds.length > 0) {
    scenarios.push({
      name: "article_detail",
      label: "公开文章详情（MySQL+Redis+图片批次解析）",
      endpointTemplate: `GET /api/articles/${targets.articleIds[0]}`,
      buildUrl: (i) => `${origin}/api/articles/${targets.articleIds[i % targets.articleIds.length]}`,
    });
    scenarios.push({
      name: "comment_root",
      label: "文章一级评论列表（MySQL+Redis）",
      endpointTemplate: `GET /api/comments?article_id=${targets.articleIds[0]}&page=1&limit=20`,
      buildUrl: (i) =>
        `${origin}/api/comments?article_id=${targets.articleIds[i % targets.articleIds.length]}&page=1&limit=20`,
    });
  }

  if (targets.articleIds.length > 0 && targets.rootCommentId) {
    scenarios.push({
      name: "comment_replies",
      label: "评论二级回复列表（MySQL+单批 Redis 计数）",
      endpointTemplate: `GET /api/comments/replies?article_id=${targets.articleIds[0]}&root_id=${targets.rootCommentId}&page=1&limit=20`,
      buildUrl: () =>
        `${origin}/api/comments/replies?article_id=${targets.articleIds[0]}&root_id=${targets.rootCommentId}&page=1&limit=20`,
    });
  }

  return scenarios;
}

async function discoverLiveTargets(origin, config, dataset) {
  const healthRes = await fetch(`${origin}/health`, { method: "GET" }).catch((err) => {
    throw new Error(
      `Health check failed at ${origin}/health (${err instanceof Error ? err.message : String(err)}). ` +
        `Start deploy/compose/local first.`
    );
  });
  if (healthRes.status !== 200) {
    throw new Error(`Health check at ${origin}/health returned HTTP ${healthRes.status}`);
  }

  const keyword = config.keyword || dataset.defaultKeyword;
  let articleIds = config.articleId ? [config.articleId] : [];

  if (articleIds.length === 0) {
    const listRes = await fetchJsonChecked(
      `${origin}/api/search/articles?type=1&page=1&limit=10&sort=1`,
      config.timeoutMs
    );
    const items = listRes.ok && Array.isArray(listRes.body?.data?.list) ? listRes.body.data.list : [];
    articleIds = items
      .map((item) => (item && item.id != null ? String(item.id) : ""))
      .filter((id) => id !== "");
  }

  let rootCommentId = config.rootCommentId || "";
  if (rootCommentId === "" && articleIds.length > 0) {
    for (const artId of articleIds.slice(0, 5)) {
      const commentRes = await fetchJsonChecked(
        `${origin}/api/comments?article_id=${artId}&page=1&limit=20`,
        config.timeoutMs
      );
      const list = commentRes.ok && Array.isArray(commentRes.body?.data?.list) ? commentRes.body.data.list : [];
      const withReplies = list.find((item) => item && item.id != null && Number(item.reply_count || 0) > 0);
      const chosen = withReplies || list.find((item) => item && item.id != null);
      if (chosen) {
        rootCommentId = String(chosen.id);
        articleIds = [artId, ...articleIds.filter((id) => id !== artId)];
        break;
      }
    }
  }

  return { keyword, articleIds, rootCommentId };
}

export function renderMarkdownReport(report) {
  const lines = [
    `### 本地真依赖 HTTP 读路径压测结果（seed=${report.meta.seed}）`,
    ``,
    `- 目标地址：\`${report.meta.base}\`（严格仅允许本机环回）`,
    `- 压测配置：并发 \`${report.meta.concurrency}\`、每场景预热 \`${report.meta.warmup}\` 次、采样 \`${report.meta.requests}\` 次`,
    `- 种子摘要：文章 ${report.meta.seedSummary.articles} 篇、置顶 ${report.meta.seedSummary.hotTops} 条、评论 ${report.meta.seedSummary.comments} 条`,
    ``,
    `| 场景 | 端点 | 成功/总数 | 错误率 | QPS | P50 (ms) | P95 (ms) | P99 (ms) | 平均响应 (B) |`,
    `| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |`,
    ...report.results.map(
      (r) =>
        `| ${r.label} | \`${r.endpointTemplate}\` | ${r.succeeded}/${r.requests} | ${r.errorRatePct.toFixed(2)}% | ${r.qps.toFixed(2)} | ${r.p50Ms.toFixed(2)} | ${r.p95Ms.toFixed(2)} | ${r.p99Ms.toFixed(2)} | ${r.avgBytes} |`
    ),
    ``,
  ];
  return lines.join("\n");
}

export function parseArgs(argv) {
  const cfg = { ...DEFAULT_CONFIG };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    const next = () => {
      if (i + 1 >= argv.length) {
        throw new Error(`Missing value for ${arg}`);
      }
      return argv[++i];
    };
    switch (arg) {
      case "--base":
        cfg.base = next();
        break;
      case "--seed":
        cfg.seed = Number.parseInt(next(), 10);
        break;
      case "--concurrency":
        cfg.concurrency = Number.parseInt(next(), 10);
        break;
      case "--requests":
        cfg.requests = Number.parseInt(next(), 10);
        break;
      case "--warmup":
        cfg.warmup = Number.parseInt(next(), 10);
        break;
      case "--timeout-ms":
        cfg.timeoutMs = Number.parseInt(next(), 10);
        break;
      case "--keyword":
        cfg.keyword = next();
        break;
      case "--article-id":
        cfg.articleId = next();
        break;
      case "--root-comment-id":
        cfg.rootCommentId = next();
        break;
      case "--out":
        cfg.outDir = next();
        break;
      case "--emit-seed-sql":
        cfg.emitSeedSql = next();
        break;
      case "--dry-run":
        cfg.dryRun = true;
        break;
      case "--self-test":
        cfg.selfTest = true;
        break;
      case "-h":
      case "--help":
        cfg.help = true;
        break;
      default:
        throw new Error(`Unknown option: ${arg}`);
    }
  }
  for (const [k, v] of [
    ["seed", cfg.seed],
    ["concurrency", cfg.concurrency],
    ["requests", cfg.requests],
    ["warmup", cfg.warmup],
    ["timeoutMs", cfg.timeoutMs],
  ]) {
    if (!Number.isInteger(v) || v < 0 || (k !== "warmup" && v === 0)) {
      throw new Error(`Invalid integer option --${k}: ${v}`);
    }
  }
  return cfg;
}

function printHelp() {
  process.stdout.write(
    [
      "Usage: node scripts/perf/backend-load.mjs [options]",
      "",
      "Options:",
      "  --base <url>             Localhost backend URL (default: http://127.0.0.1:8080)",
      "                           STRICTLY refuses non-localhost hosts.",
      "  --seed <int>             Deterministic PRNG seed (default: 560)",
      "  --concurrency <int>      Concurrent workers per scenario (default: 8)",
      "  --requests <int>         Measured requests per scenario (default: 200)",
      "  --warmup <int>           Warmup requests per scenario (default: 16)",
      "  --timeout-ms <int>       Per-request timeout ms (default: 10000)",
      "  --keyword <str>          Override search keyword",
      "  --article-id <id>        Override target article ID",
      "  --root-comment-id <id>   Override target root comment ID",
      "  --emit-seed-sql <file>   Write idempotent fixed-seed MySQL SQL file",
      "  --out <dir>              Write report.json and report.md into directory",
      "  --dry-run                Validate args & localhost guard and print plan only",
      "  --self-test              Run built-in unit + loopback stub integration tests",
      "  -h, --help               Show this help",
      "",
    ].join("\n")
  );
}

/**
 * 零外部依赖全链路自检：
 * 1) localhost 防线正反例（确保绝不会误打生产站）
 * 2) 固定种子夹具确定性 + schema.sql 对齐的 SQL 渲染
 * 3) P50 / P95 / P99 / QPS / 错误率精确统计
 * 4) 本地 127.0.0.1 临时 HTTP stub 端到端压测 + Markdown 报告渲染
 */
export async function runSelfTest() {
  // 1. Localhost guard: positive & negative cases
  for (const okUrl of [
    "http://127.0.0.1:8080",
    "http://localhost:8080",
    "http://localhost",
    "https://127.0.0.1:8443",
    "http://[::1]:8080",
  ]) {
    const origin = assertLocalhostTarget(okUrl);
    assert.ok(origin.startsWith("http"), `expected valid origin for ${okUrl}`);
  }
  for (const badUrl of [
    "",
    "not-a-url",
    "https://gentlybeing.cn",
    "http://gentlybeing.cn:8080",
    "http://10.0.0.1:8080",
    "http://192.168.1.20:8080",
    "http://0.0.0.0:8080",
    "http://localhost.evil.com",
    "http://api.localhost:8080",
    "http://user:pass@127.0.0.1:8080",
    "ftp://127.0.0.1:8080",
  ]) {
    assert.throws(() => assertLocalhostTarget(badUrl), /Refused/, `must refuse ${badUrl}`);
  }

  // 2. Deterministic fixed-seed dataset & SQL rendering
  const dsA = generateSeedDataset({ seed: 560, articles: 10, rootComments: 3, repliesPerRoot: 2 });
  const dsB = generateSeedDataset({ seed: 560, articles: 10, rootComments: 3, repliesPerRoot: 2 });
  const dsC = generateSeedDataset({ seed: 561, articles: 10, rootComments: 3, repliesPerRoot: 2 });
  const sqlA = renderSeedSQL(dsA);
  const sqlB = renderSeedSQL(dsB);
  const sqlC = renderSeedSQL(dsC);
  assert.equal(sqlA, sqlB, "same seed must produce byte-identical seed SQL");
  assert.notEqual(sqlA, sqlC, "different seed must produce different seed SQL");
  assert.match(sqlA, /INSERT IGNORE INTO `user_models`/);
  assert.match(sqlA, /INSERT IGNORE INTO `article_models`/);
  assert.match(sqlA, /INSERT IGNORE INTO `comment_models`/);
  assert.match(sqlA, /, NULL, 0, '', 0, /, "root comments must use reply_id=NULL for FK safety");
  assert.match(sqlA, /, 1, 3, 'visible'\)/, "seeded articles must be published (3) and visible");

  // 3. Percentile & stats math
  const sample100 = Array.from({ length: 100 }, (_, i) => 100 - i); // reversed 100..1
  assert.equal(percentile(sample100, 50), 50);
  assert.equal(percentile(sample100, 95), 95);
  assert.equal(percentile(sample100, 99), 99);
  const stats = computeStats([10, 20, 30, 40], 200, 4, 1, 4000);
  assert.equal(stats.requests, 5);
  assert.equal(stats.errorRatePct, 20);
  assert.equal(stats.qps, 20);
  assert.equal(stats.avgBytes, 1000);

  // 4. End-to-end loopback HTTP stub run
  const server = http.createServer((req, res) => {
    const reqUrl = new URL(req.url, "http://127.0.0.1");
    if (reqUrl.pathname === "/health") {
      res.writeHead(200);
      res.end("ok");
      return;
    }
    res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
    if (reqUrl.pathname === "/api/search/articles") {
      res.end(
        JSON.stringify({
          code: 0,
          msg: "成功",
          data: {
            list: dsA.articles.slice(0, 5).map((a) => ({ id: a.id.toString(), title: a.title })),
            total: dsA.articles.length,
          },
        })
      );
      return;
    }
    if (reqUrl.pathname === "/api/articles/hot-top") {
      res.end(JSON.stringify({ code: 0, msg: "成功", data: { list: dsA.hotTops.map((h) => ({ id: h.articleId.toString() })) } }));
      return;
    }
    if (reqUrl.pathname.startsWith("/api/articles/")) {
      const a = dsA.articles[0];
      res.end(JSON.stringify({ code: 0, msg: "成功", data: { id: a.id.toString(), title: a.title, content: a.content } }));
      return;
    }
    if (reqUrl.pathname === "/api/comments") {
      res.end(
        JSON.stringify({
          code: 0,
          msg: "成功",
          data: { list: [{ id: dsA.primaryRootCommentId, reply_count: 2 }] },
        })
      );
      return;
    }
    if (reqUrl.pathname === "/api/comments/replies") {
      res.end(JSON.stringify({ code: 0, msg: "成功", data: { root_id: dsA.primaryRootCommentId, list: [], has_more: false } }));
      return;
    }
    res.writeHead(404);
    res.end(JSON.stringify({ code: 1001, msg: "not found" }));
  });

  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  try {
    const { port } = server.address();
    const origin = assertLocalhostTarget(`http://127.0.0.1:${port}`);
    const testCfg = { ...DEFAULT_CONFIG, base: origin, seed: 560, concurrency: 4, requests: 20, warmup: 2 };
    const targets = await discoverLiveTargets(origin, testCfg, dsA);
    assert.equal(targets.articleIds[0], dsA.primaryArticleId);
    assert.equal(targets.rootCommentId, dsA.primaryRootCommentId);

    const scenarios = buildScenarios(origin, targets);
    assert.equal(scenarios.length, 6, "all 6 read-path scenarios must be scheduled");

    const results = [];
    for (const sc of scenarios) {
      const r = await runScenario(sc, testCfg);
      assert.equal(r.errors, 0, `scenario ${sc.name} had unexpected errors: ${r.sampleErrors.join(", ")}`);
      assert.equal(r.succeeded, 20);
      assert.ok(r.qps > 0);
      results.push(r);
    }

    const md = renderMarkdownReport({
      meta: {
        base: origin,
        seed: testCfg.seed,
        concurrency: testCfg.concurrency,
        warmup: testCfg.warmup,
        requests: testCfg.requests,
        seedSummary: { articles: dsA.articles.length, hotTops: dsA.hotTops.length, comments: dsA.comments.length },
      },
      results,
    });
    assert.match(md, /\| 公开文章列表（ES） \|/);
    assert.match(md, /\| 关键词全文搜索（ES） \|/);
    assert.match(md, /\| 首页热门置顶（MySQL\+Redis） \|/);
    assert.match(md, /\| 公开文章详情（MySQL\+Redis\+图片批次解析） \|/);
    assert.match(md, /\| 文章一级评论列表（MySQL\+Redis） \|/);
    assert.match(md, /\| 评论二级回复列表（MySQL\+单批 Redis 计数） \|/);
  } finally {
    await new Promise((resolve) => server.close(resolve));
  }

  process.stdout.write("backend-load.mjs --self-test: PASS (localhost guard + fixed-seed SQL + stats + 6-endpoint loopback e2e)\n");
}

async function main(argv) {
  const cfg = parseArgs(argv);
  if (cfg.help) {
    printHelp();
    return;
  }
  if (cfg.selfTest) {
    await runSelfTest();
    return;
  }

  const origin = assertLocalhostTarget(cfg.base);
  const dataset = generateSeedDataset({
    seed: cfg.seed,
    articles: cfg.seedArticles,
    rootComments: cfg.seedRootComments,
    repliesPerRoot: cfg.seedRepliesPerRoot,
  });

  if (cfg.emitSeedSql) {
    const targetPath = path.resolve(cfg.emitSeedSql);
    fs.mkdirSync(path.dirname(targetPath), { recursive: true });
    fs.writeFileSync(targetPath, renderSeedSQL(dataset), "utf8");
    process.stdout.write(`Wrote deterministic seed SQL (${dataset.articles.length} articles, ${dataset.comments.length} comments) -> ${targetPath}\n`);
  }

  if (cfg.dryRun) {
    const scenarios = buildScenarios(origin, {
      keyword: cfg.keyword || dataset.defaultKeyword,
      articleIds: [cfg.articleId || dataset.primaryArticleId],
      rootCommentId: cfg.rootCommentId || dataset.primaryRootCommentId,
    });
    const plan = {
      mode: "dry-run",
      base: origin,
      localhostGuard: "PASS",
      seed: cfg.seed,
      concurrency: cfg.concurrency,
      warmup: cfg.warmup,
      requestsPerScenario: cfg.requests,
      seedSummary: {
        authorId: dataset.author.id.toString(),
        categories: dataset.categories.length,
        articles: dataset.articles.length,
        hotTops: dataset.hotTops.length,
        comments: dataset.comments.length,
      },
      scenarios: scenarios.map((s) => ({ name: s.name, label: s.label, endpoint: s.endpointTemplate })),
      dockerLocalSteps: [
        "1. cd deploy/compose/local && docker compose up -d",
        "2. docker compose exec blogx_server /app/server -f config/settings.yaml -db",
        `3. node scripts/perf/backend-load.mjs --emit-seed-sql /tmp/blogx-bench-seed-${cfg.seed}.sql --dry-run`,
        "4. Import SQL into local mysql-master container & wait for CDC/ES sync",
        `5. node scripts/perf/backend-load.mjs --base ${origin} --seed ${cfg.seed} --concurrency ${cfg.concurrency} --requests ${cfg.requests}`,
      ],
    };
    process.stdout.write(`${JSON.stringify(plan, null, 2)}\n`);
    return;
  }

  const targets = await discoverLiveTargets(origin, cfg, dataset);
  const scenarios = buildScenarios(origin, targets);
  const results = [];
  for (const sc of scenarios) {
    results.push(await runScenario(sc, cfg));
  }

  const report = {
    meta: {
      base: origin,
      seed: cfg.seed,
      concurrency: cfg.concurrency,
      warmup: cfg.warmup,
      requests: cfg.requests,
      seedSummary: {
        articles: dataset.articles.length,
        hotTops: dataset.hotTops.length,
        comments: dataset.comments.length,
      },
    },
    results,
  };
  const markdown = renderMarkdownReport(report);
  process.stdout.write(markdown);

  if (cfg.outDir) {
    const dir = path.resolve(cfg.outDir);
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, "report.json"), `${JSON.stringify(report, null, 2)}\n`, "utf8");
    fs.writeFileSync(path.join(dir, "report.md"), markdown, "utf8");
  }
}

const isEntrypoint = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isEntrypoint) {
  main(process.argv.slice(2)).catch((err) => {
    process.stderr.write(`ERROR: ${err instanceof Error ? err.message : String(err)}\n`);
    process.exit(1);
  });
}
