import {
  DEFAULT_DOM_ALLOWED_ACTIONS,
  DOM_SNAPSHOT_MAX_ELEMENTS,
  classifyDomElementRisk,
  isDeniedElementForMode,
  isForbiddenDomRoute,
  isReadOnlyGuideDomRoute,
  isSensitiveInputMeta,
  sanitizeDomSnapshot,
  sanitizeDomText,
  type DomAgentMode,
  type DomElementCandidate,
  type DomElementMeta,
  type DomSnapshotPayload,
} from "~/utils/jellyDomGuard";

// 读者站 DOM 页面操控窄适配端口（票 #550）。
//
// 设计原则：
//   - 仅动态懒加载 `@page-agent/page-controller`（绝不引入 `@page-agent/core` 或前端自治循环）；
//   - 用户未打开「页面操作」开关时零代码加载、零 DOM 监听与零快照开销；
//   - 每次 observe / click / input 前均执行 `syncDomGuardAttributes` 物理隔离禁区子树与拒绝按钮；
//   - 对外暴露极窄的 `JellyDomController` 接口，单测可 100% 注入替身。

export const STALE_DOM_SNAPSHOT_MESSAGE = "页面快照已过期，请重新观察页面";

export interface JellyDomActionResult {
  ok: boolean;
  message: string;
  snapshot?: DomSnapshotPayload;
}

export interface JellyDomController {
  observe: (mode: DomAgentMode, allowedActions?: readonly string[]) => Promise<DomSnapshotPayload>;
  getLatestSnapshotId?: () => string;
  click: (
    index: number,
    mode: DomAgentMode,
    expectedSnapshotId?: string,
    allowedActions?: readonly string[],
  ) => Promise<JellyDomActionResult>;
  input: (
    index: number,
    text: string,
    mode: DomAgentMode,
    expectedSnapshotId?: string,
    allowedActions?: readonly string[],
  ) => Promise<JellyDomActionResult>;
  scroll: (
    options: { direction: "up" | "down"; pages?: number; index?: number },
    mode: DomAgentMode,
    allowedActions?: readonly string[],
  ) => Promise<JellyDomActionResult>;
  showMask: () => Promise<void>;
  hideMask: () => Promise<void>;
  cleanup: () => Promise<void>;
  dispose: () => void;
}

interface SelectorMapEntry {
  ref?: HTMLElement;
  tagName?: string;
  attributes?: Record<string, string>;
  highlightIndex?: number;
}

const TRANSIENT_DENY_ATTR = "data-jelly-guard-deny";
const TRANSIENT_IGNORE_ATTR = "data-jelly-guard-ignore";
const DOM_SETTLE_WAIT_MS = 160;

let snapshotCounter = 0;
function nextSnapshotId(): string {
  snapshotCounter += 1;
  return `snap_${Date.now()}_${snapshotCounter}`;
}

function readElementCandidate(el: Element): DomElementCandidate {
  const htmlEl = el as HTMLElement;
  const inputEl = el as HTMLInputElement;
  const anchorEl = el as HTMLAnchorElement;
  const tag = el.tagName.toLowerCase();
  const role = el.getAttribute("role") || undefined;
  const type = typeof inputEl.type === "string" && tag === "input" ? inputEl.type : el.getAttribute("type") || undefined;
  const text = sanitizeDomText(htmlEl.innerText || el.textContent || "");
  const ariaLabel = sanitizeDomText(el.getAttribute("aria-label") || "");
  const placeholder = sanitizeDomText(el.getAttribute("placeholder") || "");
  const name = el.getAttribute("name") || undefined;
  const autocomplete = el.getAttribute("autocomplete") || undefined;
  const href = tag === "a" ? el.getAttribute("href") || anchorEl.getAttribute("href") || undefined : undefined;
  const agentIgnore = Boolean(el.closest("[data-agent-ignore], .jelly-panel, .jelly-launcher"));
  const agentDeny = Boolean(el.closest("[data-agent-deny]"));
  const inEditor = Boolean(
    el.closest(".write-page__pane--editor, .write-page__textarea, [contenteditable='true']"),
  );

  return {
    tag,
    role,
    type,
    text,
    aria_label: ariaLabel || undefined,
    placeholder: placeholder || undefined,
    name,
    autocomplete,
    href,
    agentIgnore,
    agentDeny,
    inEditor,
  };
}

