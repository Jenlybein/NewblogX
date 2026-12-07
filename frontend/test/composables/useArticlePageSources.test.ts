import { flushPromises } from "@vue/test-utils";
import { effectScope } from "vue";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useArticlePageSources } from "~/composables/useArticlePageSources";
import { createReaderSwrCache } from "~/utils/readerSwrCache";
import type {
  AiArticleScoringResponseData,
  ArticleAuthorInfo,
  ArticleDetail,
  CommentRootItem,
  UserBaseInfo,
} from "~/types/api";
import { installAwaitableAsyncData, installFakeNuxtApp } from "../mocks/awaitableAsyncData";

const scopes: Array<ReturnType<typeof effectScope>> = [];

async function runInScope<T>(factory: () => Promise<T>) {
  const scope = effectScope();
  scopes.push(scope);
  return await scope.run(factory);
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

function blockedAfter(ms = 200) {
  return new Promise<"blocked">((resolve) => setTimeout(() => resolve("blocked"), ms));
}

const ARTICLE_ID = "a1";
const AUTHOR_ID = "u9";

function makeArticle(): ArticleDetail {
  return {
    id: ARTICLE_ID,
    title: "正文标题",
    abstract: "摘要",
    content: "正文内容",
    author_id: AUTHOR_ID,
    author_name: "作者甲",
  } as unknown as ArticleDetail;
}

function makeArticleWith(title: string): ArticleDetail {
  return { ...makeArticle(), title } as ArticleDetail;
}

afterEach(() => {
  while (scopes.length) {
    scopes.pop()?.stop();
  }
});

interface ArticleFakes {
  starts: string[];
  article: ReturnType<typeof deferred<ArticleDetail>>;
  score: ReturnType<typeof deferred<AiArticleScoringResponseData | null>>;
  comments: ReturnType<typeof deferred<{ items: CommentRootItem[]; hasMore: boolean }>>;
  authorInfo: ReturnType<typeof deferred<ArticleAuthorInfo>>;
  authorProfile: ReturnType<typeof deferred<UserBaseInfo | null>>;
  options: Parameters<typeof useArticlePageSources>[0];
}

function createArticleFakes(mode: "server" | "hydration" | "navigation"): ArticleFakes {
  const starts: string[] = [];
  const article = deferred<ArticleDetail>();
  const score = deferred<AiArticleScoringResponseData | null>();
  const comments = deferred<{ items: CommentRootItem[]; hasMore: boolean }>();
  const authorInfo = deferred<ArticleAuthorInfo>();
  const authorProfile = deferred<UserBaseInfo | null>();

  const options = {
    mode,
    articleId: ARTICLE_ID,
    fetchArticle: vi.fn(() => {
      starts.push("article");
      return article.promise;
    }),
    fetchScore: vi.fn(() => {
      starts.push("score");
      return score.promise;
    }),
    fetchComments: vi.fn(() => {
      starts.push("comments");
      return comments.promise;
    }),
    fetchAuthorInfo: vi.fn(() => {
      starts.push("author-info");
      return authorInfo.promise;
    }),
    fetchAuthorProfile: vi.fn(() => {
      starts.push("author-profile");
      return authorProfile.promise;
    }),
  } as unknown as Parameters<typeof useArticlePageSources>[0];

  return { starts, article, score, comments, authorInfo, authorProfile, options };
}

describe("useArticlePageSources：正文优先 + 第一波并行 + 作者第二波", () => {
  it("客户端跳转：正文/评论/评分在正文返回前都已发起，句柄先回来（骨架可观察）", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const fakes = createArticleFakes("navigation");

    const pendingSources = runInScope(() => useArticlePageSources(fakes.options));
    const settled = await Promise.race([pendingSources, blockedAfter()]);
    expect(settled).not.toBe("blocked");
    const sources = settled as Awaited<typeof pendingSources>;

    // 第一波并行的证据：正文还没回来，评论与评分请求已经在路上。
    expect(fakes.starts.slice().sort()).toEqual(["article", "comments", "score"]);
    // 作者资料要等正文里的 author_id，此刻还没发起（第二波）。
    expect(fakes.starts).not.toContain("author-info");
    expect(fakes.starts).not.toContain("author-profile");

    // 骨架状态：正文未到、评论区也未到。
    expect(sources.articlePending.value).toBe(true);
    expect(sources.article.value).toBeNull();
    expect(sources.commentsPager.pending.value).toBe(true);

    fakes.article.resolve(makeArticle());
    await flushPromises();

    expect(fakes.starts).toContain("author-info");
    expect(fakes.starts).toContain("author-profile");
    expect(sources.article.value?.title).toBe("正文标题");

    fakes.comments.resolve({ items: [] as CommentRootItem[], hasMore: false });
    fakes.authorInfo.resolve({ article_count: 3 } as ArticleAuthorInfo);
    fakes.authorProfile.resolve(null);
    fakes.score.resolve(null);
    await flushPromises();

    expect(sources.commentsPager.currentItems.value).toEqual([]);
    expect(sources.authorInfo.value).toEqual({ article_count: 3 });
    expect(sources.articleScoreSummary.value).toBeNull();
  });

  it("服务端：正文/评论/评分等齐，且作者第二波也落定后才返回（SSR HTML 里作者区不缺数据）", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const fakes = createArticleFakes("server");

    const pendingSources = runInScope(() => useArticlePageSources(fakes.options));
    let resolved = false;
    pendingSources.then(() => {
      resolved = true;
    });

    fakes.comments.resolve({ items: [] as CommentRootItem[], hasMore: false });
    fakes.score.resolve(null);
    await flushPromises();
    expect(resolved).toBe(false);

    fakes.article.resolve(makeArticle());
    await flushPromises();
    expect(resolved).toBe(false);

    fakes.authorInfo.resolve({ article_count: 3 } as ArticleAuthorInfo);
    fakes.authorProfile.resolve(null);
    await flushPromises();
    expect(resolved).toBe(true);

    const sources = await pendingSources;
    expect(sources.article.value?.author_id).toBe(AUTHOR_ID);
    expect(sources.authorInfo.value).toEqual({ article_count: 3 });
  });

  it("服务端无瀑布：正文先于评论返回时，作者统计第二波立即发起，不必等评论完成", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const fakes = createArticleFakes("server");

    const pendingSources = runInScope(() => useArticlePageSources(fakes.options));
    await flushPromises();

    // 正文先到，评论故意保持挂起：作者统计只依赖 author_id，必须此刻立即发起。
    fakes.article.resolve(makeArticle());
    await flushPromises();
    expect(fakes.starts).toContain("author-info");

    fakes.comments.resolve({ items: [] as CommentRootItem[], hasMore: false });
    fakes.score.resolve(null);
    fakes.authorInfo.resolve({ article_count: 3 } as ArticleAuthorInfo);
    fakes.authorProfile.resolve(null);
    const sources = await pendingSources;
    expect(sources.authorInfo.value).toEqual({ article_count: 3 });
  });

  it("首屏 hydration 复用 SSR 写入 payload 的匿名评论第 1 页（零二次请求、零私有态、预热 SWR 且手工刷新仍真发请求）", async () => {
    installAwaitableAsyncData();
    const payloadStore: Record<string, unknown> = {};
    // 模拟 Nuxt 4 真实约束：await 之后再调 useNuxtApp() 会丢上下文，必须在同步段捕获。
    let nuxtContextAlive = true;
    vi.stubGlobal("useNuxtApp", () => {
      if (!nuxtContextAlive) {
        throw new Error("[nuxt] composable called outside Nuxt context after await");
      }
      return {
        isHydrating: false,
        payload: { data: payloadStore },
        runWithContext: <T>(run: () => T) => run(),
      };
    });

    try {
      await runInScope(() =>
        useArticlePageSources({
          mode: "server",
          articleId: ARTICLE_ID,
          fetchArticle: async () => makeArticle(),
          fetchScore: async () => null,
          fetchComments: async () => {
            await Promise.resolve();
            nuxtContextAlive = false;
            return {
              items: [
                {
                  id: "c1",
                  content: "SSR 首屏评论",
                  is_digg: true,
                  relation: 1,
                } as unknown as CommentRootItem,
              ],
              hasMore: true,
            };
          },
          fetchAuthorInfo: async () => ({ article_count: 3 } as ArticleAuthorInfo),
          fetchAuthorProfile: async () => null,
        }),
      );

      const serialized = payloadStore["article-comments:a1"] as {
        items: Array<Record<string, unknown>>;
        hasMore: boolean;
      };
      expect(serialized).toBeDefined();
      expect(serialized.hasMore).toBe(true);
      expect(serialized.items).toEqual([{ id: "c1", content: "SSR 首屏评论" }]);
      expect("is_digg" in serialized.items[0]!).toBe(false);
      expect("relation" in serialized.items[0]!).toBe(false);

      // 首屏 hydration：直接消费匿名 payload，零次评论网络请求，并预热 30s SWR。
      nuxtContextAlive = true;
      const cache = createReaderSwrCache({ now: () => 1_000 });
      const hydrationFetchComments = vi.fn(async () => ({
        items: [
          {
            id: "c1",
            content: "SSR 首屏评论",
            is_digg: true,
            relation: 2,
          } as unknown as CommentRootItem,
        ],
        hasMore: true,
      }));
      const hydrated = await runInScope(() =>
        useArticlePageSources({
          mode: "hydration",
          articleId: ARTICLE_ID,
          swrCache: cache,
          fetchArticle: async () => makeArticle(),
          fetchScore: async () => null,
          fetchComments: hydrationFetchComments,
          fetchAuthorInfo: async () => ({ article_count: 3 } as ArticleAuthorInfo),
          fetchAuthorProfile: async () => null,
          fetchArticlePrivate: async () => ({ is_digg: true, is_favor: false, digg_count: 9, favor_count: 2 }),
        }),
      );

      expect(hydrationFetchComments).not.toHaveBeenCalled();
      expect(hydrated.commentsPager.currentItems.value).toEqual([{ id: "c1", content: "SSR 首屏评论" }]);
      expect(hydrated.commentsPager.hasNextPage.value).toBe(true);
      const cachedPage1 = cache.read<{ items: Array<Record<string, unknown>> }>("article-comments:a1#1");
      expect(cachedPage1.state).toBe("fresh");
      if (cachedPage1.state !== "miss") {
        expect("is_digg" in cachedPage1.value.items[0]!).toBe(false);
        expect("relation" in cachedPage1.value.items[0]!).toBe(false);
      }

      // 登录态补取：带鉴权刷新正文私有态并同步补齐当前页评论私有态，同时 30s SWR 仍零私有字段。
      await hydrated.refreshArticlePrivate();
      expect(hydrationFetchComments).toHaveBeenCalledTimes(1);
      expect((hydrated.commentsPager.currentItems.value[0] as unknown as Record<string, unknown>).is_digg).toBe(true);
      const cachedAfterPrivate = cache.read<{ items: Array<Record<string, unknown>> }>("article-comments:a1#1");
      expect(cachedAfterPrivate.state).toBe("fresh");
      if (cachedAfterPrivate.state !== "miss") {
        expect("is_digg" in cachedAfterPrivate.value.items[0]!).toBe(false);
        expect("relation" in cachedAfterPrivate.value.items[0]!).toBe(false);
      }

      // 手工刷新评论页：必须真发请求（ADR-0016 约束 6）。
      await hydrated.commentsPager.refreshCurrentPage();
      expect(hydrationFetchComments).toHaveBeenCalledTimes(2);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("首屏 hydration：作者资料不重复请求（payload 里已有），作者主页资料仍补齐", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const fakes = createArticleFakes("hydration");

    const pendingSources = runInScope(() => useArticlePageSources(fakes.options));
    let resolved = false;
    pendingSources.then(() => {
      resolved = true;
    });

    fakes.comments.resolve({ items: [] as CommentRootItem[], hasMore: false });
    await flushPromises();
    expect(resolved).toBe(true);
    const sources = await pendingSources;

    fakes.article.resolve(makeArticle());
    await flushPromises();

    expect(fakes.starts).toContain("author-profile");
    expect(fakes.starts).not.toContain("author-info");
    expect(sources.commentsPager.currentPage.value).toBe(1);
  });

  // ---- 30s SWR（票 #85 验收项） ----
  // 观众路径：首页 → 文章 → 返回首页 → 再进同一篇文章，30 秒内正文/评论不重复请求。
  it("30 秒内重进同一篇文章：正文与评论命中缓存不再请求，私有字段不进缓存", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const cache = createReaderSwrCache({ now: () => 1_000 });

    const articleWithPrivate = {
      ...makeArticle(),
      is_digg: true,
      is_favor: true,
    } as unknown as ArticleDetail;
    const comment = {
      id: "c1",
      content: "缓存里的评论",
      is_digg: true,
      relation: 1,
    } as unknown as CommentRootItem;

    // 第一次进文章：正文与评论各取一次，并把剔除私有字段后的副本写进缓存。
    await runInScope(() =>
      useArticlePageSources({
        mode: "navigation",
        articleId: ARTICLE_ID,
        swrCache: cache,
        fetchArticle: async () => articleWithPrivate,
        fetchScore: async () => null,
        fetchComments: async () => ({ items: [comment], hasMore: false }),
        fetchAuthorInfo: async () => ({ article_count: 3 } as ArticleAuthorInfo),
        fetchAuthorProfile: async () => null,
      }),
    );
    await flushPromises();
    await flushPromises();

    const cachedArticle = cache.read<Record<string, unknown>>("article-a1");
    expect(cachedArticle.state).toBe("fresh");
    if (cachedArticle.state !== "miss") {
      expect(cachedArticle.value).not.toHaveProperty("is_digg");
      expect(cachedArticle.value).not.toHaveProperty("is_favor");
      expect(cachedArticle.value.title).toBe("正文标题");
    }

    const cachedComments = cache.read<{ items: Array<Record<string, unknown>> }>("article-comments:a1#1");
    expect(cachedComments.state).toBe("fresh");
    if (cachedComments.state !== "miss") {
      expect(cachedComments.value.items[0]).not.toHaveProperty("is_digg");
      expect(cachedComments.value.items[0]).not.toHaveProperty("relation");
    }

    // 30 秒内重进：正文 / 评论都不再请求，界面直接拿缓存（作者资料仍走第二波）。
    const fetchArticle = vi.fn(async () => makeArticle());
    const fetchScore = vi.fn(async () => null);
    const fetchComments = vi.fn(async () => ({ items: [] as CommentRootItem[], hasMore: false }));
    const fetchAuthorInfo = vi.fn(async () => ({ article_count: 3 } as ArticleAuthorInfo));
    const fetchAuthorProfile = vi.fn(async () => null);
    const second = await runInScope(() =>
      useArticlePageSources({
        mode: "navigation",
        articleId: ARTICLE_ID,
        swrCache: cache,
        fetchArticle,
        fetchScore,
        fetchComments,
        fetchAuthorInfo,
        fetchAuthorProfile,
      }),
    );
    await flushPromises();
    await flushPromises();

    expect(fetchArticle).not.toHaveBeenCalled();
    expect(fetchComments).not.toHaveBeenCalled();
    expect(second.article.value?.title).toBe("正文标题");
    expect(second.article.value).not.toHaveProperty("is_digg");
    expect(second.commentsPager.currentItems.value).toEqual([{ id: "c1", content: "缓存里的评论" }]);
    expect(second.commentsPager.pending.value).toBe(false);
  });

  it("30 秒内重进同一篇：作者统计与评分也命中缓存，请求数为 0（#85 验收补口）", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const cache = createReaderSwrCache({ now: () => 1_000 });
    const sharedFetches = {
      fetchArticle: async () => makeArticle(),
      fetchComments: async () => ({ items: [] as CommentRootItem[], hasMore: false }),
      fetchAuthorProfile: async () => null,
    };

    // 第一次进文章：正文 / 评论 / 评分 / 作者统计各取一次，并写进 30s 缓存。
    const firstAuthorInfo = vi.fn(async () => ({ article_count: 3 } as ArticleAuthorInfo));
    const firstScore = vi.fn(async () => ({ score: 88 } as unknown as AiArticleScoringResponseData));
    await runInScope(() =>
      useArticlePageSources({
        ...sharedFetches,
        mode: "navigation",
        articleId: ARTICLE_ID,
        swrCache: cache,
        fetchScore: firstScore,
        fetchAuthorInfo: firstAuthorInfo,
      }),
    );
    await flushPromises();
    await flushPromises();
    expect(firstAuthorInfo).toHaveBeenCalledTimes(1);
    expect(firstScore).toHaveBeenCalledTimes(1);

    // 30 秒内重进：作者统计（第二波）与评分（lazy + watch）都直接命中缓存，不再请求。
    const fetchAuthorInfo = vi.fn(async () => ({ article_count: 3 } as ArticleAuthorInfo));
    const fetchScore = vi.fn(async () => ({ score: 88 } as unknown as AiArticleScoringResponseData));
    const second = await runInScope(() =>
      useArticlePageSources({
        ...sharedFetches,
        mode: "navigation",
        articleId: ARTICLE_ID,
        swrCache: cache,
        fetchScore,
        fetchAuthorInfo,
      }),
    );
    await flushPromises();
    await flushPromises();

    expect(fetchAuthorInfo).not.toHaveBeenCalled();
    expect(fetchScore).not.toHaveBeenCalled();
    expect(second.authorInfo.value).toEqual({ article_count: 3 });
  });

  it("超过 30 秒重进：旧值先渲染，正文与评论在后台静默刷新（不闪）", async () => {    installAwaitableAsyncData();
    installFakeNuxtApp();
    let clock = 1_000;
    const cache = createReaderSwrCache({ now: () => clock });
    cache.write("article-a1", {
      id: ARTICLE_ID,
      title: "旧标题",
      author_id: AUTHOR_ID,
      author_name: "作者甲",
    });
    cache.write("article-comments:a1#1", { items: [], hasMore: false });

    clock = 1_000 + 30_001;
    const article = deferred<ArticleDetail>();
    const comments = deferred<{ items: CommentRootItem[]; hasMore: boolean }>();
    const fetchArticle = vi.fn(() => article.promise);
    const fetchComments = vi.fn(() => comments.promise);
    const second = await runInScope(() =>
      useArticlePageSources({
        mode: "navigation",
        articleId: ARTICLE_ID,
        swrCache: cache,
        fetchArticle,
        fetchScore: async () => null,
        fetchComments,
        fetchAuthorInfo: async () => ({ article_count: 3 } as ArticleAuthorInfo),
        fetchAuthorProfile: async () => null,
      }),
    );
    await flushPromises();

    // 旧正文已经上屏；重验证在后台跑，数据没有被清空。
    expect(second.article.value?.title).toBe("旧标题");
    expect(second.commentsPager.currentItems.value).toEqual([]);
    expect(second.commentsPager.pending.value).toBe(false);
    expect(fetchArticle).toHaveBeenCalledTimes(1);
    expect(fetchComments).toHaveBeenCalledTimes(1);

    article.resolve(makeArticleWith("新标题"));
    comments.resolve({ items: [] as CommentRootItem[], hasMore: false });
    await flushPromises();

    expect(second.article.value?.title).toBe("新标题");
  });

  it("不同文章 id 不串数据：A 的缓存不会喂给 B", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const cache = createReaderSwrCache({ now: () => 1_000 });
    cache.write("article-a1", { id: "a1", title: "文章甲", author_id: AUTHOR_ID });
    cache.write("article-comments:a1#1", { items: [], hasMore: false });

    const fetchArticle = vi.fn(async () => ({ ...makeArticleWith("文章乙"), id: "a2" }) as ArticleDetail);
    const fetchComments = vi.fn(async () => ({ items: [] as CommentRootItem[], hasMore: false }));
    const second = await runInScope(() =>
      useArticlePageSources({
        mode: "navigation",
        articleId: "a2",
        swrCache: cache,
        fetchArticle,
        fetchScore: async () => null,
        fetchComments,
        fetchAuthorInfo: async () => ({ article_count: 3 } as ArticleAuthorInfo),
        fetchAuthorProfile: async () => null,
      }),
    );
    await flushPromises();

    expect(fetchArticle).toHaveBeenCalledTimes(1);
    expect(fetchComments).toHaveBeenCalledTimes(1);
    expect(second.article.value?.title).toBe("文章乙");
  });
});

