import { flushPromises } from "@vue/test-utils";
import { describe, expect, it, vi } from "vitest";
import { effectScope, nextTick, ref } from "vue";

import type { JellyAssistantApi } from "~/composables/useJellyAssistant";
import { createJellyReaderContext } from "~/composables/useJellyReaderContext";
import {
  JELLY_ARTICLE_QUICK_ACTIONS,
  JELLY_PANEL_ERROR_TEXTS,
  JELLY_QUICK_QUESTIONS,
  classifyJellyPanelError,
  useJellyPanel,
  type JellyAgentRunApi,
  type JellyPanelDeps,
  type JellyScopeInfo,
} from "~/composables/useJellyPanel";
import {
  AgentRunStreamError,
  parseAgentSseBlock,
  type AgentRunCreateInput,
  type AgentRunEvent,
  type StreamAgentRunOptions,
} from "~/services/ai";
import { ApiBusinessError, ApiTimeoutError } from "~/services/http/errors";
import type { AgentCapabilities, AgentRunToolResultInput } from "~/types/api";
import type { JellyDomController } from "~/utils/jellyDomController";
import {
  JELLY_MAX_ARTICLE_SCOPES,
  JELLY_MAX_MESSAGES_PER_SCOPE,
  JELLY_RUN_TTL_MS,
  JELLY_SESSION_IDLE_RESET_MS,
  createMemoryJellySyncBus,
  jellyChatBucketKey,
  readJellyChatBucket,
  resolveJellyScopeFromPath,
  writeJellyChatBucket,
  type JellyStorageLike,
  type JellySyncTransport,
} from "~/utils/jellyChatSync";

// 捏捏 AI 面板（票 #10 / 修订 #536）的组合层行为接缝测试。
//
// 所有外部边界均注入内存替身：
//   - 有状态内存 agentApi（模拟 POST /runs、GET /stream?after= 与 POST /cancel）；
//   - 内存 localStorage（验证「用户 + 作用域」分桶、20 条上限与 15 篇 LRU 淘汰）；
//   - 内存 BroadcastChannel 总线（验证双标签页实时流式同步与并发输入锁）。

function memoryStorage(initial: Record<string, string> = {}): JellyStorageLike & {
  map: Map<string, string>;
} {
  const map = new Map(Object.entries(initial));
  return {
    map,
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => {
      map.set(key, value);
    },
    removeItem: (key) => {
      map.delete(key);
    },
  };
}

type FakeAssistant = {
  isOpen: ReturnType<typeof ref<boolean>>;
  isAvailable: ReturnType<typeof ref<boolean>>;
  open: ReturnType<typeof vi.fn>;
  close: ReturnType<typeof vi.fn>;
};

function fakeAssistant(options: { open?: boolean; available?: boolean } = {}): FakeAssistant {
  const assistant: FakeAssistant = {
    isOpen: ref(options.open ?? true),
    isAvailable: ref(options.available ?? true),
    open: vi.fn(() => {
      assistant.isOpen.value = true;
    }),
    close: vi.fn(() => {
      assistant.isOpen.value = false;
    }),
  };
  return assistant;
}

interface ControllableRunHandle {
  api: JellyAgentRunApi;
  createCalls: AgentRunCreateInput[];
  streamCalls: Array<{ runId: string; after?: string; signal?: AbortSignal }>;
  cancelCalls: string[];
  toolResultCalls: Array<{ runId: string; input: AgentRunToolResultInput }>;
  emitDelta: (chunk: string, cursor?: string) => void;
  emitUiAction: (payload: Record<string, unknown>, cursor?: string) => void;
  emitDomToolCall: (payload: Record<string, unknown>, cursor?: string, replay?: boolean) => void;
  emitDone: (cursor?: string) => void;
  emitError: (message: string, cursor?: string) => void;
  failStreamWith: (error: unknown) => void;
}

function controllableAgentApi(options: { capabilities?: AgentCapabilities } = {}): ControllableRunHandle {
  let runSeq = 0;
  let cursorSeq = 0;
  const createCalls: AgentRunCreateInput[] = [];
  const streamCalls: Array<{ runId: string; after?: string; signal?: AbortSignal }> = [];
  const cancelCalls: string[] = [];
  const toolResultCalls: Array<{ runId: string; input: AgentRunToolResultInput }> = [];

  let currentOnEvent: ((ev: AgentRunEvent) => void) | null = null;
  let currentResolve: (() => void) | null = null;
  let currentReject: ((err: unknown) => void) | null = null;

  const api: JellyAgentRunApi = {
    async createRun(input) {
      createCalls.push(input);
      runSeq += 1;
      return { run_id: `run-${runSeq}` };
    },
    streamRun(runId, streamOptions: StreamAgentRunOptions) {
      streamCalls.push({ runId, after: streamOptions.after, signal: streamOptions.signal });
      return new Promise<void>((resolve, reject) => {
        currentOnEvent = streamOptions.onEvent ?? null;
        currentResolve = resolve;
        currentReject = reject;
        streamOptions.signal?.addEventListener("abort", () => {
          const err = new Error("The operation was aborted.");
          err.name = "AbortError";
          reject(err);
        });
      });
    },
    async cancelRun(runId) {
      cancelCalls.push(runId);
      return {};
    },
    async submitToolResult(runId, input) {
      toolResultCalls.push({ runId, input });
      return { accepted: true };
    },
    ...(options.capabilities
      ? {
          async getCapabilities() {
            return options.capabilities!;
          },
        }
      : {}),
  };

  return {
    api,
    createCalls,
    streamCalls,
    cancelCalls,
    toolResultCalls,
    emitDelta(chunk, cursor) {
      cursorSeq += 1;
      currentOnEvent?.({
        id: cursor ?? `1000-${cursorSeq}`,
        type: "delta",
        data: { content: chunk },
      });
    },
    emitUiAction(payload, cursor) {
      cursorSeq += 1;
      currentOnEvent?.({
        id: cursor ?? `1000-${cursorSeq}`,
        type: "ui_action",
        data: payload,
      });
    },
    emitDomToolCall(payload, cursor, replay) {
      cursorSeq += 1;
      currentOnEvent?.({
        id: cursor ?? `1000-${cursorSeq}`,
        type: "dom_tool_call",
        ...(replay ? { replay: true } : {}),
        data: payload,
      });
    },
    emitDone(cursor) {
      cursorSeq += 1;
      currentOnEvent?.({
        id: cursor ?? `1000-${cursorSeq}`,
        type: "done",
        data: { finished_at: 1000 },
      });
      currentResolve?.();
    },
    emitError(message, cursor) {
      cursorSeq += 1;
      currentOnEvent?.({
        id: cursor ?? `1000-${cursorSeq}`,
        type: "error",
        data: { message },
      });
      currentResolve?.();
    },
    failStreamWith(error) {
      currentReject?.(error);
    },
  };
}

interface HarnessOverrides {
  aiAvailable?: boolean;
  loggedIn?: boolean;
  userId?: ReturnType<typeof ref<string>>;
  scope?: ReturnType<typeof ref<JellyScopeInfo>>;
  storage?: JellyStorageLike;
  syncTransport?: JellySyncTransport | null;
  agentApi?: JellyAgentRunApi;
  readerContext?: ReturnType<typeof createJellyReaderContext> | null;
  actionHost?: JellyPanelDeps["actionHost"];
  loadDomController?: JellyPanelDeps["loadDomController"];
  getCurrentPath?: JellyPanelDeps["getCurrentPath"];
  getUserId?: () => string;
  onRemoteAuthChanged?: (userId: string) => void;
  getQuickPrompts?: () => readonly string[];
  tabId?: string;
  now?: () => number;
}

