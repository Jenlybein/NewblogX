import { readFileSync } from "node:fs";
import { join } from "node:path";

import { mount } from "@vue/test-utils";
import { describe, expect, it, vi } from "vitest";
import { computed, defineComponent, h, nextTick, ref } from "vue";

import JellyAiPanel from "~/components/jelly/JellyAiPanel.vue";
import type { JellyAssistantApi } from "~/composables/useJellyAssistant";
import type { JellyChatMessage } from "~/composables/useJellyPanel";

// 面板外观组件（JellyAiPanel）的渲染冒烟。
//
// 状态与流式行为归 useJellyPanel（那边 19 个用例），这里只验证「状态 → DOM 契约」：
// 非遮罩、空态快捷问句填进输入框、流式光标/停止按钮/错误态、手机抽屉、关闭入口。
// motion-v 与 Markdown 渲染在单测里用桩替换（动画框架/行内渲染不是这里要测的东西），
// 但 AnimatePresence 的存在与 role/aria 是真实渲染出来的。

const panelMock = vi.hoisted(() => ({ current: null as unknown }));

vi.mock("~/composables/useJellyPanel", () => ({
  useJellyPanel: () => panelMock.current,
  JELLY_ARTICLE_QUICK_ACTIONS: [
    { label: "30 秒看懂本文", prompt: "30 秒看懂本文", intentHint: "article_summary" },
    { label: "梳理核心观点", prompt: "梳理核心观点", intentHint: "article_key_points" },
    { label: "帮我出 3 道理解题", prompt: "帮我出 3 道理解题", intentHint: "article_quiz" },
  ],
  JELLY_PANEL_ERROR_TEXTS: {
    timeout: "超时",
    quota: "配额",
    disabled: "关闭",
    auth: "登录",
    expired: "该次对话已超过 5 分钟续传窗口，已保留已生成内容，可点击重试。",
    generic: "中断",
  },
  JELLY_PANEL_REMOTE_LOCK_TEXT: "另一标签页正在生成回答，实时同步中…",
}));

vi.mock("motion-v", () => {
  const Passthrough = (name: string) =>
    defineComponent({
      name,
      inheritAttrs: true,
      setup(_, { slots }) {
        return () => h("div", slots.default?.());
      },
    });

  return {
    __esModule: true,
    AnimatePresence: Passthrough("AnimatePresence"),
    Motion: Passthrough("Motion"),
  };
});

vi.mock("~/components/common/MarkdownRenderSurface.vue", () => ({
  __esModule: true,
  default: defineComponent({
    name: "MarkdownRenderSurfaceMock",
    props: { source: { type: String, default: "" } },
    setup(props) {
      return () => h("div", { class: "md-surface" }, props.source);
    },
  }),
}));

interface FakePanel {
  isOpen: ReturnType<typeof ref<boolean>>;
  isAvailable: ReturnType<typeof ref<boolean>>;
  isArticleScope: ReturnType<typeof ref<boolean>>;
  messages: ReturnType<typeof ref<JellyChatMessage[]>>;
  draft: ReturnType<typeof ref<string>>;
  selectedText: ReturnType<typeof ref<string>>;
  pending: ReturnType<typeof ref<boolean>>;
  remoteGenerating: ReturnType<typeof ref<boolean>>;
  canSend: ReturnType<typeof computed<boolean>>;
  showEmptyState: ReturnType<typeof computed<boolean>>;
  quickQuestions: readonly string[];
  articleQuickActions: ReadonlyArray<{ label: string; prompt: string; intentHint: string }>;
  domAgentAllowed?: ReturnType<typeof ref<boolean>>;
  domAgentMode?: ReturnType<typeof ref<"none" | "readonly" | "full">>;
  domAllowedActions?: ReturnType<typeof ref<string[]>>;
  domModeEnabled?: ReturnType<typeof ref<boolean>>;
  isForbiddenDomPage?: ReturnType<typeof ref<boolean>>;
  isReadOnlyGuideDomPage?: ReturnType<typeof ref<boolean>>;
  canToggleDomMode?: ReturnType<typeof computed<boolean>>;
  toggleDomMode?: ReturnType<typeof vi.fn>;
  send: ReturnType<typeof vi.fn>;
  sendQuickAction: ReturnType<typeof vi.fn>;
  clearSelectedText: ReturnType<typeof vi.fn>;
  confirmActionCard: ReturnType<typeof vi.fn>;
  dismissActionCard: ReturnType<typeof vi.fn>;
  stop: ReturnType<typeof vi.fn>;
  clear: ReturnType<typeof vi.fn>;
  retryExpired: ReturnType<typeof vi.fn>;
  fillDraft: ReturnType<typeof vi.fn>;
  openPanel: ReturnType<typeof vi.fn>;
  closePanel: ReturnType<typeof vi.fn>;
  togglePanel: ReturnType<typeof vi.fn>;
  handleComposerKeydown: ReturnType<typeof vi.fn>;
}

