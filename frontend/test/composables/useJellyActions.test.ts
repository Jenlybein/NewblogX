import { describe, expect, it, vi } from "vitest";

import {
  isAllowedJellyNavigatePath,
  parseJellyUiActionEvent,
  sanitizeJellyNavigatePath,
  useJellyActions,
  type JellyActionsDeps,
} from "~/composables/useJellyActions";
import type { JellyActionCard } from "~/utils/jellyChatSync";

function createHarness(overrides: Partial<JellyActionsDeps> = {}) {
  const executedIds: string[] = [];
  const navigated: string[] = [];
  const scrolled: Array<{ headingId?: string; headingText?: string }> = [];
  const themes: Array<"light" | "dark" | "system"> = [];
  const modals: Array<"auth"> = [];
  const liked: string[] = [];
  const bookmarked: string[] = [];
  const followed: string[] = [];
  const drafts: Array<{ title: string; outline: string }> = [];
  let loggedIn = true;
  const loginRequested = vi.fn();

  const actions = useJellyActions({
    getExecutedActionIds: () => executedIds,
    markActionExecuted: (id) => {
      if (!executedIds.includes(id)) {
        executedIds.push(id);
      }
    },
    navigate: async (path) => {
      navigated.push(path);
    },
    scrollToHeading: (target) => {
      scrolled.push(target);
      return true;
    },
    setTheme: (theme) => {
      themes.push(theme);
    },
    openModal: (modal) => {
      modals.push(modal);
    },
    ensureLoggedIn: async () => loggedIn,
    requestLogin: loginRequested,
    likeArticle: async (articleId) => {
      liked.push(articleId);
    },
    bookmarkArticle: async (articleId) => {
      bookmarked.push(articleId);
    },
    followAuthor: async (userId) => {
      followed.push(userId);
    },
    createDraft: async (title, outline) => {
      drafts.push({ title, outline });
      return { id: "draft-9988" };
    },
    ...overrides,
  });

  return {
    actions,
    executedIds,
    navigated,
    scrolled,
    themes,
    modals,
    liked,
    bookmarked,
    followed,
    drafts,
    loginRequested,
    setLoggedIn: (next: boolean) => {
      loggedIn = next;
    },
  };
}

describe("sanitizeJellyNavigatePath · 前端纵深防御路径校验", () => {
  it("放行白名单内的同源读者页相对路径与查询参数", () => {
    const allowed = [
      "/",
      "/articles",
      "/article/375326834096607232",
      "/collections",
      "/collections/101",
      "/projects",
      "/projects/202",
      "/users/303",
      "/search?keyword=Go&tag=Redis",
      "/studio/write",
      "/studio/write?article_id=12345",
      "/messages/private",
      "/history",
    ];
    for (const path of allowed) {
      expect(isAllowedJellyNavigatePath(path), path).toBe(true);
      expect(sanitizeJellyNavigatePath(path)).toBe(path);
    }
  });

  it("严格拦截外链、协议相对路径、脚本协议、反斜杠、控制字符、目录穿越与后台路径", () => {
    const rejected = [
      "",
      "http://evil.com",
      "https://evil.com/article/1",
      "//evil.com/article/1",
      "javascript:alert(1)",
      "data:text/html,<script>",
      "/article/1\\evil",
      "/article/1\r\nSet-Cookie:a=b",
      "/admin",
      "/admin/site/ai",
      "/api/articles",
      "/article/../admin",
      "/article/%2e%2e/admin",
      "/unknown/path",
      "/users",
      "/article/",
    ];
    for (const path of rejected) {
      expect(isAllowedJellyNavigatePath(path), path).toBe(false);
      expect(sanitizeJellyNavigatePath(path), path).toBeNull();
    }
  });
});

