<script setup lang="ts">
import type { ArticleHeadingAnchor } from "~/composables/useArticleMarkdown";
import { computed, defineAsyncComponent, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { IconEye, IconHeart, IconMessageCircle2, IconMessageCirclePlus, IconThumbUp, IconX } from "@tabler/icons-vue";
import { useDialog, useMessage } from "naive-ui";
import ArticleActionsBar from "~/components/article/ArticleActionsBar.vue";
import ArticlePageSkeleton from "~/components/article/ArticlePageSkeleton.vue";
import ArticleOutlineAside from "~/components/article/ArticleOutlineAside.vue";
import { getArticleScoreSummary } from "~/services/ai";
import { useSiteStore } from "~/stores/site";
import ArticleTocAnchor from "~/components/article/ArticleTocAnchor.vue";
import AppAvatar from "~/components/common/AppAvatar.vue";
import CommentThread from "~/components/comment/CommentThread.vue";
import { useArticleDigg } from "~/composables/useArticleDigg";
import { useArticleComments } from "~/composables/useArticleComments";
import { useArticleOutlineContext } from "~/composables/useArticleOutlineContext";
import { useArticlePageSources } from "~/composables/useArticlePageSources";
import { useArticlePrivateSession } from "~/composables/useArticlePrivateSession";
import { useArticleWritePolicy } from "~/composables/useArticleWritePolicy";
import { useDraftChatJump } from "~/composables/useDraftChatJump";
import { useJellyAssistantContext } from "~/composables/useJellyAssistant";
import { useJellyReaderContext } from "~/composables/useJellyReaderContext";
import { useMotionPreference } from "~/composables/useMotionPreference";
import { useParallax } from "~/composables/useParallax";
import { useReaderLoginGate } from "~/composables/useReaderLoginGate";
import { useReadingProgress } from "~/composables/useReadingProgress";
import { useSectionReveal } from "~/composables/useSectionReveal";
import { followUser, unfollowUser } from "~/services/follow";
import { ApiBusinessError } from "~/services/http/errors";
import { markArticleViewed, setArticleDigg } from "~/services/article";
import { createComment, deleteComment, diggComment, getReplyComments } from "~/services/comment";
import type { ArticleFavoriteResult } from "~/types/api";
import { resolveArticleEditEntry } from "~/utils/articleEdit";
import { formatCount, formatDateTimeLabel } from "~/utils/format";
import { getAuthorButtonLabel, isFollowing } from "~/utils/relation";
import { resolveAvatarInitial } from "~/utils/avatar";
import { brandAbsoluteAssetUrl, brandDescription, brandFullName } from "~/utils/brand";
import { confirmDestructive } from "~/utils/confirmDestructive";
import { articleJsonLd, breadcrumbJsonLd, canonicalArticleUrl, siteOrigin } from "~/utils/seo";
import { errorMessage } from "~/utils/errorMessage";
import { hasMathExpression } from "~/utils/markdownMathSyntax";
import type { ShadowSelectionSnapshot } from "~/utils/shadowSelection";

const route = useRoute();
const router = useRouter();
const ArticleMarkdownRenderer = defineAsyncComponent(() => import("~/components/common/MarkdownRenderSurface.vue"));
const ArticleScoreModal = defineAsyncComponent(() => import("~/components/article/ArticleScoreModal.vue"));
const CommentComposerSheet = defineAsyncComponent(() => import("~/components/comment/CommentComposerSheet.vue"));
const FavoriteFolderModal = defineAsyncComponent(() => import("~/components/favorite/FavoriteFolderModal.vue"));
const articleId = computed(() => route.params.id as string);
const authStore = useAuthStore();
const uiStore = useUiStore();
const message = useMessage();
// 删除评论的二次确认走全站统一的 `dialog.warning`（`confirmDestructive`），
// 与消息中心 / 历史记录等删除动作同一口径。
const dialog = useDialog();
const shadowPreviewRef = ref<{
  scrollToHeading: (id: string) => boolean;
  scrollToHeadingTarget?: (
    target: { headingId?: string; headingText?: string },
    options?: { highlight?: boolean },
  ) => boolean;
  getHeadingElement: (id: string) => HTMLElement | null;
  getSelectionSnapshot?: () => ShadowSelectionSnapshot | null;
} | null>(null);
const articleHeadings = ref<ArticleHeadingAnchor[]>([]);
const jellyAssistant = useJellyAssistantContext();
const jellyReaderContext = useJellyReaderContext();
const selectionSnapshot = ref<ShadowSelectionSnapshot | null>(null);

const ARTICLE_LIKE_DEBOUNCE_MS = 600;
const favoriteModalOpen = ref(false);
const favoriteModalMounted = ref(false);
const articleScoreModalOpen = ref(false);
const articleScoreModalMounted = ref(false);
const siteStore = useSiteStore();

watch(favoriteModalOpen, (open) => {
  if (open) favoriteModalMounted.value = true;
});
watch(articleScoreModalOpen, (open) => {
  if (open) articleScoreModalMounted.value = true;
});

/**
 * 站点是否开着「文章质量评分」（2026-11-28）。
 *
 * 关掉之后读者站**不显示任何分数**：按钮与弹窗整块隐藏，评分请求也不发起
 * （scoreSource 是 lazy 的，只有点按钮才取数，所以隐藏按钮就同时省掉了请求）。
 *
 * 判据按**开关**而不是"有没有分数数据"：线上历史文章都还留着评分记录，
 * 若按数据判，运营关掉开关后仍会看到旧分数，会以为开关没生效。
 */
const scoreEnabled = computed(
  () => siteStore.runtimeConfig?.article?.score_enabled !== false,
);
// 互动条（票 236）评论动作的两块落点：#comments 区块 = 滚动目标，评论框 = 聚焦目标；平滑滚动跟随动效偏好。
const commentsSectionRef = ref<HTMLElement | null>(null);

const { prefersReducedMotion } = useMotionPreference();

// 动效档位 C：文章页首屏（hero）做一个区块进场；正文 markdown 段落一律不进场。
// 装饰记号接一条 ≤10px 的视差（motion-v useScroll），减少动态下两者都归零。
const { target: revealTarget, revealStyle } = useSectionReveal();
const { parallaxStyle } = useParallax();

// 文章页取数编排（ADR-0016 决策 3）：正文 / 评论 / 评分在 composable 里同时发起，
// 作者资料依赖正文里的 author_id、作为第二波；客户端跳转不等数据，先出骨架。
const {
  article,
  articlePending,
  articleError,
  refreshArticle,
  refreshArticlePrivate,
  reportArticleWrite,
  authorInfo,
  refreshAuthorInfo,
  authorProfile,
  refreshAuthorProfile,
  articleScoreSummary,
  articleScoreSummaryPending,
  refreshArticleScoreSummary,
  commentsPager,
} = await useArticlePageSources({
  articleId: () => articleId.value,
  // 评分关闭（2026-11-28 / ADR-0037）时不发 type=1 请求：
  // 页面上没有任何分数面可显示，取一次只会多一次往返。
  // `lazy` 只把取数延后到路由空闲，并不等于"不取"，所以这里显式拦住。
  fetchScore: async (id: string) => {
    if (!scoreEnabled.value) {
      return null;
    }
    return getArticleScoreSummary(id).catch(() => null);
  },
});

// 阅读页左栏目录树（票 220 / 决定清单 A9–A11）：从 `?from=<kind>:<id>` 找回读者
// 点进来的那棵树。树**只在客户端取数**（SSR 阶段不发请求，ADR-0016 的渲染边界与
// 匿名缓存策略不变），站内跳转先出与真实三栏版式同构的骨架；没有归属树时整栏
// 不出现，右栏标题大纲与阅读进度保持原样。
const outlineFrom = computed(() => String(route.query.from ?? ""));
const {
  context: articleOutlineContext,
  pending: articleOutlinePending,
  active: outlineColumnVisible,
} = useArticleOutlineContext({ articleId, from: outlineFrom });

// 右栏：≥1101 常驻；≤1100 收成右侧「文章栏」抽屉，避免把正文压成窄列。
const articleAsideOpen = ref(false);
const articleAsideTabRef = ref<HTMLButtonElement | null>(null);
const articleAsideCloseRef = ref<HTMLButtonElement | null>(null);

function openArticleAside() {
  articleAsideOpen.value = true;
  void nextTick(() => articleAsideCloseRef.value?.focus());
}

function closeArticleAside(returnFocus: boolean) {
  articleAsideOpen.value = false;
  if (returnFocus) void nextTick(() => articleAsideTabRef.value?.focus());
}

function handleArticleAsideKeydown(event: KeyboardEvent) {
  if (event.key !== "Escape") return;
  if (selectionSnapshot.value) {
    selectionSnapshot.value = null;
  }
  if (articleAsideOpen.value) {
    closeArticleAside(true);
  }
}

function handleArticleSelectionChange(snapshot: ShadowSelectionSnapshot | null) {
  selectionSnapshot.value = snapshot;
}

function clearSelectionAsk() {
  if (selectionSnapshot.value) {
    selectionSnapshot.value = null;
  }
}

const selectionAskVisible = computed(
  () =>
    Boolean(selectionSnapshot.value?.text) &&
    siteStore.aiInfo?.assistant_enabled !== false &&
    Boolean(article.value),
);

const selectionAskStyle = computed(() => {
  const snap = selectionSnapshot.value;
  if (!snap || typeof window === "undefined") {
    return {};
  }
  const vw = window.innerWidth || 1024;
  const centerX = snap.rect.left + snap.rect.width / 2;
  const clampedLeft = Math.max(56, Math.min(vw - 56, centerX));
  const preferTop = snap.rect.top - 44;
  const clampedTop = preferTop >= 12 ? preferTop : Math.min((window.innerHeight || 768) - 48, snap.rect.bottom + 8);
  return {
    left: `${Math.round(clampedLeft)}px`,
    top: `${Math.round(clampedTop)}px`,
  };
});

async function handleAskJellyFromSelection() {
  const text = selectionSnapshot.value?.text?.trim() || "";
  selectionSnapshot.value = null;
  if (!text) return;

  if (!(await requireLogin())) {
    return;
  }
  jellyReaderContext?.setSelection(articleId.value, text);
  if (jellyAssistant?.isCollapsed.value) {
    jellyAssistant.expand();
  }
  jellyAssistant?.open();
}

let unregisterHeadingScroller: (() => void) | null = null;

watch(
  articleId,
  (nextArticleId) => {
    closeArticleAside(false);
    selectionSnapshot.value = null;
    unregisterHeadingScroller?.();
    unregisterHeadingScroller =
      jellyReaderContext?.registerHeadingScroller(nextArticleId, (target) => {
        if (shadowPreviewRef.value?.scrollToHeadingTarget) {
          return shadowPreviewRef.value.scrollToHeadingTarget(target, { highlight: true });
        }
        if (target.headingId) {
          return shadowPreviewRef.value?.scrollToHeading(target.headingId) ?? false;
        }
        return false;
      }) ?? null;
  },
  { immediate: true },
);

const articleLoadError = computed(() => {
  const error = articleError.value;
  if (!error) {
    return "";
  }

  if (error instanceof ApiBusinessError) {
    return error.message;
  }

  if (error instanceof Error) {
    return error.message;
  }

  return "文章详情暂时无法加载。";
});
const authorId = computed(() => article.value?.author_id || "");
// 读者侧封面固定居中（object-fit: cover），不再消费取景参数（票 204）：
// 上传时已定形成 16:9，未定形过的旧封面也按居中兜底，不出现空白或拉伸。
// 切页时（还没有正文）先出骨架；重试（正文已在）不闪骨架。
const articleSkeleton = computed(() => articlePending.value && !article.value);

// 互动统一登录前置（票 238 范围 7）：收藏 / 关注 / 评论提交先问登录态，
// 未登录只弹登录框、不打接口 —— 否则请求层的 markPossiblyExpired() 会把用户的
// 登录态打成失效。分享不在此列：它是纯前端 clipboard、不打任何接口，
// 游客也应该能复制链接（票 247 的修正）。
const requireLogin = useReaderLoginGate();
const { jumpToDraftChat } = useDraftChatJump();
// 评论输入面板（决定清单 §4）：内嵌输入框退役，改成一枚「去发表评论」按钮 + 底部滑出面板。
// 登录前置由 `openCommentSheet` 统一收口，未登录只弹登录框、不打接口、不展开面板。
const commentSheetOpen = ref(false);
const commentSheetMounted = ref(false);
watch(commentSheetOpen, (open) => {
  if (open) commentSheetMounted.value = true;
});

async function openCommentSheet() {
  if (!(await requireLogin())) {
    return;
  }
  commentSheetOpen.value = true;
}

async function handleCommentInvite() {
  await openCommentSheet();
}

function closeCommentSheet() {
  commentSheetOpen.value = false;
  // 关闭即清回复目标：下次打开默认是「发表评论」，而不是悄悄接着回复上一个人。
  clearReplyTarget();
}

// 评论区状态机（票 238）：回复分页、回复目标、点赞/提交的统一入口。
// 页面只负责接线与模板渲染，逻辑与登录前置都在 composable 里（可单测）。
const {
  comments,
  submitting: commentSubmitting,
  replyTarget,
  clearReplyTarget,
  replyLoading,
  replyPages,
  replyHasPrevious,
  replyHasNext,
  replyLoadedPages,
  handleReply,
  handleCommentDigg,
  handleCreateComment,
  handleLoadReplies,
  handleNextReplies,
  handlePreviousReplies,
  handleDeleteComment: performDeleteComment,
} = useArticleComments({
  articleId: () => String(articleId.value),
  pager: commentsPager,
  requireLogin,
  fetchReplies: (id, rootId, page, limit) => getReplyComments(id, rootId, page, limit),
  createComment,
  diggComment,
  deleteComment,
  refreshArticle: () => refreshArticle(),
  openComposer: () => openCommentSheet(),
  notify: message,
});

/**
 * 谁能看到「删除」（与后端 `domain.CanDelete` 同口径）：
 * **管理员 / 这条评论的作者 / 这篇文章的作者**。
 *
 * 判定收在页面里而不是组件里：组件拿不到登录态与文章作者。管理员标识也不在这里
 * 复写"角色取值 = 管理员"这条映射 —— `useArticleWritePolicy` 已经从
 * `authStore.currentUser` 推出了 `isAdmin`，读者站只该有那一份映射。
 *
 * 藏按钮只是体验：真正的拦截在后端，界面不给别人看入口即可。
 */
function canDeleteComment(comment: { user_id?: string | null }): boolean {
  const profileId = authStore.profileId;
  if (!profileId) {
    return false;
  }

  if (isAdminUser.value) {
    return true;
  }

  return profileId === comment.user_id || profileId === authorId.value;
}

/**
 * 点「删除」：先弹二次确认，确认之后才交给 composable 发请求。
 *
 * 确认文案必须说清后果：删一级评论会**连同它下面的全部回复一起删掉** ——
 * 读者点的是"一条"，实际会消失一串，这句话不能省。子评论只删自己，但仍不可恢复。
 */
function handleDeleteComment(commentId: string, rootId?: string) {
  confirmDestructive(dialog, {
    title: rootId ? "删除回复" : "删除评论",
    content: rootId
      ? "删掉这条回复后不可恢复。"
      : "删除这条评论会连同它下面的全部回复一起删除，且不可恢复。",
    onConfirm: () => performDeleteComment(commentId, rootId),
  });
}

// 正文主题由 MarkdownShadowPreview 内置（token 驱动，明暗自动跟随站点根类）；
// katex 只保留基线布局样式（分数/根号/字体），按需动态加载：无数学公式的文章不下载 katex.min.css。
const resolvedKatexCssUrl = ref("");
let katexCssLoader: Promise<string> | null = null;
function ensureKatexCssUrl() {
  if (resolvedKatexCssUrl.value) return;
  if (!katexCssLoader) {
    katexCssLoader = import("katex/dist/katex.min.css?url").then((mod) => {
      resolvedKatexCssUrl.value = mod.default;
      return mod.default;
    });
  }
}

/**
 * 给读者渲染的正文（ADR-0034）。
 *
 * 后端会多返回一个 content_display：里面的图片已按用途套上压缩样式，
 * 未过审的图被换成占位块。原 content 仍是原图地址 —— 编辑器回填只读它，
 * 所以保存时不会把样式后缀写进库。
 *
 * 没有 content_display（正文里没有本站图片、或后端没启用派生）时回落原正文，
 * 两者内容一致，只是图片不带样式后缀。
 */
const articleContentForReaders = computed(
  () => article.value?.content_display || article.value?.content || "",
);
const articleHasMath = computed(() => hasMathExpression(articleContentForReaders.value));
watch(
  articleHasMath,
  (hasMath) => {
    if (hasMath && import.meta.client) {
      ensureKatexCssUrl();
    }
  },
  { immediate: true },
);
const articleSupportStyleHrefs = computed(() =>
  articleHasMath.value && resolvedKatexCssUrl.value ? [resolvedKatexCssUrl.value] : [],
);
const { activeHeadingId, progressPercent } = useReadingProgress(
  computed(() => articleHeadings.value.map((heading) => heading.id)),
  (id) => shadowPreviewRef.value?.getHeadingElement(id) ?? null,
);
const authorInitial = computed(() => resolveAvatarInitial(article.value?.author_name, "A"));
const authorRelationText = computed(() => getAuthorButtonLabel(authorProfile.value?.relation));
const isSelfAuthor = computed(() => authStore.profileId != null && String(authStore.profileId) === authorId.value);
/** 作者公开主页：作者卡上的头像 / 昵称 / @id 都指向它。 */
const authorProfileLink = computed(() => (authorId.value ? `/users/${authorId.value}` : ""));
// 「编辑」入口（票 213 / 决定清单 C4）：只给作者本人，且与页头「创作」共用同一个
// 站点发布开关（`entryVisible`）。判定收在纯函数里（`utils/articleEdit.ts`），
// 页面只负责把两个既有信号喂给它 —— 别人 / 游客 / 未登录都拿不到入口。
const { entryVisible: writeEntryVisible, isAdmin: isAdminUser } = useArticleWritePolicy();
const articleEditEntry = computed(() =>
  resolveArticleEditEntry({
    articleId: articleId.value,
    isSelfAuthor: isSelfAuthor.value,
    writeEntryVisible: writeEntryVisible.value,
  }),
);
const articleScoreButtonLabel = computed(() => {
  if (articleScoreSummaryPending.value) {
    return "文章质量总分：读取中";
  }

  if (!articleScoreSummary.value?.has_score) {
    return "文章质量总分：--";
  }

  return `文章质量总分：${articleScoreSummary.value.total_score ?? "--"}`;
});
// 点赞状态机（乐观更新 + 脏标记 + 防抖 + 文案猜方向）见 composable。
// 这块混在页面里时没人愿意通读，所以单独成文并带测试。
const {
  articleIsDigged,
  articleDiggCount,
  articleLikePending,
  articleLikeDebouncing,
  articleDiggTouched,
  handleLike,
  dispose: disposeArticleDigg,
} = useArticleDigg({
  articleId: () => articleId.value,
  snapshot: () => ({ isDigg: article.value?.is_digg, diggCount: article.value?.digg_count }),
  patchArticle: (isDigg, diggCount) => {
    // 页面只上报「读者做了什么」：写响应回填权威计数 / 清客户端 30s SWR /
    // 私有态覆盖 / 缓存键拼接已收进阅读页取数模块（票 282、ADR-0016 决策 4）。
    reportArticleWrite({ kind: "digg", result: { is_digg: isDigg, digg_count: diggCount } });
  },
  // 点赞/收藏是写操作：用**目标态**接口（不是 toggle），写响应带回权威计数。
  setDigg: setArticleDigg,
  ensureLoggedIn: () => authStore.initializeSession(),
  openAuthModal: () => uiStore.openAuthModal(),
  notify: message,
  debounceMs: ARTICLE_LIKE_DEBOUNCE_MS,
});

// 登录态补取私有态（评审票 248 / P0-4）：
// 只在 onMounted 里判一次 initializeSession() 会漏掉「用户在文章页被弹登录框、
// 登录成功后才成为已登录」这条路径 —— 私有态永不请求，按钮继续显示未赞（库里其实已赞）。
// 这里同时接住两条触发（首屏初始化 / 登录态 false→true），单飞闸门保证一次登录只补一次。
const articlePrivateSession = useArticlePrivateSession({
  isLoggedIn: () => authStore.isLoggedIn,
  initializeSession: () => authStore.initializeSession(),
  refreshPrivate: () => refreshArticlePrivate(),
  // 用户已经手动点过赞时不覆盖乐观结果（ADR-0016 约束 3）。
  shouldSkip: () => articleDiggTouched.value,
});

async function handleFavorite() {
  if (!(await requireLogin())) {
    return;
  }
  favoriteModalOpen.value = true;
}

// 互动条的唯一状态源（票 236 验收：右栏 / 右栏抽屉与 hero 那份绑同一份 props，不可能不同步）：
// 点赞取 `useArticleDigg` 的乐观值（票 235），收藏 / 评论 / 已藏态取正文的权威字段。
const articleActionProps = computed(() => ({
  diggCount: articleDiggCount.value,
  favorCount: article.value?.favor_count ?? 0,
  commentCount: article.value?.comment_count ?? 0,
  isDigged: articleIsDigged.value,
  isFavor: Boolean(article.value?.is_favor),
  likePending: articleLikePending.value,
  likeDebouncing: articleLikeDebouncing.value,
}));

function scrollToComments() {
  commentsSectionRef.value?.scrollIntoView({ behavior: prefersReducedMotion.value ? "auto" : "smooth", block: "start" });
}

/** 「底部」按钮：滚到评论区起点（= 正文末尾）。页脚不是内容，不作为落点。 */
function handleScrollToEnd() {
  scrollToComments();
}

/** 「到顶」按钮：与「到底」成对，回到正文开头。 */
function handleScrollToTop() {
  if (!import.meta.client) return;
  window.scrollTo({ top: 0, behavior: prefersReducedMotion.value ? "auto" : "smooth" });
}

const commentSheetRef = ref<{ clear: () => void } | null>(null);
const authorFollowPending = ref(false);

/** 互动条的「评论」：直接开输入面板（未登录先弹登录框），不再滚动 + 聚焦。 */
function handleCommentJump() {
  closeArticleAside(false);
  void openCommentSheet();
}

/** 面板提交：成功后清空输入并收起面板（失败时 composer 保留用户输入）。 */
async function handleCommentSubmit(content: string) {
  const sent = await handleCreateComment(content);
  if (sent) {
    commentSheetRef.value?.clear();
    closeCommentSheet();
  }
}

async function handleShare() {
  // 分享是纯前端 clipboard、不打任何接口，因此**不需要**登录前置（票 247）：
  // 游客复制文章链接和登录用户没有任何区别，弹登录框只会伤害体验。
  if (!import.meta.client) return;

  const shareUrl = `${window.location.origin}/article/${articleId.value}`;

  try {
    await navigator.clipboard.writeText(shareUrl);
    message.success("文章链接已复制");
  } catch {
    message.error("复制失败，请手动复制地址栏链接");
  }
}

function handleFavoriteUpdated(payload: ArticleFavoriteResult | null) {
  // 页面只上报收藏写响应（含空值）：权威计数回填、空值防御与客户端 30s SWR
  // 主动失效都由阅读页取数模块统一管（票 282、ADR-0016 决策 4/6）。
  reportArticleWrite({ kind: "favorite", result: payload });
}

function handleArticleScoreOpen() {
  // 双保险：按钮已经 v-if 了，但热键 / 未来的新入口也可能调到这里。
  if (!scoreEnabled.value) {
    return;
  }

  articleScoreModalOpen.value = true;
  if (!articleScoreSummary.value) {
    void refreshArticleScoreSummary();
  }
}

async function handleAuthorFollow() {
  if (authorFollowPending.value) {
    return;
  }

  if (!(await requireLogin())) {
    return;
  }

  if (!authorId.value) {
    return;
  }

  if (isSelfAuthor.value) {
    message.info("这是你自己发布的文章。");
    return;
  }

  authorFollowPending.value = true;
  try {
    if (isFollowing(authorProfile.value?.relation)) {
      await unfollowUser(authorId.value);
      message.success("已取消关注");
    } else {
      await followUser(authorId.value);
      message.success("已关注作者");
    }
    await refreshAuthorProfile();
    await refreshAuthorInfo();
  } catch (error) {
    message.error(errorMessage(error, "关注操作失败"));
  } finally {
    authorFollowPending.value = false;
  }
}

async function handlePrivateMessage() {
  if (!(await requireLogin())) {
    return;
  }

  if (isSelfAuthor.value) {
    message.info("不能给自己发送私信。");
    return;
  }

  // 作者 id 来自正文（第一波就到），昵称与头像也在正文里；relation 来自第二波
  // 作者资料源，没到就按 0（陌生人）处理，不阻塞跳转。
  if (!authorId.value) {
    message.error("作者信息尚未就绪，请稍后再试");
    return;
  }

  void jumpToDraftChat({
    receiverId: authorId.value,
    receiverNickname: article.value?.author_name || "新会话",
    receiverAvatar: article.value?.author_avatar || "",
    relation: authorProfile.value?.relation ?? 0,
  });
}

function handleTocJump(id: string) {
  if (!id) {
    return;
  }

  closeArticleAside(false);
  // 标题渲染在正文的 shadow DOM 里，跳转必须经由预览组件提供的入口。
  // 这里没有 document.getElementById 的回退：主文档里根本查不到这些 id，
  // 写了也永远是 null（原实现留下的死代码，随目录滚动一并清理）。
  shadowPreviewRef.value?.scrollToHeading(id);
}

function handleArticleHeadingsChange(nextHeadings: ArticleHeadingAnchor[]) {
  articleHeadings.value = nextHeadings;
}

const commentsPending = computed(() => commentsPager.pending.value);
// 页码不再上屏（决定清单 §3 第 16 条删掉了分页的页码与条数话术），只在翻页按钮的
// 可用态里用到「有没有上一页 / 下一页」。
const hasPreviousCommentPage = computed(() => commentsPager.hasPreviousPage.value);
const hasNextCommentPage = computed(() => commentsPager.hasNextPage.value);

async function handlePreviousCommentPage() {
  await commentsPager.goToPreviousPage();
}

async function handleNextCommentPage() {
  await commentsPager.goToNextPage();
}

onMounted(() => {
  window.addEventListener("keydown", handleArticleAsideKeydown);
  window.addEventListener("scroll", clearSelectionAsk, { passive: true });
  markArticleViewed(articleId.value).catch(() => undefined);
  // 首屏 hydration 的 payload 是**匿名**的：点赞/收藏态不在里面（ADR-0016 约束 2）。
  // 登录初始化完成后必须补一次用户态请求（ADR-0016 决策 2/6），否则硬刷新后
  // 按钮永远显示"未赞"。这条请求不走 SWR、只投影私有字段，不污染共享缓存。
  // 页内登录成功那一路由 `useArticlePrivateSession` 的 watch 兜住（单飞去重）。
  void articlePrivateSession.initialize();
});

watch(
  [articleId, () => article.value?.title ?? ""],
  ([nextArticleId, nextTitle]) => {
    jellyReaderContext?.setActiveArticle(nextArticleId, nextTitle);
  },
  { immediate: true },
);

onUnmounted(() => {
  jellyReaderContext?.clearActiveArticle(articleId.value);
  unregisterHeadingScroller?.();
  unregisterHeadingScroller = null;
  window.removeEventListener("keydown", handleArticleAsideKeydown);
  window.removeEventListener("scroll", clearSelectionAsk);
  // 定时器归 composable 管，页面只负责通知它该收尾了。
  disposeArticleDigg();
});

// 机器读数（票 314 交付 4–6）：规范地址 / 分享卡片 / JSON-LD。
//
// 三样都只写 head，不动任何页面行为：地址栏仍然是 `?from=collection:5`，
// `route.query.from`（第 89 行）照常决定左侧抽屉显示哪棵树。
//
// 规范地址的域名取运行时 `siteUrl` 而不是从请求头反推：同一篇文章的
// `?from=` / `?utm_source=` 变体各自命中不同的 SSR 缓存键，但它们必须输出
// **同一条** canonical，否则"给搜索引擎去重"这件事本身会去重失败。
const runtimeConfig = useRuntimeConfig();
const siteUrl = computed(() => String(runtimeConfig.public.siteUrl || ""));
const canonicalUrl = computed(() => canonicalArticleUrl(siteUrl.value, articleId.value));

useSeoMeta({
  title: computed(() => article.value?.title || "文章详情"),
  description: computed(() => brandDescription(article.value?.abstract)),
  ogTitle: computed(() => article.value?.title || "文章详情"),
  ogDescription: computed(() => brandDescription(article.value?.abstract)),
  ogImage: computed(() => article.value?.cover || ""),
  // 票 314 交付 5：分享卡片声明成"一篇文章"（微信 / X / Discord 才会按文章卡片渲染，
  // 而不是当成"一个网站"）。og:url 用规范地址，与 canonical 同源。
  ogType: "article",
  ogUrl: canonicalUrl,
  // 发布时间取 `created_at`：库里没有 `published_at` 列（本票零 DDL 的硬约束），
  // 记录时间就是读者能看到的那一个"发布"时刻。空值不输出空标签。
  articlePublishedTime: computed(() => article.value?.created_at || undefined),
  // `article:author` 在 OG 里是可以重复的字段（多作者），所以这里给数组；空值时给
  // undefined 而不是空数组 —— 空数组会让 unhead 输出一条 `content` 为空的标签。
  articleAuthor: computed(() => (article.value?.author_name ? [article.value.author_name] : undefined)),
  articleTag: computed(() => (article.value?.tags?.length ? article.value.tags : undefined)),
});

// 票 314 交付 4/6：canonical 是 head 里的一行，不是一次跳转；Article 与 BreadcrumbList
// 埋成两条独立的 application/ld+json（带 key，水合与路由切换时原地替换，不叠加）。
useHead(() => {
  const current = article.value;

  return {
    link: [{ rel: "canonical", href: canonicalUrl.value }],
    script: current
      ? [
          {
            key: "seo-article-jsonld",
            type: "application/ld+json",
            innerHTML: JSON.stringify(
              articleJsonLd({
                url: canonicalUrl.value,
                siteUrl: siteUrl.value,
                siteName: brandFullName(),
                siteLogoUrl: brandAbsoluteAssetUrl(siteUrl.value, "logo"),
                title: current.title,
                abstract: current.abstract,
                cover: current.cover,
                createdAt: current.created_at,
                updatedAt: current.updated_at,
                authorName: current.author_name,
                authorId: current.author_id,
                tags: current.tags,
                categoryName: current.category_name,
              }),
            ),
          },
          {
            key: "seo-breadcrumb-jsonld",
            type: "application/ld+json",
            innerHTML: JSON.stringify(
              breadcrumbJsonLd({
                homeName: "首页",
                homeUrl: `${siteOrigin(siteUrl.value)}/`,
                articleTitle: current.title,
                articleUrl: canonicalUrl.value,
              }),
            ),
          },
        ]
      : [],
  };
});
</script>

<template>
  <div class="article-page">
    <!-- 切页先出骨架：正文还没到时按文章页版式占位，不再让 Suspense 等"数据齐了才切页"。 -->
    <ArticlePageSkeleton v-if="articleSkeleton" />

    <section v-else-if="articleLoadError" class="article-paper article-paper--state">
      <h1 class="article-state__title">文章详情暂不可用</h1>
      <p class="article-state__copy">
        {{ articleLoadError === "文章不存在" ? "当前文章详情暂不可用，请稍后重试或返回列表选择其他文章。" : articleLoadError }}
      </p>
      <div class="article-state__actions">
        <button type="button" class="article-action" @click="router.back()">返回上一页</button>
        <NuxtLink to="/search" class="article-action">返回搜索页</NuxtLink>
      </div>
    </section>

    <template v-else>
      <header ref="revealTarget" class="article-hero motion-reveal" :style="revealStyle">
        <div class="article-hero__main">
          <p class="article-eyebrow">
            <span class="article-eyebrow__mark motion-parallax" aria-hidden="true" :style="parallaxStyle" />
            阅读
          </p>
          <h1 class="article-hero__title">{{ article?.title }}</h1>
          <p class="article-hero__abstract">{{ article?.abstract }}</p>

          <div class="article-hero__taxonomy">
            <span v-if="article?.category_name" class="article-chip article-chip--mark">
              文章分类：{{ article.category_name }}
            </span>
            <span v-for="tag in article?.tags || []" :key="tag" class="article-chip">#{{ tag }}</span>
          </div>

          <dl class="article-meta">
            <div class="article-meta__item">
              <dt>发布</dt>
              <dd>{{ formatDateTimeLabel(article?.created_at) }}</dd>
            </div>
            <div class="article-meta__item">
              <dt><IconEye :size="16" /><span class="sr-only">阅读数</span></dt>
              <dd>{{ formatCount(article?.view_count || 0) }}</dd>
            </div>
            <div class="article-meta__item">
              <dt><IconThumbUp :size="16" /><span class="sr-only">点赞数</span></dt>
              <dd>{{ formatCount(articleDiggCount) }}</dd>
            </div>
            <div class="article-meta__item">
              <dt><IconHeart :size="16" /><span class="sr-only">收藏数</span></dt>
              <dd>{{ formatCount(article?.favor_count || 0) }}</dd>
            </div>
            <div class="article-meta__item">
              <dt><IconMessageCircle2 :size="16" /><span class="sr-only">评论数</span></dt>
              <dd>{{ formatCount(article?.comment_count || 0) }}</dd>
            </div>
          </dl>
        </div>

        <div class="article-actions">
          <!-- 评分关闭时整块不显示（2026-11-28）：开关要关得死，不能留一个"能点但没有分"的按钮。 -->
          <button
            v-if="scoreEnabled"
            type="button"
            class="article-action"
            @click="handleArticleScoreOpen"
          >
            {{ articleScoreButtonLabel }}
          </button>
          <!-- 「编辑」入口（票 213 门控：仅作者本人 + 站点允许发布）：票 236 起紧贴质量评分右侧。 -->
          <NuxtLink
            v-if="articleEditEntry"
            :to="articleEditEntry.href"
            class="article-action article-action--compact"
            :aria-label="articleEditEntry.ariaLabel"
            :title="articleEditEntry.ariaLabel"
          >编辑</NuxtLink>
        </div>
      </header>

      <!-- hero 互动条的挂载点（决定清单 §3 第 13 条）：现在只在 ≥1101 的桌面右栏常驻时
           由 CSS 隐藏；≤1100 右栏收成抽屉后，互动条跟着进抽屉，正文里不再单占一条。 -->
      <section class="article-paper article-actions-card article-actions-card--hero">
        <ArticleActionsBar
          v-bind="articleActionProps"
          variant="hero"
          @like="handleLike"
          @favorite="handleFavorite"
          @share="handleShare"
          @comment="handleCommentJump"
          @bottom="handleScrollToEnd"
          @top="handleScrollToTop"
        />
      </section>

      <!-- 目录不再占文章布局的一列（验收反馈：不要挤正文）：它是贴在窗口左边缘的
           可收起抽屉，见页面末尾的 ArticleOutlineAside。正文布局恒定两列。 -->
      <button
        ref="articleAsideTabRef"
        type="button"
        class="article-aside-tab"
        aria-controls="article-aside-panel"
        :aria-expanded="articleAsideOpen"
        @click="openArticleAside"
      >
        文章栏
      </button>
      <Transition name="aside-scrim">
        <button
          v-if="articleAsideOpen"
          type="button"
          class="article-aside-scrim"
          aria-label="关闭文章侧栏"
          tabindex="-1"
          @click="closeArticleAside(true)"
        ></button>
      </Transition>

      <div class="article-layout">
        <div class="article-main">
          <section v-if="article?.cover" class="article-paper article-paper--cover">
            <img :src="article.cover" :alt="article.title" class="article-cover" />
          </section>

          <section class="article-paper article-paper--body">
            <div class="article-body">
              <ArticleMarkdownRenderer
                ref="shadowPreviewRef"
                :source="articleContentForReaders"
                :extra-style-hrefs="articleSupportStyleHrefs"
                article-class="markdown-body"
                @headings-change="handleArticleHeadingsChange"
                @selection-change="handleArticleSelectionChange"
              />
            </div>
          </section>

          <section id="comments" ref="commentsSectionRef" class="article-paper comment-panel">
            <div class="comment-panel__head">
              <h2 class="comment-panel__title">评论区</h2>
              <span class="comment-panel__count">{{ formatCount(article?.comment_count || 0) }} 条评论</span>
            </div>

            <!-- 评论输入面板的入口（决定清单 §4 第 18 条）：内嵌 textarea 退役，
                 这里只留一枚高对比按钮；点它（或互动条的「评论」、某个楼层的「回复」）都会
                 从窗口底部居中滑出同一个面板。 -->
            <div class="comment-panel__invite-row">
              <button
                type="button"
                class="article-action article-action--primary comment-panel__invite"
                data-role="comment-invite"
                @click="handleCommentInvite"
              >
                <IconMessageCirclePlus :size="18" aria-hidden="true" />
                <span>去发表评论</span>
              </button>
            </div>

            <div class="comment-panel__thread">
              <CommentThread
                :comments="comments"
                :loading-replies="replyLoading"
                :reply-pages="replyPages"
                :reply-has-previous="replyHasPrevious"
                :reply-has-next="replyHasNext"
                :reply-loaded-pages="replyLoadedPages"
                :can-delete="canDeleteComment"
                @reply="handleReply"
                @digg="handleCommentDigg"
                @delete="handleDeleteComment"
                @load-replies="handleLoadReplies"
                @next-replies="handleNextReplies"
                @previous-replies="handlePreviousReplies"
              />
            </div>

            <!-- 分页行（决定清单 §3 第 16 条）：不显示分页的页码与条数话术（读者不需要"内部实现"），
                 翻页按钮保留，但只有第一页且没有下一页时整行都不渲染（不留一排点不动的按钮）。 -->
            <div
              v-if="comments.length && (hasPreviousCommentPage || hasNextCommentPage)"
              class="comment-panel__pagination comment-panel__pagination--bare"
            >
              <div class="comment-panel__pagination-actions">
                <button
                  type="button"
                  class="article-action article-action--compact"
                  :disabled="!hasPreviousCommentPage"
                  @click="handlePreviousCommentPage"
                >
                  上一页
                </button>
                <button
                  type="button"
                  class="article-action article-action--compact"
                  :disabled="!hasNextCommentPage || commentsPending"
                  @click="handleNextCommentPage"
                >
                  下一页
                </button>
              </div>
            </div>
          </section>
        </div>

        <aside
          id="article-aside-panel"
          class="article-aside article-aside-drawer"
          data-drawer-label="文章栏"
          :role="articleAsideOpen ? 'dialog' : undefined"
          :aria-modal="articleAsideOpen ? 'true' : undefined"
          aria-label="文章栏"
          :class="{ 'is-aside-open': articleAsideOpen }"
        >
          <button
            ref="articleAsideCloseRef"
            type="button"
            class="article-aside__close"
            aria-label="收起文章侧栏"
            @click="closeArticleAside(true)"
          >
            <IconX :size="16" aria-hidden="true" />
          </button>
          <section class="article-paper article-author">

            <div class="article-author__head">
              <!-- 头像 / 昵称 / @id 三处都指向作者的公开主页：之前整张卡是死的，
                   读者看到作者想点进去，点哪儿都没反应（2026-11-12）。 -->
              <NuxtLink
                v-if="authorProfileLink"
                :to="authorProfileLink"
                class="article-author__avatar-link"
                :aria-label="`查看 ${article?.author_name} 的公开主页`">
                <AppAvatar
                  :size="64"
                  :src="article?.author_avatar"
                  :name="article?.author_name"
                  :fallback="authorInitial"
                />
              </NuxtLink>
              <AppAvatar
                v-else
                :size="64"
                :src="article?.author_avatar"
                :name="article?.author_name"
                :fallback="authorInitial"
              />
              <div class="article-author__identity">
                <div class="article-author__name-row">
                  <NuxtLink
                    v-if="authorProfileLink"
                    :to="authorProfileLink"
                    class="article-author__name article-author__name--link">
                    {{ article?.author_name }}
                  </NuxtLink>
                  <span v-else class="article-author__name">{{ article?.author_name }}</span>
                  <span class="article-chip">文章作者</span>
                </div>
                <p class="article-author__handle">
                  <NuxtLink
                    v-if="authorProfileLink"
                    :to="authorProfileLink"
                    class="article-author__handle-link">
                    @{{ article?.author_username }}
                  </NuxtLink>
                  <template v-else>@{{ article?.author_username }}</template>
                </p>
                <p class="article-author__joined">
                  加入于 {{ formatDateTimeLabel(article?.author_created_time) || "暂未公开" }}
                </p>
              </div>
            </div>

            <p class="article-author__abstract">
              {{ article?.author_abstract || authorProfile?.abstract || "这位作者暂未补充个人简介。" }}
            </p>

            <dl class="article-author__stats">
              <div class="article-author__stat">
                <dt>文章</dt>
                <dd>{{ formatCount(authorInfo?.article_count || 0) }}</dd>
              </div>
              <div class="article-author__stat">
                <dt>阅读</dt>
                <dd>{{ formatCount(authorInfo?.article_visited_count || 0) }}</dd>
              </div>
              <div class="article-author__stat">
                <dt>粉丝</dt>
                <dd>{{ formatCount(authorInfo?.fans_count || 0) }}</dd>
              </div>
            </dl>

            <div class="article-author__actions">
              <button
                type="button"
                class="article-action"
                :disabled="authorFollowPending || isSelfAuthor"
                :aria-busy="authorFollowPending"
                @click="handleAuthorFollow"
              >
                {{ isSelfAuthor ? "这是你" : authorRelationText }}
              </button>
              <button type="button" class="article-action" @click="handlePrivateMessage">私信</button>
            </div>
          </section>

          <!-- 互动条（票 236）：右栏顺序固定为 作者简介 → 互动条 → 目录。
               props 与 <1024px 底部固定条共用 `articleActionProps`（同一状态源）。 -->
          <section class="article-paper article-actions-card">
            <ArticleActionsBar
              v-bind="articleActionProps"
              @like="handleLike"
              @favorite="handleFavorite"
              @share="handleShare"
              @comment="handleCommentJump"
              @bottom="handleScrollToEnd"
              @top="handleScrollToTop"
            />
          </section>

          <ArticleTocAnchor
            :headings="articleHeadings"
            :active-heading-id="activeHeadingId"
            :progress-percent="progressPercent"
            @jump="handleTocJump"
          />
        </aside>
      </div>

      <!-- 窄屏兜底那条固定条已删除（决定清单 §3 第 12 条）：互动条只在右栏（含抽屉）与 hero 下方各一份，
           宽度由 CSS 断点互斥，任何视口都只出现一份可见。 -->
    </template>

    <!-- 目录抽屉：贴在窗口左边缘，展开时覆盖正文（不占列、不挤正文），收起后只剩一条窄标。
         只有文章真的有归属树时才出现。 -->
    <ArticleOutlineAside
      v-if="outlineColumnVisible"
      :context="articleOutlineContext"
      :pending="articleOutlinePending"
      :current-article-id="articleId"
    />

    <ArticleScoreModal
      v-if="articleScoreModalMounted"
      v-model:show="articleScoreModalOpen"
      title="文章质量评分摘要"
      :loading="articleScoreSummaryPending"
      :data="articleScoreSummary ?? null"
      empty-text="当前文章还没有公开评分摘要。"
    />

    <!-- 底部评论输入面板（决定清单 §4）：宽 min(92vw,640px)、居中、无暗色遮罩、
         点面板外 / Esc / × 都可关闭；提交成功后面板自动收起。 -->
    <CommentComposerSheet
      v-if="commentSheetMounted"
      ref="commentSheetRef"
      v-model:show="commentSheetOpen"
      :loading="commentSubmitting || commentsPending"
      :title="replyTarget ? `回复 ${replyTarget.nickname}` : '发表评论'"
      :placeholder="replyTarget ? '补充你的回复内容…' : '写下你的看法，帮助更多读者补齐思路。'"
      :submit-label="replyTarget ? '发送回复' : '发表评论'"
      @submit="handleCommentSubmit" />

    <FavoriteFolderModal
      v-if="favoriteModalMounted"
      v-model:show="favoriteModalOpen"
      :article-id="String(articleId)"
      :article-title="article?.title || '当前文章'"
      @updated="handleFavoriteUpdated"
    />

    <button
      v-if="selectionAskVisible"
      type="button"
      class="article-selection-ask"
      :style="selectionAskStyle"
      aria-label="带着选中内容向捏捏提问"
      @mousedown.prevent
      @click="handleAskJellyFromSelection"
    >
      问捏捏
    </button>
  </div>
</template>
