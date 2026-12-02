import type {
  AgentCapabilities,
  AgentDOMElementMeta,
  AgentDOMSnapshot,
  AgentMessage,
  AgentPageContext,
  AgentRunCreateInput,
  AgentRunCreateResult,
  AgentRunToolResultInput,
  AiArticleMetainfo,
  AiArticleScoringRequest,
  AiArticleScoringResponseData,
  AiDiagnoseRequest,
  AiDiagnoseResponseData,
  AiOverwriteRequest,
  ApiEnvelope,
} from "~/types/api";
import { brandFullName } from "~/utils/brand";

export type {
  AgentCapabilities,
  AgentDOMElementMeta,
  AgentDOMSnapshot,
  AgentPageContext,
  AgentRunCreateInput,
  AgentRunCreateResult,
  AgentRunToolResultInput,
};

export type AiConversationMessage = AgentMessage;

export type AgentRunEventType =
  | "delta"
  | "status"
  | "ui_action"
  | "dom_tool_call"
  | "done"
  | "error"
  | "canceled";

export interface AgentRunEvent {
  id: string;
  type: AgentRunEventType;
  data?: Record<string, unknown>;
  /** 来自后端 XRANGE 断线补发的历史回放帧标记，用于区分历史回放与重连后的实时事件。 */
  replay?: boolean;
}

export type AgentRunStreamErrorKind =
  | "expired"
  | "forbidden"
  | "auth"
  | "quota"
  | "timeout"
  | "disabled"
  | "generic";

export class AgentRunStreamError extends Error {
  readonly kind: AgentRunStreamErrorKind;
  readonly code?: number;
  readonly errorCode?: string;

  constructor(kind: AgentRunStreamErrorKind, message: string, code?: number, errorCode?: string) {
    super(message);
    this.name = "AgentRunStreamError";
    this.kind = kind;
    this.code = code;
    this.errorCode = errorCode;
  }
}

export interface StreamAgentRunOptions {
  after?: string;
  signal?: AbortSignal;
  onEvent?: (event: AgentRunEvent) => void;
}

interface AiBaseResponseData {
  content?: string;
}

export interface StreamAiAssistantReplyOptions {
  history?: AiConversationMessage[];
  signal?: AbortSignal;
  onChunk?: (chunk: string) => void;
}

function normalizeApiBase(baseURL: string) {
  const normalized = String(baseURL || "/api").trim() || "/api";
  return normalized.endsWith("/") ? normalized.slice(0, -1) : normalized;
}

export function resolveAiRequestUrl(baseURL: string, path: string) {
  const normalizedBase = normalizeApiBase(baseURL);
  const baseSegments = normalizedBase.split("/").filter(Boolean);
  const pathSegments = String(path || "")
    .split("/")
    .filter(Boolean);

  if (baseSegments.length && pathSegments.length && baseSegments[baseSegments.length - 1] === pathSegments[0]) {
    pathSegments.shift();
  }

  const joinedPath = [...baseSegments, ...pathSegments].join("/");
  return joinedPath ? `/${joinedPath}` : "/";
}

export function buildAiConversationPrompt(history: AiConversationMessage[], latestUserInput: string) {
  const normalizedInput = latestUserInput.trim();
  if (!normalizedInput) {
    return "";
  }

  const normalizedHistory = history
    .map((item) => ({
      role: item.role,
      content: item.content.trim(),
    }))
    .filter((item) => item.content);

  if (!normalizedHistory.length) {
    return normalizedInput;
  }

  const recentHistory = normalizedHistory.slice(-6);
  const transcript = recentHistory
    .map((item) => `${item.role === "assistant" ? "助手" : "用户"}：${item.content}`)
    .join("\n");

  return [
    `下面是 ${brandFullName()} 首页 AI 对话的最近上下文，请延续语境回答最后一个用户问题。`,
    "如果用户是在找站内文章，请优先按文章搜索与推荐的方式回答。",
    transcript,
    `用户：${normalizedInput}`,
  ].join("\n\n");
}

