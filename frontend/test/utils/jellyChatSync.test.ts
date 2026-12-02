import { describe, expect, it } from "vitest";

import {
  JELLY_SESSION_IDLE_RESET_MS,
  formatCrossArticleConversationHistory,
  isJellySessionIdleExpired,
  readJellyChatBucket,
  writeJellyChatBucket,
  type JellyChatBucket,
  type JellyPersistedMessage,
  type JellyStorageLike,
} from "~/utils/jellyChatSync";

function memoryStorage(): JellyStorageLike {
  const map = new Map<string, string>();
  return {
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => {
      map.set(key, value);
    },
    removeItem: (key) => {
      map.delete(key);
    },
  };
}

describe("jellyChatSync · 3 小时静默自动新会话判定", () => {
  it("常量为 3 小时，仅在无 activeRun、存在消息且静默达到 3 小时时返回 true", () => {
    expect(JELLY_SESSION_IDLE_RESET_MS).toBe(3 * 60 * 60 * 1000);
    const base = 1_700_000_000_000;
    const msg: JellyPersistedMessage = { id: "m1", role: "user", content: "你好" };

    // 刚好满 3 小时 -> true
    expect(
      isJellySessionIdleExpired(
        { rev: 1, updatedAt: base, lastActivityAt: base, messages: [msg], activeRun: null, executedActionIds: [] },
        base + JELLY_SESSION_IDLE_RESET_MS,
      ),
    ).toBe(true);

    // 差 1ms 未满 3 小时 -> false
    expect(
      isJellySessionIdleExpired(
        { rev: 1, updatedAt: base, lastActivityAt: base, messages: [msg], activeRun: null, executedActionIds: [] },
        base + JELLY_SESSION_IDLE_RESET_MS - 1,
      ),
    ).toBe(false);

    // 存在 activeRun 时绝不自动重置 -> false
    expect(
      isJellySessionIdleExpired(
        {
          rev: 1,
          updatedAt: base,
          lastActivityAt: base,
          messages: [msg],
          activeRun: {
            runId: "r1",
            cursor: "1-1",
            startedAt: base,
            assistantMessageId: "a1",
            ownerTabId: "t1",
            heartbeatAt: base,
          },
          executedActionIds: [],
        },
        base + JELLY_SESSION_IDLE_RESET_MS + 60_000,
      ),
    ).toBe(false);

    // 空消息列表无需重置 -> false
    expect(
      isJellySessionIdleExpired(
        { rev: 1, updatedAt: base, lastActivityAt: base, messages: [], activeRun: null, executedActionIds: [] },
        base + JELLY_SESSION_IDLE_RESET_MS + 60_000,
      ),
    ).toBe(false);

    // 无 lastActivityAt 时回落 updatedAt
    expect(
      isJellySessionIdleExpired(
        { rev: 1, updatedAt: base, messages: [msg], activeRun: null, executedActionIds: [] },
        base + JELLY_SESSION_IDLE_RESET_MS,
      ),
    ).toBe(true);
  });
});

describe("jellyChatSync · 跨文章来源标记与统一会话历史格式化", () => {
  it("保留全部有效历史消息，仅对非当前文章的历史 user 消息前置来源标记", () => {
    const messages: JellyPersistedMessage[] = [
      { id: "u1", role: "user", content: "这篇文章核心观点是什么？", articleId: "101", articleTitle: "Go 调度器原理" },
      { id: "a1", role: "assistant", content: "核心是 GMP 模型。", articleId: "101", articleTitle: "Go 调度器原理" },
      { id: "u2", role: "user", content: "那这篇无标题文章呢？", articleId: "102" },
      { id: "a2", role: "assistant", content: "文章 102 讲内存分配。" },
      { id: "u3", role: "user", content: "全站有哪些高赞文章？" },
      { id: "a3", role: "assistant", content: "这是全站热门列表。" },
      { id: "u4", role: "user", content: "当前这篇讲了什么？", articleId: "200", articleTitle: "Nuxt SSR 实战" },
      { id: "a4", role: "assistant", content: "讲了水合与缓存。", articleId: "200", articleTitle: "Nuxt SSR 实战" },
      { id: "a5", role: "assistant", content: "还在流式输出中", streaming: true },
      { id: "a6", role: "assistant", content: "已过期内容", expired: true },
      { id: "u5", role: "user", content: "   " },
    ];

    const formatted = formatCrossArticleConversationHistory(messages, "200");
    expect(formatted).toEqual([
      { role: "user", content: "[当时阅读：《Go 调度器原理》] 这篇文章核心观点是什么？" },
      { role: "assistant", content: "核心是 GMP 模型。" },
      { role: "user", content: "[当时阅读：《102》] 那这篇无标题文章呢？" },
      { role: "assistant", content: "文章 102 讲内存分配。" },
      { role: "user", content: "全站有哪些高赞文章？" },
      { role: "assistant", content: "这是全站热门列表。" },
      { role: "user", content: "当前这篇讲了什么？" },
      { role: "assistant", content: "讲了水合与缓存。" },
    ]);

    // 回到非文章页（无 currentArticleId）时，所有带 articleId 的历史 user 消息都带来源标记
    const onGlobal = formatCrossArticleConversationHistory(messages, undefined);
    expect(onGlobal[6]).toEqual({
      role: "user",
      content: "[当时阅读：《Nuxt SSR 实战》] 当前这篇讲了什么？",
    });
  });

  it("持久化读写保留消息的 articleId/articleTitle 与分桶 lastActivityAt", () => {
    const storage = memoryStorage();
    const bucket: JellyChatBucket = {
      rev: 3,
      updatedAt: 1000,
      lastActivityAt: 950,
      messages: [
        { id: "u1", role: "user", content: "问文章", articleId: "88", articleTitle: "测试标题" },
      ],
      activeRun: null,
      executedActionIds: [],
    };
    writeJellyChatBucket(storage, "u1", "global", bucket, 1000);

    const restored = readJellyChatBucket(storage, "u1", "global");
    expect(restored.lastActivityAt).toBe(950);
    expect(restored.messages[0]).toMatchObject({
      id: "u1",
      role: "user",
      content: "问文章",
      articleId: "88",
      articleTitle: "测试标题",
    });
  });
});