describe("SSR 匿名化：服务端渲染的数据里没有用户私有状态（ADR-0016 约束 2）", () => {
  it("服务端：文章里的 is_digg / is_favor 被剔除，字段名都不留在 SSR 数据里", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const fakes = createArticleFakes("server");

    const pendingSources = runInScope(() => useArticlePageSources(fakes.options));
    fakes.comments.resolve({ items: [] as CommentRootItem[], hasMore: false });
    fakes.score.resolve(null);
    fakes.authorInfo.resolve({ article_count: 3 } as ArticleAuthorInfo);
    fakes.article.resolve({ ...makeArticle(), is_digg: true, is_favor: true } as unknown as ArticleDetail);
    fakes.authorProfile.resolve(null);
    const sources = await pendingSources;

    expect(sources.article.value).not.toBeNull();
    expect("is_digg" in (sources.article.value as object)).toBe(false);
    expect("is_favor" in (sources.article.value as object)).toBe(false);
    // 公开字段不能跟着丢：分享卡片与页面内容靠它们。
    expect(sources.article.value?.title).toBe("正文标题");
    expect(sources.article.value?.content).toBe("正文内容");
  });

  it("服务端：评论条目的 is_digg / relation 也被剔除（评论区点赞态同样是登录用户私有状态）", async () => {
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const fakes = createArticleFakes("server");

    const pendingSources = runInScope(() => useArticlePageSources(fakes.options));
    fakes.comments.resolve({
      items: [
        { id: "c1", content: "评论正文", is_digg: true, relation: 1 } as unknown as CommentRootItem,
      ],
      hasMore: false,
    });
    fakes.score.resolve(null);
    fakes.authorInfo.resolve({ article_count: 3 } as ArticleAuthorInfo);
    fakes.article.resolve(makeArticle());
    fakes.authorProfile.resolve(null);
    const sources = await pendingSources;

    const [comment] = sources.commentsPager.currentItems.value;
    expect(comment).toEqual({ id: "c1", content: "评论正文" });
    expect("is_digg" in (comment as object)).toBe(false);
    expect("relation" in (comment as object)).toBe(false);
  });

  it("客户端（跳转 / 首屏 hydration）：用户态保留 —— 客户端正是靠它补齐已点赞态", async () => {
    // canary：把剔除写成"一律剔除"时这条会红（客户端会永远显示未点赞）。
    installAwaitableAsyncData();
    installFakeNuxtApp();
    const fakes = createArticleFakes("navigation");

    const pendingSources = runInScope(() => useArticlePageSources(fakes.options));
    const sources = await pendingSources;

    fakes.article.resolve({ ...makeArticle(), is_digg: true, is_favor: true } as unknown as ArticleDetail);
    await flushPromises();

    expect(sources.article.value?.is_digg).toBe(true);
    expect(sources.article.value?.is_favor).toBe(true);
  });
});

