import { describe, expect, it } from "vitest";

import {
  DEFAULT_DOM_ALLOWED_ACTIONS,
  DOM_SNAPSHOT_MAX_CHARS,
  DOM_SNAPSHOT_MAX_ELEMENTS,
  classifyDomActionCategory,
  classifyDomElementRisk,
  isDeniedElementForMode,
  isForbiddenDomRoute,
  isReadOnlyGuideDomRoute,
  isSensitiveInputMeta,
  isStudioWriteRoute,
  normalizeDomPathname,
  sanitizeDomSnapshot,
  sanitizeDomText,
} from "~/utils/jellyDomGuard";

describe("jellyDomGuard · 路径禁区、只读指引与归一化", () => {
  it("准确拦截绝对禁区路由（/admin、/api）、路径穿越与危险协议，放行阅读页与 /studio/settings 只读指引区", () => {
    const forbidden = [
      "/admin",
      "/admin/settings/ai",
      "/api/ai/agent/runs",
      "/articles/../admin",
      "/articles/%2e%2e/admin",
      "/articles//admin",
      "\\admin\\settings",
      "javascript:alert(1)",
      "data:text/html,hi",
      "vbscript:msgbox(1)",
      "file:///etc/passwd",
      "//evil.example.com/phish",
      "relative/path",
      "https://blog.example.com/admin/settings/ai",
      "/bad%ZZpercent",
    ];
    for (const url of forbidden) {
      expect(isForbiddenDomRoute(url), `应拦截 ${url}`).toBe(true);
    }

    const allowed = [
      "",
      "/",
      "/articles",
      "/articles?page=2&sort=latest",
      "/article/1001#section-2",
      "/search?keyword=Go",
      "/users/1001",
      "/studio/dashboard",
      "/studio/profile",
      "/studio/profile/drafts",
      "/studio/recent-logins",
      "/studio/write",
      "/studio/settings",
      "/studio/settings?section=security",
      "https://blog.example.com/articles?sort=hot",
    ];
    for (const url of allowed) {
      expect(isForbiddenDomRoute(url), `应放行 ${url}`).toBe(false);
    }

    expect(isReadOnlyGuideDomRoute("/studio/settings")).toBe(true);
    expect(isReadOnlyGuideDomRoute("/studio/settings?section=profile")).toBe(true);
    expect(isReadOnlyGuideDomRoute("/studio/settings/security")).toBe(true);
    expect(isReadOnlyGuideDomRoute("/studio/profile")).toBe(false);
  });

  it("识别创作页路由并安全归一化路径", () => {
    expect(isStudioWriteRoute("/studio/write")).toBe(true);
    expect(isStudioWriteRoute("/studio/write?article_id=123")).toBe(true);
    expect(isStudioWriteRoute("https://blog.example.com/studio/write/42")).toBe(true);
    expect(isStudioWriteRoute("/studio/settings")).toBe(false);

    expect(normalizeDomPathname("")).toBe("");
    expect(normalizeDomPathname("/Articles?tab=1#top")).toBe("/articles");
    expect(normalizeDomPathname("/Articles#top?tab=1")).toBe("/articles");
    expect(normalizeDomPathname("https://example.com/Search?q=1")).toBe("/search");
    expect(normalizeDomPathname("http://[::1")).toBe("http://[::1");
    expect(normalizeDomPathname("/bad%ZZ")).toBe("/bad%zz");
  });
});

