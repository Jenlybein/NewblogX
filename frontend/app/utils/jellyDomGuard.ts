import type { AgentCapabilities, AgentDOMElementMeta, AgentDOMSnapshot } from "~/types/api";

// 读者站页面 DOM 操控纯函数脱敏与分级护栏（票 #550 + 后台可配置能力矩阵）。
//
// 架构边界：
//   - 本文件零浏览器/Vue 运行时强依赖，所有策略与脱敏规则均可单测 100% 覆盖；
//   - 线协议类型全部从 OpenAPI 生成的 `~/types/api` 派生，绝不手写重复接口；
//   - 与 Go 后端 `internal/ai/agent/dom_policy.go` 保持同口径，实现前后端双端纵深防御：
//     1. 绝对禁区路由（/admin、/api）拒绝观察与操控；`/studio/settings` 为只读指引路由（允许访问与切换分栏，严禁页内任何输入与修改）；
//     2. 绝对红线元素（捏捏面板、登录弹窗、密码/验证码/文件输入框、data-agent-ignore/deny 子树、退出登录/下线、批量取关/批量删除、修改个人资料/安全设置）恒定物理跳过；
//     3. 已登录普通用户与站长共享后台配置的 `dom_allowed_actions` 能力矩阵（未勾选能力物理隐身，已勾选能力由后端裁决直接执行或确认槽）；
//     4. 快照体积硬上限（<= 120 交互元素、<= 8000 字符）。

export type DomAgentMode = AgentCapabilities["dom_agent_mode"];
export type DomElementRisk = NonNullable<AgentDOMElementMeta["risk"]>;

export const DOM_AGENT_ACTION_KEYS = [
  "like_favorite",
  "folder_manage",
  "relation_single",
  "article_write",
  "comment_post",
  "direct_message",
] as const;

export type DomAgentActionKey = (typeof DOM_AGENT_ACTION_KEYS)[number];

export const DEFAULT_DOM_ALLOWED_ACTIONS: readonly DomAgentActionKey[] = [
  "like_favorite",
  "folder_manage",
  "relation_single",
  "article_write",
] as const;

export type DomElementMeta = Omit<AgentDOMElementMeta, "index" | "tag"> & {
  index: number;
  tag: string;
};

export type DomSnapshotPayload = Omit<AgentDOMSnapshot, "summary" | "elements"> & {
  summary: string;
  elements: DomElementMeta[];
};

export interface DomElementCandidate extends Partial<DomElementMeta> {
  name?: string;
  autocomplete?: string;
  agentIgnore?: boolean;
  agentDeny?: boolean;
  inEditor?: boolean;
}

export const DOM_SNAPSHOT_MAX_ELEMENTS = 120;
export const DOM_SNAPSHOT_MAX_CHARS = 8000;
export const DOM_ELEMENT_TEXT_MAX_CHARS = 160;

export const FORBIDDEN_DOM_ROUTE_PREFIXES = [
  "/admin",
  "/api",
] as const;

const UNSAFE_SCHEME_TOKENS = ["javascript:", "data:", "vbscript:", "file:"] as const;

const LOGOUT_OR_REVOKE_KEYWORDS = [
  "退出登录",
  "退出",
  "登出",
  "注销",
  "下线",
  "logout",
  "log out",
  "sign out",
  "revoke",
] as const;

const BULK_DESTRUCTIVE_KEYWORDS = [
  "批量取关",
  "批量取消关注",
  "全部取消关注",
  "全部取关",
  "一键取关",
  "批量移除",
  "批量删除",
  "清空",
  "全选删除",
  "batch unfollow",
  "unfollow all",
  "bulk delete",
  "clear all",
] as const;

const PROFILE_OR_SECURITY_KEYWORDS = [
  "保存资料",
  "修改资料",
  "编辑资料",
  "更换头像",
  "上传头像",
  "修改密码",
  "重置密码",
  "绑定手机",
  "换绑手机",
  "解绑手机",
  "绑定邮箱",
  "换绑邮箱",
  "解绑邮箱",
  "解绑",
  "封禁",
  "禁言",
  "禁用",
  "驳回",
  "下架",
  "退回",
  "ban",
  "mute",
  "unbind",
  "reject",
  "demote",
] as const;

