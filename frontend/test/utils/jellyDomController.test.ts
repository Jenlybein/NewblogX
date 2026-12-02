import { afterEach, describe, expect, it, vi } from "vitest";

import { loadPageAgentDomController, syncDomGuardAttributes } from "~/utils/jellyDomController";

const mockControllerFns = vi.hoisted(() => ({
  constructorArgs: [] as unknown[],
  getBrowserState: vi.fn(),
  clickElement: vi.fn(),
  inputText: vi.fn(),
  scroll: vi.fn(),
  cleanUpHighlights: vi.fn(),
  showMask: vi.fn(),
  hideMask: vi.fn(),
  dispose: vi.fn(),
  selectorMap: new Map<number, { ref?: HTMLElement; tagName?: string; attributes?: Record<string, string> }>(),
}));

vi.mock("@page-agent/page-controller", () => {
  return {
    PageController: class MockPageController {
      selectorMap = mockControllerFns.selectorMap;
      getBrowserState = mockControllerFns.getBrowserState;
      clickElement = mockControllerFns.clickElement;
      inputText = mockControllerFns.inputText;
      scroll = mockControllerFns.scroll;
      cleanUpHighlights = mockControllerFns.cleanUpHighlights;
      showMask = mockControllerFns.showMask;
      hideMask = mockControllerFns.hideMask;
      dispose = mockControllerFns.dispose;

      constructor(config?: unknown) {
        mockControllerFns.constructorArgs.push(config);
      }
    },
  };
});

afterEach(() => {
  document.body.innerHTML = "";
  window.history.replaceState({}, "", "/");
  mockControllerFns.selectorMap.clear();
  mockControllerFns.constructorArgs.length = 0;
  vi.clearAllMocks();
});

describe("jellyDomController · 物理隔离属性同步", () => {
  it("将捏捏面板、登录弹窗、密码/验证码框标为 data-page-agent-ignore，并按角色屏蔽写按钮与创作页", () => {
    document.body.innerHTML = `
      <div class="jelly-panel"><button id="panel-btn">发送</button></div>
      <div data-auth-modal="true"><input id="pwd" type="password" /><input id="otp" placeholder="请输入验证码" /></div>
      <main>
        <button id="sort-btn">按最新排序</button>
        <button id="submit-btn">发布文章</button>
        <button id="deny-btn" data-agent-deny="true">危险按钮</button>
        <textarea id="editor-ta" class="write-page__textarea"></textarea>
      </main>
    `;

    // 普通用户只读模式：发布按钮、data-agent-deny 按钮全部物理隐身；排序按钮保留
    // 捏捏面板、登录弹窗与全部后代元素同时打上 data-page-agent-not-interactive="true" + data-jelly-guard-deny="true"
    const readonlyBlacklist = syncDomGuardAttributes(document, "readonly", "/articles");
    expect(document.querySelector(".jelly-panel")?.getAttribute("data-page-agent-ignore")).toBe("true");
    expect(document.querySelector(".jelly-panel")?.getAttribute("data-page-agent-not-interactive")).toBe("true");
    expect(document.querySelector(".jelly-panel")?.getAttribute("data-jelly-guard-deny")).toBe("true");
    expect(document.getElementById("panel-btn")?.getAttribute("data-page-agent-not-interactive")).toBe("true");
    expect(document.getElementById("panel-btn")?.getAttribute("data-jelly-guard-deny")).toBe("true");
    expect(document.querySelector("[data-auth-modal]")?.getAttribute("data-page-agent-ignore")).toBe("true");
    expect(document.querySelector("[data-auth-modal]")?.getAttribute("data-page-agent-not-interactive")).toBe("true");
    expect(document.getElementById("pwd")?.getAttribute("data-page-agent-ignore")).toBe("true");
    expect(document.getElementById("pwd")?.getAttribute("data-page-agent-not-interactive")).toBe("true");
    expect(document.getElementById("otp")?.getAttribute("data-page-agent-ignore")).toBe("true");
    expect(document.getElementById("otp")?.getAttribute("data-page-agent-not-interactive")).toBe("true");
    expect(document.getElementById("sort-btn")?.getAttribute("data-page-agent-not-interactive")).toBeNull();
    expect(document.getElementById("submit-btn")?.getAttribute("data-page-agent-not-interactive")).toBe("true");
    expect(document.getElementById("deny-btn")?.getAttribute("data-page-agent-not-interactive")).toBe("true");
    expect(readonlyBlacklist.length).toBeGreaterThanOrEqual(2);

    // 切换为站长模式（/articles）：发布按钮恢复可编号（由后端反查弹确认卡），data-agent-deny 仍隐身
    syncDomGuardAttributes(document, "full", "/articles");
    expect(document.getElementById("submit-btn")?.getAttribute("data-page-agent-not-interactive")).toBeNull();
    expect(document.getElementById("deny-btn")?.getAttribute("data-page-agent-not-interactive")).toBe("true");

    // 站长进入 /studio/write：正文编辑器与发布按钮已放开（发布由后端确认槽二次把关），data-agent-deny 仍隐身
    syncDomGuardAttributes(document, "full", "/studio/write");
    expect(document.getElementById("editor-ta")?.getAttribute("data-page-agent-not-interactive")).toBeNull();
    expect(document.getElementById("submit-btn")?.getAttribute("data-page-agent-not-interactive")).toBeNull();
    expect(document.getElementById("deny-btn")?.getAttribute("data-page-agent-not-interactive")).toBe("true");
  });
});