function harness(overrides: HarnessOverrides = {}) {
  const assistant = fakeAssistant({ available: overrides.aiAvailable ?? true });
  const requestLogin = vi.fn();
  const storage = overrides.storage ?? memoryStorage();
  const userId = overrides.userId ?? ref("user-1");
  const scope = overrides.scope ?? ref<JellyScopeInfo>({ scope: "global" });
  let idCounter = 0;

  const defaultApi: JellyAgentRunApi = {
    async createRun() {
      return { run_id: "run-instant" };
    },
    async streamRun(_runId, options) {
      options.onEvent?.({ id: "100-1", type: "delta", data: { content: "先" } });
      await Promise.resolve();
      options.onEvent?.({ id: "100-2", type: "delta", data: { content: "答" } });
      options.onEvent?.({ id: "100-3", type: "done", data: { finished_at: 100 } });
    },
    async cancelRun() {
      return {};
    },
  };

  const effect = effectScope();
  const panel = effect.run(() =>
    useJellyPanel({
      assistant: assistant as unknown as JellyAssistantApi,
      readerContext: overrides.readerContext ?? null,
      actionHost: overrides.actionHost,
      agentApi: overrides.agentApi ?? defaultApi,
      loadDomController: overrides.loadDomController,
      getCurrentPath: overrides.getCurrentPath,
      storage,
      syncTransport: overrides.syncTransport ?? null,
      getUserId: overrides.getUserId ?? (() => userId.value),
      onRemoteAuthChanged: overrides.onRemoteAuthChanged,
      getQuickPrompts: overrides.getQuickPrompts,
      getScope: () => scope.value,
      tabId: overrides.tabId ?? "tab-main",
      now: overrides.now,
      ensureLoggedIn: async () => overrides.loggedIn ?? true,
      requestLogin,
      makeId: () => `msg-${(idCounter += 1)}`,
    } satisfies JellyPanelDeps),
  )!;

  return {
    panel,
    assistant,
    requestLogin,
    storage,
    userId,
    scope,
    dispose: () => effect.stop(),
  };
}

describe("useJellyPanel · 运行态主链路与关闭/停止语义（修订 ADR-0010）", () => {
  it("发送后创建 Run 并逐块追加内容，完成后 pending 归位并持久化", async () => {
    const ctrl = controllableAgentApi();
    const { panel, storage, dispose } = harness({ agentApi: ctrl.api });

    const sending = panel.send("你好");
    await flushPromises();
    expect(panel.pending.value).toBe(true);
    expect(ctrl.createCalls).toHaveLength(1);
    expect(ctrl.streamCalls[0]?.runId).toBe("run-1");

    ctrl.emitDelta("你", "1-1");
    await nextTick();
    expect(panel.messages.value[1]?.content).toBe("你");

    ctrl.emitDelta("好呀", "1-2");
    ctrl.emitDone("1-3");
    await sending;

    expect(panel.messages.value[1]?.content).toBe("你好呀");
    expect(panel.messages.value[1]?.streaming).toBe(false);
    expect(panel.pending.value).toBe(false);

    const persisted = readJellyChatBucket(storage, "user-1", "global");
    expect(persisted.messages).toHaveLength(2);
    expect(persisted.activeRun).toBeNull();
    dispose();
  });

  it("关闭面板不取消后台运行态：重开后仍能继续接收并展示完整回答", async () => {
    const ctrl = controllableAgentApi();
    const { panel, assistant, dispose } = harness({ agentApi: ctrl.api });

    const sending = panel.send("讲讲 Go 并发");
    await flushPromises();
    ctrl.emitDelta("前半段", "2-1");
    await nextTick();

    panel.closePanel();
    await nextTick();

    expect(assistant.isOpen.value).toBe(false);
    expect(ctrl.cancelCalls).toHaveLength(0);
    expect(ctrl.streamCalls[0]?.signal?.aborted).toBe(false);

    // 面板关着时流继续推进。
    ctrl.emitDelta("后半段", "2-2");
    ctrl.emitDone("2-3");
    await sending;

    panel.openPanel();
    expect(panel.messages.value[1]?.content).toBe("前半段后半段");
    expect(panel.messages.value[1]?.stopped).toBeFalsy();
    dispose();
  });

  it("显式点击停止回答：立即调用 POST /cancel 中止上游，保留已生成内容并标记 stopped", async () => {
    const ctrl = controllableAgentApi();
    const { panel, dispose } = harness({ agentApi: ctrl.api });

    const sending = panel.send("讲个长回答");
    await flushPromises();
    ctrl.emitDelta("前半段", "3-1");
    await nextTick();

    await panel.stop();
    await sending;

    expect(ctrl.cancelCalls).toEqual(["run-1"]);
    const assistantMsg = panel.messages.value[1];
    expect(assistantMsg?.content).toBe("前半段");
    expect(assistantMsg?.stopped).toBe(true);
    expect(assistantMsg?.streaming).toBe(false);
    expect(panel.pending.value).toBe(false);
    dispose();
  });

  it("空输入不发送；pending 期间阻止并发发送；快捷问句只填输入框不自动发送", async () => {
    const ctrl = controllableAgentApi();
    const { panel, dispose } = harness({ agentApi: ctrl.api });

    await panel.send("   ");
    expect(ctrl.createCalls).toHaveLength(0);

    panel.fillDraft(JELLY_QUICK_QUESTIONS[0]);
    expect(panel.draft.value).toBe(JELLY_QUICK_QUESTIONS[0]);
    expect(ctrl.createCalls).toHaveLength(0);

    const sending = panel.send();
    await flushPromises();
    expect(panel.canSend.value).toBe(false);
    await panel.send("并发第二问");
    expect(ctrl.createCalls).toHaveLength(1);

    ctrl.emitDone();
    await sending;
    dispose();
  });
});

