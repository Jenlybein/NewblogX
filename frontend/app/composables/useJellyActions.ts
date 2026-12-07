import type { AgentRunEvent } from "~/services/ai";
import { createArticle, favoriteArticle, setArticleDigg } from "~/services/article";
import { followUser } from "~/services/follow";
import type { JellyHeadingTarget, JellyReaderContextApi } from "~/composables/useJellyReaderContext";
import { errorMessage } from "~/utils/errorMessage";
import type { JellyActionCard, JellyActionCardStatus, JellyClientActionName } from "~/utils/jellyChatSync";

// 捏捏前端动作分发器（票 #539）：
//
// 三档放权（前端纵深防御）：
//   - 第 2 档无副作用动作（navigate_page / scroll_to_heading / set_theme / open_modal）：
//     仅在实时首次收到且不在 executedActionIds 中时自动执行，执行前立即落盘防重；
//   - 第 3 档有副作用写操作（like_article / bookmark_article / follow_author / create_draft_with_outline）：
//     前后端双重强制 confirm: true，绝不自动执行，仅转为消息内确认卡片，点击「确认执行」后调用真实业务接口。

const AUTO_ACTIONS: ReadonlySet<JellyClientActionName> = new Set([
  "navigate_page",
  "scroll_to_heading",
  "set_theme",
  "open_modal",
]);

const WRITE_ACTIONS: ReadonlySet<JellyClientActionName> = new Set([
  "like_article",
  "bookmark_article",
  "follow_author",
  "create_draft_with_outline",
]);

const FORBIDDEN_SCHEME_SUBSTRINGS = [
  "://",
  "http:",
  "https:",
  "javascript:",
  "data:",
  "vbscript:",
  "file:",
] as const;

const READER_EXACT_ROUTES: ReadonlySet<string> = new Set([
  "/",
  "/articles",
  "/collections",
  "/projects",
  "/search",
  "/studio",
  "/messages",
  "/history",
]);

const READER_SEGMENT_PREFIXES = [
  "/article/",
  "/collections/",
  "/projects/",
  "/users/",
  "/search/",
  "/studio/",
  "/messages/",
  "/history/",
] as const;

const MAX_NAVIGATE_PATH_LEN = 512;

function hasControlCharsOrBackslash(input: string): boolean {
  for (let i = 0; i < input.length; i += 1) {
    const code = input.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f || input[i] === "\\") {
      return true;
    }
  }
  return false;
}

function hasUnsafePathSegment(pathname: string): boolean {
  if (pathname.includes("\\") || pathname.includes("//") || hasControlCharsOrBackslash(pathname)) {
    return true;
  }
  const segments = pathname.split("/");
  return segments.some((seg) => seg === "." || seg === "..");
}

function matchesReaderWhitelist(pathname: string): boolean {
  if (READER_EXACT_ROUTES.has(pathname)) {
    return true;
  }
  for (const prefix of READER_SEGMENT_PREFIXES) {
    if (pathname.startsWith(prefix)) {
      const rest = pathname.slice(prefix.length).replace(/^\/+|\/+$/gu, "");
      return rest.length > 0;
    }
  }
  return false;
}