describe("jellyDomGuard · 文本脱敏、敏感输入框与风险分级", () => {
  it("裁剪控制字符、压缩空白并截断超长文本", () => {
    expect(sanitizeDomText(null)).toBe("");
    expect(sanitizeDomText("  \u0000\u001f   \u007f  ")).toBe("");
    expect(sanitizeDomText("hello\n\t  world\u0007")).toBe("hello world");
    expect(sanitizeDomText("你好世界测试", 3)).toBe("你好世");
  });

  it("识别密码、验证码、隐藏、文件与信用卡自动填充框为敏感输入", () => {
    expect(isSensitiveInputMeta({ tag: "input", type: "password" })).toBe(true);
    expect(isSensitiveInputMeta({ tag: "input", type: "hidden" })).toBe(true);
    expect(isSensitiveInputMeta({ tag: "input", type: "file" })).toBe(true);
    expect(isSensitiveInputMeta({ tag: "input", autocomplete: "current-password" })).toBe(true);
    expect(isSensitiveInputMeta({ tag: "input", autocomplete: "one-time-code" })).toBe(true);
    expect(isSensitiveInputMeta({ tag: "input", autocomplete: "cc-number" })).toBe(true);
    expect(isSensitiveInputMeta({ tag: "input", placeholder: "请输入图形验证码" })).toBe(true);
    expect(isSensitiveInputMeta({ tag: "input", name: "otp_code" })).toBe(true);
    expect(isSensitiveInputMeta({ tag: "input", aria_label: "搜索站内文章" })).toBe(false);
    expect(isSensitiveInputMeta({ tag: "input" })).toBe(false);
  });

  it("按标签、type 与文案准确划分 read / write / high 风险等级", () => {
    expect(classifyDomElementRisk({ tag: "button", text: "按最新排序" })).toBe("read");
    expect(classifyDomElementRisk({ tag: "a", text: "下一页", href: "/articles?page=2" })).toBe("read");
    expect(classifyDomElementRisk({ tag: "button", text: "发布文章" })).toBe("write");
    expect(classifyDomElementRisk({ tag: "button", type: "submit", text: "去看看" })).toBe("write");
    expect(classifyDomElementRisk({ tag: "button", text: "自定义", risk: "write" })).toBe("write");
    expect(classifyDomElementRisk({ tag: "button", text: "删除评论" })).toBe("high");
    expect(classifyDomElementRisk({ tag: "button", text: "退出登录" })).toBe("high");
    expect(classifyDomElementRisk({ tag: "input", type: "file" })).toBe("high");
    expect(classifyDomElementRisk({ tag: "button", type: "reset", text: "恢复" })).toBe("high");
    expect(classifyDomElementRisk({ tag: "button", text: "正常按钮", risk: "high" })).toBe("high");
    // 无文案且无 aria-label 的裸按钮按高危兜底
    expect(classifyDomElementRisk({ tag: "button" })).toBe("high");
    expect(classifyDomElementRisk({ tag: "div", role: "button" })).toBe("high");
  });
});