describe("用户私有态独立取数（ADR-0016 决策 2/6）", () => {
  function privateOptions(mode: "hydration" | "navigation") {
    return {
      mode,
      articleId: ARTICLE_ID,
      fetchArticle: async () => makeArticle(),
      fetchScore: async () => null,
      fetchComments: async () => ({ items: [] as CommentRootItem[], hasMore: false }),
      fetchAuthorInfo: async () => ({ article_count: 3 } as ArticleAuthorInfo),
      fetchAuthorProfile: async () => null,
    };
  }

  it("hydration 后必须发出一次私有态请求：即使 payload 里塞了私有键也不读，且永不进 30s SWR", async () => {
    installFakeNuxtApp();
    const cache = createReaderSwrCache({ now: () => 1_000 });
    // 恶意 payload：如果私有态源用 getCachedData 默认值 / Nuxt payload，这里就会被"命中"。
    installAwaitableAsyncData({
      hydrating: true,
      payloadData: {
        "article-a1": makeArticle(),
        "article-private-a1": { is_digg: false, is_favor: false, relation: 1 },
      },
    });

    const fetchArticlePrivate = vi.fn(async () => ({ is_digg: true, is_favor: true, digg_count: 6, favor_count: 2 }));
    const sources = await runInScope(() =>
      useArticlePageSources({
        ...privateOptions("hydration"),
        swrCache: cache,
        fetchArticlePrivate,
      }),
    );

    // 建源时（setup 同步段）不发请求：登录态还没确定。
    expect(fetchArticlePrivate).not.toHaveBeenCalled();
    expect(cache.read("article-private-a1").state).toBe("miss");

    // 页面在 `initializeSession()` 之后调用它 —— 这就是"hydration 后一次带鉴权的用户态请求"。
    await sources.refreshArticlePrivate();
    expect(fetchArticlePrivate).toHaveBeenCalledTimes(1);
    expect(sources.articlePrivate.value).toEqual({ is_digg: true, is_favor: true, digg_count: 6, favor_count: 2 });

    // 私有态只进本次渲染的数据，不进正文缓存、也不进私有键的缓存。
    expect(sources.article.value?.is_digg).toBe(true);
    expect(sources.article.value?.is_favor).toBe(true);
    expect(cache.read("article-private-a1").state).toBe("miss");

    // 再取一次仍然真发请求（getCachedData 恒 undefined，不做任何缓存）。
    await sources.refreshArticlePrivate();
    expect(fetchArticlePrivate).toHaveBeenCalledTimes(2);
  });

  it("导航重进同样只问私有态源：正文命中 30s 缓存，作者资料照旧走第二波", async () => {
    installFakeNuxtApp();
    const cache = createReaderSwrCache({ now: () => 1_000 });
    cache.write("article-a1", { id: ARTICLE_ID, title: "缓存标题", author_id: AUTHOR_ID });
    installAwaitableAsyncData();

    const fetchArticle = vi.fn(async () => makeArticle());
    const fetchArticlePrivate = vi.fn(async () => ({ is_digg: true, is_favor: false, digg_count: 4, favor_count: 1 }));
    const sources = await runInScope(() =>
      useArticlePageSources({
        ...privateOptions("navigation"),
        swrCache: cache,
        fetchArticle,
        fetchArticlePrivate,
      }),
    );

    expect(fetchArticle).not.toHaveBeenCalled();
    await sources.refreshArticlePrivate();
    expect(fetchArticlePrivate).toHaveBeenCalledTimes(1);
    expect(sources.article.value?.title).toBe("缓存标题");
    expect(sources.article.value?.is_digg).toBe(true);
  });

  it("手工 refreshArticle 不被 fresh 缓存短路：页面刷新能拿回带用户态的正文（ADR-0016 决策 1）", async () => {
    installFakeNuxtApp();
    const cache = createReaderSwrCache({ now: () => 1_000 });
    cache.write("article-a1", { id: ARTICLE_ID, title: "缓存标题", author_id: AUTHOR_ID });
    installAwaitableAsyncData();

    const fetchArticle = vi.fn(async () => ({ ...makeArticle(), is_digg: true } as ArticleDetail));
    const sources = await runInScope(() =>
      useArticlePageSources({
        ...privateOptions("navigation"),
        swrCache: cache,
        fetchArticle,
        fetchArticlePrivate: async () => ({ is_digg: true, is_favor: false, digg_count: 0, favor_count: 0 }),
      }),
    );

    expect(fetchArticle).not.toHaveBeenCalled();
    await sources.refreshArticle();
    expect(fetchArticle).toHaveBeenCalledTimes(1);
    expect(sources.article.value?.is_digg).toBe(true);
  });

  it("私有态响应里的权威计数覆盖 payload 旧值（ADR-0016 后续修订：按钮与数字同源）", async () => {
    installFakeNuxtApp();
    const cache = createReaderSwrCache({ now: () => 1_000 });
    installAwaitableAsyncData();

    // payload 里的正文是"写之前"的快照：6 个赞、2 个收藏。
    const fetchArticle = vi.fn(async () => ({ ...makeArticle(), digg_count: 6, favor_count: 2 } as ArticleDetail));
    const sources = await runInScope(() =>
      useArticlePageSources({
        ...privateOptions("hydration"),
        swrCache: cache,
        fetchArticle,
        // 同一次带鉴权响应里的权威计数：7 个赞、3 个收藏。
        fetchArticlePrivate: async () => ({ is_digg: true, is_favor: true, digg_count: 7, favor_count: 3 }),
      }),
    );

    expect(sources.article.value?.digg_count).toBe(6);
    await sources.refreshArticlePrivate();
    // 只补布尔会留下"按钮已赞、数字没变"——这正是本轮的回归点。
    expect(sources.article.value?.digg_count).toBe(7);
    expect(sources.article.value?.favor_count).toBe(3);
    expect(sources.article.value?.is_digg).toBe(true);
    expect(sources.article.value?.is_favor).toBe(true);
    // 计数仍不进缓存：私有键永远是 miss。
    expect(cache.read("article-private-a1").state).toBe("miss");
  });
});