function makePanel(overrides: Partial<FakePanel> = {}): FakePanel {
  const panel: FakePanel = {
    isOpen: ref(true),
    isAvailable: ref(true),
    isArticleScope: ref(false),
    messages: ref<JellyChatMessage[]>([]),
    draft: ref(""),
    selectedText: ref(""),
    pending: ref(false),
    remoteGenerating: ref(false),
    canSend: computed(() => Boolean(panel.draft.value.trim()) && !panel.pending.value && !panel.remoteGenerating.value),
    showEmptyState: computed(() => panel.messages.value.length === 0),
    quickQuestions: [
      "帮我找几篇讲 Go 并发的文章",
      "这篇长文的核心观点是什么？",
      "帮我把这段话改得更克制",
      "站内有哪些高赞的 Nuxt 笔记？",
    ],
    articleQuickActions: [
      { label: "30 秒看懂本文", prompt: "30 秒看懂本文", intentHint: "article_summary" },
      { label: "梳理核心观点", prompt: "梳理核心观点", intentHint: "article_key_points" },
      { label: "帮我出 3 道理解题", prompt: "帮我出 3 道理解题", intentHint: "article_quiz" },
    ],
    send: vi.fn(() => Promise.resolve()),
    sendQuickAction: vi.fn(() => Promise.resolve()),
    clearSelectedText: vi.fn(() => {
      panel.selectedText.value = "";
    }),
    confirmActionCard: vi.fn(() => Promise.resolve()),
    dismissActionCard: vi.fn(),
    stop: vi.fn(() => Promise.resolve()),
    clear: vi.fn(),
    retryExpired: vi.fn(() => Promise.resolve()),
    fillDraft: vi.fn((question: string) => {
      panel.draft.value = question;
    }),
    openPanel: vi.fn(),
    closePanel: vi.fn(),
    togglePanel: vi.fn(),
    handleComposerKeydown: vi.fn(),
  };

  return { ...panel, ...overrides };
}

function makeAssistant(overrides: { open?: boolean; mobile?: boolean } = {}) {
  const assistant = {
    isOpen: ref(overrides.open ?? true),
    isAvailable: ref(true),
    isReducedMotion: ref(false),
  };
  return assistant as unknown as JellyAssistantApi & typeof assistant;
}

async function setup(options: { panel?: FakePanel; assistant?: ReturnType<typeof makeAssistant> } = {}) {
  const panel = options.panel ?? makePanel();
  const assistant = options.assistant ?? makeAssistant();
  panelMock.current = panel;

  const wrapper = mount(JellyAiPanel, {
    props: { assistant, aiInfo: null },
  });
  await nextTick();
  await nextTick();

  return { wrapper, panel, assistant };
}