/**
 * 在调用 `@page-agent/page-controller` 脱水前，向 DOM 写入物理隔离属性：
 *   - 绝对禁区（捏捏面板、登录弹窗、密码/验证码框、`[data-agent-ignore]`）标 `data-page-agent-ignore="true"`（整棵子树零采集）；
 *   - 当前权限与站点 `dom_allowed_actions` 禁止交互的元素标 `data-page-agent-not-interactive="true"`（不分配编号）。
 */
export function syncDomGuardAttributes(
  doc: Document,
  mode: DomAgentMode,
  pathname: string,
  allowedActions: readonly string[] = DEFAULT_DOM_ALLOWED_ACTIONS,
): HTMLElement[] {
  // 先清理上一轮动态打上的瞬态拒绝标，允许角色或配置切换后正确刷新。
  for (const prev of doc.querySelectorAll(`[${TRANSIENT_DENY_ATTR}="true"]`)) {
    prev.removeAttribute("data-page-agent-not-interactive");
    prev.removeAttribute(TRANSIENT_DENY_ATTR);
  }
  for (const prev of doc.querySelectorAll(`[${TRANSIENT_IGNORE_ATTR}="true"]`)) {
    prev.removeAttribute("data-page-agent-ignore");
    prev.removeAttribute(TRANSIENT_IGNORE_ATTR);
  }

  // 1. 绝对禁区子树：@page-agent/page-controller 仅按元素精确匹配 `[data-page-agent-not-interactive]`
  //    （不沿子树继承，也不识别 `data-page-agent-ignore`），因此必须对每个禁区根元素及全部后代
  //    同时写入 `data-page-agent-not-interactive="true"` 与瞬态清理标记，彻底杜绝面板/浮球/登录弹窗被索引或高亮。
  const markNotInteractive = (el: Element) => {
    if (!el.hasAttribute("data-page-agent-not-interactive")) {
      el.setAttribute("data-page-agent-not-interactive", "true");
      el.setAttribute(TRANSIENT_DENY_ATTR, "true");
    }
  };
  const ignoreNodes = doc.querySelectorAll(
    "[data-agent-ignore], .jelly-panel, .jelly-launcher, [data-auth-modal], input[type='password'], input[type='hidden'], input[type='file']",
  );
  for (const node of ignoreNodes) {
    if (!node.hasAttribute("data-page-agent-ignore")) {
      node.setAttribute("data-page-agent-ignore", "true");
      node.setAttribute(TRANSIENT_IGNORE_ATTR, "true");
    }
    markNotInteractive(node);
    for (const descendant of node.querySelectorAll("*")) {
      markNotInteractive(descendant);
    }
  }

  // 2. 红线规则、只读指引区与站点能力白名单物理隐身（不分配交互编号）。
  const blacklist: HTMLElement[] = [];
  const candidates = doc.querySelectorAll(
    "button, a, input, textarea, select, [role='button'], [role='link'], [role='tab'], [role='textbox'], [role='switch'], [role='checkbox'], [role='radio'], [contenteditable], [data-agent-deny]",
  );
  for (const el of candidates) {
    const candidate = readElementCandidate(el);
    if (isSensitiveInputMeta(candidate)) {
      if (!el.hasAttribute("data-page-agent-ignore")) {
        el.setAttribute("data-page-agent-ignore", "true");
        el.setAttribute(TRANSIENT_IGNORE_ATTR, "true");
      }
      markNotInteractive(el);
      continue;
    }
    if (isDeniedElementForMode(candidate, mode, pathname, allowedActions)) {
      el.setAttribute("data-page-agent-not-interactive", "true");
      el.setAttribute(TRANSIENT_DENY_ATTR, "true");
      if (el instanceof HTMLElement) {
        blacklist.push(el);
      }
    }
  }

  return blacklist;
}