describe("useJellyPanel · 5 分钟断点续传与超期降级重试", () => {
  it("刷新页面后 5 分钟内回来：自动凭 activeRun.cursor 重连 /stream 无缝补齐并续播", async () => {
    const storage = memoryStorage();
    let nowMs = 1_700_000_000_000;

    // 刷新前：Tab 1 发起提问并收到第一段后离开（pagehide / dispose，不触发 /cancel）。
    const ctrl1 = controllableAgentApi();
    const tabBeforeRefresh = harness({
      storage,
      agentApi: ctrl1.api,
      tabId: "tab-old",
      now: () => nowMs,
    });
    const sendPromise = tabBeforeRefresh.panel.send("总结架构");
    await flushPromises();
    ctrl1.emitDelta("已收到前半段，", "100-1");
    await nextTick();
    tabBeforeRefresh.dispose();
    await sendPromise.catch(() => {});
    expect(ctrl1.cancelCalls).toHaveLength(0);

    // 模拟 30 秒后刷新回来（新 tabId，仍在 5 分钟窗口内，且旧 tab 心跳已过期）。
    nowMs += 30_000;
    const ctrl2 = controllableAgentApi();
    const tabAfterRefresh = harness({
      storage,
      agentApi: ctrl2.api,
      tabId: "tab-refreshed",
      now: () => nowMs,
    });
    await flushPromises();

    // 自动按断点游标 100-1 重连！
    expect(ctrl2.streamCalls).toHaveLength(1);
    expect(ctrl2.streamCalls[0]).toMatchObject({ runId: "run-1", after: "100-1" });

    ctrl2.emitDelta("补齐后半段。", "100-2");
    ctrl2.emitDone("100-3");
    await flushPromises();

    expect(tabAfterRefresh.panel.messages.value[1]?.content).toBe("已收到前半段，补齐后半段。");
    expect(tabAfterRefresh.panel.messages.value[1]?.streaming).toBe(false);
    expect(tabAfterRefresh.panel.pending.value).toBe(false);
    tabAfterRefresh.dispose();
  });

  it("超过 5 分钟或后端返回过期：保留已落盘内容、给出过期提示并支持一键重试", async () => {
    const storage = memoryStorage();
    const nowMs = 1_700_000_500_000;
    writeJellyChatBucket(
      storage,
      "user-1",
      "global",
      {
        rev: 2,
        updatedAt: nowMs - JELLY_RUN_TTL_MS - 10_000,
        messages: [
          { id: "u1", role: "user", content: "解释下 Redis Stream" },
          {
            id: "a1",
            role: "assistant",
            content: "Redis Stream 是日志型数据结构…",
            streaming: true,
            retryPrompt: "解释下 Redis Stream",
          },
        ],
        activeRun: {
          runId: "run-expired",
          cursor: "100-1",
          startedAt: nowMs - JELLY_RUN_TTL_MS - 5_000,
          assistantMessageId: "a1",
          ownerTabId: "tab-old",
          heartbeatAt: nowMs - JELLY_RUN_TTL_MS - 5_000,
        },
        executedActionIds: [],
      },
      nowMs - JELLY_RUN_TTL_MS - 10_000,
    );

    const ctrl = controllableAgentApi();
    const { panel, dispose } = harness({
      storage,
      agentApi: ctrl.api,
      tabId: "tab-new",
      now: () => nowMs,
    });
    await flushPromises();

    // 已经超 5 分钟窗口：不再白连已过期的 run，直接保留已落盘内容并标记 expired。
    expect(ctrl.streamCalls).toHaveLength(0);
    expect(panel.messages.value[1]?.content).toBe("Redis Stream 是日志型数据结构…");
    expect(panel.messages.value[1]?.expired).toBe(true);
    expect(panel.messages.value[1]?.errorKind).toBe("expired");
    expect(panel.pending.value).toBe(false);

    // 点击一键重试：用原问题发起全新 Run。
    const retryPromise = panel.retryExpired("a1");
    await flushPromises();
    expect(ctrl.createCalls).toHaveLength(1);
    expect(ctrl.createCalls[0]?.messages.at(-1)).toEqual({
      role: "user",
      content: "解释下 Redis Stream",
    });
    ctrl.emitDelta("重试成功回答", "200-1");
    ctrl.emitDone("200-2");
    await retryPromise;
    expect(panel.messages.value.at(-1)?.content).toBe("重试成功回答");
    dispose();
  });

  it("服务端返回 404/过期错误时同样保留已生成内容并标记 expired", async () => {
    const storage = memoryStorage();
    const nowMs = 1_700_000_100_000;
    writeJellyChatBucket(
      storage,
      "user-1",
      "global",
      {
        rev: 1,
        updatedAt: nowMs - 20_000,
        messages: [
          { id: "u1", role: "user", content: "问一题" },
          { id: "a1", role: "assistant", content: "半截内容", streaming: true, retryPrompt: "问一题" },
        ],
        activeRun: {
          runId: "run-gone",
          cursor: "10-1",
          startedAt: nowMs - 20_000,
          assistantMessageId: "a1",
          ownerTabId: "tab-old",
          heartbeatAt: nowMs - 20_000,
        },
        executedActionIds: [],
      },
      nowMs - 20_000,
    );

    const ctrl = controllableAgentApi();
    const { panel, dispose } = harness({
      storage,
      agentApi: ctrl.api,
      tabId: "tab-resume",
      now: () => nowMs,
    });
    await flushPromises();

    ctrl.failStreamWith(new AgentRunStreamError("expired", "该次对话运行记录不存在或已过期"));
    await flushPromises();

    expect(panel.messages.value[1]?.content).toBe("半截内容");
    expect(panel.messages.value[1]?.expired).toBe(true);
    expect(panel.activeRun.value).toBeNull();
    dispose();
  });
});

describe("useJellyPanel · 多标签页 BroadcastChannel 实时同步与并发输入锁", () => {
  it("标签页 A 流式吐字实时同步到标签页 B，同时锁住标签页 B 输入防并发覆写", async () => {
    const storage = memoryStorage();
    const bus = createMemoryJellySyncBus();
    const ctrlA = controllableAgentApi();
    const ctrlB = controllableAgentApi();

    const tabA = harness({
      storage,
      syncTransport: bus.createTabTransport(),
      agentApi: ctrlA.api,
      tabId: "tab-a",
    });
    const tabB = harness({
      storage,
      syncTransport: bus.createTabTransport(),
      agentApi: ctrlB.api,
      tabId: "tab-b",
    });

    const sending = tabA.panel.send("双标签页测试");
    await flushPromises();

    // Tab B 立即看到用户提问、进入远程生成锁定状态，无法并发发送。
    expect(tabB.panel.messages.value).toHaveLength(2);
    expect(tabB.panel.remoteGenerating.value).toBe(true);
    expect(tabB.panel.canSend.value).toBe(false);

    tabB.panel.draft.value = "抢发";
    await tabB.panel.send();
    expect(ctrlB.createCalls).toHaveLength(0);

    // Tab A 吐字通过 BroadcastChannel 毫秒同步到 Tab B。
    ctrlA.emitDelta("同步第一段，", "1-1");
    await nextTick();
    expect(tabB.panel.messages.value[1]?.content).toBe("同步第一段，");

    ctrlA.emitDelta("同步第二段。", "1-2");
    ctrlA.emitDone("1-3");
    await sending;
    await nextTick();

    // 结束后 Tab B 解锁，内容完全一致。
    expect(tabB.panel.messages.value[1]?.content).toBe("同步第一段，同步第二段。");
    expect(tabB.panel.remoteGenerating.value).toBe(false);
    expect(tabB.panel.pending.value).toBe(false);
    expect(tabB.panel.canSend.value).toBe(true);

    // Tab B 清空对话，Tab A 同步清空。
    tabB.panel.clear();
    expect(tabA.panel.messages.value).toHaveLength(0);

    tabA.dispose();
    tabB.dispose();
  });
});

