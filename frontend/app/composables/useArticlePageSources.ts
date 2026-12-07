import { computed, toValue } from "vue";
import type { MaybeRefOrGetter } from "vue";
import { usePagedResourceCache } from "~/composables/usePagedResourceCache";
import { useReaderSwrAsyncData } from "~/composables/useReaderSwrAsyncData";
import { getArticleScoreSummary } from "~/services/ai";
import { getArticleAuthorInfo, getArticleDetail, getArticleDetailAnonymous, getArticlePrivateState } from "~/services/article";
import { getRootComments, getRootCommentsAnonymous } from "~/services/comment";
import { getUserBaseInfo } from "~/services/user";
import type { ArticleAuthorInfo, ArticleDetail, ArticleFavoriteResult, CommentRootItem } from "~/types/api";
import { applyArticleFavoriteResult } from "~/utils/articleFavorite";
import { detectReaderRenderMode, type ReaderRenderMode } from "~/utils/readerRenderMode";
import { readerSwrCache, type ReaderSwrCache } from "~/utils/readerSwrCache";
import {
  readerArticleAuthorBaseCacheKey,
  readerArticleAuthorInfoCacheKey,
  readerArticleCacheKey,
  readerArticleCommentsCacheKey,
  readerArticlePrivateCacheKey,
  readerArticleScoreCacheKey,
} from "~/utils/readerCacheKeys";
import {
  withoutPrivateFields,
  withoutPrivateFieldsFromItems,
  type ArticlePrivateState,
} from "~/utils/readerPrivateFields";

/** 点赞写响应（权威态 + 权威计数，不做本地 ±1）。 */
export interface ArticleDiggWriteResult {
  is_digg?: boolean | null;
  digg_count?: number | null;
}

/**
 * 页面只上报「读者做了什么」：写动作种类 + 写响应（可能为空）。
 * 回填、私有态覆盖、缓存键拼接与主动失效全部留在本模块内。
 */
export type ArticleWriteReport =
  | { kind: "digg"; result: ArticleDiggWriteResult | null | undefined }
  | { kind: "favorite"; result: ArticleFavoriteResult | null | undefined };

export interface ArticleCommentsPage {
  items: CommentRootItem[];
  hasMore: boolean;
}

type ArticleScoreSummary = Awaited<ReturnType<typeof getArticleScoreSummary>>;
type ArticleAuthorProfile = Awaited<ReturnType<typeof getUserBaseInfo>>;

export interface ArticlePageSourcesOptions {
  articleId: MaybeRefOrGetter<string | number>;
  /** 覆盖运行环境判定（单测注入）；默认按 import.meta + isHydrating 判定。 */
  mode?: ReaderRenderMode;
  /** 取数入口可注入（单测用假请求，断言"谁在什么时候发起"）。 */
  fetchArticle?: (articleId: string) => Promise<ArticleDetail>;
  fetchScore?: (articleId: string) => Promise<ArticleScoreSummary | null>;
  fetchComments?: (articleId: string, page: number, limit: number) => Promise<ArticleCommentsPage>;
  fetchAuthorInfo?: (authorId: string) => Promise<ArticleAuthorInfo>;
  fetchAuthorProfile?: (authorId: string) => Promise<ArticleAuthorProfile | null>;
  /** 用户私有态取数（单测注入；默认走带鉴权的详情接口并只投影私有字段）。 */
  fetchArticlePrivate?: (articleId: string) => Promise<ArticlePrivateState>;
  /** 跨导航 30s SWR 缓存（单测注入假时钟实例；默认客户端共享实例、服务端禁用）。 */
  swrCache?: ReaderSwrCache;
}

const ROOT_COMMENT_PAGE_SIZE = 7;