describe("useJellyActions · 自动执行与幂等防重", () => {
  it("依次执行 4 类无副作用自动动作（跳页 / 滚章节 / 切浅暗与系统主题 / 开登录弹窗）并记录 action_id", async () => {
    const h = createHarness();

    const r1 = await h.actions.handleUiAction({
      id: "100-1",
      type: "ui_action",
      data: {
        action_id: "act_nav_1",
        action: "navigate_page",
        confirm: false,
        label: "跳转到搜索页",
        params: { path: "/search?keyword=Nuxt" },
      },
    });
    expect(r1.kind).toBe("executed");
    expect(h.navigated).toEqual(["/search?keyword=Nuxt"]);
    expect(h.executedIds).toContain("act_nav_1");

    const r2 = await h.actions.handleUiAction({
      id: "100-2",
      type: "ui_action",
      data: {
        action_id: "act_scroll_1",
        action: "scroll_to_heading",
        confirm: false,
        label: "滚动到章节：Redis Stream",
        params: { heading_id: "redis-stream", heading_text: "Redis Stream" },
      },
    });
    expect(r2.kind).toBe("executed");
    expect(h.scrolled).toEqual([{ headingId: "redis-stream", headingText: "Redis Stream" }]);

    const r3 = await h.actions.handleUiAction({
      id: "100-3",
      type: "ui_action",
      data: {
        action_id: "act_theme_sys",
        action: "set_theme",
        confirm: false,
        label: "跟随系统主题",
        params: { theme: "system" },
      },
    });
    expect(r3.kind).toBe("executed");
    expect(h.themes).toEqual(["system"]);

    const r4 = await h.actions.handleUiAction({
      id: "100-4",
      type: "ui_action",
      data: {
        action_id: "act_modal_1",
        action: "open_modal",
        confirm: false,
        label: "打开登录弹窗",
        params: { modal: "auth" },
      },
    });
    expect(r4.kind).toBe("executed");
    expect(h.modals).toEqual(["auth"]);
  });

  it("同一 action_id 重复到达或重放时绝不重复执行", async () => {
    const h = createHarness();
    const event = {
      id: "200-1",
      type: "ui_action" as const,
      data: {
        action_id: "act_once_1",
        action: "set_theme",
        confirm: false,
        label: "切换深色主题",
        params: { theme: "dark" },
      },
    };

    const first = await h.actions.handleUiAction(event);
    const second = await h.actions.handleUiAction(event);
    expect(first.kind).toBe("executed");
    expect(second.kind).toBe("skipped_duplicate");
    expect(h.themes).toEqual(["dark"]);
  });

  it("前端纵深防御拦截非法 navigate_page 路径，不调用 router 且不误执行", async () => {
    const h = createHarness();
    const res = await h.actions.handleUiAction({
      id: "200-2",
      type: "ui_action",
      data: {
        action_id: "act_evil_nav",
        action: "navigate_page",
        confirm: false,
        label: "跳转外链",
        params: { path: "https://evil.example/steal" },
      },
    });
    expect(res.kind).toBe("invalid");
    expect(h.navigated).toEqual([]);
  });
});

describe("useJellyActions · 写操作强制确认卡片（绝不自动执行）", () => {
  it("即便载荷伪造 confirm: false，写操作仍强制转为待确认卡片且绝不自动调用业务接口", async () => {
    const parsed = parseJellyUiActionEvent({
      action_id: "act_like_1",
      action: "like_article",
      confirm: false,
      label: "点赞文章《测试》",
      params: { article_id: "50001", title: "测试" },
    });
    expect(parsed?.confirm).toBe(true);

    const h = createHarness();
    const res = await h.actions.handleUiAction({
      id: "300-1",
      type: "ui_action",
      data: {
        action_id: "act_like_1",
        action: "like_article",
        confirm: false,
        label: "点赞文章《测试》",
        params: { article_id: "50001", title: "测试" },
      },
    });

    expect(res.kind).toBe("card");
    expect(res.card?.status).toBe("pending");
    expect(h.liked).toEqual([]);
  });

  it("用户点击确认后才真正执行点赞、收藏、关注与新建草稿并跳转写作页", async () => {
    const h = createHarness();

    const likeCard: JellyActionCard = {
      actionId: "act_like_2",
      action: "like_article",
      label: "点赞文章《Go 并发》",
      params: { article_id: "60001", title: "Go 并发" },
      status: "pending",
    };
    const likeRes = await h.actions.executeConfirmationCard(likeCard);
    expect(likeRes.status).toBe("confirmed");
    expect(h.liked).toEqual(["60001"]);

    const bookmarkCard: JellyActionCard = {
      actionId: "act_bm_2",
      action: "bookmark_article",
      label: "收藏文章《Go 并发》",
      params: { article_id: "60001", title: "Go 并发" },
      status: "pending",
    };
    const bmRes = await h.actions.executeConfirmationCard(bookmarkCard);
    expect(bmRes.status).toBe("confirmed");
    expect(h.bookmarked).toEqual(["60001"]);

    const followCard: JellyActionCard = {
      actionId: "act_follow_2",
      action: "follow_author",
      label: "关注作者「博主」",
      params: { user_id: "90001", nickname: "博主" },
      status: "pending",
    };
    const followRes = await h.actions.executeConfirmationCard(followCard);
    expect(followRes.status).toBe("confirmed");
    expect(h.followed).toEqual(["90001"]);

    const draftCard: JellyActionCard = {
      actionId: "act_draft_2",
      action: "create_draft_with_outline",
      label: "创建草稿《AI 智能体架构》并前往写作页",
      params: { title: "AI 智能体架构", outline_markdown: "# 一、背景\n## 二、路由" },
      status: "pending",
    };
    const draftRes = await h.actions.executeConfirmationCard(draftCard);
    expect(draftRes.status).toBe("confirmed");
    expect(h.drafts).toEqual([{ title: "AI 智能体架构", outline: "# 一、背景\n## 二、路由" }]);
    expect(h.navigated).toEqual(["/studio/write?article_id=draft-9988"]);
  });

  it("未登录点击确认时弹登录框且保持 pending 不发业务请求", async () => {
    const h = createHarness();
    h.setLoggedIn(false);

    const card: JellyActionCard = {
      actionId: "act_like_unauth",
      action: "like_article",
      label: "点赞文章《测试》",
      params: { article_id: "60002", title: "测试" },
      status: "pending",
    };
    const res = await h.actions.executeConfirmationCard(card);
    expect(res.status).toBe("pending");
    expect(h.loginRequested).toHaveBeenCalledTimes(1);
    expect(h.liked).toEqual([]);
  });
});