export function parseAiSseDataBlock<TData>(block: string): ApiEnvelope<TData> | null {
  const lines = block
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);

  const dataLines = lines
    .filter((line) => line.startsWith("data:"))
    .map((line) => line.slice(5).trim())
    .filter(Boolean);

  if (!dataLines.length) {
    return null;
  }

  return JSON.parse(dataLines.join("\n")) as ApiEnvelope<TData>;
}

async function consumeSseBlocks<TEvent>(
  stream: ReadableStream<Uint8Array>,
  parseBlock: (block: string) => TEvent | null,
  onEvent: (event: TEvent) => void,
) {
  const reader = stream.getReader();
  const decoder = new TextDecoder("utf-8");
  let buffer = "";

  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) {
        break;
      }

      buffer += decoder.decode(value, { stream: true });

      let delimiterMatch = buffer.match(/\r?\n\r?\n/);
      while (delimiterMatch && delimiterMatch.index !== undefined) {
        const delimiterLength = delimiterMatch[0].length;
        const delimiterIndex = delimiterMatch.index;
        const eventBlock = buffer.slice(0, delimiterIndex);
        buffer = buffer.slice(delimiterIndex + delimiterLength);

        const parsed = parseBlock(eventBlock);
        if (parsed) {
          onEvent(parsed);
        }

        delimiterMatch = buffer.match(/\r?\n\r?\n/);
      }
    }

    buffer += decoder.decode();
    const finalEvent = parseBlock(buffer);
    if (finalEvent) {
      onEvent(finalEvent);
    }
  } finally {
    reader.releaseLock();
  }
}

async function consumeAiSseStream<TData>(
  stream: ReadableStream<Uint8Array>,
  onEvent: (payload: ApiEnvelope<TData>) => void,
) {
  await consumeSseBlocks(stream, (block) => parseAiSseDataBlock<TData>(block), onEvent);
}

interface StreamAiSseRequestOptions<TData> {
  signal?: AbortSignal;
  onEvent?: (payload: ApiEnvelope<TData>) => void;
}

async function streamAiSseRequest<TBody extends object, TData>(
  path: string,
  body: TBody,
  options: StreamAiSseRequestOptions<TData> = {},
) {
  if (import.meta.server) {
    throw new Error("AI 流式请求仅支持在浏览器环境中发起。");
  }

  const authStore = useAuthStore();
  await authStore.initializeSession();

  if (!authStore.accessToken) {
    throw new Error("请先登录后再使用 AI 辅助。");
  }

  const runtimeConfig = useRuntimeConfig();
  const requestUrl = resolveAiRequestUrl(runtimeConfig.public.apiBase, path);

  const execute = async () => {
    const headers = new Headers({
      "Content-Type": "application/json",
      Authorization: `Bearer ${authStore.accessToken}`,
    });

    return fetch(requestUrl, {
      method: "POST",
      headers,
      body: JSON.stringify(body),
      credentials: "include",
      signal: options.signal,
    });
  };

  let response = await execute();

  if ((response.status === 401 || response.status === 403) && (await authStore.refreshSession()) && authStore.accessToken) {
    response = await execute();
  }

  if (!response.ok) {
    const errorText = (await response.text()).trim();
    throw new Error(errorText || `AI 请求失败（${response.status}）`);
  }

  if (!response.body) {
    throw new Error("AI 响应为空。");
  }

  await consumeAiSseStream<TData>(response.body, (payload) => {
    if (payload.code !== 0) {
      throw new Error(payload.msg || "AI 请求失败");
    }

    options.onEvent?.(payload);
  });
}