describe("JellyAiPanel · 形态与无障碍", () => {
  it("关闭时不渲染面板（开关来自共享的 useJellyAssistant 实例）", async () => {
    const { wrapper } = await setup({ panel: makePanel({ isOpen: ref(false) }) });

    expect(wrapper.find(".jelly-panel").exists()).toBe(false);
    wrapper.unmount();
  });

  it("打开时是非遮罩 panel：role=dialog + aria-modal=false + 可读的 aria-label", async () => {
    const { wrapper } = await setup();
    const panel = wrapper.find(".jelly-panel");

    expect(panel.exists()).toBe(true);
    expect(panel.attributes("role")).toBe("dialog");
    expect(panel.attributes("aria-modal")).toBe("false");
    expect(panel.attributes("aria-label")).toContain("AI 助手");
    expect(wrapper.find(".jelly-panel__mask").exists()).toBe(false);
    expect(wrapper.find(".jelly-panel__overlay").exists()).toBe(false);

    wrapper.unmount();
  });

  it("桌面从右下角生长：transform-origin 落在右下角", async () => {
    const { wrapper } = await setup();
    expect(wrapper.find(".jelly-panel").attributes("style")).toContain("transform-origin: 100% 100%");
    wrapper.unmount();
  });

  it("手机宽度下变成底部抽屉：移动端 class + 从底边中点生长（高度由 78vh/78dvh 样式类控制）", async () => {
    const originalWidth = window.innerWidth;
    window.innerWidth = 480;

    try {
      const { wrapper } = await setup();
      const panel = wrapper.find(".jelly-panel");

      expect(panel.classes()).toContain("jelly-panel--mobile");
      // 高度由 .jelly-panel--mobile 提供 78vh → 78dvh 渐进增强，不再被内联 78vh 锁死。
      expect(panel.attributes("style")).not.toContain("78vh");
      // 底部抽屉从底边中点升起（原点在底边中央），不是从右下角缩出来。
      expect(panel.attributes("style")).toContain("transform-origin: 50% 100%");
      wrapper.unmount();
    } finally {
      window.innerWidth = originalWidth;
    }
  });

  it("桌面与手机的 transform-origin 各归各的（桌面仍是右下角）", async () => {
    const { wrapper } = await setup();
    expect(wrapper.find(".jelly-panel").attributes("style")).toContain("transform-origin: 100% 100%");
    wrapper.unmount();

    const originalWidth = window.innerWidth;
    window.innerWidth = 480;

    try {
      const mobile = await setup();
      expect(mobile.wrapper.find(".jelly-panel").attributes("style")).toContain(
        "transform-origin: 50% 100%",
      );
      mobile.wrapper.unmount();
    } finally {
      window.innerWidth = originalWidth;
    }
  });

  it("按 Esc 收起面板（键盘能退出，不要只能点关闭）", async () => {
    const { wrapper, panel } = await setup();

    await wrapper.find(".jelly-panel").trigger("keydown", { key: "Escape" });
    expect(panel.closePanel).toHaveBeenCalled();

    wrapper.unmount();
  });
});

describe("JellyAiPanel · 空态与精简顶栏", () => {
  it("顶栏不渲染多余欢迎语，空态给出至多 3 条简洁快捷问句，点击填进输入框不直接发送", async () => {
    const { wrapper, panel } = await setup();
    expect(wrapper.find(".jelly-panel__tagline").exists()).toBe(false);
    const chips = wrapper.findAll(".jelly-panel__chip");

    expect(chips).toHaveLength(3);
    expect(chips[0].text()).toContain("Go 并发");

    await chips[1].trigger("click");
    await nextTick();

    expect(panel.fillDraft).toHaveBeenCalledWith("这篇长文的核心观点是什么？");
    expect((wrapper.find("textarea").element as HTMLTextAreaElement).value).toBe(
      "这篇长文的核心观点是什么？",
    );
    expect(panel.send).not.toHaveBeenCalled();

    wrapper.unmount();
  });
});