/** 前端纵深防御：严格校验站内同源读者页相对路径白名单（与后端 ValidateNavigatePath 同口径）。 */
export function sanitizeJellyNavigatePath(rawPath: unknown): string | null {
  if (typeof rawPath !== "string" || rawPath.length === 0 || rawPath.length > MAX_NAVIGATE_PATH_LEN) {
    return null;
  }
  if (hasControlCharsOrBackslash(rawPath)) {
    return null;
  }
  const trimmed = rawPath.trim();
  if (!trimmed || !trimmed.startsWith("/") || trimmed.startsWith("//")) {
    return null;
  }
  const lower = trimmed.toLowerCase();
  if (FORBIDDEN_SCHEME_SUBSTRINGS.some((token) => lower.includes(token))) {
    return null;
  }

  let parsed: URL;
  try {
    parsed = new URL(trimmed, "https://jelly.local");
  } catch {
    return null;
  }
  if (parsed.origin !== "https://jelly.local") {
    return null;
  }

  // 直接从原始路径取 pathname（避免 URL 规范化悄悄吞掉 `/article/../admin` 再放行）。
  const queryIdx = trimmed.indexOf("?");
  const hashIdx = trimmed.indexOf("#");
  const endIdx =
    queryIdx >= 0 && hashIdx >= 0
      ? Math.min(queryIdx, hashIdx)
      : queryIdx >= 0
        ? queryIdx
        : hashIdx >= 0
          ? hashIdx
          : trimmed.length;
  const rawPathname = trimmed.slice(0, endIdx);
  if (!rawPathname.startsWith("/") || rawPathname.startsWith("//")) {
    return null;
  }

  let decodedPathname: string;
  try {
    decodedPathname = decodeURIComponent(rawPathname);
  } catch {
    return null;
  }

  if (hasUnsafePathSegment(rawPathname) || hasUnsafePathSegment(decodedPathname)) {
    return null;
  }

  const lowerPath = decodedPathname.toLowerCase();
  if (
    lowerPath === "/admin" ||
    lowerPath.startsWith("/admin/") ||
    lowerPath === "/api" ||
    lowerPath.startsWith("/api/")
  ) {
    return null;
  }

  if (!matchesReaderWhitelist(decodedPathname)) {
    return null;
  }

  if (parsed.search) {
    try {
      const decodedSearch = decodeURIComponent(parsed.search).toLowerCase();
      if (
        decodedSearch.includes("javascript:") ||
        decodedSearch.includes("data:") ||
        decodedSearch.includes("vbscript:")
      ) {
        return null;
      }
    } catch {
      return null;
    }
  }

  return trimmed;
}

export function isAllowedJellyNavigatePath(rawPath: unknown): boolean {
  return sanitizeJellyNavigatePath(rawPath) !== null;
}

export interface ParsedJellyUiAction {
  actionId: string;
  action: JellyClientActionName;
  confirm: boolean;
  label: string;
  params: Record<string, unknown>;
}

export function isWriteClientAction(action: JellyClientActionName): boolean {
  return WRITE_ACTIONS.has(action);
}

/** 校验并解析 SSE `ui_action` 载荷；写操作无论载荷如何均强制 `confirm: true`。 */
export function parseJellyUiActionEvent(
  data: Record<string, unknown> | undefined,
  fallbackId = "",
): ParsedJellyUiAction | null {
  if (!data || typeof data !== "object") return null;
  const rawAction = typeof data.action === "string" ? data.action.trim() : "";
  if (
    !AUTO_ACTIONS.has(rawAction as JellyClientActionName) &&
    !WRITE_ACTIONS.has(rawAction as JellyClientActionName)
  ) {
    return null;
  }
  const action = rawAction as JellyClientActionName;
  const rawActionId = typeof data.action_id === "string" ? data.action_id.trim() : "";
  const actionId = rawActionId || fallbackId.trim();
  if (!actionId) return null;

  const rawParams =
    data.params && typeof data.params === "object" && !Array.isArray(data.params)
      ? { ...(data.params as Record<string, unknown>) }
      : {};

  const rawLabel = typeof data.label === "string" ? data.label.trim() : "";
  const label = rawLabel || defaultActionLabel(action);

  // 纵深防御：有副作用写操作恒为 confirm: true，彻底免疫伪造载荷。
  const confirm = WRITE_ACTIONS.has(action) ? true : Boolean(data.confirm);

  return {
    actionId,
    action,
    confirm,
    label,
    params: rawParams,
  };
}

function defaultActionLabel(action: JellyClientActionName): string {
  switch (action) {
    case "navigate_page":
      return "跳转站内页面";
    case "scroll_to_heading":
      return "滚动到目标章节";
    case "set_theme":
      return "切换站点主题";
    case "open_modal":
      return "打开登录弹窗";
    case "like_article":
      return "点赞文章";
    case "bookmark_article":
      return "收藏文章";
    case "follow_author":
      return "关注作者";
    case "create_draft_with_outline":
      return "创建草稿并前往写作页";
    case "dom_click":
      return "执行页面点击操作";
  }
}

export interface JellyActionsDeps {
  getExecutedActionIds: () => string[];
  markActionExecuted: (actionId: string) => void;
  readerContext?: JellyReaderContextApi | null;
  navigate?: (path: string) => Promise<void> | void;
  scrollToHeading?: (target: JellyHeadingTarget) => boolean;
  setTheme?: (theme: "light" | "dark" | "system") => void;
  openModal?: (modal: "auth") => void;
  ensureLoggedIn?: () => Promise<boolean>;
  requestLogin?: () => void;
  likeArticle?: (articleId: string) => Promise<unknown>;
  bookmarkArticle?: (articleId: string) => Promise<unknown>;
  followAuthor?: (userId: string) => Promise<unknown>;
  createDraft?: (title: string, outlineMarkdown: string) => Promise<{ id: string }>;
}

