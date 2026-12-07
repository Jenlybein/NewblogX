// 捏捏全站对话的本地分桶存储 + 跨标签页实时同步适配器（票 536）。
//
// 设计目标：
//   1. 对话历史不存服务端，仅按「用户 + 作用域」落在浏览器 localStorage：
//      - jelly:chat:<uid>:global
//      - jelly:chat:<uid>:article:<articleId>
//   2. 单分桶最多保留 20 条消息；文章分桶采用 LRU 淘汰（最多 15 篇），避免写满 5MB。
//   3. 跨标签页流式 delta 与收起状态走 BroadcastChannel 毫秒同步（附 storage 事件兜底），
//      绝不每个 token 同步写 localStorage；只在发送 / 800ms 节流 / pagehide / 终态 / 清空时落盘。
//   4. 并发输入锁带心跳 TTL（ownerTabId + heartbeatAt）：拥有者标签页异常崩溃时自动释放，
//      其余标签页可无缝按游标接管或解锁。

export const JELLY_CHAT_CHANNEL_NAME = "jelly:chat";
export const JELLY_CHAT_STORAGE_PREFIX = "jelly:chat:";
export const JELLY_MAX_MESSAGES_PER_SCOPE = 20;
export const JELLY_MAX_ARTICLE_SCOPES = 15;
export const JELLY_RUN_TTL_MS = 5 * 60 * 1000;
export const JELLY_SESSION_IDLE_RESET_MS = 3 * 60 * 60 * 1000;
export const JELLY_TAB_HEARTBEAT_TTL_MS = 12_000;
export const JELLY_TAB_HEARTBEAT_INTERVAL_MS = 4_000;
export const JELLY_PERSIST_THROTTLE_MS = 800;

export type JellyStoredErrorKind = "timeout" | "quota" | "disabled" | "auth" | "expired" | "generic";

export type JellyClientActionName =
  | "navigate_page"
  | "scroll_to_heading"
  | "set_theme"
  | "open_modal"
  | "like_article"
  | "bookmark_article"
  | "follow_author"
  | "create_draft_with_outline"
  | "dom_click";

export type JellyActionCardStatus = "pending" | "running" | "confirmed" | "dismissed" | "failed";

export interface JellyActionCard {
  actionId: string;
  action: JellyClientActionName;
  label: string;
  params: Record<string, unknown>;
  status: JellyActionCardStatus;
  errorMessage?: string;
  resultText?: string;
}

export interface JellyPersistedMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
  streaming?: boolean;
  stopped?: boolean;
  expired?: boolean;
  errorKind?: JellyStoredErrorKind;
  /** 超过 5 分钟续传窗口降级时，保留触发该轮的用户问题以便一键重试。 */
  retryPrompt?: string;
  /** 挂载在该条助手消息下的写操作确认卡片（持久化并跨标签页同步状态）。 */
  actions?: JellyActionCard[];
  /** 发送/生成该条消息时读者所在的文章 ID（用于统一会话跨篇来源标记与阅读分隔线）。 */
  articleId?: string;
  /** 发送/生成该条消息时读者所在的文章标题。 */
  articleTitle?: string;
}

export interface JellyActiveRunState {
  runId: string;
  cursor: string;
  startedAt: number;
  assistantMessageId: string;
  ownerTabId: string;
  heartbeatAt: number;
  /** 若页面刷新/重连时仍有未回执的 DOM 工具调用，重连后立即上报 aborted: true 释放后端锁。 */
  pendingDomCallId?: string;
}

export interface JellyChatBucket {
  rev: number;
  updatedAt: number;
  lastActivityAt?: number;
  messages: JellyPersistedMessage[];
  activeRun: JellyActiveRunState | null;
  executedActionIds: string[];
}

export interface JellyStorageLike {
  getItem: (key: string) => string | null;
  setItem: (key: string, value: string) => void;
  removeItem?: (key: string) => void;
}