describe("JellyAiPanel · 消息与流式反馈", () => {
  it("渲染用户与助手消息；流式回答带打字光标；停止后标记已停止", async () => {
    const panel = makePanel({
      messages: ref<JellyChatMessage[]>([
        { id: "u1", role: "user", content: "帮我讲讲 SSE" },
        { id: "a1", role: "assistant", content: "先说结论", streaming: true },
      ]),
    });
    const { wrapper } = await setup({ panel });

    expect(wrapper.find(".jelly-panel__message--user").text()).toContain("帮我讲讲 SSE");
    expect(wrapper.find(".md-surface").text()).toContain("先说结论");
    expect(wrapper.find(".jelly-panel__caret").exists()).toBe(true);

    panel.messages.value = [
      panel.messages.value[0],
      { id: "a1", role: "assistant", content: "先说结论", stopped: true },
    ];
    await nextTick();

    expect(wrapper.find(".jelly-panel__caret").exists()).toBe(false);
    expect(wrapper.find(".jelly-panel__stopped").exists()).toBe(true);

    wrapper.unmount();
  });

  it("错误消息用错误态样式（不把失败混进正常回答的样子）", async () => {
    const panel = makePanel({
      messages: ref<JellyChatMessage[]>([
        { id: "u1", role: "user", content: "问一下" },
        { id: "a1", role: "assistant", content: "等太久了…", errorKind: "timeout" },
      ]),
    });
    const { wrapper } = await setup({ panel });

    expect(wrapper.find(".jelly-panel__message--error").exists()).toBe(true);

    wrapper.unmount();
  });

  it("进行中在发送位切换为停止单图标按钮，点击调 stop()；关闭单图标按钮调 closePanel()", async () => {
    const panel = makePanel();
    const { wrapper } = await setup({ panel });

    panel.pending.value = true;
    await nextTick();

    const stopButton = wrapper.find(".jelly-panel__stop");
    expect(stopButton.exists()).toBe(true);
    expect(stopButton.attributes("aria-label")).toBe("停止回答");
    await stopButton.trigger("click");
    expect(panel.stop).toHaveBeenCalled();

    const closeButton = wrapper.find(".jelly-panel__close");
    expect(closeButton.attributes("aria-label")).toBe("关闭 AI 面板");
    await closeButton.trigger("click");
    expect(panel.closePanel).toHaveBeenCalled();

    wrapper.unmount();
  });

  it("超过 5 分钟续传窗口的过期消息保留已生成内容并提供一键重试按钮", async () => {
    const panel = makePanel({
      messages: ref<JellyChatMessage[]>([
        { id: "u1", role: "user", content: "总结本文" },
        {
          id: "a1",
          role: "assistant",
          content: "已生成前半段",
          expired: true,
          errorKind: "expired",
          retryPrompt: "总结本文",
        },
      ]),
    });
    const { wrapper } = await setup({ panel });

    expect(wrapper.find(".md-surface").text()).toContain("已生成前半段");
    expect(wrapper.find(".jelly-panel__expired-hint").exists()).toBe(true);
    await wrapper.find(".jelly-panel__retry").trigger("click");
    expect(panel.retryExpired).toHaveBeenCalledWith("a1");

    wrapper.unmount();
  });

  it("另一标签页生成中时展示同步锁提示并禁用输入框", async () => {
    const panel = makePanel({
      pending: ref(true),
      remoteGenerating: ref(true),
    });
    const { wrapper } = await setup({ panel });

    expect(wrapper.find(".jelly-panel__remote-lock").exists()).toBe(true);
    expect(wrapper.find("textarea").attributes("disabled")).toBeDefined();

    wrapper.unmount();
  });

  it("新对话为单图标按钮，aria-label 为「新对话」且点击调 clear()", async () => {
    const panel = makePanel({
      messages: ref<JellyChatMessage[]>([{ id: "u1", role: "user", content: "有内容" }]),
    });
    const { wrapper } = await setup({ panel });

    const clearBtn = wrapper.find(".jelly-panel__clear");
    expect(clearBtn.attributes("aria-label")).toBe("新对话");
    await clearBtn.trigger("click");
    expect(panel.clear).toHaveBeenCalled();

    wrapper.unmount();
  });

  it("跨文章消息流在 articleId 切换处展示「正在阅读：《...》」发丝分隔线，同篇连续消息不重复渲染", async () => {
    const panel = makePanel({
      messages: ref<JellyChatMessage[]>([
        { id: "u1", role: "user", content: "第一篇第一问", articleId: "101", articleTitle: "Go 调度器" },
        { id: "a1", role: "assistant", content: "第一篇第一答", articleId: "101", articleTitle: "Go 调度器" },
        { id: "u2", role: "user", content: "第一篇追问", articleId: "101", articleTitle: "Go 调度器" },
        { id: "a2", role: "assistant", content: "第一篇再答" },
        { id: "u3", role: "user", content: "第二篇问题", articleId: "202", articleTitle: "Nuxt 水合实践" },
        { id: "a3", role: "assistant", content: "第二篇回答", articleId: "202", articleTitle: "Nuxt 水合实践" },
      ]),
    });
    const { wrapper } = await setup({ panel });

    const dividers = wrapper.findAll(".jelly-panel__article-divider");
    expect(dividers).toHaveLength(2);
    expect(dividers[0]?.text()).toContain("正在阅读：《Go 调度器》");
    expect(dividers[1]?.text()).toContain("正在阅读：《Nuxt 水合实践》");

    wrapper.unmount();
  });
});