/**
 * 仅在 PageAgent 做 DOM 命中探测（`getBrowserState`）或派发点击/输入期间，
 * 临时令捏捏悬浮面板与浮球透传指针事件（`pointer-events: none`），
 * 防止高 z-index 悬浮面板遮挡右上角账户下拉菜单或侧栏互动按钮导致 `elementFromPoint` 命中面板本身。
 */
export async function withJellyOverlayPassThrough<T>(doc: Document, fn: () => Promise<T>): Promise<T> {
  const overlays = Array.from(doc.querySelectorAll<HTMLElement>(".jelly-panel, .jelly-launcher"));
  const previous = overlays.map((el) => ({
    el,
    value: el.style.getPropertyValue("pointer-events"),
    priority: el.style.getPropertyPriority("pointer-events"),
  }));
  for (const { el } of previous) {
    el.style.setProperty("pointer-events", "none", "important");
  }
  try {
    return await fn();
  } finally {
    for (const { el, value, priority } of previous) {
      if (value) {
        el.style.setProperty("pointer-events", value, priority);
      } else {
        el.style.removeProperty("pointer-events");
      }
    }
  }
}

function extractElementsFromController(
  controller: unknown,
  simplifiedContent: string,
): DomElementCandidate[] {
  const map = (controller as { selectorMap?: Map<number, SelectorMapEntry> } | null)?.selectorMap;
  if (map instanceof Map && map.size > 0) {
    const list: DomElementCandidate[] = [];
    for (const [index, entry] of map.entries()) {
      if (list.length >= DOM_SNAPSHOT_MAX_ELEMENTS * 2) break;
      if (entry?.ref) {
        const meta = readElementCandidate(entry.ref);
        list.push({
          ...meta,
          index,
          risk: classifyDomElementRisk(meta),
        });
      } else {
        const attrs = entry?.attributes ?? {};
        const tag = String(entry?.tagName ?? "div").toLowerCase();
        const meta: DomElementCandidate = {
          index,
          tag,
          role: attrs.role,
          type: attrs.type,
          aria_label: attrs["aria-label"],
          placeholder: attrs.placeholder,
          href: attrs.href,
        };
        list.push({
          ...meta,
          risk: classifyDomElementRisk(meta),
        });
      }
    }
    list.sort((a, b) => (a.index ?? 0) - (b.index ?? 0));
    return list;
  }

  // 兜底解析 simplifiedHTML 行：`[0]<button aria-label=最新>最新 />`
  const fallback: DomElementCandidate[] = [];
  const lineRegex = /^\s*\[(\d+)\]<([a-zA-Z0-9-]+)([^>]*)>([\s\S]*?)(?:\s*\/>)?$/;
  for (const line of simplifiedContent.split(/\r?\n/u)) {
    const match = line.match(lineRegex);
    if (!match) continue;
    const index = Number.parseInt(match[1] ?? "", 10);
    if (!Number.isInteger(index) || index < 0) continue;
    const tag = (match[2] ?? "div").toLowerCase();
    const attrStr = match[3] ?? "";
    const text = sanitizeDomText(match[4] ?? "");
    const roleMatch = attrStr.match(/role=([^\s>]+)/u);
    const typeMatch = attrStr.match(/type=([^\s>]+)/u);
    const hrefMatch = attrStr.match(/href=([^\s>]+)/u);
    const candidate: DomElementCandidate = {
      index,
      tag,
      role: roleMatch?.[1],
      type: typeMatch?.[1],
      href: hrefMatch?.[1],
      text,
    };
    fallback.push({ ...candidate, risk: classifyDomElementRisk(candidate) });
  }
  return fallback;
}