/**
 * 票 #282：写响应回填 / 清客户端 30 秒 SWR / 私有态覆盖 / 缓存键拼接统一收进
 * 阅读页取数模块。页面只上报「读者做了什么」，不再 import `readerSwrCache` 单例。
 *
 * 这条用例从「读者动作 → 写响应 → 返回重进」的取数接缝观察行为：
 * 权威计数来自写响应 / 重取，不是本地 ±1；私有态只进本次渲染，不进共享缓存。
 */
describe("点赞缓存收拢（#282）：写响应由阅读页取数模块统一管", () => {
  // 写之前的快照。
  const BEFORE = { digg_count: 6, favor_count: 2 };
  // 权威值故意取 9 / 5：本地 ±1 只能算出 7 / 3，能算对 9 / 5 才说明用了权威值。
  const AUTHORITATIVE = { digg_count: 9, favor_count: 5 };

  type ArticlePageSourcesHandle = Awaited<ReturnType<typeof useArticlePageSources>>;

  interface WriteScenario {
    name: string;
    /** 页面只上报「读者做了什么 + 写响应」。 */
    report: (sources: ArticlePageSourcesHandle) => void;
    /** 写响应后本次渲染该看到的数字（空响应时不许造脏值）。 */
    afterWrite: { digg_count: number; favor_count: number; is_digg?: boolean; is_favor?: boolean };
  }

  const scenarios: WriteScenario[] = [
    {
      name: "点赞写响应 {is_digg:true, digg_count:9}",
      report: (sources) =>
        sources.reportArticleWrite({ kind: "digg", result: { is_digg: true, digg_count: 9 } }),
      afterWrite: { digg_count: 9, favor_count: 2, is_digg: true },
    },
    {
      name: "收藏写响应 {is_favor:true, favor_count:5}",
      report: (sources) =>
        sources.reportArticleWrite({ kind: "favorite", result: { is_favor: true, favor_count: 5 } }),
      afterWrite: { digg_count: 6, favor_count: 5, is_favor: true },
    },
    {
      name: "写响应为空（null）",
      report: (sources) => sources.reportArticleWrite({ kind: "favorite", result: null }),
      afterWrite: { digg_count: 6, favor_count: 2 },
    },
  ];

  it("点赞 / 收藏 / 写响应为空三种情形：返回重进读到权威数字，私有键不进客户端 30s SWR 缓存、缓存里不留脏值", async () => {
    for (const scenario of scenarios) {
      installFakeNuxtApp();
      installAwaitableAsyncData();
      const cache = createReaderSwrCache({ now: () => 1_000 });
      // 首页与评论分页缓存不在本票治理面内：写操作之后它们必须原样还在。
      cache.write("home-latest-articles", { marker: "首页缓存不受影响" });

      const firstFetch = vi.fn(async () => ({ ...makeArticle(), ...BEFORE }) as ArticleDetail);
      const first = await runInScope(() =>
        useArticlePageSources({
          mode: "navigation",
          articleId: ARTICLE_ID,
          swrCache: cache,
          fetchArticle: firstFetch,
          fetchScore: async () => null,
          fetchComments: async () => ({ items: [] as CommentRootItem[], hasMore: false }),
          fetchAuthorInfo: async () => ({ article_count: 3 } as ArticleAuthorInfo),
          fetchAuthorProfile: async () => null,
        }),
      );
      await flushPromises();
      await flushPromises();

      // 前情：30 秒内重进本来会命中这份旧正文（写之前烤进去的数字）。
      expect(cache.read("article-a1").state, scenario.name).toBe("fresh");
      expect(first.article.value?.digg_count, scenario.name).toBe(6);

      scenario.report(first);

      // 本次渲染采用写响应的权威数字与私有态；空响应不许造出 ±1 或布尔脏值。
      expect(first.article.value?.digg_count, scenario.name).toBe(scenario.afterWrite.digg_count);
      expect(first.article.value?.favor_count, scenario.name).toBe(scenario.afterWrite.favor_count);
      expect(first.article.value?.is_digg, scenario.name).toBe(scenario.afterWrite.is_digg);
      expect(first.article.value?.is_favor, scenario.name).toBe(scenario.afterWrite.is_favor);

      // 只失效客户端 30s SWR 的正文键：缓存里不留旧计数 / 私有态。
      expect(cache.read("article-a1").state, scenario.name).toBe("miss");
      expect(cache.read("article-private-a1").state, scenario.name).toBe("miss");
      expect(cache.read("home-latest-articles").state, scenario.name).toBe("fresh");
      expect(cache.read("article-comments:a1#1").state, scenario.name).toBe("fresh");

      // 返回重进：正文键已失效 → 真发请求，读到服务端权威数字（不是缓存里的 6 / 2，也不是 ±1）。
      const reFetch = vi.fn(async () =>
        ({ ...makeArticle(), ...AUTHORITATIVE, is_digg: true, is_favor: true, relation: 1 }) as unknown as ArticleDetail,
      );
      const second = await runInScope(() =>
        useArticlePageSources({
          mode: "navigation",
          articleId: ARTICLE_ID,
          swrCache: cache,
          fetchArticle: reFetch,
          fetchScore: async () => null,
          fetchComments: async () => ({ items: [] as CommentRootItem[], hasMore: false }),
          fetchAuthorInfo: async () => ({ article_count: 3 } as ArticleAuthorInfo),
          fetchAuthorProfile: async () => null,
        }),
      );
      await flushPromises();
      await flushPromises();

      expect(reFetch, scenario.name).toHaveBeenCalledTimes(1);
      expect(second.article.value?.digg_count, scenario.name).toBe(9);
      expect(second.article.value?.favor_count, scenario.name).toBe(5);
      expect(second.article.value?.digg_count, scenario.name).not.toBe(7);
      expect(second.article.value?.favor_count, scenario.name).not.toBe(3);

      // 重取后写进 30s SWR 的仍是净化过的权威值：私有键一个都不留。
      const cached = cache.read<Record<string, unknown>>("article-a1");
      expect(cached.state, scenario.name).toBe("fresh");
      if (cached.state !== "miss") {
        expect(cached.value.digg_count, scenario.name).toBe(9);
        expect(cached.value.favor_count, scenario.name).toBe(5);
        expect(cached.value, scenario.name).not.toHaveProperty("is_digg");
        expect(cached.value, scenario.name).not.toHaveProperty("is_favor");
        expect(cached.value, scenario.name).not.toHaveProperty("relation");
      }
      expect(cache.read("article-private-a1").state, scenario.name).toBe("miss");
    }
  });
});