describe("JellyAiPanel · 输入区", () => {
  it("有内容才能点发送；点发送调 send()", async () => {
    const panel = makePanel();
    const { wrapper } = await setup({ panel });

    const sendButton = wrapper.find(".jelly-panel__send");
    expect(sendButton.attributes("disabled")).toBeDefined();

    panel.draft.value = "有内容";
    await nextTick();
    expect(wrapper.find(".jelly-panel__send").attributes("disabled")).toBeUndefined();

    await wrapper.find(".jelly-panel__send").trigger("click");
    expect(panel.send).toHaveBeenCalled();

    wrapper.unmount();
  });

  it("输入框回车交给 composable 的键盘处理（Shift+Enter 换行由它判断）", async () => {
    const panel = makePanel();
    const { wrapper } = await setup({ panel });

    await wrapper.find("textarea").trigger("keydown", { key: "Enter" });
    expect(panel.handleComposerKeydown).toHaveBeenCalled();

    wrapper.unmount();
  });

  it("输入框受控绑定 draft（快捷问句填充后能看到文字）", async () => {
    const panel = makePanel();
    const { wrapper } = await setup({ panel });

    await wrapper.find("textarea").setValue("我自己写的");
    expect(panel.draft.value).toBe("我自己写的");

    wrapper.unmount();
  });
});

