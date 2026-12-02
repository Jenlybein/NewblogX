import { computed, getCurrentScope, onScopeDispose, ref, watch } from "vue";

import type { JellyAssistantApi } from "~/composables/useJellyAssistant";
import { useJellyActions, type JellyActionsDeps } from "~/composables/useJellyActions";
import { useJellyReaderContext, type JellyReaderContextApi } from "~/composables/useJellyReaderContext";
import { SHADOW_SELECTION_MAX_CHARS } from "~/utils/shadowSelection";
import {
  AgentRunStreamError,
  cancelAgentRun,
  createAgentRun,
  getAgentCapabilities,
  streamAgentRun,
  submitAgentToolResult,
  type AgentRunCreateInput,
  type AgentRunCreateResult,
  type AgentRunEvent,
  type AiConversationMessage,
  type StreamAgentRunOptions,
} from "~/services/ai";
import { ApiBusinessError, ApiTimeoutError } from "~/services/http/errors";
import type { AgentCapabilities, AgentRunToolResultInput } from "~/types/api";
import {
  STALE_DOM_SNAPSHOT_MESSAGE,
  loadPageAgentDomController,
  type JellyDomActionResult,
  type JellyDomController,
} from "~/utils/jellyDomController";
import {
  DEFAULT_DOM_ALLOWED_ACTIONS,
  isForbiddenDomRoute,
  isReadOnlyGuideDomRoute,
  type DomAgentMode,
  type DomSnapshotPayload,
} from "~/utils/jellyDomGuard";
import { BRAND, brandFullName } from "~/utils/brand";
import {
  JELLY_PERSIST_THROTTLE_MS,
  JELLY_TAB_HEARTBEAT_INTERVAL_MS,
  JELLY_TAB_HEARTBEAT_TTL_MS,
  cloneJellyActionCard,
  cloneJellyPersistedMessage,
  compareJellyStreamCursor,
  createBrowserJellySyncTransport,
  formatCrossArticleConversationHistory,
  generateJellyTabId,
  isJellySessionIdleExpired,
  isRemoteRunLockFresh,
  isRunWindowExpired,
  normalizeJellyScope,
  normalizeJellyUserId,
  readJellyChatBucket,
  resolveJellyScopeFromPath,
  trimMessagesToCap,
  writeJellyChatBucket,
  type JellyActionCard,
  type JellyActiveRunState,
  type JellyPersistedMessage,
  type JellyStorageLike,
  type JellyStoredErrorKind,
  type JellySyncMessage,
  type JellySyncTransport,
} from "~/utils/jellyChatSync";

// 捏捏 AI 面板（票 10 / 修订 票 536）的状态层。
//
// 面板开关仍消费共享 `useJellyAssistant` 实例（`isOpen` 是唯一开关真相源）；
// 本模块负责：
//   - 新一代智能体运行态三接口（POST /runs + GET /stream?after= + POST /cancel）；
//   - 按「用户 + 作用域」隔离的 localStorage 分桶（单分桶 ≤20 条，文章分桶 LRU ≤15）；
//   - BroadcastChannel 跨标签页实时同步流式吐字与并发输入锁（带心跳 TTL）；
//   - 刷新 / 重开 5 分钟内按游标无缝断点续传，超期保留已生成内容并提供一键重试；
//   - 修订 ADR-0010：关闭 / 收起面板不取消后台运行态，仅显式点「停止回答」触发 /cancel。

export type JellyPanelErrorKind = JellyStoredErrorKind;

/** 可行动错误文案，不把原始异常甩给读者。 */
export const JELLY_PANEL_ERROR_TEXTS: Record<JellyPanelErrorKind, string> = {
  timeout: "等太久了：AI 这次没有按时回答。稍后再试，或者把问题拆短一点。",
  quota: "今天的 AI 配额用完了，明天再来就恢复了；也可以先去后台看看用量。",
  disabled: "AI 还开着小差：站点暂时关闭了 AI 助手。",
  auth: "登录状态过期了，先重新登录再问吧。",
  expired: "该次对话已超过 5 分钟续传窗口，已保留已生成内容，可点击重试。",
  generic: "这次回答中断了，请稍后再试一次。",
};

/** 空态四个快捷问句：点击只填进输入框，不自动发送（避免用户被代发）。 */
export const JELLY_QUICK_QUESTIONS = [
  "帮我找几篇讲 Go 并发的文章",
  "这篇长文的核心观点是什么？",
  "帮我把这段话改得更克制",
  "站内有哪些高赞的 Nuxt 笔记？",
] as const;

export interface JellyArticleQuickAction {
  label: string;
  prompt: string;
  intentHint: string;
}

/** 阅读页伴读专属快捷动作：点击后附带 intent_hint 直接发起当前文章伴读，后端短路直达。 */
export const JELLY_ARTICLE_QUICK_ACTIONS: readonly JellyArticleQuickAction[] = [
  { label: "30 秒看懂本文", prompt: "30 秒看懂本文", intentHint: "article_summary" },
  { label: "梳理核心观点", prompt: "梳理核心观点", intentHint: "article_key_points" },
  { label: "帮我出 3 道理解题", prompt: "帮我出 3 道理解题", intentHint: "article_quiz" },
] as const;

export interface JellySendOptions {
  intentHint?: string;
  selectedText?: string;
}

function extractStructuredErrorCode(error: unknown): string | undefined {
  if (!error || typeof error !== "object") return undefined;
  if (error instanceof AgentRunStreamError) {
    return error.errorCode?.trim() || undefined;
  }
  if (error instanceof ApiBusinessError) {
    if (error.errorCode?.trim()) {
      return error.errorCode.trim();
    }
    const data = error.data;
    if (data && typeof data === "object" && !Array.isArray(data)) {
      const code = (data as Record<string, unknown>).error_code;
      if (typeof code === "string" && code.trim()) {
        return code.trim();
      }
    }
    return undefined;
  }
  const candidate = error as Record<string, unknown>;
  for (const key of ["errorCode", "error_code", "code"] as const) {
    const val = candidate[key];
    if (typeof val === "string" && val.trim()) {
      return val.trim();
    }
  }
  return undefined;
}

function extractNumericStatus(error: unknown): { code?: number; status?: number } {
  if (!error || typeof error !== "object") return {};
  const candidate = error as Record<string, unknown>;
  const code = typeof candidate.code === "number" ? candidate.code : undefined;
  const status =
    typeof candidate.statusCode === "number"
      ? candidate.statusCode
      : typeof candidate.status === "number"
        ? candidate.status
        : undefined;
  return { code, status };
}

/**
 * 把后端/网络错误按结构化错误码（apperr code / 协议码 1003 / HTTP 状态码）归到可行动文案之一。
 *
 * 绝不按中文文案子串分支，避免后端措辞调整导致前端状态机悄悄失灵。
 */