describe("useJellyPanel · 账号隔离、统一单会话与 3 小时自动新会话", () => {
  it("同账号全站与文章页共用统一 global 会话不断流，切账号/退出登录立即隔离", async () => {
    const storage = memoryStorage();
    const userId = ref("user-1");
    const scope = ref<JellyScopeInfo>({ scope: "global" });
    const readerContext = createJellyReaderContext();
    const ctrl = controllableAgentApi();

    const { panel, dispose } = harness({ storage, userId, scope, readerContext, agentApi: ctrl.api });

    // 1. 首页发问期间直接跳转到文章 101：绝不切分桶、绝不断流！
    const sending = panel.send("全站问题");
    await flushPromises();
    ctrl.emitDelta("正在处理…", "1-1");
    await nextTick();

    readerContext.setActiveArticle("101", "Go 调度器原理");
    scope.value = { scope: "article:101", articleId: "101" };
    await nextTick();

    // 活跃 SSE 流完好无损，页面感知已动态切到文章 101
    expect(ctrl.streamCalls[0]?.signal?.aborted).toBe(false);
    expect(panel.isArticleScope.value).toBe(true);
    expect(panel.currentArticleId.value).toBe("101");
    expect(panel.currentArticleTitle.value).toBe("Go 调度器原理");

    ctrl.emitDelta("已答完", "1-2");
    ctrl.emitDone("1-3");
    await sending;
    await flushPromises();

    expect(panel.messages.value).toHaveLength(2);
    expect(panel.messages.value[1]?.content).toBe("正在处理…已答完");

    // 2. 在文章 101 继续提问：保留首页历史，且用户消息打上文章 101 元数据
    const sending2 = panel.send("这篇文章讲什么？");
    await flushPromises();
    ctrl.emitDelta("文章 101 讲 GMP。", "2-1");
    ctrl.emitDone("2-2");
    await sending2;
    await flushPromises();

    expect(panel.messages.value).toHaveLength(4);
    expect(panel.messages.value[2]).toMatchObject({
      role: "user",
      content: "这篇文章讲什么？",
      articleId: "101",
      articleTitle: "Go 调度器原理",
    });

    // 3. 切回全站：仍保留统一会话全部 4 条消息
    scope.value = { scope: "global" };
    await nextTick();
    expect(panel.isArticleScope.value).toBe(false);
    expect(panel.messages.value).toHaveLength(4);

    // 4. 切换账号到 user-2：立即隔离
    userId.value = "user-2";
    await nextTick();
    expect(panel.messages.value).toHaveLength(0);

    // 5. 退出登录：内存清空
    userId.value = "";
    await nextTick();
    expect(panel.messages.value).toHaveLength(0);

    dispose();
  });

  it("静默满 3 小时后打开面板或发送前自动开启新会话并同步其它标签页；有进行中 run 时绝不重置", async () => {
    const storage = memoryStorage();
    const bus = createMemoryJellySyncBus();
    let clock = 1_700_000_000_000;
    const ctrlA = controllableAgentApi();

    const tabA = harness({
      storage,
      syncTransport: bus.createTabTransport(),
      agentApi: ctrlA.api,
      tabId: "tab-idle-a",
      now: () => clock,
    });
    const tabB = harness({
      storage,
      syncTransport: bus.createTabTransport(),
      agentApi: controllableAgentApi().api,
      tabId: "tab-idle-b",
      now: () => clock,
    });

    const p1 = tabA.panel.send("三小时前的问题");
    await flushPromises();
    ctrlA.emitDelta("三小时前的回答");
    ctrlA.emitDone();
    await p1;
    await flushPromises();

    expect(tabA.panel.messages.value).toHaveLength(2);
    expect(tabB.panel.messages.value).toHaveLength(2);

    // 推进 3 小时后重新打开面板 -> 自动清空旧会话并广播给 tabB
    tabA.panel.closePanel();
    await nextTick();
    clock += JELLY_SESSION_IDLE_RESET_MS;
    tabA.panel.openPanel();
    await nextTick();

    expect(tabA.panel.messages.value).toHaveLength(0);
    expect(tabB.panel.messages.value).toHaveLength(0);

    // 再发一轮并在流进行中推进超过 3 小时 -> activeRun 活跃期间绝不自动重置
    const p2 = tabA.panel.send("长任务");
    await flushPromises();
    ctrlA.emitDelta("前半段");
    tabA.panel.closePanel();
    clock += JELLY_SESSION_IDLE_RESET_MS + 60_000;
    tabA.panel.openPanel();
    await nextTick();
    expect(tabA.panel.messages.value).toHaveLength(2);
    expect(tabA.panel.pending.value).toBe(true);

    ctrlA.emitDone();
    await p2;

    // 完成后再推进 3 小时直接 send() -> 发送前自动清空旧历史，不把 3 小时前对话带进新 run
    clock += JELLY_SESSION_IDLE_RESET_MS;
    const p3 = tabA.panel.send("全新话题");
    await flushPromises();
    expect(ctrlA.createCalls.at(-1)?.messages).toEqual([{ role: "user", content: "全新话题" }]);
    ctrlA.emitDone();
    await p3;

    tabA.dispose();
    tabB.dispose();
  });

  it("单分桶最多保留 20 条消息，文章分桶 LRU 最多保留 15 篇", () => {
    const storage = memoryStorage();

    // 写入 25 条消息应只保留最后 20 条。
    const many = Array.from({ length: 25 }, (_, idx) => ({
      id: `m-${idx}`,
      role: (idx % 2 === 0 ? "user" : "assistant") as "user" | "assistant",
      content: `msg-${idx}`,
    }));
    const saved = writeJellyChatBucket(storage, "u1", "global", {
      rev: 1,
      updatedAt: 1,
      messages: many,
      activeRun: null,
      executedActionIds: [],
    });
    expect(saved.messages).toHaveLength(JELLY_MAX_MESSAGES_PER_SCOPE);
    expect(saved.messages[0]?.id).toBe("m-5");

    // 连续写入 16 篇文章分桶，最早的第 1 篇被 LRU 淘汰。
    for (let i = 1; i <= JELLY_MAX_ARTICLE_SCOPES + 1; i += 1) {
      writeJellyChatBucket(storage, "u1", `article:${i}`, {
        rev: 1,
        updatedAt: i,
        messages: [{ id: `u-${i}`, role: "user", content: `q-${i}` }],
        activeRun: null,
        executedActionIds: [],
      });
    }
    expect(storage.getItem(jellyChatBucketKey("u1", "article:1"))).toBeNull();
    expect(storage.getItem(jellyChatBucketKey("u1", "article:2"))).not.toBeNull();
    expect(storage.getItem(jellyChatBucketKey("u1", "article:16"))).not.toBeNull();
  });
});

describe("useJellyPanel · 错误分类与辅助解析", () => {
  it("按结构化错误码与状态码稳定分类，不依赖中文文案子串", () => {
    expect(classifyJellyPanelError(new ApiTimeoutError("/api/ai/agent/runs", 90_000)).kind).toBe("timeout");
    expect(classifyJellyPanelError({ code: "ai.timeout", message: "custom" }).kind).toBe("timeout");
    expect(
      classifyJellyPanelError(new ApiBusinessError("custom", 1002, { error_code: "ai.daily_limit_exceeded" })).kind,
    ).toBe("quota");
    expect(
      classifyJellyPanelError(new ApiBusinessError("custom", 1001, { error_code: "ai.agent_disabled" })).kind,
    ).toBe("disabled");
    expect(classifyJellyPanelError(new ApiBusinessError("custom", 1003, { error_code: "auth.required" })).kind).toBe("auth");
    expect(classifyJellyPanelError(new AgentRunStreamError("expired", "custom", 1001, "ai.run_not_found")).kind).toBe("expired");
    expect(classifyJellyPanelError(new Error("boom")).kind).toBe("generic");
    // 中文文案变体但无结构化错误码时回退 generic，确认不靠中文子串分支
    expect(classifyJellyPanelError(new Error("随便写个登录超时配额")).kind).toBe("generic");
  });

  it("未登录发送时引导登录并关闭面板；AI 总闸关闭时不发请求", async () => {
    const ctrl = controllableAgentApi();
    const unauthed = harness({ loggedIn: false, agentApi: ctrl.api });
    await unauthed.panel.send("问一下");
    expect(unauthed.requestLogin).toHaveBeenCalledTimes(1);
    expect(unauthed.assistant.close).toHaveBeenCalled();
    expect(ctrl.createCalls).toHaveLength(0);
    unauthed.dispose();

    const off = harness({ aiAvailable: false, agentApi: ctrl.api });
    await off.panel.send("问一下");
    expect(ctrl.createCalls).toHaveLength(0);
    expect(off.panel.messages.value[1]?.errorKind).toBe("disabled");
    expect(off.panel.messages.value[1]?.content).toBe(JELLY_PANEL_ERROR_TEXTS.disabled);
    off.dispose();
  });

  it("路由作用域解析与 SSE 帧解析准确", () => {
    expect(resolveJellyScopeFromPath("/article/375326834096607232")).toEqual({
      scope: "article:375326834096607232",
      articleId: "375326834096607232",
    });
    expect(resolveJellyScopeFromPath("/studio/write")).toEqual({ scope: "global" });

    const parsed = parseAgentSseBlock(
      'id: 1700000000000-0\nevent: delta\ndata: {"id":"1700000000000-0","type":"delta","data":{"content":"你好"}}',
    );
    expect(parsed).toEqual({
      id: "1700000000000-0",
      type: "delta",
      data: { content: "你好" },
    });
  });

  it("Enter 发送、Shift+Enter 换行、IME 组合态不发送", async () => {
    const ctrl = controllableAgentApi();
    const { panel, dispose } = harness({ agentApi: ctrl.api });

    panel.draft.value = "回车发送";
    const prevented = vi.fn();
    panel.handleComposerKeydown({
      key: "Enter",
      shiftKey: false,
      isComposing: false,
      preventDefault: prevented,
    } as unknown as KeyboardEvent);
    await flushPromises();
    expect(prevented).toHaveBeenCalled();
    expect(ctrl.createCalls).toHaveLength(1);

    ctrl.emitDone();
    await flushPromises();

    panel.draft.value = "换行";
    panel.handleComposerKeydown({
      key: "Enter",
      shiftKey: true,
      isComposing: false,
      preventDefault: vi.fn(),
    } as unknown as KeyboardEvent);
    panel.handleComposerKeydown({
      key: "Enter",
      shiftKey: false,
      isComposing: true,
      preventDefault: vi.fn(),
    } as unknown as KeyboardEvent);
    await flushPromises();
    expect(ctrl.createCalls).toHaveLength(1);
    dispose();
  });
});