describe("JellyAiPanel · T3 伴读单图标建议菜单与划词引用", () => {
  it("文章作用域下展示「本文伴读」徽标；点击底栏单图标建议按钮展开上拉菜单，点选伴读项直接触发 sendQuickAction", async () => {
    const panel = makePanel({
      isArticleScope: ref(true),
      messages: ref<JellyChatMessage[]>([{ id: "u1", role: "user", content: "已有历史" }]),
    });
    const { wrapper } = await setup({ panel });

    expect(wrapper.find(".jelly-panel__scope-badge").text()).toBe("本文伴读");
    // 常驻芯片栏已收纳进单图标建议菜单
    expect(wrapper.find('[data-role="jelly-suggestions-menu"]').exists()).toBe(false);

    const trigger = wrapper.find('[data-role="jelly-suggestions-trigger"]');
    expect(trigger.attributes("aria-label")).toBe("快捷建议");
    await trigger.trigger("click");
    await nextTick();

    const menu = wrapper.find('[data-role="jelly-suggestions-menu"]');
    expect(menu.exists()).toBe(true);
    const menuItems = menu.findAll(".jelly-popover__item");
    expect(menuItems.slice(0, 3).map((c) => c.text())).toEqual([
      "30 秒看懂本文",
      "梳理核心观点",
      "帮我出 3 道理解题",
    ]);

    await menuItems[1]!.trigger("click");
    expect(panel.sendQuickAction).toHaveBeenCalledWith({
      label: "梳理核心观点",
      prompt: "梳理核心观点",
      intentHint: "article_key_points",
    });
    expect(wrapper.find('[data-role="jelly-suggestions-menu"]').exists()).toBe(false);

    wrapper.unmount();
  });

  it("存在划词摘录时展示引用胶囊，点移除按钮调 clearSelectedText()", async () => {
    const panel = makePanel({
      isArticleScope: ref(true),
      selectedText: ref("KV Cache 要求静态前缀字节级完全一致"),
    });
    const { wrapper } = await setup({ panel });

    expect(wrapper.find(".jelly-panel__quote-pill").exists()).toBe(true);
    expect(wrapper.find(".jelly-panel__quote-text").text()).toContain("KV Cache 要求静态前缀字节级完全一致");

    await wrapper.find(".jelly-panel__quote-clear").trigger("click");
    expect(panel.clearSelectedText).toHaveBeenCalled();

    wrapper.unmount();
  });
});

describe("JellyAiPanel · T5 确认操作停靠条与消息回执（人在回路）", () => {
  it("待确认写操作卡片抽离消息流并停靠在对话框正上方，点「确认执行」与「取消」分别调用 confirmActionCard / dismissActionCard", async () => {
    const panel = makePanel({
      messages: ref<JellyChatMessage[]>([
        {
          id: "msg-a1",
          role: "assistant",
          content: "已为你准备好操作确认：",
          actions: [
            {
              actionId: "act_like_1",
              action: "like_article",
              label: "点赞文章《Go 并发实战》",
              params: { article_id: "5001", title: "Go 并发实战" },
              status: "pending",
            },
            {
              actionId: "act_draft_1",
              action: "create_draft_with_outline",
              label: "创建草稿《智能体路由》并前往写作页",
              params: { title: "智能体路由", outline_markdown: "# 引言\n## 三层路由" },
              status: "pending",
            },
          ],
        },
      ]),
    });

    const { wrapper } = await setup({ panel });
    // 不再放在消息流里，而是显眼停靠在输入区正上方
    expect(wrapper.find(".jelly-panel__thread .jelly-action-card").exists()).toBe(false);
    const dock = wrapper.find('[data-role="jelly-action-dock"]');
    expect(dock.exists()).toBe(true);

    const cards = dock.findAll(".jelly-action-card");
    expect(cards).toHaveLength(2);
    expect(cards[0]!.text()).toContain("点赞文章《Go 并发实战》");
    expect(cards[1]!.text()).toContain("智能体路由");

    await cards[0]!.find(".jelly-action-card__confirm").trigger("click");
    expect(panel.confirmActionCard).toHaveBeenCalledWith("msg-a1", "act_like_1");

    await cards[1]!.find(".jelly-action-card__dismiss").trigger("click");
    expect(panel.dismissActionCard).toHaveBeenCalledWith("msg-a1", "act_draft_1");

    wrapper.unmount();
  });

  it("已确认/已取消在消息末尾渲染单行安静回执，执行失败保留在停靠条支持重试", async () => {
    const panel = makePanel({
      messages: ref<JellyChatMessage[]>([
        {
          id: "msg-a2",
          role: "assistant",
          content: "操作结果：",
          actions: [
            {
              actionId: "act_ok",
              action: "bookmark_article",
              label: "收藏文章《测试》",
              params: { article_id: "5002", title: "测试" },
              status: "confirmed",
              resultText: "已收藏到默认收藏夹",
            },
            {
              actionId: "act_cancel",
              action: "follow_author",
              label: "关注作者「博主」",
              params: { user_id: "9001", nickname: "博主" },
              status: "dismissed",
            },
            {
              actionId: "act_fail",
              action: "like_article",
              label: "点赞文章《失败重试》",
              params: { article_id: "5003", title: "失败重试" },
              status: "failed",
              errorMessage: "网络波动，请稍后重试",
            },
          ],
        },
      ]),
    });

    const { wrapper } = await setup({ panel });
    const receipts = wrapper.findAll(".jelly-action-receipt");
    expect(receipts).toHaveLength(2);
    expect(receipts[0]!.text()).toContain("已执行");
    expect(receipts[0]!.text()).toContain("已收藏到默认收藏夹");
    expect(receipts[1]!.text()).toContain("已取消");

    const dockCards = wrapper.findAll('[data-role="jelly-action-dock"] .jelly-action-card');
    expect(dockCards).toHaveLength(1);
    expect(dockCards[0]!.text()).toContain("执行失败");
    expect(dockCards[0]!.text()).toContain("网络波动，请稍后重试");
    expect(dockCards[0]!.find(".jelly-action-card__confirm").text()).toContain("重试");

    await dockCards[0]!.find(".jelly-action-card__confirm").trigger("click");
    expect(panel.confirmActionCard).toHaveBeenCalledWith("msg-a2", "act_fail");

    wrapper.unmount();
  });
});