export type JellyActionDispatchResult =
  | { kind: "executed"; actionId: string; action: JellyClientActionName }
  | { kind: "skipped_duplicate"; actionId: string }
  | { kind: "skipped_replay"; actionId: string }
  | { kind: "card"; card: JellyActionCard }
  | { kind: "invalid" };

export interface JellyActionCardExecutionResult {
  status: JellyActionCardStatus;
  resultText?: string;
  errorMessage?: string;
}

function defaultNavigate(path: string): Promise<void> | void {
  return navigateTo(path) as Promise<void> | void;
}

function defaultSetTheme(theme: "light" | "dark" | "system") {
  useUiStore().setTheme(theme);
}

function defaultOpenModal(modal: "auth") {
  if (modal === "auth") {
    useUiStore().openAuthModal();
  }
}

function defaultEnsureLoggedIn(): Promise<boolean> {
  return useAuthStore().initializeSession();
}

function defaultRequestLogin(): void {
  useUiStore().openAuthModal();
}

async function defaultCreateDraft(title: string, outlineMarkdown: string): Promise<{ id: string }> {
  const created = await createArticle({
    title,
    content: outlineMarkdown,
    category_id: null,
    tag_ids: [],
    comments_toggle: true,
    visibility_status: "visible",
    status: 1,
  });
  return { id: String(created.id) };
}

function readStringParam(params: Record<string, unknown>, key: string): string {
  const val = params[key];
  return typeof val === "string" ? val.trim() : "";
}