/**
 * 文章页的取数编排（ADR-0016 决策 3）。
 *
 * 病根：以前是 `await 正文 → await 作者资料 → await 评论 → await 评分`，
 * 一次切页 4 个接口严格首尾相接；而且作者资料只能靠"正文的 author_id"才知道取谁，
 * 天然是两段式。这里把它拆成两波：
 *
 * - **第一波（正文优先）**：正文 / 评论 / 评分都以路由里的文章 id 为参数，
 *   在这里同时发起 —— 正文先回来就先渲染正文，评论与评分随后填；
 * - **第二波（作者资料）**：正文到达后拿到 author_id，才发起作者资料；
 *   首屏 hydration 时作者统计已在 payload 里，只补作者主页资料（它本来就不服务端渲染）。
 *
 * 第一波与第二波的作者统计都走 30s SWR（ADR-0016 决策 4 / 约束 4）：30 秒内重进同一篇，
 * 正文 / 评论 / 评分 / 作者统计都直接命中缓存、**请求数为 0**（作者主页资料因为不在
 * payload 且 key 依赖第二波，不参与这条验收）。
 *
 * 三种环境下的等待口径：
 * - 服务端：第一波等齐 + 第二波（作者统计）也等 —— SSR 的 HTML 不能缺内容；
 * - 首屏 hydration：只等评论分页（不在 payload 里，等不到会和 SSR 的列表打架）；
 * - 客户端跳转：一个都不等，setup 立刻返回 → 页面先画骨架，数据并行到达后自己填。
 *
 * 服务端还有一个额外口径（ADR-0016 决策 5 / 约束 2）：SSR 的 HTML 会进按 URL 键的
 * 30s 共享缓存，所以服务端取到的正文与评论都要先过一层匿名化 —— 匿名取数（不携带
 * 登录身份）+ 剔除 `is_digg` / `is_favor` / `relation`。客户端照旧拿带鉴权的数据，
 * 登录用户的点赞态由它自己补齐（先默认态、后跳变，ADR 已接受这个观感）。
 */