describe("useJellyPanel：T3 阅读页上下文伴读、划词引用与文章分桶隔离", () => {
  it("文章页作用域下点伴读快捷入口，发送 page_context(article_id) 与 intent_hint，绝不上传整篇正文", async () => {
    const ctrl = controllableAgentApi();
    const scopeRef = ref<JellyScopeInfo>({ scope: "article:375326834096607232", articleId: "375326834096607232" });
    const { panel, dispose } = harness({
      agentApi: ctrl.api,
      scope: scopeRef,
    });

    expect(panel.isArticleScope.value).toBe(true);
    const summaryAction = JELLY_ARTICLE_QUICK_ACTIONS[0]!;
    const sendPromise = panel.sendQuickAction(summaryAction);
    await flushPromises();

    expect(ctrl.createCalls).toHaveLength(1);
    const call = ctrl.createCalls[0]!;
    expect(call.scope).toBe("global");
    expect(call.intent_hint).toBe("article_summary");
    expect(call.page_context).toEqual({
      kind: "article",
      article_id: "375326834096607232",
    });
    expect("content" in (call.page_context ?? {})).toBe(false);

    ctrl.emitDelta("30 秒总结结果");
    ctrl.emitDone();
    await sendPromise;
    await flushPromises();
    dispose();
  });

  it("从阅读页划词桥接「问捏捏」接收 selected_text，发送时随 page_context 提交并在发后清空", async () => {
    const ctrl = controllableAgentApi();
    const readerContext = createJellyReaderContext();
    const scopeRef = ref<JellyScopeInfo>({ scope: "article:888", articleId: "888" });
    const { panel, dispose } = harness({
      agentApi: ctrl.api,
      readerContext,
      scope: scopeRef,
    });

    readerContext.setSelection("888", "select { case <-ctx.Done(): return }");
    await nextTick();
    expect(panel.selectedText.value).toBe("select { case <-ctx.Done(): return }");

    const sendPromise = panel.send("这段代码为什么这样写？");
    await flushPromises();

    expect(ctrl.createCalls).toHaveLength(1);
    expect(ctrl.createCalls[0]!.page_context).toEqual({
      kind: "article",
      article_id: "888",
      selected_text: "select { case <-ctx.Done(): return }",
    });
    expect(panel.selectedText.value).toBe("");

    ctrl.emitDone();
    await sendPromise;
    await flushPromises();
    dispose();
  });

  it("从文章 A 切换到文章 B 时保留统一会话历史、清空残留划词，并在发往后端的历史中为文章 A 提问自动打上来源标记", async () => {
    const ctrl = controllableAgentApi();
    const store = memoryStorage();
    const readerContext = createJellyReaderContext();
    readerContext.setActiveArticle("A", "第一篇：Go 调度器");
    const scopeRef = ref<JellyScopeInfo>({ scope: "article:A", articleId: "A" });
    const { panel, dispose } = harness({
      agentApi: ctrl.api,
      storage: store,
      readerContext,
      scope: scopeRef,
    });

    readerContext.setSelection("A", "来自文章 A 的摘录");
    await nextTick();
    expect(panel.selectedText.value).toBe("来自文章 A 的摘录");

    const sendA = panel.send("文章 A 的问题");
    await flushPromises();
    ctrl.emitDelta("文章 A 的回答");
    ctrl.emitDone();
    await sendA;
    await flushPromises();

    // 再次选中文章 A 的文字后直接切到文章 B
    readerContext.setSelection("A", "尚未发送的文章 A 摘录");
    await nextTick();
    expect(panel.selectedText.value).toBe("尚未发送的文章 A 摘录");

    readerContext.setActiveArticle("B", "第二篇：Rust 异步");
    scopeRef.value = { scope: "article:B", articleId: "B" };
    await nextTick();

    // 统一会话保留文章 A 的历史（便于跨篇对比），但残留划词已清空
    expect(panel.messages.value).toHaveLength(2);
    expect(panel.selectedText.value).toBe("");

    const sendB = panel.send("对比两篇文章的调度思路");
    await flushPromises();

    expect(ctrl.createCalls[1]?.page_context).toEqual({
      kind: "article",
      article_id: "B",
    });
    expect(ctrl.createCalls[1]?.messages).toEqual([
      { role: "user", content: "[当时阅读：《第一篇：Go 调度器》] 文章 A 的问题" },
      { role: "assistant", content: "文章 A 的回答" },
      { role: "user", content: "对比两篇文章的调度思路" },
    ]);

    ctrl.emitDelta("文章 B 的对比回答");
    ctrl.emitDone();
    await sendB;
    await flushPromises();

    const persisted = readJellyChatBucket(store, "user-1", "global");
    expect(persisted.messages.map((m) => m.content)).toEqual([
      "文章 A 的问题",
      "文章 A 的回答",
      "对比两篇文章的调度思路",
      "文章 B 的对比回答",
    ]);
    expect(persisted.messages[0]).toMatchObject({ articleId: "A", articleTitle: "第一篇：Go 调度器" });
    expect(persisted.messages[2]).toMatchObject({ articleId: "B", articleTitle: "第二篇：Rust 异步" });
    dispose();
  });

  it("未公开文章错误按 ai.article_unavailable 返回清晰伴读提示", () => {
    const classified = classifyJellyPanelError(
      new ApiBusinessError("any", 1001, { error_code: "ai.article_unavailable" }),
    );
    expect(classified.text).toContain("暂不支持伴读");
  });
});