export function classifyJellyPanelError(error: unknown): { kind: JellyPanelErrorKind; text: string } {
  const errorCode = extractStructuredErrorCode(error);
  if (errorCode) {
    if (errorCode === "ai.article_unavailable") {
      return { kind: "generic", text: "当前文章未公开发布或不可见，暂不支持伴读。" };
    }
    if (
      errorCode === "ai.disabled" ||
      errorCode === "ai.service_off" ||
      errorCode === "ai.agent_disabled"
    ) {
      return { kind: "disabled", text: JELLY_PANEL_ERROR_TEXTS.disabled };
    }
    if (errorCode === "ai.daily_limit_exceeded") {
      return { kind: "quota", text: JELLY_PANEL_ERROR_TEXTS.quota };
    }
    if (errorCode === "ai.timeout") {
      return { kind: "timeout", text: JELLY_PANEL_ERROR_TEXTS.timeout };
    }
    if (errorCode === "ai.run_not_found" || errorCode === "ai.run_expired") {
      return { kind: "expired", text: JELLY_PANEL_ERROR_TEXTS.expired };
    }
    if (errorCode === "ai.run_busy" || errorCode === "ai.run_in_progress") {
      return { kind: "generic", text: "您已有一个回答正在生成中，请稍候或先停止当前回答。" };
    }
    if (errorCode === "ai.run_capacity_full" || errorCode === "ai.server_busy") {
      return { kind: "generic", text: "当前使用人数较多，请稍后再试。" };
    }
    if (errorCode === "ai.run_forbidden") {
      return { kind: "generic", text: "无权访问该对话运行记录。" };
    }
    if (errorCode === "ai.dom_forbidden") {
      return { kind: "generic", text: "当前账号或站点策略未开启页面操控权限。" };
    }
    if (errorCode === "ai.dom_forbidden_route") {
      return { kind: "generic", text: "当前页面属于安全隔离禁区，禁止页面操作。" };
    }
    if (errorCode === "ai.dom_snapshot_invalid") {
      return { kind: "generic", text: "页面快照无效或体积超出限制，请重试。" };
    }
    if (errorCode.startsWith("auth.")) {
      return { kind: "auth", text: JELLY_PANEL_ERROR_TEXTS.auth };
    }
  }

  if (error instanceof AgentRunStreamError) {
    if (error.kind === "expired") return { kind: "expired", text: JELLY_PANEL_ERROR_TEXTS.expired };
    if (error.kind === "auth") return { kind: "auth", text: JELLY_PANEL_ERROR_TEXTS.auth };
    if (error.kind === "quota") return { kind: "quota", text: JELLY_PANEL_ERROR_TEXTS.quota };
    if (error.kind === "timeout") return { kind: "timeout", text: JELLY_PANEL_ERROR_TEXTS.timeout };
    if (error.kind === "disabled") return { kind: "disabled", text: JELLY_PANEL_ERROR_TEXTS.disabled };
    if (error.kind === "forbidden") return { kind: "generic", text: "无权访问该对话运行记录。" };
  }

  if (error instanceof ApiTimeoutError) {
    return { kind: "timeout", text: JELLY_PANEL_ERROR_TEXTS.timeout };
  }

  if (error instanceof Error && error.name === "TimeoutError") {
    return { kind: "timeout", text: JELLY_PANEL_ERROR_TEXTS.timeout };
  }

  const { code, status } = extractNumericStatus(error);
  if (code === 1003 || status === 401) {
    return { kind: "auth", text: JELLY_PANEL_ERROR_TEXTS.auth };
  }
  if (status === 404 || status === 410) {
    return { kind: "expired", text: JELLY_PANEL_ERROR_TEXTS.expired };
  }
  if (status === 429) {
    return { kind: "quota", text: JELLY_PANEL_ERROR_TEXTS.quota };
  }
  if (status === 504) {
    return { kind: "timeout", text: JELLY_PANEL_ERROR_TEXTS.timeout };
  }

  return { kind: "generic", text: JELLY_PANEL_ERROR_TEXTS.generic };
}

export type JellyChatMessage = JellyPersistedMessage;

export interface JellyAgentRunApi {
  createRun: (input: AgentRunCreateInput) => Promise<AgentRunCreateResult>;
  streamRun: (runId: string, options: StreamAgentRunOptions) => Promise<void>;
  cancelRun: (runId: string) => Promise<unknown>;
  submitToolResult?: (runId: string, input: AgentRunToolResultInput) => Promise<unknown>;
  getCapabilities?: () => Promise<AgentCapabilities>;
}

export interface JellyScopeInfo {
  scope: string;
  articleId?: string;
}

export interface JellyPanelDeps {
  /** #9 的共享实例（应用根层 provide）；面板绝不自己 new。 */
  assistant: JellyAssistantApi;
  /** 阅读页划词与滚章节桥接上下文（应用根层 provide，单测可注入）。 */
  readerContext?: JellyReaderContextApi | null;
  /** 前端动作宿主回调覆写（单测注入替身；缺省走真实 router/uiStore/业务接口）。 */
  actionHost?: Partial<Omit<JellyActionsDeps, "getExecutedActionIds" | "markActionExecuted">>;
  /** 智能体运行态接口；缺省走 services/ai.ts。 */
  agentApi?: JellyAgentRunApi;
  /** 按需懒加载页面 DOM 控制器（仅开启「页面操作」开关后才触发；单测可注入替身）。 */
  loadDomController?: () => Promise<JellyDomController>;
  /** 当前页面路由路径（用于禁区路由判定；缺省读当前路由或 window.location.pathname）。 */
  getCurrentPath?: () => string;
  /** 本地分桶存储；缺省走 window.localStorage。 */
  storage?: JellyStorageLike | null;
  /** 跨标签页同步传输层；缺省走 BroadcastChannel + storage 兜底。 */
  syncTransport?: JellySyncTransport | null;
  /** 当前登录用户 ID（用于账号隔离分桶；空串表示未登录）。 */
  getUserId?: () => string;
  /** 收到同源其它标签页退出登录或切号广播时的同步钩子（缺省通知 authStore）。 */
  onRemoteAuthChanged?: (userId: string) => void;
  /** 后台可配置的全局空态快捷问句；为空时自动回落 JELLY_QUICK_QUESTIONS。 */
  getQuickPrompts?: () => readonly string[];
  /** 当前页面作用域（global 或 article:<id>）。 */
  getScope?: () => JellyScopeInfo;
  /** 当前标签页 ID（单测注入固定值）。 */
  tabId?: string;
  /** 时钟函数（单测验证 TTL / 过期）。 */
  now?: () => number;
  /** 发送前的登录检查；缺省 authStore.initializeSession()。 */
  ensureLoggedIn?: () => Promise<boolean>;
  /** 未登录时的登录引导；缺省 uiStore.openAuthModal()。 */
  requestLogin?: () => void;
  /** 消息 id 生成（测试注入稳定 id）。 */
  makeId?: () => string;
}

/** 主动停止时给一句明确的收尾，避免把「空消息气泡」留在界面上。 */
export const JELLY_PANEL_STOPPED_TEXT = "本次回答已停止。";
/** 流正常结束但一个字都没生成时的兜底。 */
export const JELLY_PANEL_EMPTY_REPLY_TEXT = "AI 暂时没有返回可显示的内容。";
/** 另一标签页正在生成时的提示文案。 */
export const JELLY_PANEL_REMOTE_LOCK_TEXT = "另一标签页正在生成回答，实时同步中…";

function defaultEnsureLoggedIn(): Promise<boolean> {
  return useAuthStore().initializeSession();
}

function defaultRequestLogin(): void {
  useUiStore().openAuthModal();
}

function defaultGetUserId(): string {
  const authStore = useAuthStore();
  if (!authStore.isLoggedIn) return "";
  return authStore.currentUser?.id || "";
}

function defaultGetScope(): JellyScopeInfo {
  return resolveJellyScopeFromPath(useRoute().path);
}

function defaultGetCurrentPath(): string {
  try {
    const route = useRoute();
    if (route && typeof route.path === "string" && route.path) {
      return route.path;
    }
  } catch {
    // 非 Nuxt 路由上下文（如单测）回落浏览器地址栏路径。
  }
  if (typeof window !== "undefined" && window.location?.pathname) {
    return window.location.pathname;
  }
  return "/";
}

function normalizeDomAgentMode(raw: unknown): DomAgentMode {
  if (raw === "full" || raw === "readonly") {
    return raw;
  }
  return "none";
}

const UNIFIED_STORAGE_SCOPE = "global";

function cleanDocumentArticleTitle(): string {
  if (typeof document === "undefined" || typeof document.title !== "string") return "";
  const raw = document.title.trim();
  if (!raw) return "";
  const suffixPattern = new RegExp(`\\s*[·\\-|—]\\s*${BRAND.name.en}.*$`, "u");
  const cleaned = raw.replace(suffixPattern, "").trim();
  if (!cleaned || cleaned === brandFullName() || cleaned === BRAND.name.en || cleaned === "文章详情") {
    return "";
  }
  return cleaned;
}