const COMMENT_ACTION_KEYWORDS = [
  "发表评论",
  "去发表评论",
  "发布评论",
  "提交评论",
  "写评论",
  "写下你的评论",
  "删除评论",
  "回复评论",
  "回复",
  "post comment",
  "submit comment",
  "reply",
] as const;

const DIRECT_MESSAGE_KEYWORDS = [
  "发私信",
  "发送私信",
  "发送消息",
  "私信",
  "send message",
] as const;

const FOLDER_ENTITY_KEYWORDS = [
  "收藏夹",
  "文件夹",
  "分类",
  "folder",
  "category",
] as const;

const MUTATE_VERB_KEYWORDS = [
  "新建",
  "创建",
  "添加",
  "新增",
  "编辑",
  "修改",
  "重命名",
  "改名",
  "删除",
  "移除",
  "移出",
  "保存",
  "确认",
  "提交",
  "管理",
  "create",
  "add",
  "edit",
  "rename",
  "delete",
  "remove",
  "save",
  "submit",
  "confirm",
] as const;

const LIKE_FAVORITE_KEYWORDS = [
  "取消点赞",
  "点赞",
  "取消收藏",
  "收藏",
  "like",
  "unlike",
  "bookmark",
  "favorite",
] as const;

const RELATION_SINGLE_KEYWORDS = [
  "取消关注",
  "取关",
  "移除粉丝",
  "互相关注",
  "已关注",
  "回关",
  "关注",
  "follow",
  "unfollow",
] as const;

const ARTICLE_WRITE_EXPLICIT_KEYWORDS = [
  "发布文章",
  "删除文章",
  "保存草稿",
  "存草稿",
  "编辑文章",
  "更新文章",
  "新建文章",
] as const;

const ARTICLE_WRITE_KEYWORDS = [
  ...ARTICLE_WRITE_EXPLICIT_KEYWORDS,
  "发布",
  "更新",
  "保存",
  "删除",
  "publish",
  "save draft",
] as const;

const HIGH_RISK_KEYWORDS = [
  "删除",
  "注销",
  "退出",
  "登出",
  "清空",
  "重置",
  "移除",
  "撤销",
  "退回",
  "驳回",
  "封禁",
  "禁言",
  "禁用",
  "下架",
  "解绑",
  "修改密码",
  "重置密码",
  "delete",
  "remove",
  "logout",
  "log out",
  "sign out",
  "clear",
  "reset",
  "revoke",
  "demote",
  "reject",
  "ban",
  "mute",
  "unbind",
] as const;

const WRITE_RISK_KEYWORDS = [
  "发布",
  "提交",
  "保存",
  "发送",
  "确认",
  "评论",
  "回复",
  "点赞",
  "收藏",
  "关注",
  "取消关注",
  "私信",
  "绑定",
  "新建",
  "创建",
  "编辑",
  "上传",
  "publish",
  "submit",
  "save",
  "send",
  "confirm",
  "post",
  "reply",
  "bind",
  "create",
  "upload",
] as const;

const SENSITIVE_INPUT_KEYWORDS = [
  "密码",
  "口令",
  "验证码",
  "图形码",
  "校验码",
  "密钥",
  "私钥",
  "令牌",
  "password",
  "passwd",
  "passcode",
  "otp",
  "captcha",
  "verify",
  "token",
  "secret",
] as const;

function stripControlChars(raw: string): string {
  let out = "";
  for (let i = 0; i < raw.length; i += 1) {
    const code = raw.charCodeAt(i);
    if (code > 0x1f && code !== 0x7f) {
      out += raw[i];
    }
  }
  return out;
}

export function sanitizeDomText(raw: unknown, maxChars = DOM_ELEMENT_TEXT_MAX_CHARS): string {
  if (typeof raw !== "string") return "";
  const cleaned = stripControlChars(raw).replace(/\s+/gu, " ").trim();
  if (!cleaned) return "";
  const chars = Array.from(cleaned);
  return chars.length <= maxChars ? cleaned : chars.slice(0, maxChars).join("");
}