describe("useJellyPanel · Client Actions 自动执行、确认卡片、刷新幂等与跨标签页同步（票 539）", () => {
  it("收到无副作用 ui_action 自动跳页且面板保持开启，落盘 executedActionIds 且跨标签页绝不重复触发", async () => {
    const bus = createMemoryJellySyncBus();
    const store = memoryStorage();
    const ctrlA = controllableAgentApi();
    const navA = vi.fn();
    const navB = vi.fn();

    const tabA = harness({
      agentApi: ctrlA.api,
      storage: store,
      syncTransport: bus.createTabTransport(),
      tabId: "tab-a",
      actionHost: { navigate: navA },
    });
    const tabB = harness({
      agentApi: controllableAgentApi().api,
      storage: store,
      syncTransport: bus.createTabTransport(),
      tabId: "tab-b",
      actionHost: { navigate: navB },
    });

    const sendPromise = tabA.panel.send("带我去搜 Go 并发");
    await flushPromises();

    ctrlA.emitUiAction({
      action_id: "act_nav_go_1",
      action: "navigate_page",
      confirm: false,
      label: "跳转到站内页面：/search?keyword=Go",
      params: { path: "/search?keyword=Go" },
    });
    await flushPromises();

    expect(navA).toHaveBeenCalledTimes(1);
    expect(navA).toHaveBeenCalledWith("/search?keyword=Go");
    expect(tabA.panel.isOpen.value).toBe(true);
    // Tab B 通过同步只记录 executedActionIds，绝不自动跳页！
    expect(navB).not.toHaveBeenCalled();

    const persisted = readJellyChatBucket(store, "user-1", "global");
    expect(persisted.executedActionIds).toContain("act_nav_go_1");

    // 同一流中即便重复到达同一 action_id，也绝不二次触发
    ctrlA.emitUiAction({
      action_id: "act_nav_go_1",
      action: "navigate_page",
      confirm: false,
      label: "跳转到站内页面：/search?keyword=Go",
      params: { path: "/search?keyword=Go" },
    });
    ctrlA.emitDelta("已为你跳转到 Go 搜索页。");
    ctrlA.emitDone();
    await sendPromise;
    await flushPromises();

    expect(navA).toHaveBeenCalledTimes(1);

    tabA.dispose();
    tabB.dispose();
  });

  it("页面刷新断点续传回放历史 ui_action 时绝不重复触发跳页或切主题", async () => {
    const store = memoryStorage();
    const nowTs = 20_000;
    writeJellyChatBucket(
      store,
      "user-1",
      "global",
      {
        rev: 2,
        updatedAt: nowTs,
        messages: [
          { id: "m-u1", role: "user", content: "切换暗色模式" },
          { id: "m-a1", role: "assistant", content: "正在处理…", streaming: true },
        ],
        activeRun: {
          runId: "run-resume-1",
          cursor: "100-1",
          startedAt: nowTs - 1000,
          assistantMessageId: "m-a1",
          ownerTabId: "tab-old-crashed",
          heartbeatAt: nowTs - 30_000,
        },
        executedActionIds: ["act_theme_dark_1"],
      },
      nowTs,
    );

    const setTheme = vi.fn();
    const navigate = vi.fn();
    const replayApi: JellyAgentRunApi = {
      async createRun() {
        return { run_id: "unused" };
      },
      async streamRun(_runId, options) {
        // 1. 服务端补发历史流（replay: true 或已在 executedActionIds），绝不重复触发
        options.onEvent?.({
          id: "100-2",
          type: "ui_action",
          replay: true,
          data: {
            action_id: "act_theme_dark_1",
            action: "set_theme",
            confirm: false,
            label: "切换为深色主题",
            params: { theme: "dark" },
          },
        });
        options.onEvent?.({
          id: "100-3",
          type: "ui_action",
          replay: true,
          data: {
            action_id: "act_missed_during_refresh",
            action: "set_theme",
            confirm: false,
            label: "历史回放的切主题",
            params: { theme: "light" },
          },
        });
        // 2. 重连后新到达的实时 ui_action（replay 未置 true 且 cursor > afterCursor）必须正常执行！
        options.onEvent?.({
          id: "100-4",
          type: "ui_action",
          data: {
            action_id: "act_live_after_resume",
            action: "navigate_page",
            confirm: false,
            label: "跳转到搜索页",
            params: { path: "/search?keyword=Go" },
          },
        });
        options.onEvent?.({ id: "100-5", type: "delta", data: { content: "已为你切换深色主题。" } });
        options.onEvent?.({ id: "100-6", type: "done", data: { finished_at: nowTs } });
      },
      async cancelRun() {
        return {};
      },
    };

    const resumed = harness({
      agentApi: replayApi,
      storage: store,
      tabId: "tab-reloaded",
      now: () => nowTs,
      actionHost: { setTheme, navigate },
    });
    await flushPromises();

    expect(setTheme).not.toHaveBeenCalled();
    expect(navigate).toHaveBeenCalledTimes(1);
    expect(navigate).toHaveBeenCalledWith("/search?keyword=Go");
    expect(resumed.panel.messages.value[1]?.content).toContain("已为你切换深色主题");
    resumed.dispose();
  });

  it("跨标签页退出登录或切换账号时，另一标签页立即重置并切到新用户隔离分桶", async () => {
    const bus = createMemoryJellySyncBus();
    const store = memoryStorage();
    const userA = ref("user-1");
    const userB = ref("user-1");
    const remoteAuthCalls: string[] = [];

    writeJellyChatBucket(store, "user-1", "global", {
      rev: 1,
      updatedAt: 1000,
      messages: [{ id: "u1-m1", role: "user", content: "用户 1 的私密提问" }],
      activeRun: null,
      executedActionIds: [],
    });
    writeJellyChatBucket(store, "user-2", "global", {
      rev: 1,
      updatedAt: 1000,
      messages: [{ id: "u2-m1", role: "user", content: "用户 2 的提问" }],
      activeRun: null,
      executedActionIds: [],
    });

    const tabA = harness({
      storage: store,
      syncTransport: bus.createTabTransport(),
      tabId: "tab-auth-a",
      getUserId: () => userA.value,
    });
    const tabB = harness({
      storage: store,
      syncTransport: bus.createTabTransport(),
      tabId: "tab-auth-b",
      getUserId: () => userB.value,
      onRemoteAuthChanged: (uid) => {
        remoteAuthCalls.push(uid);
        userB.value = uid;
      },
    });
    await flushPromises();
    expect(tabB.panel.messages.value.map((m) => m.content)).toEqual(["用户 1 的私密提问"]);

    // Tab A 退出登录 → Tab B 立即清空内存消息
    userA.value = "";
    await flushPromises();
    expect(remoteAuthCalls).toEqual([""]);
    expect(tabB.panel.messages.value).toEqual([]);

    // Tab A 登录账号 user-2 → Tab B 立即切到 user-2 分桶
    userA.value = "user-2";
    await flushPromises();
    expect(remoteAuthCalls).toEqual(["", "user-2"]);
    expect(tabB.panel.messages.value.map((m) => m.content)).toEqual(["用户 2 的提问"]);

    tabA.dispose();
    tabB.dispose();
  });

  it("支持后台自定义快捷问句，空配置时回落默认问句", () => {
    const custom = harness({
      getQuickPrompts: () => ["问句 A", "  问句 B  ", ""],
    });
    expect(custom.panel.quickQuestions.value).toEqual(["问句 A", "问句 B"]);
    custom.dispose();

    const empty = harness({
      getQuickPrompts: () => [],
    });
    expect(empty.panel.quickQuestions.value.length).toBeGreaterThan(0);
    empty.dispose();
  });

  it("写操作确认卡片挂载到助手消息、持久化并跨标签页同步确认与取消状态", async () => {
    const bus = createMemoryJellySyncBus();
    const store = memoryStorage();
    const ctrlA = controllableAgentApi();
    const likeArticle = vi.fn(async () => ({}));
    const followAuthor = vi.fn(async () => ({}));

    const tabA = harness({
      agentApi: ctrlA.api,
      storage: store,
      syncTransport: bus.createTabTransport(),
      tabId: "tab-a",
      actionHost: { likeArticle, followAuthor },
    });
    const tabB = harness({
      agentApi: controllableAgentApi().api,
      storage: store,
      syncTransport: bus.createTabTransport(),
      tabId: "tab-b",
      actionHost: { likeArticle, followAuthor },
    });

    const sendPromise = tabA.panel.send("帮我点赞这篇文章并关注作者");
    await flushPromises();

    ctrlA.emitUiAction({
      action_id: "act_like_500",
      action: "like_article",
      confirm: true,
      label: "点赞文章《测试文》",
      params: { article_id: "500", title: "测试文" },
    });
    ctrlA.emitUiAction({
      action_id: "act_follow_900",
      action: "follow_author",
      confirm: true,
      label: "关注作者「站长」",
      params: { user_id: "900", nickname: "站长" },
    });
    ctrlA.emitDelta("请点击下方确认卡片执行点赞与关注。");
    ctrlA.emitDone();
    await sendPromise;
    await flushPromises();

    // 绝不自动执行写接口
    expect(likeArticle).not.toHaveBeenCalled();
    expect(followAuthor).not.toHaveBeenCalled();

    const assistantA = tabA.panel.messages.value.find((m) => m.role === "assistant")!;
    const assistantB = tabB.panel.messages.value.find((m) => m.role === "assistant")!;
    expect(assistantA.actions).toHaveLength(2);
    expect(assistantB.actions).toHaveLength(2);
    expect(assistantA.actions![0]!.status).toBe("pending");

    // 用户在 Tab A 点击「确认执行」点赞
    await tabA.panel.confirmActionCard(assistantA.id, "act_like_500");
    await flushPromises();
    expect(likeArticle).toHaveBeenCalledTimes(1);
    expect(likeArticle).toHaveBeenCalledWith("500");
    expect(assistantA.actions![0]!.status).toBe("confirmed");
    expect(assistantB.actions![0]!.status).toBe("confirmed");

    // 用户在 Tab A 点击「取消」关注
    tabA.panel.dismissActionCard(assistantA.id, "act_follow_900");
    await flushPromises();
    expect(followAuthor).not.toHaveBeenCalled();
    expect(assistantA.actions![1]!.status).toBe("dismissed");
    expect(assistantB.actions![1]!.status).toBe("dismissed");

    // 刷新后从 localStorage 读回，确认卡片状态完整保留
    const persisted = readJellyChatBucket(store, "user-1", "global");
    const persistedMsg = persisted.messages.find((m) => m.id === assistantA.id);
    expect(persistedMsg?.actions?.map((a) => a.status)).toEqual(["confirmed", "dismissed"]);

    tabA.dispose();
    tabB.dispose();
  });
});