export async function streamAiAssistantReply(
  content: string,
  options: StreamAiAssistantReplyOptions = {},
) {
  if (import.meta.server) {
    throw new Error("AI 首页对话仅支持在浏览器环境中发起。");
  }

  const authStore = useAuthStore();
  const runtimeConfig = useRuntimeConfig();
  const prompt = buildAiConversationPrompt(options.history || [], content);

  if (!prompt) {
    throw new Error("请输入要发送给 AI 的内容。");
  }

  const requestUrl = resolveAiRequestUrl(runtimeConfig.public.apiBase, "/api/ai/search/llm");
  let combinedContent = "";

  const execute = async () => {
    const headers = new Headers({
      "Content-Type": "application/json",
    });

    if (authStore.accessToken) {
      headers.set("Authorization", `Bearer ${authStore.accessToken}`);
    }

    return fetch(requestUrl, {
      method: "POST",
      headers,
      body: JSON.stringify({ content: prompt }),
      credentials: "include",
      signal: options.signal,
    });
  };

  let response = await execute();

  if ((response.status === 401 || response.status === 403) && (await authStore.refreshSession())) {
    response = await execute();
  }

  if (!response.ok) {
    const errorText = (await response.text()).trim();
    throw new Error(errorText || `AI 对话请求失败（${response.status}）`);
  }

  if (!response.body) {
    throw new Error("AI 对话响应为空。");
  }

  await consumeAiSseStream<AiBaseResponseData>(response.body, (payload) => {
    if (payload.code !== 0) {
      throw new Error(payload.msg || "AI 对话失败");
    }

    const chunk = payload.data?.content || "";
    if (!chunk) {
      return;
    }

    combinedContent += chunk;
    options.onChunk?.(chunk);
  });

  return combinedContent;
}

export interface StreamAiOverwriteOptions {
  signal?: AbortSignal;
  onChunk?: (chunk: string) => void;
}

export async function streamAiOverwrite(request: AiOverwriteRequest, options: StreamAiOverwriteOptions = {}) {
  let combinedContent = "";

  await streamAiSseRequest<AiOverwriteRequest, AiBaseResponseData>("/api/ai/overwrite", request, {
    signal: options.signal,
    onEvent(payload) {
      const chunk = payload.data?.content || "";
      if (!chunk) {
        return;
      }

      combinedContent += chunk;
      options.onChunk?.(chunk);
    },
  });

  return combinedContent;
}

export interface StreamAiDiagnoseOptions {
  signal?: AbortSignal;
  onResult?: (result: AiDiagnoseResponseData) => void;
}

export async function streamAiDiagnose(request: AiDiagnoseRequest, options: StreamAiDiagnoseOptions = {}) {
  let finalResult: AiDiagnoseResponseData | null = null;

  await streamAiSseRequest<AiDiagnoseRequest, AiDiagnoseResponseData>("/api/ai/diagnose", request, {
    signal: options.signal,
    onEvent(payload) {
      if (!payload.data) {
        return;
      }

      finalResult = payload.data;
      options.onResult?.(payload.data);
    },
  });

  if (!finalResult) {
    throw new Error("AI 诊断未返回结果。");
  }

  return finalResult;
}

// AI 接口后面是真在调大模型，几十秒是常态，不能套用普通接口那个 15 秒超时。
// 放宽只对这几个接口生效，其余仍走默认兜底。
const AI_TIMEOUT_MS = 90_000;

export function generateArticleMetainfo(content: string) {
  return useNuxtApp().$api.request<AiArticleMetainfo>("/api/ai/metainfo", {
    method: "POST",
    body: {
      content,
    },
    timeoutMs: AI_TIMEOUT_MS,
  });
}

export function getArticleScoreSummary(article_id: string) {
  return useNuxtApp().$api.request<AiArticleScoringResponseData>("/api/ai/scoring/article", {
    method: "POST",
    body: {
      type: 1,
      article_id,
    } satisfies AiArticleScoringRequest,
    timeoutMs: AI_TIMEOUT_MS,
  });
}

export function getArticleScoreDetail(article_id: string) {
  return useNuxtApp().$api.request<AiArticleScoringResponseData>("/api/ai/scoring/article", {
    method: "POST",
    body: {
      type: 2,
      article_id,
    } satisfies AiArticleScoringRequest,
    timeoutMs: AI_TIMEOUT_MS,
  });
}