/** 提取原始 pathname（剥离 origin / query / hash），供归一化与禁区校验共用。 */
function extractRawDomPathname(trimmed: string): { pathname: string; invalidUrl: boolean } {
  if (trimmed.includes("://")) {
    try {
      return { pathname: new URL(trimmed).pathname, invalidUrl: false };
    } catch {
      return { pathname: trimmed, invalidUrl: true };
    }
  }
  const queryIdx = trimmed.indexOf("?");
  const hashIdx = trimmed.indexOf("#");
  const cut =
    queryIdx >= 0 && hashIdx >= 0
      ? Math.min(queryIdx, hashIdx)
      : queryIdx >= 0
        ? queryIdx
        : hashIdx >= 0
          ? hashIdx
          : trimmed.length;
  return { pathname: trimmed.slice(0, cut), invalidUrl: false };
}

/** 提取归一化后的站内路径（仅 pathname，去 query/hash、尝试 percent 解码）。 */
export function normalizeDomPathname(rawUrl: string): string {
  const trimmed = String(rawUrl ?? "").trim();
  if (!trimmed) return "";

  const extracted = extractRawDomPathname(trimmed);
  if (extracted.invalidUrl) return trimmed;

  let pathname = extracted.pathname;
  try {
    pathname = decodeURIComponent(pathname);
  } catch {
    // 保留原值由禁区校验兜底拦截
  }
  return pathname.trim().toLowerCase();
}

/** 判定路径或 URL 是否命中绝对安全隔离禁区（与后端 IsForbiddenDOMRoute 同口径）。 */
export function isForbiddenDomRoute(rawUrl: string): boolean {
  const trimmed = String(rawUrl ?? "").trim();
  if (!trimmed) return false;
  const lowerRaw = trimmed.toLowerCase();
  if (UNSAFE_SCHEME_TOKENS.some((scheme) => lowerRaw.includes(scheme))) {
    return true;
  }
  if (trimmed.includes("\\")) {
    return true;
  }

  const extracted = extractRawDomPathname(trimmed);
  if (extracted.invalidUrl) {
    return true;
  }
  const rawPathname = extracted.pathname;
  if (!rawPathname) return false;
  if (!rawPathname.startsWith("/") || rawPathname.startsWith("//")) {
    return true;
  }

  let decoded: string;
  try {
    decoded = decodeURIComponent(rawPathname);
  } catch {
    return true;
  }

  for (const candidate of [rawPathname, decoded]) {
    if (candidate.includes("//") || candidate.includes("\\")) return true;
    const segments = candidate.split("/");
    if (segments.some((seg) => seg === "." || seg === "..")) {
      return true;
    }
  }

  const lowerPath = decoded.toLowerCase();
  return FORBIDDEN_DOM_ROUTE_PREFIXES.some(
    (prefix) => lowerPath === prefix || lowerPath.startsWith(`${prefix}/`),
  );
}

/** 判定当前路径是否为写作页（/studio/write）。 */
export function isStudioWriteRoute(rawUrl: string): boolean {
  const pathname = normalizeDomPathname(rawUrl);
  return pathname === "/studio/write" || pathname.startsWith("/studio/write/");
}

/** 判定当前路径是否为「只读指引区」（/studio/settings）：允许观察与切换分栏指引，禁止任何页内输入与修改。 */
export function isReadOnlyGuideDomRoute(rawUrl: string): boolean {
  const pathname = normalizeDomPathname(rawUrl);
  return pathname === "/studio/settings" || pathname.startsWith("/studio/settings/");
}

/** 判定输入框是否属于密码、验证码、文件、隐藏等绝对禁止操控的敏感输入控件。 */
export function isSensitiveInputMeta(meta: DomElementCandidate): boolean {
  const type = String(meta.type ?? "").trim().toLowerCase();
  if (type === "password" || type === "hidden" || type === "file") {
    return true;
  }
  const autocomplete = String(meta.autocomplete ?? "").trim().toLowerCase();
  if (
    autocomplete.includes("password") ||
    autocomplete.includes("one-time-code") ||
    autocomplete.includes("cc-")
  ) {
    return true;
  }
  const combined = [meta.text, meta.aria_label, meta.placeholder, meta.name]
    .filter((item): item is string => typeof item === "string" && item.trim() !== "")
    .join(" ")
    .toLowerCase();
  if (!combined) return false;
  return SENSITIVE_INPUT_KEYWORDS.some((kw) => combined.includes(kw));
}