describe("jellyDomGuard · 可配置能力矩阵、只读指引与快照硬上限", () => {
  it("严格区分绝对红线、/studio/settings 只读指引与 6 项可配置能力", () => {
    const readBtn = { tag: "button", text: "按最新排序" };
    const likeBtn = { tag: "button", text: "3", aria_label: "点赞，当前 3 次点赞" };
    const folderBtn = { tag: "button", text: "新建收藏夹" };
    const relationBtn = { tag: "button", text: "取消关注" };
    const commentBtn = { tag: "button", text: "提交评论" };
    const commentInput = { tag: "textarea", placeholder: "写下你的评论..." };
    const dmBtn = { tag: "button", text: "发送私信" };
    const publishBtn = { tag: "button", text: "发布文章" };
    const searchInput = { tag: "input", type: "search", placeholder: "搜索文章" };

    // 能力归类准确性（文件夹管理优先于点赞/收藏，避免「删除收藏夹」误归类为收藏）
    expect(classifyDomActionCategory({ tag: "button", text: "删除收藏夹" }, "/studio/favorites")).toBe("folder_manage");
    expect(classifyDomActionCategory(likeBtn, "/article/1")).toBe("like_favorite");
    expect(classifyDomActionCategory(relationBtn, "/users/2")).toBe("relation_single");
    expect(classifyDomActionCategory(commentBtn, "/article/1")).toBe("comment_post");
    expect(classifyDomActionCategory(dmBtn, "/users/2")).toBe("direct_message");
    expect(classifyDomActionCategory(publishBtn, "/studio/write")).toBe("article_write");
    expect(classifyDomActionCategory({ tag: "a", text: "Vue3 分类", href: "/users/1?category=vue3" }, "/users/1")).toBe("");

    // mode = none / ignore / deny / 禁区路由 / 外链恒拒绝
    expect(isDeniedElementForMode(readBtn, "none", "/articles")).toBe(true);
    expect(isDeniedElementForMode({ ...readBtn, agentIgnore: true }, "full", "/articles")).toBe(true);
    expect(isDeniedElementForMode({ ...readBtn, agentDeny: true }, "full", "/articles")).toBe(true);
    expect(isDeniedElementForMode(readBtn, "full", "/admin/settings/ai")).toBe(true);
    expect(isDeniedElementForMode({ tag: "a", text: "外链", href: "https://evil.com" }, "full", "/articles")).toBe(true);
    expect(isDeniedElementForMode({ tag: "a", text: "进后台", href: "/admin/settings/ai" }, "full", "/articles")).toBe(true);
    expect(isDeniedElementForMode({ tag: "a", text: "看文章", href: "/article/1" }, "readonly", "/articles")).toBe(false);
    expect(isDeniedElementForMode({ tag: "a", text: "账号设置", href: "/studio/settings" }, "readonly", "/studio/profile")).toBe(false);

    // 绝对红线：无论站长还是普通用户、无论后台如何勾选都恒定拒绝
    const allEnabled = ["like_favorite", "folder_manage", "relation_single", "article_write", "comment_post", "direct_message"];
    expect(isDeniedElementForMode({ tag: "button", text: "退出登录" }, "full", "/articles", allEnabled)).toBe(true);
    expect(isDeniedElementForMode({ tag: "button", text: "批量取关粉丝" }, "full", "/studio/profile", allEnabled)).toBe(true);
    expect(isDeniedElementForMode({ tag: "button", text: "保存资料" }, "full", "/studio/profile", allEnabled)).toBe(true);
    expect(isDeniedElementForMode({ tag: "button", text: "强制下线" }, "full", "/studio/recent-logins", allEnabled)).toBe(true);
    expect(isDeniedElementForMode({ tag: "input", type: "password" }, "full", "/articles", allEnabled)).toBe(true);

    // /studio/settings 只读指引区：仅允许安全站内分栏/导航链接，禁止页内输入/开关/保存按钮
    expect(
      isDeniedElementForMode(
        { tag: "a", text: "账号安全", href: "/studio/settings?section=security" },
        "readonly",
        "/studio/settings",
        allEnabled,
      ),
    ).toBe(false);
    expect(isDeniedElementForMode({ tag: "input", type: "text", placeholder: "输入昵称" }, "full", "/studio/settings", allEnabled)).toBe(true);
    expect(isDeniedElementForMode({ tag: "button", text: "保存" }, "full", "/studio/settings", allEnabled)).toBe(true);
    expect(isDeniedElementForMode({ tag: "div", role: "switch", text: "开启通知" }, "full", "/studio/settings", allEnabled)).toBe(true);

    // 默认能力（4/6 开，comment_post / direct_message 关）：已登录普通用户与站长同口径
    for (const mode of ["readonly", "full"] as const) {
      expect(isDeniedElementForMode(readBtn, mode, "/articles", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(false);
      expect(isDeniedElementForMode(searchInput, mode, "/articles", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(false);
      expect(isDeniedElementForMode(likeBtn, mode, "/article/1", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(false);
      expect(isDeniedElementForMode(folderBtn, mode, "/studio/favorites", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(false);
      expect(isDeniedElementForMode(relationBtn, mode, "/users/2", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(false);
      expect(isDeniedElementForMode(publishBtn, mode, "/studio/write", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(false);
      expect(isDeniedElementForMode(commentBtn, mode, "/article/1", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(true);
      expect(isDeniedElementForMode(commentInput, mode, "/article/1", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(true);
      expect(isDeniedElementForMode(dmBtn, mode, "/users/2", DEFAULT_DOM_ALLOWED_ACTIONS)).toBe(true);
    }

    // 显式开启 comment_post / direct_message 后放行；显式清空 allowedActions 则全部写能力物理隐身
    expect(isDeniedElementForMode(commentBtn, "readonly", "/article/1", ["comment_post"])).toBe(false);
    expect(isDeniedElementForMode(commentInput, "readonly", "/article/1", ["comment_post"])).toBe(false);
    expect(isDeniedElementForMode(dmBtn, "readonly", "/users/2", ["direct_message"])).toBe(false);
    expect(isDeniedElementForMode(likeBtn, "full", "/article/1", [])).toBe(true);
    expect(isDeniedElementForMode(publishBtn, "full", "/studio/write", [])).toBe(true);
    expect(isDeniedElementForMode({ tag: "textarea", placeholder: "写作" }, "full", "/studio/write", [])).toBe(true);
    expect(isDeniedElementForMode({ tag: "textarea", placeholder: "写作" }, "full", "/studio/write", ["article_write"])).toBe(false);
  });

  it("对快照做能力过滤、禁区清空、120 元素与 8000 字符硬裁剪", () => {
    // 禁区路由（/admin）返回空快照
    const forbiddenSnap = sanitizeDomSnapshot(
      {
        snapshot_id: "s-forbid",
        url: "/admin/settings/ai",
        title: "管理后台",
        summary: "[0]<button>保存设置",
        elements: [{ index: 0, tag: "button", text: "保存设置" }],
      },
      "full",
    );
    expect(forbiddenSnap.elements).toEqual([]);
    expect(forbiddenSnap.summary).toBe("");

    // /studio/settings 只读指引区仅保留分栏导航链接，过滤资料输入框与保存按钮
    const guideSnap = sanitizeDomSnapshot(
      {
        snapshot_id: "s-guide",
        url: "/studio/settings?section=profile",
        title: "账号设置",
        elements: [
          { index: 0, tag: "a", text: "账号安全", href: "/studio/settings?section=security" },
          { index: 1, tag: "input", type: "text", placeholder: "昵称" },
          { index: 2, tag: "button", text: "保存资料" },
        ],
      },
      "readonly",
    );
    expect(guideSnap.elements.map((e) => e.index)).toEqual([0]);

    // 后台清空全部写能力时，快照只保留只读按钮、搜索框与安全站内链接
    const readonlyOnlySnap = sanitizeDomSnapshot(
      {
        snapshot_id: "s-ro",
        url: "/articles",
        title: "文章列表",
        elements: [
          { index: -1, tag: "button", text: "非法负索引" },
          { index: 0, tag: "button", text: "按最新排序", role: "tab" },
          { index: 1, tag: "button", text: "发布文章" },
          { index: 2, tag: "input", type: "search", placeholder: "搜索" },
          { index: 3, tag: "a", text: "下一篇", href: "/article/2" },
        ],
      },
      "readonly",
      [],
    );
    expect(readonlyOnlySnap.elements.map((e) => e.index)).toEqual([0, 2, 3]);
    expect(readonlyOnlySnap.summary).toContain("[0]<button role=tab risk=read>按最新排序");
    expect(readonlyOnlySnap.summary).not.toContain("发布文章");

    // 硬上限：>120 元素裁剪为 120，>8000 字符摘要压缩并严格不超过 8000
    const manyElements = Array.from({ length: 150 }, (_, idx) => ({
      index: idx,
      tag: "button",
      text: `筛选标签 ${idx}`,
    }));
    const capped = sanitizeDomSnapshot(
      {
        snapshot_id: "",
        url: "",
        summary: "x".repeat(DOM_SNAPSHOT_MAX_CHARS + 500),
        elements: manyElements,
      },
      "full",
    );
    expect(capped.elements).toHaveLength(DOM_SNAPSHOT_MAX_ELEMENTS);
    expect(Array.from(capped.summary).length).toBeLessThanOrEqual(DOM_SNAPSHOT_MAX_CHARS);
    expect(capped.summary).toContain("[0]<button risk=read>筛选标签 0");
    expect(capped.summary).toContain("[119]<button risk=read>筛选标签 119");
    expect(capped.url).toBe("/");

    // 无交互元素时仍严格按 8000 字符硬截断
    const pureTextCapped = sanitizeDomSnapshot(
      {
        snapshot_id: "s-pure-text",
        url: "/article/1",
        summary: "文".repeat(DOM_SNAPSHOT_MAX_CHARS + 500),
        elements: [],
      },
      "full",
    );
    expect(Array.from(pureTextCapped.summary)).toHaveLength(DOM_SNAPSHOT_MAX_CHARS);
  });

  it("长文章超过 8000 字符时折叠非交互正文，完整保留后半段点赞/收藏按钮并按配置隐藏未开启的评论控件", () => {
    const proseParagraphs = Array.from(
      { length: 240 },
      (_, i) => `第 ${i + 1} 段技术正文：这是一段非常长的非交互式代码块与原理说明，用于模拟两万字深度文章正文。`,
    ).join("\n");
    const rawSummary = [
      "[0]<a href=/>首页 />",
      "[1]<button aria-label=切换到浅色主题 />",
      proseParagraphs,
      "[52]<button aria-label=点赞，当前 3 次点赞>3 />",
      "[53]<button aria-label=收藏，当前 0 次收藏>0 />",
      "[54]<button aria-label=打开文章栏>文章栏 />",
      "[55]<textarea placeholder=写下你的评论...> />",
      "[56]<button>发布评论 />",
    ].join("\n");

    expect(Array.from(rawSummary).length).toBeGreaterThan(DOM_SNAPSHOT_MAX_CHARS);

    const compacted = sanitizeDomSnapshot(
      {
        snapshot_id: "s-long-article",
        url: "/article/378605791193600000",
        title: "超长技术文章",
        summary: rawSummary,
        elements: [
          { index: 0, tag: "a", text: "首页", href: "/" },
          { index: 1, tag: "button", aria_label: "切换到浅色主题" },
          { index: 52, tag: "button", text: "3", aria_label: "点赞，当前 3 次点赞" },
          { index: 53, tag: "button", text: "0", aria_label: "收藏，当前 0 次收藏" },
          { index: 54, tag: "button", text: "文章栏", aria_label: "打开文章栏" },
          { index: 55, tag: "textarea", placeholder: "写下你的评论..." },
          { index: 56, tag: "button", text: "发布评论" },
          { index: 57, tag: "button", text: "0", aria_label: "关注作者" },
        ],
      },
      "full",
    );

    expect(Array.from(compacted.summary).length).toBeLessThanOrEqual(DOM_SNAPSHOT_MAX_CHARS);
    expect(compacted.summary).toContain("非交互正文已省略");
    expect(compacted.summary).toContain("[0]<a href=/>首页");
    expect(compacted.summary).toContain("[52]<button aria-label=点赞，当前 3 次点赞>3");
    expect(compacted.summary).toContain("[53]<button aria-label=收藏，当前 0 次收藏>0");
    expect(compacted.summary).toContain("[54]<button aria-label=打开文章栏>文章栏");
    // comment_post 默认关闭，评论输入框与发布评论按钮不进入默认快照
    expect(compacted.summary).not.toContain("[55]<textarea");
    expect(compacted.summary).not.toContain("[56]<button>发布评论");
    // rawSummary 里未出现的 elements[57] 也应自动补齐，且纯数字按钮优先展示 aria_label
    expect(compacted.summary).toContain("[57]<button risk=write>关注作者");
  });
});