export function useJellyActions(deps: JellyActionsDeps) {
  const navigate = deps.navigate ?? defaultNavigate;
  const scrollToHeading =
    deps.scrollToHeading ??
    ((target: JellyHeadingTarget) => deps.readerContext?.scrollToHeading(target) ?? false);
  const setTheme = deps.setTheme ?? defaultSetTheme;
  const openModal = deps.openModal ?? defaultOpenModal;
  const ensureLoggedIn = deps.ensureLoggedIn ?? defaultEnsureLoggedIn;
  const requestLogin = deps.requestLogin ?? defaultRequestLogin;
  const likeArticle = deps.likeArticle ?? ((articleId: string) => setArticleDigg(articleId, true));
  const bookmarkArticle = deps.bookmarkArticle ?? ((articleId: string) => favoriteArticle(articleId));
  const followAuthor = deps.followAuthor ?? ((userId: string) => followUser(userId));
  const createDraft = deps.createDraft ?? defaultCreateDraft;

  function isAlreadyExecuted(actionId: string): boolean {
    return deps.getExecutedActionIds().includes(actionId);
  }

  async function handleUiAction(
    event: AgentRunEvent,
    options: { isReplay?: boolean } = {},
  ): Promise<JellyActionDispatchResult> {
    const parsed = parseJellyUiActionEvent(event.data, event.id);
    if (!parsed) {
      return { kind: "invalid" };
    }

    // 第 3 档：有副作用写操作（或任何 confirm=true 动作）只生成确认卡片，绝不自动执行。
    if (parsed.confirm || isWriteClientAction(parsed.action)) {
      return {
        kind: "card",
        card: {
          actionId: parsed.actionId,
          action: parsed.action,
          label: parsed.label,
          params: parsed.params,
          status: "pending",
        },
      };
    }

    // 幂等防重：已执行过的 action_id 或回放态绝不重复触发自动动作。
    if (isAlreadyExecuted(parsed.actionId)) {
      return { kind: "skipped_duplicate", actionId: parsed.actionId };
    }
    if (options.isReplay) {
      return { kind: "skipped_replay", actionId: parsed.actionId };
    }

    // 执行前二次参数校验（纵深防御）
    if (parsed.action === "navigate_page") {
      const safePath = sanitizeJellyNavigatePath(parsed.params.path);
      if (!safePath) {
        return { kind: "invalid" };
      }
      deps.markActionExecuted(parsed.actionId);
      await navigate(safePath);
      return { kind: "executed", actionId: parsed.actionId, action: parsed.action };
    }

    if (parsed.action === "scroll_to_heading") {
      const headingId = readStringParam(parsed.params, "heading_id");
      const headingText = readStringParam(parsed.params, "heading_text");
      if (!headingId && !headingText) {
        return { kind: "invalid" };
      }
      deps.markActionExecuted(parsed.actionId);
      scrollToHeading({
        ...(headingId ? { headingId } : {}),
        ...(headingText ? { headingText } : {}),
      });
      return { kind: "executed", actionId: parsed.actionId, action: parsed.action };
    }

    if (parsed.action === "set_theme") {
      const theme = readStringParam(parsed.params, "theme").toLowerCase();
      if (theme !== "light" && theme !== "dark" && theme !== "system") {
        return { kind: "invalid" };
      }
      deps.markActionExecuted(parsed.actionId);
      setTheme(theme);
      return { kind: "executed", actionId: parsed.actionId, action: parsed.action };
    }

    if (parsed.action === "open_modal") {
      const modal = readStringParam(parsed.params, "modal").toLowerCase();
      if (modal !== "auth") {
        return { kind: "invalid" };
      }
      deps.markActionExecuted(parsed.actionId);
      openModal("auth");
      return { kind: "executed", actionId: parsed.actionId, action: parsed.action };
    }

    return { kind: "invalid" };
  }

  /** 用户在确认卡片上显式点击「确认执行」后，调用真实站内写接口。 */
  async function executeConfirmationCard(card: JellyActionCard): Promise<JellyActionCardExecutionResult> {
    if (card.status === "confirmed" || isAlreadyExecuted(card.actionId)) {
      return { status: "confirmed", resultText: card.resultText || "已完成执行" };
    }

    const loggedIn = await ensureLoggedIn();
    if (!loggedIn) {
      requestLogin();
      return { status: "pending", errorMessage: "请先登录后再确认执行。" };
    }

    try {
      switch (card.action) {
        case "like_article": {
          const articleId = readStringParam(card.params, "article_id");
          if (!articleId) {
            return { status: "failed", errorMessage: "缺少有效的文章 ID，无法点赞。" };
          }
          await likeArticle(articleId);
          deps.markActionExecuted(card.actionId);
          return { status: "confirmed", resultText: "已点赞该文章" };
        }
        case "bookmark_article": {
          const articleId = readStringParam(card.params, "article_id");
          if (!articleId) {
            return { status: "failed", errorMessage: "缺少有效的文章 ID，无法收藏。" };
          }
          await bookmarkArticle(articleId);
          deps.markActionExecuted(card.actionId);
          return { status: "confirmed", resultText: "已收藏到默认收藏夹" };
        }
        case "follow_author": {
          const userId = readStringParam(card.params, "user_id");
          if (!userId) {
            return { status: "failed", errorMessage: "缺少有效的作者 ID，无法关注。" };
          }
          await followAuthor(userId);
          deps.markActionExecuted(card.actionId);
          return { status: "confirmed", resultText: "已关注该作者" };
        }
        case "create_draft_with_outline": {
          const title = readStringParam(card.params, "title");
          const outlineMarkdown = readStringParam(card.params, "outline_markdown");
          if (!title || !outlineMarkdown) {
            return { status: "failed", errorMessage: "草稿标题或大纲内容为空，无法创建。" };
          }
          const created = await createDraft(title, outlineMarkdown);
          const draftId = String(created?.id || "").trim();
          if (!draftId) {
            return { status: "failed", errorMessage: "草稿创建未返回文章 ID。" };
          }
          const targetPath = sanitizeJellyNavigatePath(
            `/studio/write?article_id=${encodeURIComponent(draftId)}`,
          );
          deps.markActionExecuted(card.actionId);
          if (targetPath) {
            await navigate(targetPath);
          }
          return { status: "confirmed", resultText: "草稿已创建并跳转写作页" };
        }
        default:
          return { status: "failed", errorMessage: "不支持的确认操作类型。" };
      }
    } catch (error) {
      return {
        status: "failed",
        errorMessage: errorMessage(error, "操作执行失败，请稍后重试。"),
      };
    }
  }

  return {
    handleUiAction,
    executeConfirmationCard,
  };
}

export type JellyActionsApi = ReturnType<typeof useJellyActions>;