export type JellySyncMessage =
  | {
      type: "run_start";
      tabId: string;
      userId: string;
      scope: string;
      rev: number;
      userMessage: JellyPersistedMessage;
      assistantMessage: JellyPersistedMessage;
      activeRun: JellyActiveRunState;
    }
  | {
      type: "run_delta";
      tabId: string;
      userId: string;
      scope: string;
      rev: number;
      runId: string;
      cursor: string;
      chunk: string;
      assistantMessageId: string;
      heartbeatAt: number;
    }
  | {
      type: "run_heartbeat";
      tabId: string;
      userId: string;
      scope: string;
      runId: string;
      cursor: string;
      heartbeatAt: number;
    }
  | {
      type: "run_end";
      tabId: string;
      userId: string;
      scope: string;
      rev: number;
      runId: string;
      status: "done" | "error" | "canceled" | "expired";
      assistantMessage: JellyPersistedMessage;
    }
  | {
      type: "action_executed";
      tabId: string;
      userId: string;
      scope: string;
      rev: number;
      actionId: string;
    }
  | {
      type: "action_card_update";
      tabId: string;
      userId: string;
      scope: string;
      rev: number;
      messageId: string;
      card: JellyActionCard;
    }
  | {
      type: "bucket_clear";
      tabId: string;
      userId: string;
      scope: string;
      rev: number;
    }
  | {
      type: "collapsed_change";
      tabId: string;
      collapsed: boolean;
    }
  | {
      type: "auth_changed";
      tabId: string;
      userId: string;
    };

export interface JellySyncTransport {
  postMessage: (message: JellySyncMessage) => void;
  subscribe: (listener: (message: JellySyncMessage) => void) => () => void;
  close?: () => void;
}

const STORAGE_FALLBACK_KEY = `${JELLY_CHAT_STORAGE_PREFIX}sync-event`;
const ARTICLE_SCOPE_PREFIX = "article:";

export function createEmptyJellyBucket(rev = 0): JellyChatBucket {
  return {
    rev,
    updatedAt: 0,
    lastActivityAt: 0,
    messages: [],
    activeRun: null,
    executedActionIds: [],
  };
}

export function normalizeJellyUserId(userId: string | null | undefined): string {
  const trimmed = String(userId ?? "").trim();
  return trimmed || "anon";
}

export function normalizeJellyScope(scope: string | null | undefined): string {
  const trimmed = String(scope ?? "").trim();
  if (!trimmed || trimmed === "global") return "global";
  if (trimmed.startsWith(ARTICLE_SCOPE_PREFIX) && trimmed.length > ARTICLE_SCOPE_PREFIX.length) {
    return trimmed;
  }
  return "global";
}

