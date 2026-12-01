// 读者站页面 DOM 操控纯函数脱敏与分级护栏（票 #550）。
//
// 架构边界：
//   - 本文件零浏览器/Vue 运行时强依赖，所有策略与脱敏规则均可单测 100% 覆盖；
//   - 与 Go 后端 `internal/ai/agent/dom_policy.go` 保持同口径，实现前后端双端纵深防御：
//     1. 绝对禁区路由（/studio/settings、/studio/profile、/studio/recent-logins、/admin、/api）拒绝观察与操控；
//     2. 绝对禁区元素（捏捏面板、登录弹窗、密码/验证码/文件输入框、data-agent-ignore 子树）物理跳过；
//     3. 角色差异化物理隐身（data-agent-deny、写作页编辑器与发布按钮、普通用户态下全部写/高危按钮不分配编号）；
//     4. 快照体积硬上限（<= 120 交互元素、<= 8000 字符）。

export type DomAgentMode = "none" | "readonly" | "full";
export type DomElementRisk = "read" | "write" | "high";

export interface DomElementMeta {
  index: number;
  tag: string;
  role?: string;
  type?: string;
  text?: string;
  aria_label?: string;
  href?: string;
  placeholder?: string;
  risk?: DomElementRisk;
}

export interface DomSnapshotPayload {
  snapshot_id: string;
  url: string;
  title?: string;
  summary: string;
  elements: DomElementMeta[];
}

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
  "/studio/settings",
  "/studio/profile",
  "/studio/recent-logins",
  "/admin",
  "/api",
] as const;

const UNSAFE_SCHEME_TOKENS = ["javascript:", "data:", "vbscript:", "file:"] as const;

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

/** 提取归一化后的站内路径（仅 pathname，去 query/hash、尝试 percent 解码）。 */
export function normalizeDomPathname(rawUrl: string): string {
  const trimmed = String(rawUrl ?? "").trim();
  if (!trimmed) return "";

  let pathname = trimmed;
  if (trimmed.includes("://")) {
    try {
      pathname = new URL(trimmed).pathname;
    } catch {
      return trimmed;
    }
  } else {
    const queryIdx = pathname.indexOf("?");
    const hashIdx = pathname.indexOf("#");
    const cut =
      queryIdx >= 0 && hashIdx >= 0
        ? Math.min(queryIdx, hashIdx)
        : queryIdx >= 0
          ? queryIdx
          : hashIdx >= 0
            ? hashIdx
            : pathname.length;
    pathname = pathname.slice(0, cut);
  }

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

  let rawPathname = trimmed;
  if (trimmed.includes("://")) {
    try {
      rawPathname = new URL(trimmed).pathname;
    } catch {
      return true;
    }
  } else {
    const queryIdx = rawPathname.indexOf("?");
    const hashIdx = rawPathname.indexOf("#");
    const cut =
      queryIdx >= 0 && hashIdx >= 0
        ? Math.min(queryIdx, hashIdx)
        : queryIdx >= 0
          ? queryIdx
          : hashIdx >= 0
            ? hashIdx
            : rawPathname.length;
    rawPathname = rawPathname.slice(0, cut);
  }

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

/**
 * 判定指定元素在当前权限档位与路由下是否应物理隐身（不分配编号，拒绝操控）。
 *
 * 规则：
 *   - mode === "none" 或禁区路由或 agentIgnore / agentDeny 或敏感输入框：全部拒绝；
 *   - 指向禁区路由或站外链接的 `<a>`：全部拒绝；
 *   - `/studio/write`：拒绝编辑器正文（textarea/textbox/inEditor）及任何写/高危按钮（发布/保存）；
 *   - `readonly`（普通登录用户）：拒绝全部 `write` / `high` 按钮（仅允许只读导览、筛选、翻页、安全搜索预填）；
 *   - `full`（站长）：允许非禁区、非 `agentDeny` 按钮获得编号（写操作由后端反查强制弹确认卡）。
 */
export function isDeniedElementForMode(
  meta: DomElementCandidate,
  mode: DomAgentMode,
  pathname: string,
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
  const risk = classifyDomElementRisk(meta);

  if (isStudioWriteRoute(pathname)) {
    if (meta.inEditor || tag === "textarea" || role === "textbox") {
      return true;
    }
    if (risk === "write" || risk === "high") {
      return true;
    }
  }

  if (mode === "readonly") {
    // 普通用户允许向非敏感文本/搜索输入框预填，但不允许点击任何写操作/高危/语义不明按钮。
    const isSafeTextInput =
      (tag === "input" &&
        (!meta.type ||
          meta.type === "text" ||
          meta.type === "search" ||
          meta.type === "email" ||
          meta.type === "url" ||
          meta.type === "number")) ||
      tag === "select";
    if (!isSafeTextInput && (risk === "write" || risk === "high")) {
      return true;
    }
  }

  return false;
}

/** 对采集到的 DOM 快照做脱敏、角色过滤与体积硬上限裁剪（<= 120 元素、<= 8000 字）。 */
export function sanitizeDomSnapshot(
  raw: {
    snapshot_id: string;
    url: string;
    title?: string;
    summary?: string;
    elements?: DomElementCandidate[];
  },
  mode: DomAgentMode,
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
    if (isDeniedElementForMode(item, mode, url)) continue;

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

  let summary = typeof raw.summary === "string" ? raw.summary.trim() : "";
  if (!summary && filtered.length > 0) {
    summary = filtered
      .map((el) => {
        const label = el.text || el.aria_label || el.placeholder || "";
        const attrs = [
          el.role ? `role=${el.role}` : "",
          el.type ? `type=${el.type}` : "",
          el.href ? `href=${el.href}` : "",
          el.risk ? `risk=${el.risk}` : "",
        ]
          .filter(Boolean)
          .join(" ");
        return `[${el.index}]<${el.tag}${attrs ? ` ${attrs}` : ""}>${label}`;
      })
      .join("\n");
  }

  const summaryChars = Array.from(summary);
  if (summaryChars.length > DOM_SNAPSHOT_MAX_CHARS) {
    summary = summaryChars.slice(0, DOM_SNAPSHOT_MAX_CHARS).join("");
  }

  return {
    snapshot_id: snapshotId,
    url,
    ...(title ? { title } : {}),
    summary,
    elements: filtered,
  };
}