describe("JellyAiPanel · 对话区暗色滚动条与表格防撑破", () => {
  it("对话区使用语义 token 定制细滚动条（暗色下无刺眼原生白条），且层级高于虚拟光标与 800px 文章侧栏页签", () => {
    const source = readFileSync(join(process.cwd(), "app/components/jelly/JellyAiPanel.vue"), "utf8");
    expect(source).toContain("scrollbar-width: thin;");
    expect(source).toContain("scrollbar-color: var(--color-line-strong) transparent;");
    expect(source).toContain(".jelly-panel__thread::-webkit-scrollbar-thumb");
    expect(source).toContain("min-width: 0;");
    expect(source).toContain("z-index: 2147483645;");
    expect(source).toContain("@media (max-width: 860px)");
    expect(source).toContain("max-width: calc(100vw - 24px);");
  });

  it("创作页底栏避让模式同步抬高桌面面板底边，不压编辑器状态栏", async () => {
    const panel = makePanel();
    const assistant = makeAssistant();
    panelMock.current = panel;

    const normal = mount(JellyAiPanel, {
      props: { assistant, aiInfo: null, avoidBottomBar: false },
    });
    await nextTick();
    await nextTick();
    const normalStyle = normal.find(".jelly-panel").attributes("style") ?? "";
    const normalBottom = Number(normalStyle.match(/bottom:\s*(\d+)px/u)?.[1] ?? 0);
    normal.unmount();

    const raised = mount(JellyAiPanel, {
      props: { assistant, aiInfo: null, avoidBottomBar: true },
    });
    await nextTick();
    await nextTick();
    const raisedStyle = raised.find(".jelly-panel").attributes("style") ?? "";
    const raisedBottom = Number(raisedStyle.match(/bottom:\s*(\d+)px/u)?.[1] ?? 0);
    raised.unmount();

    expect(raisedBottom).toBeGreaterThan(normalBottom + 40);
  });
});