describe("useJellyPanel · 页面 DOM 操控开关、懒加载与挂起恢复闭环（票 #550）", () => {
  function fakeDomController(): JellyDomController & {
    observe: ReturnType<typeof vi.fn>;
    click: ReturnType<typeof vi.fn>;
    input: ReturnType<typeof vi.fn>;
    scroll: ReturnType<typeof vi.fn>;
    showMask: ReturnType<typeof vi.fn>;
    hideMask: ReturnType<typeof vi.fn>;
    cleanup: ReturnType<typeof vi.fn>;
    dispose: ReturnType<typeof vi.fn>;
  } {
    const baseSnapshot = {
      snapshot_id: "snap-1",
      url: "/articles",
      title: "文章列表",
      summary: "[0]<button>按最新排序\n[1]<button>发布文章",
      elements: [
        { index: 0, tag: "button", text: "按最新排序", risk: "read" as const },
        { index: 1, tag: "button", text: "发布文章", risk: "write" as const },
      ],
    };
    return {
      observe: vi.fn(async () => baseSnapshot),
      click: vi.fn(async (index: number) => ({
        ok: true,
        message: `已点击元素 [${index}]`,
        snapshot: { ...baseSnapshot, snapshot_id: `snap-after-click-${index}` },
      })),
      input: vi.fn(async (index: number, text: string) => ({
        ok: true,
        message: `已向 [${index}] 填入 ${text}`,
        snapshot: { ...baseSnapshot, snapshot_id: `snap-after-input-${index}` },
      })),
      scroll: vi.fn(async () => ({
        ok: true,
        message: "已向下滚动",
        snapshot: { ...baseSnapshot, snapshot_id: "snap-after-scroll" },
      })),
      showMask: vi.fn(async () => undefined),
      hideMask: vi.fn(async () => undefined),
      cleanup: vi.fn(async () => undefined),
      dispose: vi.fn(),
    };
  }

  it("开关默认关闭：即使后端授权也不懒加载 PageController、不传 dom_mode 与 dom_snapshot", async () => {
    const ctrlApi = controllableAgentApi({
      capabilities: { dom_agent_allowed: true, dom_agent_mode: "full" },
    });
    const domCtrl = fakeDomController();
    const loadDomController = vi.fn(async () => domCtrl);

    const h = harness({
      agentApi: ctrlApi.api,
      loadDomController,
      getCurrentPath: () => "/articles",
    });
    await flushPromises();

    expect(h.panel.domAgentAllowed.value).toBe(true);
    expect(h.panel.domAgentMode.value).toBe("full");
    expect(h.panel.domModeEnabled.value).toBe(false);

    const sendPromise = h.panel.send("随便聊点什么");
    await flushPromises();
    ctrlApi.emitDelta("你好！");
    ctrlApi.emitDone();
    await sendPromise;

    expect(loadDomController).not.toHaveBeenCalled();
    expect(ctrlApi.createCalls[0]?.dom_mode).toBeUndefined();
    expect(ctrlApi.createCalls[0]?.dom_snapshot).toBeUndefined();
    h.dispose();
  });

  it("显式开启后懒加载控制器、上报初始快照，并完成自动工具执行与高危确认卡闭环", async () => {
    const ctrlApi = controllableAgentApi({
      capabilities: { dom_agent_allowed: true, dom_agent_mode: "full" },
    });
    const domCtrl = fakeDomController();
    const loadDomController = vi.fn(async () => domCtrl);

    const h = harness({
      agentApi: ctrlApi.api,
      loadDomController,
      getCurrentPath: () => "/articles",
    });
    await flushPromises();

    h.panel.toggleDomMode();
    expect(h.panel.domModeEnabled.value).toBe(true);

    const sendPromise = h.panel.send("帮我按最新排序并确认发布");
    await flushPromises();

    expect(loadDomController).toHaveBeenCalledTimes(1);
    expect(domCtrl.observe).toHaveBeenCalledWith("full", [
      "like_favorite",
      "folder_manage",
      "relation_single",
      "article_write",
    ]);
    expect(domCtrl.showMask).toHaveBeenCalledTimes(1);
    expect(ctrlApi.createCalls[0]?.dom_mode).toBe(true);
    expect(ctrlApi.createCalls[0]?.dom_snapshot?.snapshot_id).toBe("snap-1");

    // 1. 收到 confirm=false 的只读点击：自动执行（保持展示虚拟光标遮罩）并回传 /tool-result
    ctrlApi.emitDomToolCall({
      call_id: "call-auto-1",
      tool: "dom_click",
      snapshot_id: "snap-1",
      confirm: false,
      label: "点击页面按钮「按最新排序」",
      params: { index: 0, risk: "read", target_label: "按最新排序" },
    });
    await flushPromises();

    expect(domCtrl.showMask).toHaveBeenCalledTimes(2);
    expect(domCtrl.hideMask).not.toHaveBeenCalled();
    expect(domCtrl.click).toHaveBeenCalledWith(0, "full", "snap-1", [
      "like_favorite",
      "folder_manage",
      "relation_single",
      "article_write",
    ]);
    expect(ctrlApi.toolResultCalls).toHaveLength(1);
    expect(ctrlApi.toolResultCalls[0]).toMatchObject({
      runId: "run-1",
      input: {
        call_id: "call-auto-1",
        ok: true,
        snapshot_id: "snap-1",
        snapshot: {
          snapshot_id: "snap-after-click-0",
        },
      },
    });

    // 2. 收到 confirm=true 的高危写点击：立即收起虚拟光标遮罩，绝不自动点击，必须先生成确认卡片
    ctrlApi.emitDomToolCall({
      call_id: "call-confirm-1",
      tool: "dom_click",
      snapshot_id: "snap-after-click-0",
      confirm: true,
      label: "点击页面高危按钮「发布文章」",
      params: { index: 1, risk: "high", target_label: "发布文章" },
    });
    await flushPromises();

    expect(domCtrl.hideMask).toHaveBeenCalledTimes(1);
    expect(domCtrl.click).toHaveBeenCalledTimes(1);
    const assistantMsg = h.panel.messages.value.find((m) => m.role === "assistant")!;
    expect(assistantMsg.actions).toHaveLength(1);
    expect(assistantMsg.actions![0]).toMatchObject({
      actionId: "call-confirm-1",
      action: "dom_click",
      label: "点击页面高危按钮「发布文章」",
      status: "pending",
    });

    // 用户点击「确认执行」→ 重新展示虚拟光标遮罩、触发点击并回传 /tool-result
    await h.panel.confirmActionCard(assistantMsg.id, "call-confirm-1");
    await flushPromises();
    expect(domCtrl.showMask).toHaveBeenCalledTimes(3);
    expect(domCtrl.click).toHaveBeenCalledWith(1, "full", "snap-after-click-0", [
      "like_favorite",
      "folder_manage",
      "relation_single",
      "article_write",
    ]);
    expect(ctrlApi.toolResultCalls).toHaveLength(2);
    expect(ctrlApi.toolResultCalls[1]?.input).toMatchObject({
      call_id: "call-confirm-1",
      ok: true,
      snapshot_id: "snap-after-click-0",
      snapshot: {
        snapshot_id: "snap-after-click-1",
      },
    });
    expect(assistantMsg.actions![0]?.status).toBe("confirmed");

    // 3. 再收到一个 confirm=true 卡片，用户点「取消」→ 收起遮罩、不点击，回传 ok=false 唤醒后端
    ctrlApi.emitDomToolCall({
      call_id: "call-cancel-1",
      tool: "dom_click",
      snapshot_id: "snap-after-click-1",
      confirm: true,
      label: "点击删除按钮",
      params: { index: 1, risk: "high", target_label: "删除" },
    });
    await flushPromises();
    expect(domCtrl.hideMask).toHaveBeenCalledTimes(2);
    h.panel.dismissActionCard(assistantMsg.id, "call-cancel-1");
    await flushPromises();

    expect(domCtrl.click).toHaveBeenCalledTimes(2);
    expect(ctrlApi.toolResultCalls).toHaveLength(3);
    expect(ctrlApi.toolResultCalls[2]?.input).toMatchObject({
      call_id: "call-cancel-1",
      ok: false,
      message: "用户取消了该页面操作",
    });

    ctrlApi.emitDelta("全部处理完成。");
    ctrlApi.emitDone();
    await sendPromise;
    await flushPromises();

    expect(domCtrl.hideMask.mock.calls.length).toBeGreaterThanOrEqual(3);
    expect(domCtrl.cleanup).toHaveBeenCalled();
    h.dispose();
  });

  it("收到陈旧 snapshot_id 的 dom_click / dom_input 时绝不点击真实 DOM，而是带最新快照上报过期失败", async () => {
    const ctrlApi = controllableAgentApi({
      capabilities: { dom_agent_allowed: true, dom_agent_mode: "full" },
    });
    let observeCount = 0;
    const domCtrl = fakeDomController();
    domCtrl.observe = vi.fn(async () => {
      observeCount += 1;
      return {
        snapshot_id: `snap-fresh-${observeCount}`,
        url: "/articles",
        title: "文章列表",
        summary: `[0]<button>最新 />`,
        elements: [{ index: 0, tag: "button", text: "最新", risk: "read" as const }],
      };
    });
    const loadDomController = vi.fn(async () => domCtrl);

    const h = harness({
      agentApi: ctrlApi.api,
      loadDomController,
      getCurrentPath: () => "/articles",
    });
    await flushPromises();
    h.panel.toggleDomMode();

    const sendPromise = h.panel.send("帮我点一下");
    await flushPromises();
    expect(ctrlApi.createCalls[0]?.dom_snapshot?.snapshot_id).toBe("snap-fresh-1");

    // 下发一个过期的 snapshot_id
    ctrlApi.emitDomToolCall({
      call_id: "call-stale-1",
      tool: "dom_click",
      snapshot_id: "snap-old-drifted",
      confirm: false,
      label: "点击旧索引",
      params: { index: 0 },
    });
    await flushPromises();

    expect(domCtrl.click).not.toHaveBeenCalled();
    expect(ctrlApi.toolResultCalls).toHaveLength(1);
    expect(ctrlApi.toolResultCalls[0]?.input).toMatchObject({
      call_id: "call-stale-1",
      snapshot_id: "snap-old-drifted",
      ok: false,
      message: "页面快照已过期，请重新观察页面",
      snapshot: {
        snapshot_id: "snap-fresh-2",
      },
    });

    // 确认卡片同样拦截过期的 snapshot_id
    ctrlApi.emitDomToolCall({
      call_id: "call-stale-confirm",
      tool: "dom_click",
      snapshot_id: "snap-fresh-1",
      confirm: true,
      label: "点击确认按钮",
      params: { index: 0 },
    });
    await flushPromises();
    const assistantMsg = h.panel.messages.value.find((m) => m.role === "assistant")!;
    await h.panel.confirmActionCard(assistantMsg.id, "call-stale-confirm");
    await flushPromises();

    expect(domCtrl.click).not.toHaveBeenCalled();
    expect(ctrlApi.toolResultCalls).toHaveLength(2);
    expect(ctrlApi.toolResultCalls[1]?.input).toMatchObject({
      call_id: "call-stale-confirm",
      snapshot_id: "snap-fresh-1",
      ok: false,
      message: "页面快照已过期，请重新观察页面",
      snapshot: {
        snapshot_id: "snap-fresh-3",
      },
    });

    ctrlApi.emitDone();
    await sendPromise;
    h.dispose();
  });

  it("页面刷新断点续传发现残留挂起 DOM 调用时立即上报 aborted=true 释放后端锁，进入禁区路由自动关停开关", async () => {
    const store = memoryStorage();
    const nowTs = 50_000;
    writeJellyChatBucket(
      store,
      "user-1",
      "global",
      {
        rev: 3,
        updatedAt: nowTs,
        messages: [
          { id: "u1", role: "user", content: "点一下发布" },
          { id: "a1", role: "assistant", content: "", streaming: true },
        ],
        activeRun: {
          runId: "run-stale-dom",
          cursor: "200-1",
          startedAt: nowTs - 1000,
          assistantMessageId: "a1",
          ownerTabId: "tab-before-refresh",
          heartbeatAt: nowTs - 30_000,
          pendingDomCallId: "call-pending-before-refresh",
        },
        executedActionIds: [],
      },
      nowTs,
    );

    const ctrlApi = controllableAgentApi({
      capabilities: { dom_agent_allowed: true, dom_agent_mode: "full" },
    });
    const currentPath = ref("/articles");
    const h = harness({
      agentApi: ctrlApi.api,
      storage: store,
      tabId: "tab-after-refresh",
      now: () => nowTs,
      getCurrentPath: () => currentPath.value,
    });
    await flushPromises();

    expect(ctrlApi.toolResultCalls).toHaveLength(1);
    expect(ctrlApi.toolResultCalls[0]).toMatchObject({
      runId: "run-stale-dom",
      input: {
        call_id: "call-pending-before-refresh",
        ok: false,
        aborted: true,
      },
    });

    ctrlApi.emitDone();
    await flushPromises();

    // 开启页面操作后切入 /studio/settings 只读指引区，开关保持可用且标记为只读指引；切入 /admin 禁区才自动关闭
    h.panel.toggleDomMode();
    expect(h.panel.domModeEnabled.value).toBe(true);
    currentPath.value = "/studio/settings?section=profile";
    await nextTick();
    expect(h.panel.isForbiddenDomPage.value).toBe(false);
    expect(h.panel.isReadOnlyGuideDomPage.value).toBe(true);
    expect(h.panel.domModeEnabled.value).toBe(true);

    currentPath.value = "/admin/settings/ai";
    await nextTick();
    expect(h.panel.isForbiddenDomPage.value).toBe(true);
    expect(h.panel.domModeEnabled.value).toBe(false);

    // 结构化 DOM 错误码分类
    expect(classifyJellyPanelError({ code: "ai.dom_forbidden" }).text).toContain("未开启页面操控权限");
    expect(classifyJellyPanelError({ code: "ai.dom_forbidden_route" }).text).toContain("安全隔离禁区");
    expect(classifyJellyPanelError({ code: "ai.dom_snapshot_invalid" }).text).toContain("快照无效");

    h.dispose();
  });
});