export function regenerateArticleScore(request: Omit<AiArticleScoringRequest, "type">) {
  return useNuxtApp().$api.request<AiArticleScoringResponseData>("/api/ai/scoring/article", {
    method: "POST",
    body: {
      type: 3,
      ...request,
    } satisfies AiArticleScoringRequest,
    timeoutMs: AI_TIMEOUT_MS,
  });
}

export function parseAgentSseBlock(block: string): AgentRunEvent | null {
  const lines = block
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);

  let frameId = "";
  let frameEvent = "";
  const dataLines: string[] = [];

  for (const line of lines) {
    if (line.startsWith("id:")) {
      frameId = line.slice(3).trim();
    } else if (line.startsWith("event:")) {
      frameEvent = line.slice(6).trim();
    } else if (line.startsWith("data:")) {
      const value = line.slice(5).trim();
      if (value) dataLines.push(value);
    }
  }

  if (!dataLines.length) {
    return null;
  }

  const parsed = JSON.parse(dataLines.join("\n")) as Partial<AgentRunEvent>;
  const type = (parsed.type || frameEvent) as AgentRunEventType | undefined;
  if (!type) {
    return null;
  }

  return {
    id: typeof parsed.id === "string" && parsed.id ? parsed.id : frameId,
    type,
    data: parsed.data && typeof parsed.data === "object" ? parsed.data : undefined,
    ...(parsed.replay ? { replay: true } : {}),
  };
}

export function getAgentCapabilities() {
  return useNuxtApp().$api.request<AgentCapabilities>("/api/ai/agent/capabilities", {
    method: "GET",
  });
}

export function createAgentRun(input: AgentRunCreateInput) {
  return useNuxtApp().$api.request<AgentRunCreateResult>("/api/ai/agent/runs", {
    method: "POST",
    body: input,
    timeoutMs: AI_TIMEOUT_MS,
  });
}

export function submitAgentToolResult(runId: string, body: AgentRunToolResultInput) {
  return useNuxtApp().$api.request<Record<string, never>>(
    `/api/ai/agent/runs/${encodeURIComponent(runId)}/tool-result`,
    {
      method: "POST",
      body,
      timeoutMs: AI_TIMEOUT_MS,
    },
  );
}

export function cancelAgentRun(runId: string) {
  return useNuxtApp().$api.request<Record<string, never>>(
    `/api/ai/agent/runs/${encodeURIComponent(runId)}/cancel`,
    {
      method: "POST",
      timeoutMs: AI_TIMEOUT_MS,
    },
  );
}

function extractEnvelopeErrorCode(data: unknown): string | undefined {
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    return undefined;
  }
  const raw = (data as Record<string, unknown>).error_code;
  return typeof raw === "string" && raw.trim() ? raw.trim() : undefined;
}

export function classifyAgentStreamEnvelopeError(
  payload: ApiEnvelope<unknown>,
  httpStatus?: number,
  headerErrorCode?: string,
): AgentRunStreamError {
  const msg = String(payload.msg || "AI 对话连接失败");
  const errorCode = headerErrorCode?.trim() || extractEnvelopeErrorCode(payload.data);

  if (payload.code === 1003 || httpStatus === 401 || errorCode?.startsWith("auth.")) {
    return new AgentRunStreamError("auth", msg, payload.code, errorCode);
  }
  if (
    httpStatus === 404 ||
    httpStatus === 410 ||
    errorCode === "ai.run_not_found" ||
    errorCode === "ai.run_expired"
  ) {
    return new AgentRunStreamError("expired", msg, payload.code, errorCode);
  }
  if (httpStatus === 403 || errorCode === "ai.run_forbidden") {
    return new AgentRunStreamError("forbidden", msg, payload.code, errorCode);
  }
  if (httpStatus === 429 || errorCode === "ai.daily_limit_exceeded") {
    return new AgentRunStreamError("quota", msg, payload.code, errorCode);
  }
  if (httpStatus === 504 || errorCode === "ai.timeout") {
    return new AgentRunStreamError("timeout", msg, payload.code, errorCode);
  }
  if (
    errorCode === "ai.disabled" ||
    errorCode === "ai.service_off" ||
    errorCode === "ai.agent_disabled"
  ) {
    return new AgentRunStreamError("disabled", msg, payload.code, errorCode);
  }
  return new AgentRunStreamError("generic", msg, payload.code, errorCode);
}