/** 按标签、类型、文案与语义对交互元素做风险分级（read / write / high）。 */
export function classifyDomElementRisk(meta: DomElementCandidate): DomElementRisk {
  const tag = String(meta.tag ?? "").trim().toLowerCase();
  const role = String(meta.role ?? "").trim().toLowerCase();
  const type = String(meta.type ?? "").trim().toLowerCase();

  if (meta.risk === "high") return "high";
  if (type === "file" || type === "reset") return "high";
  if (type === "submit") return "write";

  const text = sanitizeDomText(meta.text, DOM_ELEMENT_TEXT_MAX_CHARS).toLowerCase();
  const aria = sanitizeDomText(meta.aria_label, DOM_ELEMENT_TEXT_MAX_CHARS).toLowerCase();
  const combined = `${text} ${aria}`.trim();

  if (HIGH_RISK_KEYWORDS.some((kw) => combined.includes(kw))) {
    return "high";
  }
  if (WRITE_RISK_KEYWORDS.some((kw) => combined.includes(kw))) {
    return "write";
  }
  if (meta.risk === "write") {
    return "write";
  }

  // 无文案且无 aria-label 的裸按钮按高风险处理，避免语义不明按钮被静默点击。
  if ((tag === "button" || role === "button") && !combined) {
    return "high";
  }

  return "read";
}

function isExternalHref(href: string): boolean {
  const trimmed = href.trim();
  if (!trimmed) return false;
  return trimmed.includes("://") || trimmed.startsWith("//");
}

function containsAnyKeyword(combined: string, keywords: readonly string[]): boolean {
  return keywords.some((kw) => combined.includes(kw));
}