describe("jellyDomController · 懒加载 PageController 窄适配器", () => {
  it("支持 observe / click / input / scroll，并在禁区路由或非法索引下安全拒绝", async () => {
    window.history.replaceState({}, "", "/articles?page=1");
    document.body.innerHTML = `
      <button id="latest">按最新排序</button>
      <input id="search" type="search" placeholder="搜索站内文章" />
      <button id="delete">删除</button>
    `;

    const latestBtn = document.getElementById("latest")!;
    const searchInput = document.getElementById("search")!;
    const deleteBtn = document.getElementById("delete")!;

    mockControllerFns.selectorMap.set(0, { ref: latestBtn });
    mockControllerFns.selectorMap.set(1, { ref: searchInput });
    mockControllerFns.selectorMap.set(2, { ref: deleteBtn });
    mockControllerFns.getBrowserState.mockResolvedValue({
      url: "https://blog.local/articles?page=1",
      title: "文章列表",
      header: "",
      content: "[0]<button>按最新排序 />\n[1]<input type=search placeholder=搜索站内文章 />",
      footer: "",
    });
    mockControllerFns.clickElement.mockResolvedValue({ success: true, message: "clicked 0" });
    mockControllerFns.inputText.mockResolvedValue({ success: true, message: "typed" });
    mockControllerFns.scroll.mockResolvedValue({ success: true, message: "scrolled" });
    mockControllerFns.cleanUpHighlights.mockResolvedValue(undefined);
    mockControllerFns.showMask.mockResolvedValue(undefined);
    mockControllerFns.hideMask.mockResolvedValue(undefined);

    const ctrl = await loadPageAgentDomController();

    // 初始化启用 SimulatorMask 虚拟光标且关闭彩色调试高亮透明度
    expect(mockControllerFns.constructorArgs[0]).toEqual({
      enableMask: true,
      highlightOpacity: 0,
      highlightLabelOpacity: 0,
      includeAttributes: ["role", "type", "aria-label", "placeholder", "href", "name"],
    });

    // readonly 模式观察：高危删除按钮 [2] 被过滤，仅保留 [0] 与 [1]；且立即清理编号高亮角标
    const snap = await ctrl.observe("readonly");
    expect(snap.url).toBe("/articles?page=1");
    expect(snap.elements.map((e) => e.index)).toEqual([0, 1]);
    expect(mockControllerFns.cleanUpHighlights).toHaveBeenCalledTimes(1);

    // 虚拟光标遮罩 showMask / hideMask 透传
    await ctrl.showMask();
    expect(mockControllerFns.showMask).toHaveBeenCalledTimes(1);
    await ctrl.hideMask();
    expect(mockControllerFns.hideMask).toHaveBeenCalledTimes(1);

    // 点击被过滤的删除按钮 [2] 被拒绝，绝不透传给 PageController
    const blockedClick = await ctrl.click(2, "readonly");
    expect(blockedClick.ok).toBe(false);
    expect(mockControllerFns.clickElement).not.toHaveBeenCalled();

    // 点击合法的排序按钮 [0] 执行成功并回传新快照
    const okClick = await ctrl.click(0, "readonly");
    expect(okClick.ok).toBe(true);
    expect(okClick.snapshot?.url).toBe("/articles?page=1");
    expect(mockControllerFns.clickElement).toHaveBeenCalledWith(0);

    // 搜索框输入与滚动均正常透传并返回刷新快照
    const okInput = await ctrl.input(1, "Go 并发", "readonly");
    expect(okInput.ok).toBe(true);
    expect(mockControllerFns.inputText).toHaveBeenCalledWith(1, "Go 并发");

    const okScroll = await ctrl.scroll({ direction: "down", pages: 2 }, "readonly");
    expect(okScroll.ok).toBe(true);
    expect(mockControllerFns.scroll).toHaveBeenCalledWith({ down: true, numPages: 2 });

    // 进入禁区路由后所有观察与操作全部拒绝
    window.history.replaceState({}, "", "/studio/settings");
    await expect(ctrl.observe("full")).rejects.toThrow("安全隔离禁区");
    expect((await ctrl.click(0, "full")).ok).toBe(false);
    expect((await ctrl.input(1, "abc", "full")).ok).toBe(false);
    expect((await ctrl.scroll({ direction: "down" }, "full")).ok).toBe(false);

    // cleanup & dispose 透传
    mockControllerFns.cleanUpHighlights.mockClear();
    await ctrl.cleanup();
    expect(mockControllerFns.cleanUpHighlights).toHaveBeenCalledTimes(1);
    ctrl.dispose();
    expect(mockControllerFns.dispose).toHaveBeenCalledTimes(1);
  });

  it("在无 selectorMap 时回退解析 simplifiedHTML，且点击跳入禁区路由时自动清理高亮停止观察", async () => {
    window.history.replaceState({}, "", "/articles");
    mockControllerFns.selectorMap.clear();
    mockControllerFns.getBrowserState.mockResolvedValue({
      url: "https://blog.local/articles",
      title: "文章列表",
      header: "",
      content: "[0]<button role=tab>热门文章 />\n[1]<a href=/article/1>查看详情 />",
      footer: "",
    });
    mockControllerFns.clickElement.mockImplementation(async () => {
      window.history.replaceState({}, "", "/studio/settings");
      return { success: true, message: "navigated" };
    });
    mockControllerFns.cleanUpHighlights.mockResolvedValue(undefined);

    const ctrl = await loadPageAgentDomController();
    const snap = await ctrl.observe("full");
    expect(snap.elements.map((e) => e.index)).toEqual([0, 1]);

    const res = await ctrl.click(0, "full");
    expect(res.ok).toBe(true);
    expect(res.snapshot).toBeUndefined();
    expect(mockControllerFns.cleanUpHighlights).toHaveBeenCalled();
  });

  it("在 snapshot_id 过期时拒绝点击与输入真实 DOM，并返回刷新后的最新快照", async () => {
    window.history.replaceState({}, "", "/articles");
    document.body.innerHTML = `
      <button id="latest">按最新排序</button>
      <input id="search" type="search" placeholder="搜索文章" />
    `;
    mockControllerFns.selectorMap.set(0, { ref: document.getElementById("latest")! });
    mockControllerFns.selectorMap.set(1, { ref: document.getElementById("search")! });
    mockControllerFns.getBrowserState.mockResolvedValue({
      url: "https://blog.local/articles",
      title: "文章列表",
      header: "",
      content: "[0]<button>按最新排序 />\n[1]<input type=search placeholder=搜索文章 />",
      footer: "",
    });
    mockControllerFns.clickElement.mockResolvedValue({ success: true, message: "clicked" });
    mockControllerFns.inputText.mockResolvedValue({ success: true, message: "typed" });

    const ctrl = await loadPageAgentDomController();
    const snap1 = await ctrl.observe("full");
    expect(ctrl.getLatestSnapshotId?.()).toBe(snap1.snapshot_id);

    // 传入陈旧 snapshot_id：绝不能点击真实 DOM，必须返回过期提示与刷新后的新快照
    const staleClick = await ctrl.click(0, "full", "snap_very_old");
    expect(staleClick.ok).toBe(false);
    expect(staleClick.message).toBe("页面快照已过期，请重新观察页面");
    expect(staleClick.snapshot?.snapshot_id).toBeTruthy();
    expect(staleClick.snapshot?.snapshot_id).not.toBe(snap1.snapshot_id);
    expect(mockControllerFns.clickElement).not.toHaveBeenCalled();

    // 同样校验 dom_input 使用旧 snapshot_id（此时最新已是 staleClick.snapshot）
    const staleInput = await ctrl.input(1, "Go", "full", snap1.snapshot_id);
    expect(staleInput.ok).toBe(false);
    expect(staleInput.message).toBe("页面快照已过期，请重新观察页面");
    expect(staleInput.snapshot?.snapshot_id).toBeTruthy();
    expect(mockControllerFns.inputText).not.toHaveBeenCalled();

    // 使用最新 snapshot_id 才允许真正执行
    const okClick = await ctrl.click(0, "full", staleInput.snapshot!.snapshot_id);
    expect(okClick.ok).toBe(true);
    expect(mockControllerFns.clickElement).toHaveBeenCalledTimes(1);
  });
});