export async function useArticlePageSources(options: ArticlePageSourcesOptions) {
  const mode = options.mode ?? detectReaderRenderMode();
  // 第二波取数发生在 `await` 之后（正文回来才知道 author_id），那时已经不在 setup 的同步段里：
  // 服务端渲染中直接调用 `useNuxtApp()`（所有 service 内部都这么取 client）会丢 Nuxt 上下文。
  // 所以在同步段先抓住 nuxtApp，第二波用 runWithContext 把取数包回上下文里。
  const nuxtApp = useNuxtApp();
  const inNuxtContext = <T>(run: () => T) => nuxtApp.runWithContext(run);
  const articleId = computed(() => String(toValue(options.articleId)));
  // 客户端 30s SWR 实例：与正文源共用同一份（单测注入假时钟时也必须注入同一份，
  // 否则写响应后失效的是另一张 Map）。服务端渲染不碰客户端缓存。
  const activeSwrCache: ReaderSwrCache | null =
    mode === "server" ? null : (options.swrCache === undefined ? readerSwrCache : options.swrCache);

  // 服务端显式匿名取数：缓存键只有 URL，SSR 请求绝不能带登录身份（哪怕后端将来从
  // cookie 里认出用户，进 HTML 的也只能是匿名内容）。
  const fetchArticle =
    options.fetchArticle ??
    ((id: string) => (mode === "server" ? getArticleDetailAnonymous(id) : getArticleDetail(id)));
  const fetchScore =
    options.fetchScore ?? ((id: string) => getArticleScoreSummary(id).catch(() => null));
  const fetchComments =
    options.fetchComments ??
    (async (id: string, page: number, limit: number) => {
      // 服务端显式匿名：评论区里的 is_digg / relation 同样是登录用户私有状态，
      // 不能进按 URL 键的共享缓存（ADR-0016 约束 2）。
      const load = mode === "server" ? getRootCommentsAnonymous : getRootComments;
      const payload = await load(id, page, limit);
      return {
        items: payload.list,
        hasMore: payload.has_more,
      };
    });
  const fetchAuthorInfo = options.fetchAuthorInfo ?? ((authorId: string) => getArticleAuthorInfo(authorId));
  const fetchAuthorProfile =
    options.fetchAuthorProfile ?? ((authorId: string) => getUserBaseInfo(authorId).catch(() => null));
  // 私有态默认走带鉴权的详情接口，只投影 is_digg / is_favor（详情接口不返回 relation，
  // 作者关系由 authorProfile 源负责；`relation` 曾是永为 null 的死字段，已删除）。
  const fetchArticlePrivate =
    options.fetchArticlePrivate ?? ((id: string) => getArticlePrivateState(id));

  // 用户态只在服务端剔除；客户端（跳转 / 首屏 hydration）要原样保留，靠它渲染"已点赞"。
  // 私有字段清单来自 `readerPrivateFields.ts` —— 与客户端 30s 缓存用的是同一份（ADR-0016 约束 2）。
  const articleForRender = (article: ArticleDetail) =>
    mode === "server" ? withoutPrivateFields(article) : article;

  // 第一波：三个请求只依赖路由里的文章 id，**同时发起**。
  // 正文走 30s SWR（ADR-0016 决策 4）：30 秒内重进同一篇文章直接命中、不再请求；过期则
  // 旧值先上屏、后台静默刷新。写缓存前剔除 `is_digg` / `is_favor`（私有字段不进缓存）；
  // 服务端渲染的正文同样经过 `articleForRender` 剔除 —— 它要进按 URL 键的 30s 共享缓存。
  const articleSource = useReaderSwrAsyncData({
    key: () => readerArticleCacheKey(articleId.value),
    handler: () => fetchArticle(articleId.value).then(articleForRender),
    mode,
    cache: activeSwrCache,
    sanitizeForCache: withoutPrivateFields,
  });
  const scoreSource = useReaderSwrAsyncData<ArticleScoreSummary | null>({
    key: () => readerArticleScoreCacheKey(articleId.value),
    handler: () => fetchScore(articleId.value),
    mode,
    cache: activeSwrCache,
    lazy: true,
    watch: [articleId],
  });

  // 用户私有态（ADR-0016 决策 2）：已赞 / 已收藏是**登录用户私有**数据，
  // 既不能进 SSR payload（ADR-0016 约束 2），也不能进 30 秒 SWR（那是共享缓存）。
  // 所以它不走 `useReaderSwrAsyncData`，而是单独的 `useAsyncData`：
  //   - `server: false`：服务端不取、也不把值写进 payload；
  //   - `getCachedData: () => undefined`：任何 cause 都不读缓存/payload，真发请求；
  //   - `immediate: false`：登录态由页面在 `initializeSession()` 之后显式触发
  //     （匿名时不必多打一次接口）。
  // `article-private-<id>` 这个 key 只用于同页去重，不承载任何缓存值。
  const articlePrivateSource = useAsyncData<ArticlePrivateState | null>(
    () => readerArticlePrivateCacheKey(articleId.value),
    () => fetchArticlePrivate(articleId.value),
    { server: false, lazy: true, immediate: false, getCachedData: () => undefined },
  );

  // 私有态补进本次渲染的正文（按钮据此显示"已点赞"，数字据此覆盖 SSR payload 的旧值），
  // 不写回缓存：下一次重进仍按匿名 payload 先渲染，再由页面补一次私有态请求。
  function applyArticlePrivateState(state: ArticlePrivateState | null | undefined) {
    if (!state || !articleSource.data.value) {
      return;
    }
    articleSource.data.value = {
      ...articleSource.data.value,
      is_digg: state.is_digg,
      is_favor: state.is_favor,
      // 权威计数一起回填（ADR-0016 后续修订）：payload 里的数字是写之前的快照，
      // 只补两个布尔会留下"按钮已赞、数字没变"。
      digg_count: state.digg_count,
      favor_count: state.favor_count,
    };
  }

  /** 页面在登录初始化完成后调用：取一次私有态并补进当前正文（有评论时同步补齐评论私有态）。 */
  async function refreshArticlePrivate() {
    await articlePrivateSource.refresh();
    const state = articlePrivateSource.data.value ?? null;
    applyArticlePrivateState(state);
    if (commentsPager.currentItems.value.length > 0) {
      await commentsPager.refreshCurrentPage().catch(() => null);
    }
    return state;
  }

  const authorId = computed(() => articleSource.data.value?.author_id || "");

  // 第二波的两个源在**同一个同步段里建好**（`immediate: false` → 现在不取数，等正文回来再 refresh）。
  // 为什么必须建在这里、不能挪到下面 await 之后：`useAsyncData` 要求 setup/Nuxt 上下文，
  // 而跨过 `usePagedResourceCache` 的 await 再调用，服务端渲染里会丢上下文（实测 500）。
  // 另外它们都 `immediate: false`：key 依赖正文里的 author_id，让 key 变化/监听自动取数
  // 会和下面的显式第二波重复发请求（dedupe=cancel 只是把前一个取消掉）。
  const authorInfoSource = useReaderSwrAsyncData<ArticleAuthorInfo | null>({
    key: () => readerArticleAuthorInfoCacheKey(authorId.value || articleId.value),
    handler: () => (authorId.value ? fetchAuthorInfo(authorId.value) : Promise.resolve(null)),
    mode,
    cache: activeSwrCache,
    immediate: false,
  });
  const authorProfileSource = useAsyncData<ArticleAuthorProfile | null>(
    () => readerArticleAuthorBaseCacheKey(authorId.value || articleId.value),
    () => (authorId.value ? fetchAuthorProfile(authorId.value) : Promise.resolve(null)),
    { server: false, lazy: true, immediate: false },
  );

  // 先启动作者第二波，再等待评论分页：正文先于评论回来时作者统计立即发起，
  // 不必被慢评论接口串行卡住（消除 commentsPager → authorWave 的隐藏瀑布）。
  const authorWave = (async () => {
    await articleSource;
    if (!authorId.value) {
      return;
    }

    const tasks: Array<Promise<unknown>> = [];
    if (mode !== "server") {
      // 作者主页资料本来就不进 SSR（server: false），首屏与切页都在客户端补齐。
      tasks.push(inNuxtContext(() => authorProfileSource.refresh()));
    }
    if (mode !== "hydration") {
      // 统计三项由服务端渲染 / 由第二波补：hydrating 时 payload 里已经有，不重复请求。
      // 用 refreshIfNeeded 而非 refresh：30 秒内重进同一篇时命中 30s SWR、请求数为 0
      // （#85 验收）；手工刷新（用户动作）仍走 refresh，必须真发请求。
      tasks.push(inNuxtContext(() => authorInfoSource.refreshIfNeeded()));
    }
    await Promise.allSettled(tasks);
  })();

  const payloadData = (nuxtApp as { payload?: { data?: Record<string, unknown> } } | null)?.payload?.data;
  // 首屏 hydration 优先复用 SSR 写入 payload 的匿名评论第 1 页（与 useHomePageSources 同口径），
  // 消除水合期重复 GET /api/comments 与 30s 匿名 SSR 缓存窗口内的评论区 Hydration Mismatch。
  const readHydratedCommentsPage1 = (): ArticleCommentsPage | null => {
    if (mode !== "hydration") return null;
    const cached = payloadData?.[readerArticleCommentsCacheKey(articleId.value)] as ArticleCommentsPage | undefined;
    if (cached && Array.isArray(cached.items)) {
      return {
        items: withoutPrivateFieldsFromItems(cached.items),
        hasMore: Boolean(cached.hasMore),
      };
    }
    return null;
  };
  let hydratedCommentsConsumed = false;

  // 评论分页首屏：客户端跳转时后台取（先出骨架），服务端与首屏 hydration 等它（SSR 内容 / 不闪）。
  // 服务端渲染的评论条目要匿名化：评论的"我点过赞""和作者的关系"都是登录用户私有状态；
  // 客户端侧 30 秒内重进同一篇文章直接命中缓存（缓存里同样不含私有态）。
  const commentsPager = await usePagedResourceCache<CommentRootItem>({
    cacheKey: () => readerArticleCommentsCacheKey(articleId.value),
    pageSize: () => ROOT_COMMENT_PAGE_SIZE,
    initialLoad: mode === "navigation" ? "background" : "block",
    swrCache: activeSwrCache,
    sanitizeForCache: (page) => ({
      ...page,
      items: withoutPrivateFieldsFromItems(page.items),
    }),
    fetchPage: async (page, limit) => {
      if (page === 1 && !hydratedCommentsConsumed) {
        hydratedCommentsConsumed = true;
        const fromPayload = readHydratedCommentsPage1();
        if (fromPayload) {
          return fromPayload;
        }
      }
      try {
        const payload = await fetchComments(articleId.value, page, limit);
        return mode === "server"
          ? { items: withoutPrivateFieldsFromItems(payload.items), hasMore: payload.hasMore }
          : payload;
      } catch {
        // 评论区失败不抛错：评论是次要数据，不能把整页带崩。
        return { items: [], hasMore: false };
      }
    },
  });

  if (mode === "server") {
    await Promise.all([articleSource, scoreSource, commentsPager.ready, authorWave]);
    const page1 = commentsPager.pages.value[1];
    if (payloadData && page1) {
      payloadData[readerArticleCommentsCacheKey(articleId.value)] = {
        items: withoutPrivateFieldsFromItems(page1.items),
        hasMore: Boolean(page1.hasMore),
      } satisfies ArticleCommentsPage;
    }
  }

  /**
   * 阅读页取数模块统一管写响应（ADR-0016 决策 4 / 票 282）：
   * 页面只上报「读者做了什么 + 写响应」，不接触缓存单例与缓存键。
   *
   * - 写响应带权威字段：直接覆盖本次渲染的正文（权威计数 + 私有态），**不做本地 ±1**；
   * - 写响应为空：不 patch、不造脏值，但仍失效客户端 30s SWR；
   * - 每次写都只删正文键 `readerArticleCacheKey(id)`：那份是写之前烤进去的匿名快照，
   *   留着会让「返回/重进」先渲染旧数字再等 TTL。匿名服务端渲染缓存、首页与评论
   *   分页缓存、私有态独立源都不在这条治理面内，一概不动。
   */
  function reportArticleWrite(report: ArticleWriteReport) {
    const current = articleSource.data.value;
    if (current) {
      if (report.kind === "digg") {
        const result = report.result;
        if (typeof result?.is_digg === "boolean" && typeof result.digg_count === "number") {
          articleSource.data.value = {
            ...current,
            is_digg: result.is_digg,
            digg_count: result.digg_count,
          } as ArticleDetail;
        }
      } else {
        // 收藏写响应（含 null）的空值防御在纯函数里，页面与这里都不手写第二份判空。
        articleSource.data.value = (applyArticleFavoriteResult(current, report.result) ?? undefined) as ArticleDetail | undefined;
      }
    }
    // 缓存键拼接与主动失效都留在这里：服务端不碰客户端缓存，其它键一概不删。
    activeSwrCache?.delete(readerArticleCacheKey(articleId.value));
  }

  return {
    article: articleSource.data,
    articlePending: articleSource.pending,
    articleError: articleSource.error,
    refreshArticle: articleSource.refresh,
    /** 页面上报一次读者写动作：回填与缓存失效由本模块收口。 */
    reportArticleWrite,
    /** 登录用户私有态（只进本次渲染，不进 payload / SWR）。 */
    articlePrivate: articlePrivateSource.data,
    refreshArticlePrivate,
    authorInfo: authorInfoSource.data,
    refreshAuthorInfo: authorInfoSource.refresh,
    authorProfile: authorProfileSource.data,
    refreshAuthorProfile: authorProfileSource.refresh,
    articleScoreSummary: scoreSource.data,
    articleScoreSummaryPending: scoreSource.pending,
    refreshArticleScoreSummary: scoreSource.refresh,
    commentsPager,
  };
}