function isRoutePrefix(pathname: string, prefix: string): boolean {
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

function hasAllowedAction(allowedActions: readonly string[], target: DomAgentActionKey): boolean {
  return allowedActions.some((item) => item.trim() === target);
}

function buildElementSearchText(meta: DomElementCandidate): string {
  return [
    sanitizeDomText(meta.text, DOM_ELEMENT_TEXT_MAX_CHARS),
    sanitizeDomText(meta.aria_label, DOM_ELEMENT_TEXT_MAX_CHARS),
    sanitizeDomText(meta.placeholder, DOM_ELEMENT_TEXT_MAX_CHARS),
  ]
    .filter(Boolean)
    .join(" ")
    .toLowerCase();
}

function isSafeReadOnlyGuideNavLink(meta: DomElementCandidate, combined: string): boolean {
  const tag = String(meta.tag ?? "").trim().toLowerCase();
  const role = String(meta.role ?? "").trim().toLowerCase();
  const href = String(meta.href ?? "").trim();
  return (
    (tag === "a" || role === "link" || role === "tab") &&
    Boolean(href) &&
    !isForbiddenDomRoute(href) &&
    !isExternalHref(href) &&
    !containsAnyKeyword(combined, MUTATE_VERB_KEYWORDS)
  );
}

/**
 * 将页面交互元素归类到后台可配置的 6 项 PageAgent 能力之一（与 Go `ClassifyDOMActionCategory` 同口径）；
 * 返回 `""` 表示普通只读导览或未归类的常规元素。
 */
export function classifyDomActionCategory(
  meta: DomElementCandidate,
  pathname: string,
): DomAgentActionKey | "" {
  const tag = String(meta.tag ?? "").trim().toLowerCase();
  const type = String(meta.type ?? "").trim().toLowerCase();
  const href = String(meta.href ?? "").trim();
  const combined = buildElementSearchText(meta);
  const normalizedPath = normalizeDomPathname(pathname);
  const isNavLink = tag === "a" && Boolean(href);

  // 1. 发表/回复/删除评论（默认关）
  if (containsAnyKeyword(combined, COMMENT_ACTION_KEYWORDS)) {
    return "comment_post";
  }

  // 2. 发送私信（默认关）
  if (!isNavLink && containsAnyKeyword(combined, DIRECT_MESSAGE_KEYWORDS)) {
    return "direct_message";
  }
  if (
    (isRoutePrefix(normalizedPath, "/messages") || isRoutePrefix(normalizedPath, "/studio/inbox")) &&
    !isNavLink &&
    (type === "submit" || containsAnyKeyword(combined, ["发送", "提交", "回复", "send", "post"]))
  ) {
    return "direct_message";
  }

  // 3. 收藏夹与分类管理（必须在 like_favorite 之前判，避免「删除收藏夹」误判为收藏）
  if (!isNavLink) {
    const isFolderRoute =
      isRoutePrefix(normalizedPath, "/studio/favorites") ||
      isRoutePrefix(normalizedPath, "/studio/categories");
    const isMutate = type === "submit" || containsAnyKeyword(combined, MUTATE_VERB_KEYWORDS);
    if ((containsAnyKeyword(combined, FOLDER_ENTITY_KEYWORDS) && isMutate) || (isFolderRoute && isMutate)) {
      return "folder_manage";
    }
  }

  // 4. 点赞与收藏（简单互动：默认开且直接执行）
  if (!isNavLink && containsAnyKeyword(combined, LIKE_FAVORITE_KEYWORDS)) {
    return "like_favorite";
  }

  // 5. 单个关注 / 取关作者或粉丝（批量取关已在硬红线拦截）
  if (!isNavLink && containsAnyKeyword(combined, RELATION_SINGLE_KEYWORDS)) {
    return "relation_single";
  }

  // 6. 写作与文章管理
  const isWriteOrManageRoute =
    isRoutePrefix(normalizedPath, "/studio/write") || isRoutePrefix(normalizedPath, "/studio/profile");
  if (
    !isNavLink &&
    (containsAnyKeyword(combined, ARTICLE_WRITE_EXPLICIT_KEYWORDS) ||
      (isWriteOrManageRoute && (type === "submit" || containsAnyKeyword(combined, ARTICLE_WRITE_KEYWORDS))))
  ) {
    return "article_write";
  }

  return "";
}

/**
 * 判定指定元素在当前权限档位、路由与站点 `dom_allowed_actions` 配置下是否应物理隐身（不分配编号，拒绝操控）。
 *
 * 规则（与后端 `EvaluateDOMClickPolicyWithActions` / `EvaluateDOMInputPolicyWithActions` 同口径）：
 *   - mode === "none"、绝对禁区路由（/admin、/api）、agentIgnore/agentDeny、敏感输入框、站外/禁区链接：恒拒绝；
 *   - 绝对红线（退出登录/下线设备、批量取关/批量删除、修改个人资料/安全设置）：恒拒绝；
 *   - `/studio/settings` 只读指引区：仅保留安全站内分栏/导航链接，禁止所有输入、开关与修改按钮；
 *   - 已登录普通用户与站长均按后台 `allowedActions` 放行或物理隐身（如评论/私信默认关闭即不可见，点赞/收藏/文件夹/单次关注/写作按勾选生效）。
 */
export function isDeniedElementForMode(
  meta: DomElementCandidate,
  mode: DomAgentMode,
  pathname: string,
  allowedActions: readonly string[] = DEFAULT_DOM_ALLOWED_ACTIONS,
): boolean {
  if (mode === "none") return true;
  if (meta.agentIgnore || meta.agentDeny) return true;
  if (isForbiddenDomRoute(pathname)) return true;
  if (isSensitiveInputMeta(meta)) return true;

  const href = String(meta.href ?? "").trim();
  if (href && (isForbiddenDomRoute(href) || isExternalHref(href))) {
    return true;
  }

  const tag = String(meta.tag ?? "").trim().toLowerCase();
  const role = String(meta.role ?? "").trim().toLowerCase();
  const type = String(meta.type ?? "").trim().toLowerCase();
  const combined = buildElementSearchText(meta);

  if (
    containsAnyKeyword(combined, LOGOUT_OR_REVOKE_KEYWORDS) ||
    containsAnyKeyword(combined, BULK_DESTRUCTIVE_KEYWORDS) ||
    containsAnyKeyword(combined, PROFILE_OR_SECURITY_KEYWORDS)
  ) {
    return true;
  }

  if (isReadOnlyGuideDomRoute(pathname)) {
    return !isSafeReadOnlyGuideNavLink(meta, combined);
  }

  const isTextLikeInput =
    tag === "textarea" ||
    role === "textbox" ||
    Boolean(meta.inEditor) ||
    (tag === "input" &&
      (!type ||
        type === "text" ||
        type === "search" ||
        type === "email" ||
        type === "url" ||
        type === "number"));

  const normalizedPath = normalizeDomPathname(pathname);
  if (isTextLikeInput) {
    if (containsAnyKeyword(combined, ["评论", "回复", "comment", "reply"])) {
      return !hasAllowedAction(allowedActions, "comment_post");
    }
    if (
      isRoutePrefix(normalizedPath, "/messages") ||
      isRoutePrefix(normalizedPath, "/studio/inbox") ||
      containsAnyKeyword(combined, DIRECT_MESSAGE_KEYWORDS)
    ) {
      return !hasAllowedAction(allowedActions, "direct_message");
    }
    if (isRoutePrefix(normalizedPath, "/studio/write")) {
      return !hasAllowedAction(allowedActions, "article_write");
    }
    if (
      isRoutePrefix(normalizedPath, "/studio/favorites") ||
      isRoutePrefix(normalizedPath, "/studio/categories")
    ) {
      if (type !== "search" && !containsAnyKeyword(combined, ["搜索", "筛选", "search", "filter"])) {
        return !hasAllowedAction(allowedActions, "folder_manage");
      }
    }
    return false;
  }

  const category = classifyDomActionCategory(meta, pathname);
  if (category) {
    return !hasAllowedAction(allowedActions, category);
  }

  const risk = classifyDomElementRisk(meta);
  if (tag !== "select" && (risk === "write" || risk === "high")) {
    return allowedActions.length === 0;
  }

  return false;
}

const INTERACTIVE_SUMMARY_LINE_RE = /^\s*\*?\[(\d+)\]<[a-zA-Z0-9-]+/;
const COMPACT_SUMMARY_OMIT_MARKER = "...（非交互正文已省略）...";
const COMPACT_SUMMARY_LINE_MAX_CHARS = 220;

/**
 * 判断元素可见文本是否仅为计数（如 "0"、"12"、"1.2k"、"3.5w"、"99+"）或纯标点/符号。
 * 与后端 `dom_policy.go#isCounterOrSymbolOnly` 保持一致，便于摘要在数字按钮上优先展示 `aria_label`。
 */
function isCounterOrSymbolText(text: string): boolean {
  const trimmed = text.trim();
  if (!trimmed) return true;
  const chars = Array.from(trimmed);
  let hasDigit = false;
  for (let i = 0; i < chars.length; i += 1) {
    const ch = chars[i]!;
    if (/\p{Nd}/u.test(ch)) {
      hasDigit = true;
      continue;
    }
    if (ch === "." || ch === "," || ch === "+" || ch === "-" || ch === "/" || ch === "%" || ch === " ") {
      continue;
    }
    if (/[kKmMwW]/.test(ch) && hasDigit && i === chars.length - 1) {
      continue;
    }
    if (/\p{L}/u.test(ch)) {
      return false;
    }
  }
  return true;
}

function formatDomElementSummaryLine(el: DomElementMeta): string {
  const text = (el.text ?? "").trim();
  const aria = (el.aria_label ?? "").trim();
  const placeholder = (el.placeholder ?? "").trim();
  const label = aria && (!text || isCounterOrSymbolText(text)) ? aria : text || aria || placeholder;
  const attrs = [
    el.role ? `role=${el.role}` : "",
    el.type ? `type=${el.type}` : "",
    el.href ? `href=${el.href}` : "",
    el.risk ? `risk=${el.risk}` : "",
  ]
    .filter(Boolean)
    .join(" ");
  return `[${el.index}]<${el.tag}${attrs ? ` ${attrs}` : ""}>${label}`;
}

function truncateChars(value: string, maxChars: number): string {
  const chars = Array.from(value);
  if (chars.length <= maxChars) return value;
  return chars.slice(0, maxChars).join("");
}

/**
 * 长文页面 DOM 快照压缩：当 `@page-agent/page-controller` 产出的 `summary` 超出 8000 字上限时，
 * 折叠连续的非交互正文/代码块行，保留所有允许的 `[index]<tag ...>` 交互控件并补齐遗漏元素，
 * 避免长文章正文把后半段的侧栏、点赞、收藏、关注与评论按钮截断出快照窗口。
 */
export function compactDomSummary(
  rawSummary: string,
  elements: DomElementMeta[],
  maxChars = DOM_SNAPSHOT_MAX_CHARS,
): string {
  const trimmed = rawSummary.trim();
  const fallbackFromElements = () =>
    truncateChars(elements.map(formatDomElementSummaryLine).join("\n"), maxChars);

  if (!trimmed) {
    return elements.length > 0 ? fallbackFromElements() : "";
  }
  if (Array.from(trimmed).length <= maxChars) {
    return trimmed;
  }

  const allowedIndices = new Set(elements.map((el) => el.index));
  const seenIndices = new Set<number>();
  const compactedLines: string[] = [];
  let keptInteractiveLines = 0;
  let omittingProse = false;

  for (const rawLine of trimmed.split(/\r?\n/u)) {
    const match = rawLine.match(INTERACTIVE_SUMMARY_LINE_RE);
    if (match) {
      const idx = Number.parseInt(match[1] ?? "", 10);
      if (elements.length > 0 && !allowedIndices.has(idx)) {
        continue;
      }
      omittingProse = false;
      seenIndices.add(idx);
      keptInteractiveLines += 1;
      compactedLines.push(truncateChars(rawLine.trimEnd(), COMPACT_SUMMARY_LINE_MAX_CHARS));
      continue;
    }

    if (rawLine.trim() === "") {
      continue;
    }
    if (!omittingProse) {
      compactedLines.push(COMPACT_SUMMARY_OMIT_MARKER);
      omittingProse = true;
    }
  }

  if (keptInteractiveLines === 0) {
    return elements.length > 0 ? fallbackFromElements() : truncateChars(trimmed, maxChars);
  }

  for (const el of elements) {
    if (!seenIndices.has(el.index)) {
      compactedLines.push(formatDomElementSummaryLine(el));
      seenIndices.add(el.index);
    }
  }

  const compacted = compactedLines.join("\n");
  if (Array.from(compacted).length <= maxChars) {
    return compacted;
  }
  return elements.length > 0 ? fallbackFromElements() : truncateChars(compacted, maxChars);
}

/** 对采集到的 DOM 快照做脱敏、能力过滤与体积硬上限裁剪（<= 120 元素、<= 8000 字）。 */
export function sanitizeDomSnapshot(
  raw: {
    snapshot_id: string;
    url: string;
    title?: string;
    summary?: string;
    elements?: DomElementCandidate[];
  },
  mode: DomAgentMode,
  allowedActions: readonly string[] = DEFAULT_DOM_ALLOWED_ACTIONS,
): DomSnapshotPayload {
  const snapshotId = sanitizeDomText(raw.snapshot_id, 64) || `snap_${Date.now()}`;
  const url = sanitizeDomText(raw.url, 512) || "/";
  const title = sanitizeDomText(raw.title, 160);

  if (mode === "none" || isForbiddenDomRoute(url)) {
    return {
      snapshot_id: snapshotId,
      url,
      ...(title ? { title } : {}),
      summary: "",
      elements: [],
    };
  }

  const filtered: DomElementMeta[] = [];
  for (const item of raw.elements ?? []) {
    if (filtered.length >= DOM_SNAPSHOT_MAX_ELEMENTS) break;
    if (typeof item.index !== "number" || !Number.isInteger(item.index) || item.index < 0) continue;
    if (isDeniedElementForMode(item, mode, url, allowedActions)) continue;

    const tag = sanitizeDomText(item.tag, 32).toLowerCase() || "div";
    const role = sanitizeDomText(item.role, 32).toLowerCase();
    const type = sanitizeDomText(item.type, 32).toLowerCase();
    const text = sanitizeDomText(item.text, DOM_ELEMENT_TEXT_MAX_CHARS);
    const ariaLabel = sanitizeDomText(item.aria_label, DOM_ELEMENT_TEXT_MAX_CHARS);
    const href = sanitizeDomText(item.href, 512);
    const placeholder = sanitizeDomText(item.placeholder, DOM_ELEMENT_TEXT_MAX_CHARS);
    const risk = classifyDomElementRisk({
      ...item,
      tag,
      role,
      type,
      text,
      aria_label: ariaLabel,
    });

    filtered.push({
      index: item.index,
      tag,
      ...(role ? { role } : {}),
      ...(type ? { type } : {}),
      ...(text ? { text } : {}),
      ...(ariaLabel ? { aria_label: ariaLabel } : {}),
      ...(href ? { href } : {}),
      ...(placeholder ? { placeholder } : {}),
      risk,
    });
  }

  const summary = compactDomSummary(
    typeof raw.summary === "string" ? raw.summary : "",
    filtered,
    DOM_SNAPSHOT_MAX_CHARS,
  );

  return {
    snapshot_id: snapshotId,
    url,
    ...(title ? { title } : {}),
    summary,
    elements: filtered,
  };
}