export async function streamAgentRun(runId: string, options: StreamAgentRunOptions = {}) {
  if (import.meta.server) {
    throw new Error("AI 运行态流式订阅仅支持在浏览器环境中发起。");
  }

  const authStore = useAuthStore();
  await authStore.initializeSession();
  if (!authStore.accessToken) {
    throw new AgentRunStreamError("auth", "请先登录后再使用 AI 助手。", 1003, "auth.required");
  }

  const runtimeConfig = useRuntimeConfig();
  const basePath = `/api/ai/agent/runs/${encodeURIComponent(runId)}/stream`;
  const query = options.after ? `?after=${encodeURIComponent(options.after)}` : "";
  const requestUrl = `${resolveAiRequestUrl(runtimeConfig.public.apiBase, basePath)}${query}`;

  const execute = async () => {
    const headers = new Headers({
      Accept: "text/event-stream",
      Authorization: `Bearer ${authStore.accessToken}`,
    });

    return fetch(requestUrl, {
      method: "GET",
      headers,
      credentials: "include",
      signal: options.signal,
    });
  };

  let response = await execute();

  if (
    (response.status === 401 || response.status === 403) &&
    (await authStore.refreshSession()) &&
    authStore.accessToken
  ) {
    response = await execute();
  }

  const contentType = response.headers.get("content-type") || "";
  if (contentType.includes("application/json")) {
    const headerErrorCode = response.headers.get("x-error-code") || undefined;
    const payload = (await response.json()) as ApiEnvelope<unknown>;
    if (payload.code === 1003 && (await authStore.refreshSession()) && authStore.accessToken) {
      response = await execute();
      const retryType = response.headers.get("content-type") || "";
      if (retryType.includes("application/json")) {
        const retryErrorCode = response.headers.get("x-error-code") || undefined;
        const retryPayload = (await response.json()) as ApiEnvelope<unknown>;
        throw classifyAgentStreamEnvelopeError(retryPayload, response.status, retryErrorCode);
      }
    } else {
      throw classifyAgentStreamEnvelopeError(payload, response.status, headerErrorCode);
    }
  }

  if (response.status === 401) {
    throw new AgentRunStreamError("auth", "登录状态已过期，请重新登录", 1003, "auth.required");
  }
  if (response.status === 404 || response.status === 410) {
    throw new AgentRunStreamError("expired", "该次对话运行记录不存在或已过期", response.status, "ai.run_not_found");
  }
  if (response.status === 403) {
    throw new AgentRunStreamError("forbidden", "无权访问该对话运行记录", response.status, "ai.run_forbidden");
  }
  if (response.status === 429) {
    throw new AgentRunStreamError("quota", "今天的 AI 使用次数已用完，明天恢复", response.status, "ai.daily_limit_exceeded");
  }
  if (response.status === 504) {
    throw new AgentRunStreamError("timeout", "AI 生成超时，请稍后再试", response.status, "ai.timeout");
  }
  if (!response.ok) {
    const errorText = (await response.text()).trim();
    throw new AgentRunStreamError("generic", errorText || `AI 流式订阅失败（${response.status}）`, response.status);
  }
  if (!response.body) {
    throw new AgentRunStreamError("generic", "AI 流式响应为空。");
  }

  await consumeSseBlocks(response.body, parseAgentSseBlock, (parsed) => {
    options.onEvent?.(parsed);
  });
}