describe("JellyAiPanel · 页面 DOM 操控开关与物理隔离标记（票 #550）", () => {
  it("面板根节点携带 data-agent-ignore，未授权时不渲染「页面操作」开关", async () => {
    const panel = makePanel({
      domAgentAllowed: ref(false),
      domAgentMode: ref("none"),
      domModeEnabled: ref(false),
      isForbiddenDomPage: ref(false),
      canToggleDomMode: computed(() => false),
      toggleDomMode: vi.fn(),
    });
    const { wrapper } = await setup({ panel });

    const root = wrapper.find(".jelly-panel");
    expect(root.attributes("data-agent-ignore")).toBe("true");
    expect(root.attributes("data-page-agent-ignore")).toBe("true");
    expect(wrapper.find('[data-role="jelly-dom-toggle"]').exists()).toBe(false);

    wrapper.unmount();
  });

  it("已授权用户可见页面操作权限单图标按钮，点击展开上拉菜单切换开关并展示权限档位；dom_click 高危确认停靠在输入框上方", async () => {
    const domModeEnabled = ref(false);
    const toggleDomMode = vi.fn(() => {
      domModeEnabled.value = !domModeEnabled.value;
    });
    const panel = makePanel({
      domAgentAllowed: ref(true),
      domAgentMode: ref("full"),
      domAllowedActions: ref(["like_favorite", "folder_manage", "relation_single", "article_write"]),
      domModeEnabled,
      isForbiddenDomPage: ref(false),
      isReadOnlyGuideDomPage: ref(false),
      canToggleDomMode: computed(() => true),
      toggleDomMode,
      messages: ref<JellyChatMessage[]>([
        {
          id: "msg-dom-1",
          role: "assistant",
          content: "检测到高危操作，请确认：",
          actions: [
            {
              actionId: "call-dom-high",
              action: "dom_click",
              label: "点击按钮「发布文章」",
              params: { index: 3, risk: "high", target_label: "发布文章" },
              status: "pending",
            },
          ],
        },
      ]),
    });
    const { wrapper } = await setup({ panel });

    const toggle = wrapper.find('[data-role="jelly-dom-toggle"]');
    expect(toggle.exists()).toBe(true);
    expect(toggle.attributes("aria-pressed")).toBe("false");
    expect(wrapper.find('[data-role="jelly-dom-menu"]').exists()).toBe(false);

    await toggle.trigger("click");
    await nextTick();
    const domMenu = wrapper.find('[data-role="jelly-dom-menu"]');
    expect(domMenu.exists()).toBe(true);
    expect(domMenu.text()).toContain("站长全控");

    const switchBtn = domMenu.find('[data-role="jelly-dom-switch"]');
    await switchBtn.trigger("click");
    await nextTick();
    expect(toggleDomMode).toHaveBeenCalledTimes(1);
    expect(toggle.attributes("aria-pressed")).toBe("true");
    expect(switchBtn.attributes("aria-checked")).toBe("true");

    const card = wrapper.find('[data-role="jelly-action-dock"] [data-action-id="call-dom-high"]');
    expect(card.exists()).toBe(true);
    expect(card.text()).toContain("高危操作");
    expect(card.text()).toContain("发布文章");

    // 桌面端渲染可拖拽调大小把手
    expect(wrapper.find('[data-role="jelly-resize-left"]').exists()).toBe(true);
    expect(wrapper.find('[data-role="jelly-resize-top"]').exists()).toBe(true);
    expect(wrapper.find('[data-role="jelly-resize-corner"]').exists()).toBe(true);

    wrapper.unmount();
  });

  it("在 /studio/settings 只读指引区展示「只读指引」徽标与说明，且允许开启页面操作指引开关", async () => {
    const panel = makePanel({
      domAgentAllowed: ref(true),
      domAgentMode: ref("readonly"),
      domAllowedActions: ref(["like_favorite"]),
      domModeEnabled: ref(false),
      isForbiddenDomPage: ref(false),
      isReadOnlyGuideDomPage: ref(true),
      canToggleDomMode: computed(() => true),
      toggleDomMode: vi.fn(),
    });
    const { wrapper } = await setup({ panel });

    await wrapper.find('[data-role="jelly-dom-toggle"]').trigger("click");
    await nextTick();
    const domMenu = wrapper.find('[data-role="jelly-dom-menu"]');
    expect(domMenu.text()).toContain("只读指引");
    expect(domMenu.text()).toContain("禁止修改任何个人资料或安全设置");
    expect(domMenu.find('[data-role="jelly-dom-switch"]').attributes("disabled")).toBeUndefined();

    wrapper.unmount();
  });
});