function waitDomSettle(): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, DOM_SETTLE_WAIT_MS);
  });
}

function currentRelativeUrl(): string {
  if (typeof window === "undefined") return "/";
  return `${window.location.pathname || "/"}${window.location.search || ""}`;
}

/**
 * 按需懒加载 `@page-agent/page-controller` 并封装为受安全护栏约束的 `JellyDomController`。
 * 仅在用户显式打开「页面操作」开关后才调用此函数。
 */
export async function loadPageAgentDomController(): Promise<JellyDomController> {
  if (typeof window === "undefined" || typeof document === "undefined") {
    throw new Error("页面 DOM 操控仅支持在浏览器环境中启用。");
  }

  const { PageController } = await import("@page-agent/page-controller");
  const controller = new PageController({
    enableMask: true,
    highlightOpacity: 0,
    highlightLabelOpacity: 0,
    includeAttributes: ["role", "type", "aria-label", "placeholder", "href", "name"],
  });

  let latestElementsByIndex = new Map<number, DomElementMeta>();
  let latestSnapshotId = "";

  async function observe(
    mode: DomAgentMode,
    allowedActions: readonly string[] = DEFAULT_DOM_ALLOWED_ACTIONS,
  ): Promise<DomSnapshotPayload> {
    const relUrl = currentRelativeUrl();
    if (mode === "none" || isForbiddenDomRoute(relUrl)) {
      latestElementsByIndex = new Map();
      latestSnapshotId = "";
      throw new Error("当前页面属于安全隔离禁区，禁止页面操作。");
    }

    syncDomGuardAttributes(document, mode, relUrl, allowedActions);
    const state = await withJellyOverlayPassThrough(document, () => controller.getBrowserState());
    await controller.cleanUpHighlights();
    const rawElements = extractElementsFromController(controller, state.content || "");
    const snapshot = sanitizeDomSnapshot(
      {
        snapshot_id: nextSnapshotId(),
        url: relUrl,
        title: state.title || document.title || "",
        summary: state.content || "",
        elements: rawElements,
      },
      mode,
      allowedActions,
    );

    latestElementsByIndex = new Map(snapshot.elements.map((el) => [el.index, el]));
    latestSnapshotId = snapshot.snapshot_id;
    return snapshot;
  }

  async function rejectStaleSnapshot(
    mode: DomAgentMode,
    allowedActions: readonly string[] = DEFAULT_DOM_ALLOWED_ACTIONS,
  ): Promise<JellyDomActionResult> {
    let freshSnapshot: DomSnapshotPayload | undefined;
    try {
      freshSnapshot = await observe(mode, allowedActions);
    } catch {
      // 禁区页面无法采集新快照，仅返回过期提示。
    }
    return {
      ok: false,
      message: STALE_DOM_SNAPSHOT_MESSAGE,
      ...(freshSnapshot ? { snapshot: freshSnapshot } : {}),
    };
  }

  async function click(
    index: number,
    mode: DomAgentMode,
    expectedSnapshotId?: string,
    allowedActions: readonly string[] = DEFAULT_DOM_ALLOWED_ACTIONS,
  ): Promise<JellyDomActionResult> {
    const relUrl = currentRelativeUrl();
    if (mode === "none" || isForbiddenDomRoute(relUrl)) {
      return { ok: false, message: "当前页面属于安全隔离禁区，已拒绝点击。" };
    }
    if (expectedSnapshotId !== undefined) {
      const expected = expectedSnapshotId.trim();
      if (!expected || !latestSnapshotId || expected !== latestSnapshotId) {
        return rejectStaleSnapshot(mode, allowedActions);
      }
    }
    const target = latestElementsByIndex.get(index);
    if (!target || isDeniedElementForMode(target, mode, relUrl, allowedActions)) {
      return { ok: false, message: `元素编号 [${index}] 不可操作或已失效，请重新观察页面。` };
    }

    const res = await withJellyOverlayPassThrough(document, () => controller.clickElement(index));
    await waitDomSettle();
    const nextUrl = currentRelativeUrl();
    if (isForbiddenDomRoute(nextUrl)) {
      latestSnapshotId = "";
      await controller.cleanUpHighlights();
      await controller.hideMask();
      return {
        ok: true,
        message: "已跳转到安全敏感页面，页面操作已自动停止观察。",
      };
    }
    const snapshot = await observe(mode, allowedActions);
    return {
      ok: Boolean(res?.success),
      message: res?.message || (res?.success ? "已点击目标元素" : "点击目标元素失败"),
      snapshot,
    };
  }

  async function input(
    index: number,
    text: string,
    mode: DomAgentMode,
    expectedSnapshotId?: string,
    allowedActions: readonly string[] = DEFAULT_DOM_ALLOWED_ACTIONS,
  ): Promise<JellyDomActionResult> {
    const relUrl = currentRelativeUrl();
    if (mode === "none" || isForbiddenDomRoute(relUrl)) {
      return { ok: false, message: "当前页面属于安全隔离禁区，已拒绝输入。" };
    }
    if (isReadOnlyGuideDomRoute(relUrl)) {
      return {
        ok: false,
        message: "账号设置页仅允许浏览与切换分栏指引，禁止输入或修改个人资料与安全设置。",
      };
    }
    if (expectedSnapshotId !== undefined) {
      const expected = expectedSnapshotId.trim();
      if (!expected || !latestSnapshotId || expected !== latestSnapshotId) {
        return rejectStaleSnapshot(mode, allowedActions);
      }
    }
    const target = latestElementsByIndex.get(index);
    if (!target || isDeniedElementForMode(target, mode, relUrl, allowedActions)) {
      return { ok: false, message: `输入框编号 [${index}] 不可操作或受保护，已拒绝输入。` };
    }

    const res = await withJellyOverlayPassThrough(document, () => controller.inputText(index, text));
    await waitDomSettle();
    const snapshot = await observe(mode, allowedActions);
    return {
      ok: Boolean(res?.success),
      message: res?.message || (res?.success ? "已填入文本" : "输入文本失败"),
      snapshot,
    };
  }

  async function scroll(
    options: { direction: "up" | "down"; pages?: number; index?: number },
    mode: DomAgentMode,
    allowedActions: readonly string[] = DEFAULT_DOM_ALLOWED_ACTIONS,
  ): Promise<JellyDomActionResult> {
    const relUrl = currentRelativeUrl();
    if (mode === "none" || isForbiddenDomRoute(relUrl)) {
      return { ok: false, message: "当前页面属于安全隔离禁区，已拒绝滚动。" };
    }
    const pages = Math.max(1, Math.min(3, Math.round(options.pages ?? 1)));
    const res = await controller.scroll({
      down: options.direction !== "up",
      numPages: pages,
      ...(typeof options.index === "number" ? { index: options.index } : {}),
    });
    await waitDomSettle();
    const snapshot = await observe(mode, allowedActions);
    return {
      ok: Boolean(res?.success),
      message: res?.message || "已滚动页面",
      snapshot,
    };
  }

  async function showMask() {
    await controller.showMask();
  }

  async function hideMask() {
    await controller.hideMask();
  }

  async function cleanup() {
    await controller.cleanUpHighlights();
  }

  function dispose() {
    latestElementsByIndex.clear();
    latestSnapshotId = "";
    controller.dispose();
  }

  return {
    observe,
    getLatestSnapshotId: () => latestSnapshotId,
    click,
    input,
    scroll,
    showMask,
    hideMask,
    cleanup,
    dispose,
  };
}