function readBrowserLocalStorage(): JellyStorageLike | null {
  if (typeof window === "undefined") return null;
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

let idSequence = 0;
function defaultMakeId(): string {
  idSequence += 1;
  return `jelly-msg-${Date.now()}-${idSequence}`;
}

export function useJellyPanel(deps: JellyPanelDeps) {
  const { assistant } = deps;
  const readerContext: JellyReaderContextApi | null =
    deps.readerContext !== undefined ? deps.readerContext : useJellyReaderContext();
  const agentApi: JellyAgentRunApi = deps.agentApi
    ? deps.agentApi
    : {
        createRun: createAgentRun,
        streamRun: streamAgentRun,
        cancelRun: cancelAgentRun,
        submitToolResult: submitAgentToolResult,
        getCapabilities: getAgentCapabilities,
      };
  const loadDomController = deps.loadDomController ?? loadPageAgentDomController;
  const resolveCurrentPath = deps.getCurrentPath ?? defaultGetCurrentPath;
  const storage: JellyStorageLike | null =
    deps.storage === undefined ? readBrowserLocalStorage() : deps.storage;
  const ownsSyncTransport = deps.syncTransport === undefined;
  const syncTransport: JellySyncTransport | null =
    deps.syncTransport !== undefined
      ? deps.syncTransport
      : typeof window !== "undefined"
        ? createBrowserJellySyncTransport()
        : null;
  const resolveUserId = deps.getUserId ?? defaultGetUserId;
  const resolveScope = deps.getScope ?? defaultGetScope;
  const resolveQuickPrompts = deps.getQuickPrompts;
  const handleRemoteAuthChanged = deps.onRemoteAuthChanged;
  const ensureLoggedIn = deps.ensureLoggedIn ?? defaultEnsureLoggedIn;
  const requestLogin = deps.requestLogin ?? defaultRequestLogin;
  const makeId = deps.makeId ?? defaultMakeId;
  const now = deps.now ?? (() => Date.now());
  const tabId = deps.tabId ?? generateJellyTabId();

  const { isOpen, isAvailable, open, close } = assistant;

  const messages = ref<JellyChatMessage[]>([]);
  const draft = ref("");
  const selectedText = ref("");
  const pending = ref(false);
  const remoteGenerating = ref(false);
  const activeRun = ref<JellyActiveRunState | null>(null);
  const bucketRev = ref(0);
  const lastActivityAt = ref(0);
  const executedActionIds = ref<string[]>([]);
  const domAgentAllowed = ref(false);
  const domAgentMode = ref<DomAgentMode>("none");
  const domAllowedActions = ref<string[]>([...DEFAULT_DOM_ALLOWED_ACTIONS]);
  const domModeEnabled = ref(false);
  const domControllerLoading = ref(false);

  const activeController = ref<AbortController | null>(null);
  let domController: JellyDomController | null = null;
  let domControllerPromise: Promise<JellyDomController> | null = null;
  let latestDomSnapshotId = "";
  let domCapabilityEpoch = 0;
  let heartbeatTimer: ReturnType<typeof setInterval> | null = null;
  let remoteWatchdogTimer: ReturnType<typeof setInterval> | null = null;
  let persistThrottleTimer: ReturnType<typeof setTimeout> | null = null;
  let dirtyPersist = false;
  let lastPersistAt = 0;
  let stopRequested = false;
  let sendInFlight = false;
  let suppressNextAuthBroadcast = false;
  // 切换账号/作用域时递增，丢弃旧作用域尚未退出的异步回调。
  let bucketEpoch = 0;

  // 当前已装载的分桶坐标（供落盘与跨 Tab 过滤使用）。
  let loadedUserId = "";
  let loadedScope = "global";

  function recordExecutedActionId(actionId: string, broadcast = true) {
    const id = actionId.trim();
    if (!id) return;
    if (!executedActionIds.value.includes(id)) {
      executedActionIds.value = [...executedActionIds.value, id].slice(-100);
    }
    if (broadcast) {
      // 执行自动动作前立即落盘 + 广播其他标签页，彻底杜绝刷新重放或跨标签页重复执行。
      persistNow(false);
      if (loadedUserId) {
        syncTransport?.postMessage({
          type: "action_executed",
          tabId,
          userId: normalizeJellyUserId(loadedUserId),
          scope: loadedScope,
          rev: bucketRev.value,
          actionId: id,
        });
      }
    }
  }

  const actionsApi = useJellyActions({
    readerContext,
    ensureLoggedIn,
    requestLogin,
    ...deps.actionHost,
    getExecutedActionIds: () => executedActionIds.value,
    markActionExecuted: (actionId) => recordExecutedActionId(actionId, true),
  });

  const currentUserId = computed(() => resolveUserId().trim());
  const currentScopeInfo = computed(() => {
    const info = resolveScope();
    return {
      scope: normalizeJellyScope(info.scope),
      articleId: info.articleId?.trim() || undefined,
    };
  });
  const currentArticleId = computed(() => currentScopeInfo.value.articleId ?? "");
  const isArticleScope = computed(() => Boolean(currentArticleId.value));
  const currentArticleTitle = computed(() => {
    const activeId = currentArticleId.value;
    if (!activeId) return "";
    const fromReader = readerContext?.activeArticle?.value;
    if (fromReader && fromReader.articleId === activeId && fromReader.title.trim()) {
      return fromReader.title.trim();
    }
    return cleanDocumentArticleTitle();
  });
  const currentPath = computed(() => resolveCurrentPath());
  const isForbiddenDomPage = computed(() => isForbiddenDomRoute(currentPath.value));
  const isReadOnlyGuideDomPage = computed(() => isReadOnlyGuideDomRoute(currentPath.value));
  const canToggleDomMode = computed(
    () =>
      domAgentAllowed.value &&
      domAgentMode.value !== "none" &&
      !isForbiddenDomPage.value &&
      !pending.value &&
      !remoteGenerating.value,
  );
  const isDomModeActive = computed(
    () =>
      domModeEnabled.value &&
      domAgentAllowed.value &&
      domAgentMode.value !== "none" &&
      !isForbiddenDomPage.value,
  );

  function showDomMaskSafe(ctrl?: JellyDomController | null) {
    const target = ctrl ?? domController;
    void target?.showMask?.().catch(() => {});
  }

  function hideDomMaskSafe(ctrl?: JellyDomController | null) {
    const target = ctrl ?? domController;
    void target?.hideMask?.().catch(() => {});
  }

  function disposeDomController() {
    const ctrl = domController;
    domController = null;
    domControllerPromise = null;
    latestDomSnapshotId = "";
    domControllerLoading.value = false;
    hideDomMaskSafe(ctrl);
    try {
      ctrl?.dispose();
    } catch {
      // 销毁失败不影响主流程。
    }
  }

  async function ensureDomController(): Promise<JellyDomController> {
    if (domController) return domController;
    if (!domControllerPromise) {
      domControllerLoading.value = true;
      domControllerPromise = loadDomController()
        .then((ctrl) => {
          domController = ctrl;
          return ctrl;
        })
        .catch((err) => {
          domControllerPromise = null;
          throw err;
        })
        .finally(() => {
          domControllerLoading.value = false;
        });
    }
    return domControllerPromise;
  }

  async function refreshDomCapabilities(uid: string) {
    domCapabilityEpoch += 1;
    const capEpoch = domCapabilityEpoch;
    if (!uid || !agentApi.getCapabilities) {
      domAgentAllowed.value = false;
      domAgentMode.value = "none";
      domAllowedActions.value = [];
      domModeEnabled.value = false;
      disposeDomController();
      return;
    }
    try {
      const cap = await agentApi.getCapabilities();
      if (capEpoch !== domCapabilityEpoch) return;
      const mode = normalizeDomAgentMode(cap?.dom_agent_mode);
      const allowed = Boolean(cap?.dom_agent_allowed) && mode !== "none";
      const allowedActions = Array.isArray(cap?.dom_allowed_actions)
        ? cap.dom_allowed_actions.filter((item): item is string => typeof item === "string" && item.trim() !== "")
        : [...DEFAULT_DOM_ALLOWED_ACTIONS];
      domAgentAllowed.value = allowed;
      domAgentMode.value = allowed ? mode : "none";
      domAllowedActions.value = allowed ? allowedActions : [];
      if (!allowed) {
        domModeEnabled.value = false;
        disposeDomController();
      }
    } catch {
      if (capEpoch !== domCapabilityEpoch) return;
      domAgentAllowed.value = false;
      domAgentMode.value = "none";
      domAllowedActions.value = [];
      domModeEnabled.value = false;
      disposeDomController();
    }
  }

  function setDomModeEnabled(enabled: boolean) {
    if (!enabled) {
      domModeEnabled.value = false;
      hideDomMaskSafe();
      void domController?.cleanup().catch(() => {});
      return;
    }
    if (!domAgentAllowed.value || domAgentMode.value === "none" || isForbiddenDomPage.value) {
      domModeEnabled.value = false;
      return;
    }
    domModeEnabled.value = true;
  }

  function toggleDomMode() {
    setDomModeEnabled(!domModeEnabled.value);
  }

  async function submitDomToolResultSafe(runId: string, payload: AgentRunToolResultInput) {
    if (!agentApi.submitToolResult || !runId || !payload.call_id) return;
    try {
      await agentApi.submitToolResult(runId, payload);
    } catch {
      // 回执上报失败时不抛未捕获异常；后端挂起超时兜底释放。
    }
  }

  function clearPendingDomCallId(runId: string, callId: string) {
    if (
      activeRun.value &&
      activeRun.value.runId === runId &&
      activeRun.value.pendingDomCallId === callId
    ) {
      activeRun.value.pendingDomCallId = undefined;
      persistNow(false);
    }
  }

  async function abortPendingDomCall(runId: string, callId: string, reason: string) {
    if (!runId || !callId) return;
    clearPendingDomCallId(runId, callId);
    await submitDomToolResultSafe(runId, {
      call_id: callId,
      ok: false,
      aborted: true,
      message: reason,
    });
  }

  async function runDomToolCommand(
    tool: string,
    params: Record<string, unknown>,
    mode: DomAgentMode,
    expectedSnapshotId?: string,
  ): Promise<JellyDomActionResult> {
    if (mode === "none" || isForbiddenDomPage.value) {
      return { ok: false, message: "当前页面属于安全隔离禁区或未授权页面操作。" };
    }
    const ctrl = await ensureDomController();
    const recordSnapshot = (snap?: DomSnapshotPayload) => {
      if (snap?.snapshot_id) {
        latestDomSnapshotId = snap.snapshot_id;
      }
    };
    const currentAllowedActions = domAllowedActions.value;
    const verifyFreshSnapshot = async (): Promise<JellyDomActionResult | null> => {
      const expected = (expectedSnapshotId ?? "").trim();
      const currentLatest = (ctrl.getLatestSnapshotId ? ctrl.getLatestSnapshotId() : latestDomSnapshotId).trim();
      if (!expected || !currentLatest || expected !== currentLatest) {
        let freshSnapshot: DomSnapshotPayload | undefined;
        try {
          freshSnapshot = await ctrl.observe(mode, currentAllowedActions);
          recordSnapshot(freshSnapshot);
        } catch {
          // 禁区页面无法重新观察时仅返回过期提示。
        }
        return {
          ok: false,
          message: STALE_DOM_SNAPSHOT_MESSAGE,
          ...(freshSnapshot ? { snapshot: freshSnapshot } : {}),
        };
      }
      return null;
    };

    if (tool === "dom_observe") {
      const snapshot = await ctrl.observe(mode, currentAllowedActions);
      recordSnapshot(snapshot);
      return { ok: true, message: "已获取最新页面快照", snapshot };
    }
    if (tool === "dom_scroll") {
      const rawDir = typeof params.direction === "string" ? params.direction.toLowerCase() : "down";
      const direction = rawDir === "up" ? "up" : "down";
      const pages = typeof params.pages === "number" && Number.isFinite(params.pages) ? params.pages : 1;
      const index = typeof params.index === "number" && Number.isInteger(params.index) ? params.index : undefined;
      const outcome = await ctrl.scroll(
        { direction, pages, ...(index !== undefined ? { index } : {}) },
        mode,
        currentAllowedActions,
      );
      recordSnapshot(outcome.snapshot);
      return outcome;
    }
    if (tool === "dom_input") {
      const index = typeof params.index === "number" && Number.isInteger(params.index) ? params.index : -1;
      const text = typeof params.text === "string" ? params.text : "";
      if (index < 0) {
        return { ok: false, message: "缺少有效的输入框编号。" };
      }
      const stale = await verifyFreshSnapshot();
      if (stale) return stale;
      const outcome = await ctrl.input(index, text, mode, expectedSnapshotId, currentAllowedActions);
      recordSnapshot(outcome.snapshot);
      return outcome;
    }
    if (tool === "dom_click") {
      const index = typeof params.index === "number" && Number.isInteger(params.index) ? params.index : -1;
      if (index < 0) {
        return { ok: false, message: "缺少有效的页面元素编号。" };
      }
      const stale = await verifyFreshSnapshot();
      if (stale) return stale;
      const outcome = await ctrl.click(index, mode, expectedSnapshotId, currentAllowedActions);
      recordSnapshot(outcome.snapshot);
      return outcome;
    }
    return { ok: false, message: `不支持的页面 DOM 工具：${tool}` };
  }

  const canSend = computed(() => Boolean(draft.value.trim()) && !pending.value && !remoteGenerating.value);
  const showEmptyState = computed(() => messages.value.length === 0);
  const quickQuestions = computed<readonly string[]>(() => {
    const custom = (resolveQuickPrompts?.() ?? [])
      .map((item) => String(item ?? "").trim())
      .filter(Boolean)
      .slice(0, 6);
    return custom.length > 0 ? custom : JELLY_QUICK_QUESTIONS;
  });

  function createMessage(
    role: JellyChatMessage["role"],
    content: string,
    extra: Partial<JellyChatMessage> = {},
  ): JellyChatMessage {
    return { id: makeId(), role, content, ...extra };
  }

  function clearHeartbeatTimer() {
    if (heartbeatTimer !== null) {
      clearInterval(heartbeatTimer);
      heartbeatTimer = null;
    }
  }

  function clearRemoteWatchdog() {
    if (remoteWatchdogTimer !== null) {
      clearInterval(remoteWatchdogTimer);
      remoteWatchdogTimer = null;
    }
  }

  function clearPersistThrottle() {
    if (persistThrottleTimer !== null) {
      clearTimeout(persistThrottleTimer);
      persistThrottleTimer = null;
    }
  }

  /** 仅断开本地 SSE 连接，绝不向服务端发 /cancel（刷新/切换作用域/组件卸载使用）。 */
  function detachLocalStream() {
    clearHeartbeatTimer();
    clearRemoteWatchdog();
    const controller = activeController.value;
    activeController.value = null;
    if (controller && !controller.signal.aborted) {
      controller.abort();
    }
  }

  function persistNow(bumpRev = false) {
    clearPersistThrottle();
    dirtyPersist = false;
    if (!loadedUserId) return;
    if (bumpRev) {
      bucketRev.value += 1;
    }
    const trimmed = trimMessagesToCap(messages.value);
    if (trimmed.length !== messages.value.length) {
      messages.value = trimmed;
    }
    writeJellyChatBucket(
      storage,
      loadedUserId,
      loadedScope,
      {
        rev: bucketRev.value,
        updatedAt: now(),
        lastActivityAt: lastActivityAt.value,
        messages: messages.value,
        activeRun: activeRun.value,
        executedActionIds: executedActionIds.value,
      },
      now(),
    );
    lastPersistAt = now();
  }

  /** 流式 delta 期间按 800ms 节流落盘，避免每 token 同步阻塞主线程。 */
  function scheduleThrottledPersist() {
    if (!loadedUserId) return;
    dirtyPersist = true;
    const elapsed = now() - lastPersistAt;
    if (elapsed >= JELLY_PERSIST_THROTTLE_MS) {
      persistNow(false);
      return;
    }
    if (persistThrottleTimer === null) {
      persistThrottleTimer = setTimeout(() => {
        persistThrottleTimer = null;
        if (dirtyPersist) {
          persistNow(false);
        }
      }, Math.max(50, JELLY_PERSIST_THROTTLE_MS - elapsed));
    }
  }

  function findAssistantMessage(messageId: string): JellyChatMessage | undefined {
    if (messageId) {
      const exact = messages.value.find((m) => m.id === messageId);
      if (exact) return exact;
    }
    for (let i = messages.value.length - 1; i >= 0; i -= 1) {
      if (messages.value[i]?.role === "assistant") {
        return messages.value[i];
      }
    }
    return undefined;
  }

  function findPrecedingUserPrompt(assistantMessageId: string): string {
    const idx = messages.value.findIndex((m) => m.id === assistantMessageId);
    const searchFrom = idx > 0 ? idx - 1 : messages.value.length - 1;
    for (let i = searchFrom; i >= 0; i -= 1) {
      const candidate = messages.value[i];
      if (candidate?.role === "user" && candidate.content.trim()) {
        return candidate.content.trim();
      }
    }
    return "";
  }

  function markRunExpired(assistantMessageId: string) {
    const target = findAssistantMessage(assistantMessageId);
    const retryPrompt = target?.retryPrompt || findPrecedingUserPrompt(assistantMessageId);
    if (target) {
      target.streaming = false;
      target.expired = true;
      target.errorKind = "expired";
      if (retryPrompt) {
        target.retryPrompt = retryPrompt;
      }
      if (!target.content.trim()) {
        target.content = JELLY_PANEL_ERROR_TEXTS.expired;
      }
    }
    const endedRunId = activeRun.value?.runId || "";
    activeRun.value = null;
    pending.value = false;
    remoteGenerating.value = false;
    clearHeartbeatTimer();
    clearRemoteWatchdog();
    hideDomMaskSafe();
    persistNow(true);
    if (target && endedRunId && loadedUserId) {
      syncTransport?.postMessage({
        type: "run_end",
        tabId,
        userId: normalizeJellyUserId(loadedUserId),
        scope: loadedScope,
        rev: bucketRev.value,
        runId: endedRunId,
        status: "expired",
        assistantMessage: { ...target },
      });
    }
  }

  function startOwnerHeartbeat(runId: string) {
    clearHeartbeatTimer();
    heartbeatTimer = setInterval(() => {
      const current = activeRun.value;
      if (!current || current.runId !== runId || !loadedUserId) {
        clearHeartbeatTimer();
        return;
      }
      const ts = now();
      current.heartbeatAt = ts;
      syncTransport?.postMessage({
        type: "run_heartbeat",
        tabId,
        userId: normalizeJellyUserId(loadedUserId),
        scope: loadedScope,
        runId,
        cursor: current.cursor,
        heartbeatAt: ts,
      });
    }, JELLY_TAB_HEARTBEAT_INTERVAL_MS);
  }

  function startRemoteLockWatchdog(epoch: number) {
    clearRemoteWatchdog();
    remoteWatchdogTimer = setInterval(() => {
      if (epoch !== bucketEpoch) {
        clearRemoteWatchdog();
        return;
      }
      const run = activeRun.value;
      if (!run || !remoteGenerating.value) {
        clearRemoteWatchdog();
        return;
      }
      if (isRunWindowExpired(run, now())) {
        markRunExpired(run.assistantMessageId);
        return;
      }
      if (!isRemoteRunLockFresh(run, tabId, now())) {
        // 原发起标签页心跳超时（崩溃或异常关闭）：当前标签页接管续传！
        clearRemoteWatchdog();
        remoteGenerating.value = false;
        void attachToRun(run.runId, run.cursor, run.assistantMessageId, epoch, true);
      }
    }, Math.min(2_000, JELLY_TAB_HEARTBEAT_TTL_MS / 2));
  }

  function upsertMessageActionCard(messageId: string, incoming: JellyActionCard, broadcast: boolean) {
    const msg = findAssistantMessage(messageId);
    if (!msg) return;
    const copy = cloneJellyActionCard(incoming);
    if (!Array.isArray(msg.actions)) {
      msg.actions = [copy];
    } else {
      const idx = msg.actions.findIndex((item) => item.actionId === copy.actionId);
      if (idx >= 0) {
        msg.actions[idx] = copy;
      } else {
        msg.actions.push(copy);
      }
    }
    if (broadcast) {
      persistNow(false);
      if (loadedUserId) {
        syncTransport?.postMessage({
          type: "action_card_update",
          tabId,
          userId: normalizeJellyUserId(loadedUserId),
          scope: loadedScope,
          rev: bucketRev.value,
          messageId: msg.id,
          card: cloneJellyActionCard(copy),
        });
      }
    }
  }

  async function confirmActionCard(messageId: string, actionId: string) {
    const msg = findAssistantMessage(messageId);
    const card = msg?.actions?.find((item) => item.actionId === actionId);
    if (!msg || !card) return;
    if (card.status === "running" || card.status === "confirmed" || card.status === "dismissed") {
      return;
    }

    card.status = "running";
    card.errorMessage = undefined;

    if (card.action === "dom_click") {
      const runId = typeof card.params.run_id === "string" ? card.params.run_id : activeRun.value?.runId || "";
      const callId = typeof card.params.call_id === "string" ? card.params.call_id : card.actionId;
      const snapshotId = typeof card.params.snapshot_id === "string" ? card.params.snapshot_id : undefined;
      const index = typeof card.params.index === "number" && Number.isInteger(card.params.index) ? card.params.index : -1;
      let outcome: JellyDomActionResult;
      try {
        if (index < 0) {
          outcome = { ok: false, message: "目标元素编号无效，无法执行点击。" };
        } else {
          const ctrl = await ensureDomController();
          showDomMaskSafe(ctrl);
          outcome = await runDomToolCommand("dom_click", { index }, domAgentMode.value, snapshotId);
        }
      } catch (err) {
        outcome = {
          ok: false,
          message: err instanceof Error && err.message ? err.message : "页面点击执行失败",
        };
      }

      if (!activeRun.value) {
        hideDomMaskSafe();
      }
      clearPendingDomCallId(runId, callId);
      await submitDomToolResultSafe(runId, {
        call_id: callId,
        snapshot_id: snapshotId || outcome.snapshot?.snapshot_id,
        ok: outcome.ok,
        message: outcome.message,
        ...(outcome.snapshot ? { snapshot: outcome.snapshot } : {}),
      });

      card.status = outcome.ok ? "confirmed" : "failed";
      card.resultText = outcome.ok ? outcome.message || "已完成页面点击操作" : undefined;
      card.errorMessage = outcome.ok ? undefined : outcome.message || "页面点击执行失败";
      persistNow(true);

      if (loadedUserId) {
        syncTransport?.postMessage({
          type: "action_card_update",
          tabId,
          userId: normalizeJellyUserId(loadedUserId),
          scope: loadedScope,
          rev: bucketRev.value,
          messageId: msg.id,
          card: cloneJellyActionCard(card),
        });
      }
      return;
    }

    const result = await actionsApi.executeConfirmationCard(card);
    card.status = result.status;
    card.resultText = result.resultText;
    card.errorMessage = result.errorMessage;
    persistNow(true);

    if (loadedUserId) {
      syncTransport?.postMessage({
        type: "action_card_update",
        tabId,
        userId: normalizeJellyUserId(loadedUserId),
        scope: loadedScope,
        rev: bucketRev.value,
        messageId: msg.id,
        card: cloneJellyActionCard(card),
      });
    }
  }

  function dismissActionCard(messageId: string, actionId: string) {
    const msg = findAssistantMessage(messageId);
    const card = msg?.actions?.find((item) => item.actionId === actionId);
    if (!msg || !card) return;
    if (card.status === "running" || card.status === "confirmed") {
      return;
    }

    card.status = "dismissed";
    card.errorMessage = undefined;
    persistNow(true);

    if (card.action === "dom_click") {
      const runId = typeof card.params.run_id === "string" ? card.params.run_id : activeRun.value?.runId || "";
      const callId = typeof card.params.call_id === "string" ? card.params.call_id : card.actionId;
      const snapshotId = typeof card.params.snapshot_id === "string" ? card.params.snapshot_id : undefined;
      clearPendingDomCallId(runId, callId);
      void submitDomToolResultSafe(runId, {
        call_id: callId,
        snapshot_id: snapshotId,
        ok: false,
        message: "用户取消了该页面操作",
      });
    }

    if (loadedUserId) {
      syncTransport?.postMessage({
        type: "action_card_update",
        tabId,
        userId: normalizeJellyUserId(loadedUserId),
        scope: loadedScope,
        rev: bucketRev.value,
        messageId: msg.id,
        card: cloneJellyActionCard(card),
      });
    }
  }

  async function attachToRun(
    runId: string,
    afterCursor: string,
    assistantMessageId: string,
    epoch: number,
    isResume = false,
  ) {
    const controller = new AbortController();
    activeController.value = controller;
    pending.value = true;
    remoteGenerating.value = false;

    if (activeRun.value && activeRun.value.runId === runId) {
      activeRun.value.ownerTabId = tabId;
      activeRun.value.heartbeatAt = now();
    } else {
      activeRun.value = {
        runId,
        cursor: afterCursor,
        startedAt: now(),
        assistantMessageId,
        ownerTabId: tabId,
        heartbeatAt: now(),
      };
    }
    persistNow(false);
    startOwnerHeartbeat(runId);

    const targetMessage = findAssistantMessage(assistantMessageId);
    if (targetMessage) {
      targetMessage.streaming = true;
      targetMessage.expired = false;
      targetMessage.stopped = false;
      targetMessage.errorKind = undefined;
    }

    let terminalStatus: "done" | "error" | "canceled" | "expired" | null = null;

    const handleEvent = (event: AgentRunEvent) => {
      if (epoch !== bucketEpoch || controller.signal.aborted) return;

      const msg = findAssistantMessage(assistantMessageId);
      if (event.id && activeRun.value && activeRun.value.runId === runId) {
        activeRun.value.cursor = event.id;
        activeRun.value.heartbeatAt = now();
      }

      if (event.type === "delta") {
        const chunk = typeof event.data?.content === "string" ? event.data.content : "";
        if (!chunk) return;
        lastActivityAt.value = now();
        if (msg) {
          msg.content += chunk;
        }
        if (loadedUserId) {
          syncTransport?.postMessage({
            type: "run_delta",
            tabId,
            userId: normalizeJellyUserId(loadedUserId),
            scope: loadedScope,
            rev: bucketRev.value,
            runId,
            cursor: event.id || activeRun.value?.cursor || "",
            chunk,
            assistantMessageId,
            heartbeatAt: now(),
          });
        }
        scheduleThrottledPersist();
        return;
      }

      if (event.type === "ui_action") {
        // 仅跳过历史补发帧（后端显式标记 replay 或游标 <= 断点游标），重连后新到达的实时 ui_action 必须正常执行！
        const isEventReplay =
          Boolean(event.replay) ||
          (isResume &&
            Boolean(afterCursor) &&
            Boolean(event.id) &&
            compareJellyStreamCursor(event.id, afterCursor) <= 0);
        void actionsApi
          .handleUiAction(event, { isReplay: isEventReplay })
          .then((result) => {
            if (epoch !== bucketEpoch) return;
            if (result.kind === "card") {
              upsertMessageActionCard(assistantMessageId, result.card, true);
            }
          })
          .catch(() => {
            // 单个动作执行异常不中断整条 SSE 对话流。
          });
        return;
      }

      if (event.type === "dom_tool_call") {
        const data = event.data && typeof event.data === "object" ? event.data : {};
        const callId = typeof data.call_id === "string" ? data.call_id.trim() : "";
        const tool = typeof data.tool === "string" ? data.tool.trim() : "";
        const snapshotId = typeof data.snapshot_id === "string" ? data.snapshot_id.trim() : "";
        const label = typeof data.label === "string" ? data.label.trim() : "";
        const confirm = Boolean(data.confirm);
        const rawParams =
          data.params && typeof data.params === "object" && !Array.isArray(data.params)
            ? { ...(data.params as Record<string, unknown>) }
            : {};
        if (!callId || !tool) return;

        const isEventReplay =
          Boolean(event.replay) ||
          (isResume &&
            Boolean(afterCursor) &&
            Boolean(event.id) &&
            compareJellyStreamCursor(event.id, afterCursor) <= 0);
        if (isEventReplay) {
          // 刷新重连回放的挂起 DOM 工具帧绝不重放执行，立即上报 aborted=true 释放后端锁。
          void abortPendingDomCall(runId, callId, "页面已刷新或重连，中断未完成的页面操作");
          return;
        }

        if (activeRun.value && activeRun.value.runId === runId) {
          activeRun.value.pendingDomCallId = callId;
          persistNow(false);
        }

        if (confirm) {
          // 收到写操作/高危确认卡片时立即收起虚拟光标遮罩，方便用户清晰查看页面并点击确认或取消。
          hideDomMaskSafe();
          upsertMessageActionCard(
            assistantMessageId,
            {
              actionId: callId,
              action: "dom_click",
              label: label || "执行页面点击操作",
              params: {
                ...rawParams,
                run_id: runId,
                call_id: callId,
                tool,
                ...(snapshotId ? { snapshot_id: snapshotId } : {}),
              },
              status: "pending",
            },
            true,
          );
          return;
        }

        void (async () => {
          let outcome: JellyDomActionResult;
          try {
            const ctrl = await ensureDomController();
            showDomMaskSafe(ctrl);
            outcome = await runDomToolCommand(tool, rawParams, domAgentMode.value, snapshotId);
          } catch (err) {
            outcome = {
              ok: false,
              message: err instanceof Error && err.message ? err.message : "页面操作执行失败",
            };
          }
          clearPendingDomCallId(runId, callId);
          await submitDomToolResultSafe(runId, {
            call_id: callId,
            snapshot_id: snapshotId || outcome.snapshot?.snapshot_id || undefined,
            ok: outcome.ok,
            message: outcome.message,
            ...(outcome.snapshot ? { snapshot: outcome.snapshot } : {}),
          });
        })();
        return;
      }

      if (event.type === "done") {
        terminalStatus = "done";
        lastActivityAt.value = now();
        hideDomMaskSafe();
        void domController?.cleanup().catch(() => {});
        if (msg) {
          msg.streaming = false;
          if (!msg.content.trim() && !(msg.actions && msg.actions.length > 0)) {
            msg.content = JELLY_PANEL_EMPTY_REPLY_TEXT;
          }
        }
        return;
      }

      if (event.type === "canceled") {
        terminalStatus = "canceled";
        lastActivityAt.value = now();
        hideDomMaskSafe();
        void domController?.cleanup().catch(() => {});
        if (msg) {
          msg.streaming = false;
          msg.stopped = true;
          if (!msg.content.trim()) {
            msg.content = JELLY_PANEL_STOPPED_TEXT;
          }
        }
        return;
      }

      if (event.type === "error") {
        terminalStatus = "error";
        lastActivityAt.value = now();
        hideDomMaskSafe();
        void domController?.cleanup().catch(() => {});
        const errCode = typeof event.data?.code === "string" ? event.data.code : undefined;
        const errMsg = typeof event.data?.message === "string" ? event.data.message : "";
        const classified = classifyJellyPanelError({ code: errCode, message: errMsg });
        if (msg) {
          msg.streaming = false;
          msg.errorKind = classified.kind;
          if (!msg.content.trim()) {
            msg.content = classified.text;
          }
        }
      }
    };

    try {
      await agentApi.streamRun(runId, {
        after: afterCursor || undefined,
        signal: controller.signal,
        onEvent: handleEvent,
      });

      if (epoch !== bucketEpoch) return;
      if (controller.signal.aborted) return;

      if (!terminalStatus) {
        terminalStatus = "done";
        lastActivityAt.value = now();
        hideDomMaskSafe();
        const msg = findAssistantMessage(assistantMessageId);
        if (msg) {
          msg.streaming = false;
          if (!msg.content.trim()) {
            msg.content = JELLY_PANEL_EMPTY_REPLY_TEXT;
          }
        }
      }
    } catch (error) {
      if (epoch !== bucketEpoch) return;
      if (controller.signal.aborted) {
        // 主动 stop() 或卸载断开：stop() 已经负责收尾，卸载断开保留 activeRun 以便 5 分钟内续传。
        return;
      }

      const classified = classifyJellyPanelError(error);
      if (classified.kind === "expired") {
        markRunExpired(assistantMessageId);
        return;
      }

      terminalStatus = "error";
      lastActivityAt.value = now();
      hideDomMaskSafe();
      const msg = findAssistantMessage(assistantMessageId);
      if (msg) {
        msg.streaming = false;
        msg.errorKind = classified.kind;
        if (!msg.content.trim()) {
          msg.content = classified.text;
        }
      }
    } finally {
      clearHeartbeatTimer();
      if (activeController.value === controller) {
        activeController.value = null;
      }

      if (epoch === bucketEpoch && !controller.signal.aborted && terminalStatus) {
        hideDomMaskSafe();
        activeRun.value = null;
        pending.value = false;
        remoteGenerating.value = false;
        persistNow(true);

        const finalMsg = findAssistantMessage(assistantMessageId);
        if (finalMsg && loadedUserId) {
          syncTransport?.postMessage({
            type: "run_end",
            tabId,
            userId: normalizeJellyUserId(loadedUserId),
            scope: loadedScope,
            rev: bucketRev.value,
            runId,
            status: terminalStatus,
            assistantMessage: cloneJellyPersistedMessage(finalMsg),
          });
        }
      }
    }
  }

  function loadBucket(userId: string) {
    if (dirtyPersist && loadedUserId) {
      persistNow(false);
    }
    detachLocalStream();
    bucketEpoch += 1;
    const epoch = bucketEpoch;

    loadedUserId = userId;
    // 单一统一会话分桶（"global"）：跨全站与文章页不切分桶、不断流，按登录账号隔离。
    loadedScope = UNIFIED_STORAGE_SCOPE;

    // 退出登录或未登录：立即清空内存态，彻底隔离不同账号会话。
    if (!loadedUserId) {
      messages.value = [];
      activeRun.value = null;
      bucketRev.value = 0;
      lastActivityAt.value = 0;
      executedActionIds.value = [];
      pending.value = false;
      remoteGenerating.value = false;
      return;
    }

    const bucket = readJellyChatBucket(storage, loadedUserId, loadedScope);
    bucketRev.value = bucket.rev;
    lastActivityAt.value = bucket.lastActivityAt || bucket.updatedAt || 0;
    messages.value = bucket.messages.map((m) => cloneJellyPersistedMessage(m));
    activeRun.value = bucket.activeRun ? { ...bucket.activeRun } : null;
    executedActionIds.value = [...bucket.executedActionIds];
    pending.value = false;
    remoteGenerating.value = false;

    const run = activeRun.value;
    if (!run) return;

    if (isRunWindowExpired(run, now())) {
      markRunExpired(run.assistantMessageId);
      return;
    }

    if (isRemoteRunLockFresh(run, tabId, now())) {
      remoteGenerating.value = true;
      pending.value = true;
      startRemoteLockWatchdog(epoch);
      return;
    }

    // 若上次页面刷新/断开时存在挂起的 DOM 工具调用，立刻上报 aborted=true 释放后端锁。
    if (run.pendingDomCallId) {
      const staleCallId = run.pendingDomCallId;
      run.pendingDomCallId = undefined;
      persistNow(false);
      void submitDomToolResultSafe(run.runId, {
        call_id: staleCallId,
        ok: false,
        aborted: true,
        message: "页面已刷新或重连，中断未完成的页面操作",
      });
    }

    // 刷新页面或关闭重开（5 分钟内）：自动凭 cursor 断点续传（标记 isResume=true 防自动动作重放）！
    void attachToRun(run.runId, run.cursor, run.assistantMessageId, epoch, true);
  }

  /** 打开面板或发送前检查：若无进行中 run 且静默超过 3 小时，自动开启全新会话并同步其它标签页。 */
  function checkAndResetIdleSession(): boolean {
    if (!loadedUserId || activeRun.value || pending.value || remoteGenerating.value) {
      return false;
    }
    const snapshot = {
      activeRun: activeRun.value,
      messages: messages.value,
      lastActivityAt: lastActivityAt.value,
      updatedAt: lastActivityAt.value,
    };
    if (!isJellySessionIdleExpired(snapshot, now())) {
      return false;
    }
    messages.value = [];
    selectedText.value = "";
    executedActionIds.value = [];
    lastActivityAt.value = 0;
    persistNow(true);
    syncTransport?.postMessage({
      type: "bucket_clear",
      tabId,
      userId: normalizeJellyUserId(loadedUserId),
      scope: loadedScope,
      rev: bucketRev.value,
    });
    return true;
  }

  function conversationHistory(activeArticleId?: string): AiConversationMessage[] {
    return formatCrossArticleConversationHistory(messages.value, activeArticleId);
  }

  async function send(explicitContent?: string, options?: JellySendOptions) {
    const content = (explicitContent ?? draft.value).trim();
    if (!content || pending.value || remoteGenerating.value || sendInFlight) {
      return;
    }

    sendInFlight = true;
    stopRequested = false;
    try {
      const activeArticleId = currentArticleId.value;
      const activeArticleTitle = currentArticleTitle.value;
      const articleStamp = activeArticleId
        ? {
            articleId: activeArticleId,
            ...(activeArticleTitle ? { articleTitle: activeArticleTitle } : {}),
          }
        : {};

      if (!isAvailable.value) {
        messages.value = trimMessagesToCap([
          ...messages.value,
          createMessage("user", content, articleStamp),
          createMessage("assistant", JELLY_PANEL_ERROR_TEXTS.disabled, {
            errorKind: "disabled",
            ...articleStamp,
          }),
        ]);
        draft.value = "";
        selectedText.value = "";
        lastActivityAt.value = now();
        persistNow(true);
        return;
      }

      const loggedIn = await ensureLoggedIn();
      if (!loggedIn) {
        requestLogin();
        close();
        return;
      }

      const uid = currentUserId.value;
      if (uid && uid !== loadedUserId) {
        loadBucket(uid);
      }

      // 发送前复查一次最新存储：防止另一标签页刚刚抢先开始生成造成并发覆写。
      if (loadedUserId) {
        const latest = readJellyChatBucket(storage, loadedUserId, loadedScope);
        if (isRemoteRunLockFresh(latest.activeRun, tabId, now())) {
          loadBucket(loadedUserId);
          return;
        }
      }

      // 超过 3 小时无活跃且无运行中任务：发送前自动开启新会话。
      checkAndResetIdleSession();

      const quotedSelection = (options?.selectedText ?? selectedText.value)
        .trim()
        .slice(0, SHADOW_SELECTION_MAX_CHARS);
      const intentHint = options?.intentHint?.trim() || "";

      const history = conversationHistory(activeArticleId || undefined);
      const userMessage = createMessage("user", content, articleStamp);
      const assistantMessage = createMessage("assistant", "", {
        streaming: true,
        retryPrompt: content,
        ...articleStamp,
      });
      messages.value = trimMessagesToCap([...messages.value, userMessage, assistantMessage]);
      draft.value = "";
      selectedText.value = "";
      lastActivityAt.value = now();
      pending.value = true;

      if (stopRequested) {
        stopRequested = false;
        assistantMessage.streaming = false;
        assistantMessage.stopped = true;
        assistantMessage.content = JELLY_PANEL_STOPPED_TEXT;
        pending.value = false;
        persistNow(true);
        return;
      }

      const epoch = bucketEpoch;
      let runId = "";
      try {
        const pageContext = activeArticleId
          ? {
              kind: "article",
              article_id: activeArticleId,
              ...(quotedSelection ? { selected_text: quotedSelection } : {}),
            }
          : { kind: "global" };
        let initialDomSnapshot: AgentRunCreateInput["dom_snapshot"];
        const enableDomRun = isDomModeActive.value;
        if (enableDomRun) {
          const ctrl = await ensureDomController();
          initialDomSnapshot = await ctrl.observe(domAgentMode.value, domAllowedActions.value);
          latestDomSnapshotId = initialDomSnapshot.snapshot_id;
          showDomMaskSafe(ctrl);
        }
        const created = await agentApi.createRun({
          scope: loadedScope,
          messages: [...history, { role: "user", content }],
          page_context: pageContext,
          ...(intentHint ? { intent_hint: intentHint } : {}),
          ...(enableDomRun
            ? {
                dom_mode: true,
                ...(initialDomSnapshot ? { dom_snapshot: initialDomSnapshot } : {}),
              }
            : {}),
        });
        runId = created.run_id;
      } catch (error) {
        hideDomMaskSafe();
        if (epoch !== bucketEpoch) return;
        const classified = classifyJellyPanelError(error);
        assistantMessage.streaming = false;
        assistantMessage.errorKind = classified.kind;
        assistantMessage.content = classified.text;
        pending.value = false;
        persistNow(true);
        return;
      }

      if (epoch !== bucketEpoch) return;

      const createdAt = now();
      const newActiveRun: JellyActiveRunState = {
        runId,
        cursor: "",
        startedAt: createdAt,
        assistantMessageId: assistantMessage.id,
        ownerTabId: tabId,
        heartbeatAt: createdAt,
      };
      activeRun.value = newActiveRun;
      persistNow(true);

      if (loadedUserId) {
        syncTransport?.postMessage({
          type: "run_start",
          tabId,
          userId: normalizeJellyUserId(loadedUserId),
          scope: loadedScope,
          rev: bucketRev.value,
          userMessage: { ...userMessage },
          assistantMessage: { ...assistantMessage },
          activeRun: { ...newActiveRun },
        });
      }

      if (stopRequested) {
        stopRequested = false;
        await stop();
        return;
      }

      await attachToRun(runId, "", assistantMessage.id, epoch);
    } finally {
      sendInFlight = false;
    }
  }

  /** 显式停止生成：调用服务端 /cancel 中止上游 LLM 计费，清空运行态并通知其他标签页。 */
  async function stop() {
    if (sendInFlight && !activeRun.value) {
      stopRequested = true;
    }

    const current = activeRun.value;
    detachLocalStream();
    hideDomMaskSafe();

    if (!current) {
      pending.value = false;
      remoteGenerating.value = false;
      return;
    }

    const msg = findAssistantMessage(current.assistantMessageId);
    if (msg) {
      msg.streaming = false;
      msg.stopped = true;
      if (!msg.content.trim()) {
        msg.content = JELLY_PANEL_STOPPED_TEXT;
      }
    }

    activeRun.value = null;
    pending.value = false;
    remoteGenerating.value = false;
    lastActivityAt.value = now();
    persistNow(true);
    void domController?.cleanup().catch(() => {});

    if (current.pendingDomCallId) {
      void submitDomToolResultSafe(current.runId, {
        call_id: current.pendingDomCallId,
        ok: false,
        aborted: true,
        message: "用户主动停止了本次回答",
      });
    }

    if (msg && loadedUserId) {
      syncTransport?.postMessage({
        type: "run_end",
        tabId,
        userId: normalizeJellyUserId(loadedUserId),
        scope: loadedScope,
        rev: bucketRev.value,
        runId: current.runId,
        status: "canceled",
        assistantMessage: { ...msg },
      });
    }

    try {
      await agentApi.cancelRun(current.runId);
    } catch {
      // 取消请求失败不阻断前端收尾（如运行已结束或过期）。
    }
  }

  function clear() {
    if (activeRun.value || sendInFlight) {
      void stop();
    }
    messages.value = [];
    draft.value = "";
    selectedText.value = "";
    activeRun.value = null;
    lastActivityAt.value = 0;
    pending.value = false;
    remoteGenerating.value = false;
    hideDomMaskSafe();
    persistNow(true);
    void domController?.cleanup().catch(() => {});

    if (loadedUserId) {
      syncTransport?.postMessage({
        type: "bucket_clear",
        tabId,
        userId: normalizeJellyUserId(loadedUserId),
        scope: loadedScope,
        rev: bucketRev.value,
      });
    }
  }

  async function retryExpired(messageId: string) {
    const target = findAssistantMessage(messageId);
    const prompt = target?.retryPrompt || findPrecedingUserPrompt(messageId);
    if (!prompt) return;
    await send(prompt);
  }

  function fillDraft(question: string) {
    draft.value = question;
  }

  function clearSelectedText() {
    selectedText.value = "";
  }

  async function sendQuickAction(action: JellyArticleQuickAction) {
    await send(action.prompt, { intentHint: action.intentHint });
  }

  function openPanel() {
    checkAndResetIdleSession();
    open();
  }

  // 修订 ADR-0010（票 536）：关闭面板不取消后台运行态，仅关闭浮层；重开后无缝继续观看。
  function closePanel() {
    close();
  }

  function togglePanel() {
    if (isOpen.value) {
      closePanel();
    } else {
      openPanel();
    }
  }

  function handleComposerKeydown(event: KeyboardEvent) {
    if (event.key !== "Enter" || event.shiftKey || event.isComposing) {
      return;
    }

    event.preventDefault();
    void send();
  }

  // 跨标签页同步消息处理器。
  function handleSyncMessage(message: JellySyncMessage) {
    if (message.type === "collapsed_change") return;
    if (message.tabId === tabId) return;
    if (message.type === "auth_changed") {
      const nextUid = String(message.userId ?? "").trim();
      if (nextUid !== loadedUserId) {
        suppressNextAuthBroadcast = true;
        handleRemoteAuthChanged?.(nextUid);
        loadBucket(nextUid);
        suppressNextAuthBroadcast = false;
      }
      return;
    }
    if (!loadedUserId) return;
    if (message.userId !== normalizeJellyUserId(loadedUserId)) return;
    if (normalizeJellyScope(message.scope) !== loadedScope) return;

    if (message.type === "run_start") {
      if (message.rev < bucketRev.value) return;
      bucketRev.value = message.rev;
      lastActivityAt.value = now();
      detachLocalStream();
      const existingIds = new Set(messages.value.map((m) => m.id));
      const next = [...messages.value];
      if (!existingIds.has(message.userMessage.id)) next.push({ ...message.userMessage });
      if (!existingIds.has(message.assistantMessage.id)) next.push({ ...message.assistantMessage });
      messages.value = trimMessagesToCap(next);
      activeRun.value = { ...message.activeRun };
      pending.value = true;
      remoteGenerating.value = true;
      startRemoteLockWatchdog(bucketEpoch);
      return;
    }

    if (message.type === "run_delta") {
      lastActivityAt.value = now();
      if (activeRun.value && activeRun.value.runId === message.runId) {
        activeRun.value.cursor = message.cursor || activeRun.value.cursor;
        activeRun.value.heartbeatAt = message.heartbeatAt;
      }
      const msg = findAssistantMessage(message.assistantMessageId);
      if (msg) {
        msg.content += message.chunk;
        msg.streaming = true;
      }
      return;
    }

    if (message.type === "run_heartbeat") {
      if (activeRun.value && activeRun.value.runId === message.runId) {
        activeRun.value.heartbeatAt = message.heartbeatAt;
        if (message.cursor) {
          activeRun.value.cursor = message.cursor;
        }
      }
      return;
    }

    if (message.type === "run_end") {
      if (message.rev >= bucketRev.value) {
        bucketRev.value = message.rev;
      }
      lastActivityAt.value = now();
      clearRemoteWatchdog();
      const idx = messages.value.findIndex((m) => m.id === message.assistantMessage.id);
      if (idx >= 0) {
        messages.value[idx] = cloneJellyPersistedMessage(message.assistantMessage);
      } else {
        messages.value = trimMessagesToCap([...messages.value, cloneJellyPersistedMessage(message.assistantMessage)]);
      }
      if (activeRun.value?.runId === message.runId) {
        activeRun.value = null;
      }
      pending.value = false;
      remoteGenerating.value = false;
      return;
    }

    if (message.type === "action_executed") {
      if (message.rev >= bucketRev.value) {
        bucketRev.value = message.rev;
      }
      // 跨标签页仅同步已执行 ID，绝不在接收端重复执行无副作用自动动作。
      recordExecutedActionId(message.actionId, false);
      return;
    }

    if (message.type === "action_card_update") {
      if (message.rev >= bucketRev.value) {
        bucketRev.value = message.rev;
      }
      upsertMessageActionCard(message.messageId, message.card, false);
      return;
    }

    if (message.type === "bucket_clear") {
      if (message.rev < bucketRev.value) return;
      bucketRev.value = message.rev;
      lastActivityAt.value = 0;
      detachLocalStream();
      messages.value = [];
      activeRun.value = null;
      pending.value = false;
      remoteGenerating.value = false;
    }
  }

  const unsubscribeSync = syncTransport?.subscribe(handleSyncMessage) ?? null;

  const handlePageHide = () => {
    if (activeRun.value?.pendingDomCallId) {
      const pendingRunId = activeRun.value.runId;
      const pendingCallId = activeRun.value.pendingDomCallId;
      activeRun.value.pendingDomCallId = undefined;
      void submitDomToolResultSafe(pendingRunId, {
        call_id: pendingCallId,
        ok: false,
        aborted: true,
        message: "页面即将离开或刷新，已释放挂起操作",
      });
    }
    if (dirtyPersist || activeRun.value) {
      persistNow(false);
    }
  };
  if (typeof window !== "undefined") {
    window.addEventListener("pagehide", handlePageHide);
  }

  // 仅监听登录账号变化：切号/登出时切换账号隔离分桶并广播信号；绝不因路由切进/切出文章页切换分桶或断开正在进行的流！
  watch(
    currentUserId,
    (uid, prev) => {
      if (prev !== undefined && prev !== uid && !suppressNextAuthBroadcast) {
        syncTransport?.postMessage({
          type: "auth_changed",
          tabId,
          userId: uid,
        });
      }
      void refreshDomCapabilities(uid);
      loadBucket(uid);
    },
    { immediate: true },
  );

  // 跨路由/跨文章导航时仅清理残留的上一篇文章划选文本，保留统一对话流与运行中任务不断线。
  watch(currentArticleId, (nextArticleId, prevArticleId) => {
    if (prevArticleId !== undefined && nextArticleId !== prevArticleId) {
      selectedText.value = "";
    }
  });

  // 面板展开时：检查 3 小时静默自动新会话，并刷新一次 DOM 操控能力，确保后台实时开关生效。
  watch(isOpen, (opened) => {
    if (opened) {
      checkAndResetIdleSession();
      if (currentUserId.value) {
        void refreshDomCapabilities(currentUserId.value);
      }
    }
  });

  // 跳转到安全禁区路由时自动关闭「页面操作」开关、隐藏虚拟光标遮罩并清理页面高亮。
  watch(isForbiddenDomPage, (forbidden) => {
    if (forbidden && domModeEnabled.value) {
      domModeEnabled.value = false;
      hideDomMaskSafe();
      void domController?.cleanup().catch(() => {});
    }
  });

  // 接收来自阅读页 ShadowRoot 划词浮标「问捏捏」的引用文本，仅绑定当前文章作用域。
  if (readerContext) {
    watch(
      () => readerContext.pendingSelection.value,
      (snippet) => {
        if (!snippet || !snippet.text.trim()) return;
        const activeArticleId = currentArticleId.value;
        if (activeArticleId && snippet.articleId === activeArticleId) {
          selectedText.value = snippet.text.trim().slice(0, SHADOW_SELECTION_MAX_CHARS);
          readerContext.clearSelection();
        }
      },
      { immediate: true },
    );
  }

  if (getCurrentScope()) {
    onScopeDispose(() => {
      handlePageHide();
      clearPersistThrottle();
      detachLocalStream();
      disposeDomController();
      unsubscribeSync?.();
      if (ownsSyncTransport) {
        syncTransport?.close?.();
      }
      if (typeof window !== "undefined") {
        window.removeEventListener("pagehide", handlePageHide);
      }
    });
  }

  return {
    // 状态
    isOpen,
    isAvailable,
    isArticleScope,
    currentArticleId,
    currentArticleTitle,
    messages,
    draft,
    selectedText,
    pending,
    remoteGenerating,
    activeRun,
    canSend,
    showEmptyState,
    quickQuestions,
    articleQuickActions: JELLY_ARTICLE_QUICK_ACTIONS,
    domAgentAllowed,
    domAgentMode,
    domAllowedActions,
    domModeEnabled,
    domControllerLoading,
    isForbiddenDomPage,
    isReadOnlyGuideDomPage,
    canToggleDomMode,
    isDomModeActive,
    // 动作
    send,
    sendQuickAction,
    clearSelectedText,
    confirmActionCard,
    dismissActionCard,
    setDomModeEnabled,
    toggleDomMode,
    refreshDomCapabilities: () => refreshDomCapabilities(currentUserId.value),
    stop,
    clear,
    retryExpired,
    fillDraft,
    openPanel,
    closePanel,
    togglePanel,
    handleComposerKeydown,
  };
}

export type JellyPanelApi = ReturnType<typeof useJellyPanel>;