export function resolveJellyScopeFromPath(path: string): { scope: string; articleId?: string } {
  const match = String(path || "").match(/^\/article\/([^/?#]+)/u);
  if (match && match[1]) {
    const articleId = decodeURIComponent(match[1]).trim();
    if (articleId) {
      return { scope: `${ARTICLE_SCOPE_PREFIX}${articleId}`, articleId };
    }
  }
  return { scope: "global" };
}

export function jellyChatBucketKey(userId: string, scope: string): string {
  const uid = normalizeJellyUserId(userId);
  const normScope = normalizeJellyScope(scope);
  return `${JELLY_CHAT_STORAGE_PREFIX}${uid}:${normScope}`;
}

export function jellyArticleLruKey(userId: string): string {
  const uid = normalizeJellyUserId(userId);
  return `${JELLY_CHAT_STORAGE_PREFIX}${uid}:article-lru`;
}

const KNOWN_CLIENT_ACTIONS: ReadonlySet<string> = new Set<JellyClientActionName>([
  "navigate_page",
  "scroll_to_heading",
  "set_theme",
  "open_modal",
  "like_article",
  "bookmark_article",
  "follow_author",
  "create_draft_with_outline",
]);

const KNOWN_CARD_STATUSES: ReadonlySet<string> = new Set<JellyActionCardStatus>([
  "pending",
  "running",
  "confirmed",
  "dismissed",
  "failed",
]);

export function cloneJellyActionCard(card: JellyActionCard): JellyActionCard {
  return {
    actionId: card.actionId,
    action: card.action,
    label: card.label,
    params: card.params && typeof card.params === "object" ? { ...card.params } : {},
    status: card.status,
    ...(card.errorMessage ? { errorMessage: card.errorMessage } : {}),
    ...(card.resultText ? { resultText: card.resultText } : {}),
  };
}

export function cloneJellyPersistedMessage(message: JellyPersistedMessage): JellyPersistedMessage {
  return {
    ...message,
    ...(Array.isArray(message.actions) && message.actions.length > 0
      ? { actions: message.actions.map((card) => cloneJellyActionCard(card)) }
      : {}),
  };
}

function sanitizePersistedActions(raw: unknown): JellyActionCard[] | undefined {
  if (!Array.isArray(raw) || raw.length === 0) return undefined;
  const out: JellyActionCard[] = [];
  const seen = new Set<string>();
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const candidate = item as Partial<JellyActionCard>;
    const actionId = typeof candidate.actionId === "string" ? candidate.actionId.trim() : "";
    const action = typeof candidate.action === "string" ? candidate.action.trim() : "";
    const label = typeof candidate.label === "string" ? candidate.label.trim() : "";
    if (!actionId || seen.has(actionId) || !KNOWN_CLIENT_ACTIONS.has(action) || !label) continue;
    seen.add(actionId);
    const rawStatus =
      typeof candidate.status === "string" && KNOWN_CARD_STATUSES.has(candidate.status)
        ? (candidate.status as JellyActionCardStatus)
        : "pending";
    // 刷新恢复时若卡片曾停在 running（页面异常中断），回退为 pending 允许用户重新决定。
    const status: JellyActionCardStatus = rawStatus === "running" ? "pending" : rawStatus;
    out.push({
      actionId,
      action: action as JellyClientActionName,
      label,
      params:
        candidate.params && typeof candidate.params === "object" && !Array.isArray(candidate.params)
          ? { ...(candidate.params as Record<string, unknown>) }
          : {},
      status,
      ...(typeof candidate.errorMessage === "string" && candidate.errorMessage
        ? { errorMessage: candidate.errorMessage }
        : {}),
      ...(typeof candidate.resultText === "string" && candidate.resultText
        ? { resultText: candidate.resultText }
        : {}),
    });
  }
  return out.length > 0 ? out : undefined;
}

export function trimMessagesToCap(messages: JellyPersistedMessage[]): JellyPersistedMessage[] {
  const sliced =
    messages.length <= JELLY_MAX_MESSAGES_PER_SCOPE
      ? messages
      : messages.slice(messages.length - JELLY_MAX_MESSAGES_PER_SCOPE);
  return sliced.map((m) => cloneJellyPersistedMessage(m));
}

export function readJellyChatBucket(
  storage: JellyStorageLike | null | undefined,
  userId: string,
  scope: string,
): JellyChatBucket {
  if (!storage) return createEmptyJellyBucket();
  const key = jellyChatBucketKey(userId, scope);
  try {
    const raw = storage.getItem(key);
    if (!raw) return createEmptyJellyBucket();
    const parsed = JSON.parse(raw) as Partial<JellyChatBucket>;
    if (!parsed || typeof parsed !== "object") return createEmptyJellyBucket();

    const messages = Array.isArray(parsed.messages)
      ? parsed.messages
          .filter(
            (item): item is JellyPersistedMessage =>
              Boolean(item) &&
              typeof item === "object" &&
              typeof item.id === "string" &&
              (item.role === "user" || item.role === "assistant") &&
              typeof item.content === "string",
          )
          .slice(-JELLY_MAX_MESSAGES_PER_SCOPE)
          .map((item) => {
            const sanitizedActions = sanitizePersistedActions(item.actions);
            const copy: JellyPersistedMessage = { ...item };
            if (sanitizedActions) {
              copy.actions = sanitizedActions;
            } else {
              delete copy.actions;
            }
            if (typeof item.articleId === "string" && item.articleId.trim()) {
              copy.articleId = item.articleId.trim();
            } else {
              delete copy.articleId;
            }
            if (typeof item.articleTitle === "string" && item.articleTitle.trim()) {
              copy.articleTitle = item.articleTitle.trim();
            } else {
              delete copy.articleTitle;
            }
            return copy;
          })
      : [];

    const rawRun = parsed.activeRun;
    const activeRun: JellyActiveRunState | null =
      rawRun &&
      typeof rawRun === "object" &&
      typeof rawRun.runId === "string" &&
      rawRun.runId.trim() !== ""
        ? {
            runId: rawRun.runId,
            cursor: typeof rawRun.cursor === "string" ? rawRun.cursor : "",
            startedAt: typeof rawRun.startedAt === "number" ? rawRun.startedAt : 0,
            assistantMessageId: typeof rawRun.assistantMessageId === "string" ? rawRun.assistantMessageId : "",
            ownerTabId: typeof rawRun.ownerTabId === "string" ? rawRun.ownerTabId : "",
            heartbeatAt: typeof rawRun.heartbeatAt === "number" ? rawRun.heartbeatAt : 0,
            ...(typeof rawRun.pendingDomCallId === "string" && rawRun.pendingDomCallId.trim()
              ? { pendingDomCallId: rawRun.pendingDomCallId.trim() }
              : {}),
          }
        : null;

    const executedActionIds = Array.isArray(parsed.executedActionIds)
      ? parsed.executedActionIds.filter((id): id is string => typeof id === "string").slice(-100)
      : [];

    const updatedAt = typeof parsed.updatedAt === "number" && Number.isFinite(parsed.updatedAt) ? parsed.updatedAt : 0;
    const lastActivityAt =
      typeof parsed.lastActivityAt === "number" && Number.isFinite(parsed.lastActivityAt)
        ? parsed.lastActivityAt
        : updatedAt;

    return {
      rev: typeof parsed.rev === "number" && Number.isFinite(parsed.rev) ? parsed.rev : 0,
      updatedAt,
      lastActivityAt,
      messages,
      activeRun,
      executedActionIds,
    };
  } catch {
    return createEmptyJellyBucket();
  }
}

export function writeJellyChatBucket(
  storage: JellyStorageLike | null | undefined,
  userId: string,
  scope: string,
  bucket: JellyChatBucket,
  nowMs = Date.now(),
): JellyChatBucket {
  const normalizedScope = normalizeJellyScope(scope);
  const trimmedMessages = trimMessagesToCap(bucket.messages);
  const lastActivityAt =
    typeof bucket.lastActivityAt === "number" && Number.isFinite(bucket.lastActivityAt)
      ? bucket.lastActivityAt
      : trimmedMessages.length > 0
        ? nowMs
        : 0;
  const next: JellyChatBucket = {
    rev: bucket.rev,
    updatedAt: nowMs,
    lastActivityAt,
    messages: trimmedMessages,
    activeRun: bucket.activeRun ? { ...bucket.activeRun } : null,
    executedActionIds: bucket.executedActionIds.slice(-100),
  };

  if (!storage) return next;

  try {
    const key = jellyChatBucketKey(userId, normalizedScope);
    storage.setItem(key, JSON.stringify(next));

    if (normalizedScope.startsWith(ARTICLE_SCOPE_PREFIX)) {
      touchArticleScopeLru(storage, userId, normalizedScope.slice(ARTICLE_SCOPE_PREFIX.length));
    }
  } catch {
    // 隐私模式或超配额时静默降级，不阻断内存态交互。
  }

  return next;
}

function touchArticleScopeLru(storage: JellyStorageLike, userId: string, articleId: string) {
  const lruKey = jellyArticleLruKey(userId);
  let list: string[] = [];
  try {
    const raw = storage.getItem(lruKey);
    if (raw) {
      const parsed = JSON.parse(raw) as unknown;
      if (Array.isArray(parsed)) {
        list = parsed.filter((id): id is string => typeof id === "string" && id.trim() !== "");
      }
    }
  } catch {
    list = [];
  }

  const deduped = [articleId, ...list.filter((id) => id !== articleId)];
  const kept = deduped.slice(0, JELLY_MAX_ARTICLE_SCOPES);
  const evicted = deduped.slice(JELLY_MAX_ARTICLE_SCOPES);

  for (const oldId of evicted) {
    const oldKey = jellyChatBucketKey(userId, `${ARTICLE_SCOPE_PREFIX}${oldId}`);
    if (storage.removeItem) {
      storage.removeItem(oldKey);
    } else {
      storage.setItem(oldKey, "");
    }
  }

  storage.setItem(lruKey, JSON.stringify(kept));
}

export function isRemoteRunLockFresh(activeRun: JellyActiveRunState | null, currentTabId: string, nowMs = Date.now()): boolean {
  if (!activeRun) return false;
  if (!activeRun.ownerTabId || activeRun.ownerTabId === currentTabId) return false;
  return nowMs - activeRun.heartbeatAt < JELLY_TAB_HEARTBEAT_TTL_MS;
}

export function isRunWindowExpired(activeRun: JellyActiveRunState | null, nowMs = Date.now()): boolean {
  if (!activeRun || !activeRun.startedAt) return false;
  return nowMs - activeRun.startedAt > JELLY_RUN_TTL_MS;
}

/** 仅在无进行中 run、存在历史消息且距上次活跃达到 3 小时时判定静默超期，触发自动新会话。 */
export function isJellySessionIdleExpired(
  bucket: Pick<JellyChatBucket, "activeRun" | "messages" | "lastActivityAt" | "updatedAt">,
  nowMs = Date.now(),
): boolean {
  if (bucket.activeRun || bucket.messages.length === 0) return false;
  const lastActive = bucket.lastActivityAt || bucket.updatedAt || 0;
  return nowMs - lastActive >= JELLY_SESSION_IDLE_RESET_MS;
}

/**
 * 组装跨文章统一会话的对话历史：
 *   - 保留全部有效近期消息（绝不因切换文章丢弃历史，便于跨篇对比与追问）；
 *   - 仅对来自其它文章（`msg.articleId && msg.articleId !== currentArticleId`）的历史 user 消息
 *     前置 `[当时阅读：《${msg.articleTitle || msg.articleId}》] ` 来源标记。
 */
export function formatCrossArticleConversationHistory(
  messages: readonly JellyPersistedMessage[],
  currentArticleId?: string,
): Array<{ role: "user" | "assistant"; content: string }> {
  const activeArticleId = String(currentArticleId ?? "").trim();
  const out: Array<{ role: "user" | "assistant"; content: string }> = [];
  for (const msg of messages) {
    if (msg.streaming || msg.expired || !msg.content.trim()) continue;
    const msgArticleId = String(msg.articleId ?? "").trim();
    if (msg.role === "user" && msgArticleId && msgArticleId !== activeArticleId) {
      const label = String(msg.articleTitle ?? "").trim() || msgArticleId;
      out.push({
        role: "user",
        content: `[当时阅读：《${label}》] ${msg.content}`,
      });
      continue;
    }
    out.push({
      role: msg.role,
      content: msg.content,
    });
  }
  return out;
}

/** 按 Redis Stream ID (`<ms>-<seq>`) 数值序比较两条游标，与后端 CompareStreamCursor 同口径。 */
export function compareJellyStreamCursor(a: string, b: string): number {
  const left = a.trim();
  const right = b.trim();
  if (left === right) return 0;
  if (!left) return -1;
  if (!right) return 1;

  const leftMatch = left.match(/^(\d+)-(\d+)$/u);
  const rightMatch = right.match(/^(\d+)-(\d+)$/u);
  if (leftMatch && rightMatch) {
    const leftMs = Number(leftMatch[1]);
    const rightMs = Number(rightMatch[1]);
    if (leftMs !== rightMs) return leftMs < rightMs ? -1 : 1;
    const leftSeq = Number(leftMatch[2]);
    const rightSeq = Number(rightMatch[2]);
    if (leftSeq !== rightSeq) return leftSeq < rightSeq ? -1 : 1;
    return 0;
  }

  return left < right ? -1 : 1;
}

/**
 * 广播登录态变更（退出登录或切换账号）到同源其它标签页。
 *
 * 优先走 BroadcastChannel，同时写入 localStorage 兜底信号键，确保不同传输路径的同源标签页
 * 都能立刻清空上一账号的内存对话并切到新账号分桶。
 */
export function broadcastJellyAuthChanged(userId: string, tabId = generateJellyTabId()) {
  if (typeof window === "undefined") return;
  const payload: JellySyncMessage = {
    type: "auth_changed",
    tabId,
    userId: String(userId ?? "").trim(),
  };

  if (typeof BroadcastChannel !== "undefined") {
    try {
      const channel = new BroadcastChannel(JELLY_CHAT_CHANNEL_NAME);
      channel.postMessage(payload);
      channel.close();
    } catch {
      // 忽略 BroadcastChannel 不可用异常
    }
  }

  try {
    window.localStorage.setItem(
      STORAGE_FALLBACK_KEY,
      JSON.stringify({ nonce: `${Date.now()}-${Math.random()}`, payload }),
    );
  } catch {
    // 忽略隐私模式或存储受限异常
  }
}

let tabCounter = 0;
export function generateJellyTabId(): string {
  tabCounter += 1;
  return `jelly-tab-${Date.now()}-${Math.random().toString(36).slice(2, 8)}-${tabCounter}`;
}

/** 浏览器端跨 Tab 同步传输层：优先 BroadcastChannel，不可用时自动退回 window storage 事件。 */
export function createBrowserJellySyncTransport(channelName = JELLY_CHAT_CHANNEL_NAME): JellySyncTransport {
  const listeners = new Set<(message: JellySyncMessage) => void>();
  let channel: BroadcastChannel | null = null;
  let storageHandler: ((event: StorageEvent) => void) | null = null;

  if (typeof window !== "undefined") {
    if (typeof BroadcastChannel !== "undefined") {
      try {
        channel = new BroadcastChannel(channelName);
        channel.onmessage = (event: MessageEvent) => {
          const payload = event.data as JellySyncMessage | null;
          if (!payload || typeof payload !== "object" || typeof payload.type !== "string") return;
          for (const listener of listeners) {
            listener(payload);
          }
        };
      } catch {
        channel = null;
      }
    }

    if (!channel) {
      storageHandler = (event: StorageEvent) => {
        if (event.key !== STORAGE_FALLBACK_KEY || !event.newValue) return;
        try {
          const parsed = JSON.parse(event.newValue) as { payload?: JellySyncMessage };
          if (!parsed?.payload || typeof parsed.payload.type !== "string") return;
          for (const listener of listeners) {
            listener(parsed.payload);
          }
        } catch {
          // 忽略坏数据
        }
      };
      window.addEventListener("storage", storageHandler);
    }
  }

  return {
    postMessage(message) {
      if (channel) {
        try {
          channel.postMessage(message);
        } catch {
          // 忽略已关闭 channel 异常
        }
        return;
      }
      if (typeof window !== "undefined") {
        try {
          window.localStorage.setItem(
            STORAGE_FALLBACK_KEY,
            JSON.stringify({ nonce: `${Date.now()}-${Math.random()}`, payload: message }),
          );
        } catch {
          // 忽略存储写入异常
        }
      }
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    close() {
      listeners.clear();
      if (channel) {
        channel.close();
        channel = null;
      }
      if (storageHandler && typeof window !== "undefined") {
        window.removeEventListener("storage", storageHandler);
        storageHandler = null;
      }
    },
  };
}

/** 内存版跨标签页总线（测试专用）：模拟多个独立标签页通过 BroadcastChannel 互通（发送者自身不回环）。 */
export function createMemoryJellySyncBus() {
  const peerListeners = new Map<symbol, Set<(message: JellySyncMessage) => void>>();

  function createTabTransport(): JellySyncTransport {
    const peerId = Symbol("jelly-tab-peer");
    const listeners = new Set<(message: JellySyncMessage) => void>();
    peerListeners.set(peerId, listeners);

    return {
      postMessage(message) {
        const cloned = JSON.parse(JSON.stringify(message)) as JellySyncMessage;
        for (const [otherId, set] of peerListeners.entries()) {
          if (otherId === peerId) continue;
          for (const listener of set) {
            listener(cloned);
          }
        }
      },
      subscribe(listener) {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      close() {
        listeners.clear();
        peerListeners.delete(peerId);
      },
    };
  }

  return { createTabTransport };
}
