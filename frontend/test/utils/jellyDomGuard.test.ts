import { describe, expect, it } from "vitest";

import {
  DOM_SNAPSHOT_MAX_CHARS,
  DOM_SNAPSHOT_MAX_ELEMENTS,
  classifyDomElementRisk,
  isDeniedElementForMode,
  isForbiddenDomRoute,
  isSensitiveInputMeta,
  isStudioWriteRoute,
  normalizeDomPathname,
  sanitizeDomSnapshot,
  sanitizeDomText,
} from "~/utils/jellyDomGuard";

describe("jellyDomGuard · 路径禁区与归一化", () => {
  it("准确拦截绝对禁区路由、路径穿越与危险协议，放行公开阅读页", () => {
    const forbidden = [
      "/studio/settings",
      "/studio/settings/security?tab=password",
      "/studio/settings?section=profile",
      "/admin",
      "/admin/settings/ai",
      "/api/ai/agent/runs",
      "/articles/../admin",
      "/articles/%2e%2e/studio/settings",
      "/articles//admin",
      "\\studio\\settings",
      "javascript:alert(1)",
      "data:text/html,hi",
      "vbscript:msgbox(1)",
      "file:///etc/passwd",
      "//evil.example.com/phish",
      "relative/path",
      "https://blog.example.com/studio/settings",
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
      "https://blog.example.com/articles?sort=hot",
    ];
    for (const url of allowed) {
      expect(isForbiddenDomRoute(url), `应放行 ${url}`).toBe(false);
    }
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

describe("jellyDomGuard · 角色差异化物理隐身与快照硬上限", () => {
  it("严格区分 none / readonly / full 与创作页边界", () => {
    const readBtn = { tag: "button", text: "按最新排序" };
    const writeBtn = { tag: "button", text: "提交评论" };
    const dangerBtn = { tag: "button", text: "删除文章" };
    const searchInput = { tag: "input", type: "search", placeholder: "搜索文章" };

    // mode = none 全部拒绝
    expect(isDeniedElementForMode(readBtn, "none", "/articles")).toBe(true);
    // ignore / deny 标记恒拒绝
    expect(isDeniedElementForMode({ ...readBtn, agentIgnore: true }, "full", "/articles")).toBe(true);
    expect(isDeniedElementForMode({ ...readBtn, agentDeny: true }, "full", "/articles")).toBe(true);
    // 禁区路由恒拒绝
    expect(isDeniedElementForMode(readBtn, "full", "/studio/settings")).toBe(true);
    // 站外或禁区链接恒拒绝
    expect(isDeniedElementForMode({ tag: "a", text: "外链", href: "https://evil.com" }, "full", "/articles")).toBe(true);
    expect(isDeniedElementForMode({ tag: "a", text: "去设置", href: "/studio/settings" }, "full", "/articles")).toBe(true);
    expect(isDeniedElementForMode({ tag: "a", text: "看文章", href: "/article/1" }, "readonly", "/articles")).toBe(false);

    // readonly（普通登录用户）：只读导览与安全搜索预填放行，所有写/高危按钮物理隐身
    expect(isDeniedElementForMode(readBtn, "readonly", "/articles")).toBe(false);
    expect(isDeniedElementForMode(searchInput, "readonly", "/articles")).toBe(false);
    expect(isDeniedElementForMode(writeBtn, "readonly", "/articles")).toBe(true);
    expect(isDeniedElementForMode(dangerBtn, "readonly", "/articles")).toBe(true);

    // full（站长）：普通页面的读/写按钮允许编号（写操作由后端二次拦截弹确认卡），敏感输入框仍拒绝
    expect(isDeniedElementForMode(readBtn, "full", "/articles")).toBe(false);
    expect(isDeniedElementForMode(writeBtn, "full", "/articles")).toBe(false);
    expect(isDeniedElementForMode({ tag: "input", type: "password" }, "full", "/articles")).toBe(true);

    // /studio/write：已放开站长编辑与发布（发布/保存由后端确认槽把关），普通用户仍拒绝发布按钮
    expect(isDeniedElementForMode({ tag: "textarea", placeholder: "写作" }, "full", "/studio/write")).toBe(false);
    expect(isDeniedElementForMode({ tag: "div", role: "textbox" }, "full", "/studio/write")).toBe(false);
    expect(isDeniedElementForMode({ tag: "div", inEditor: true }, "full", "/studio/write")).toBe(false);
    expect(isDeniedElementForMode({ tag: "button", text: "发布" }, "full", "/studio/write")).toBe(false);
    expect(isDeniedElementForMode({ tag: "button", text: "发布" }, "readonly", "/studio/write")).toBe(true);
    expect(isDeniedElementForMode({ tag: "button", text: "目录" }, "full", "/studio/write")).toBe(false);
  });

  it("对快照做角色过滤、禁区清空、120 元素与 8000 字符硬裁剪", () => {
    // 禁区路由返回空快照
    const forbiddenSnap = sanitizeDomSnapshot(
      {
        snapshot_id: "s-forbid",
        url: "/studio/settings",
        title: "账号设置",
        summary: "[0]<button>修改密码",
        elements: [{ index: 0, tag: "button", text: "修改密码" }],
      },
      "full",
    );
    expect(forbiddenSnap.elements).toEqual([]);
    expect(forbiddenSnap.summary).toBe("");

    // 普通用户自动滤除写按钮并保留读按钮，且生成可读摘要
    const readonlySnap = sanitizeDomSnapshot(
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
    );
    expect(readonlySnap.elements.map((e) => e.index)).toEqual([0, 2, 3]);
    expect(readonlySnap.summary).toContain("[0]<button role=tab risk=read>按最新排序");
    expect(readonlySnap.summary).not.toContain("发布文章");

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

  it("长文章超过 8000 字符时折叠非交互正文，完整保留后半段点赞/收藏/评论按钮", () => {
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
    expect(compacted.summary).toContain("[56]<button>发布评论");
    // rawSummary 里未出现的 elements[57] 也应自动补齐，且纯数字按钮优先展示 aria_label
    expect(compacted.summary).toContain("[57]<button risk=write>关注作者");
  });
});
