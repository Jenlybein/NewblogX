import type { UserProfileUpdatePayload } from "~/types/api";

/**
 * 账号设置页三条 `PUT /api/users/info` 提交路径的严格互斥载荷构造。
 *
 * 历史病根：
 * 1. 评审票 248 / P1-4：`stranger_msg_enabled` 曾同时被资料卡与隐私卡提交；
 * 2. 票 355 拆出可见性分栏后，`buildProfileUpdatePayload` 仍残留三个 visibility 字段，
 *    导致保存资料静默覆盖可见性分栏的改动（Live Bug 3）。
 *
 * 现行契约：三个 builder 的键集合**两两交集为空**：
 * - {@link buildProfileUpdatePayload}：仅 `username / nickname / abstract / like_tag_ids / avatar_image_id?`
 * - {@link buildVisibilityUpdatePayload}：仅 `favorites_visibility / followers_visibility / fans_visibility`
 * - {@link buildPrivacyUpdatePayload}：仅 `stranger_msg_enabled`
 */

/** 资料卡里参与提交的字段（头像单独走 options）。 */
export interface ProfileFormForUpdate {
  username: string;
  nickname: string;
  abstract: string;
}

export interface ProfileUpdateExtras {
  /** 已归一化的偏好标签 ID。 */
  likeTagIds: string[];
  /**
   * 头像处理：`undefined` = 不改（不传字段）；`null` = 移除头像；
   * 字符串 = 新上传图片的标识。
   */
  avatarImageId?: string | null;
}

/**
 * 构造 `PUT /api/users/info` 的**资料**载荷。
 *
 * 刻意不带可见性三开关与 `stranger_msg_enabled` —— 它们分别归属
 * {@link buildVisibilityUpdatePayload} 与 {@link buildPrivacyUpdatePayload}。
 */
export function buildProfileUpdatePayload(
  form: ProfileFormForUpdate,
  extras: ProfileUpdateExtras,
): UserProfileUpdatePayload {
  const payload: UserProfileUpdatePayload = {
    username: form.username.trim() || null,
    nickname: form.nickname.trim() || null,
    abstract: form.abstract.trim() || null,
    like_tag_ids: extras.likeTagIds,
  };

  if (extras.avatarImageId !== undefined) {
    payload.avatar_image_id = extras.avatarImageId;
  }

  return payload;
}

/**
 * 构造 `PUT /api/users/info` 的**隐私**载荷。
 *
 * 只提交陌生人私信开关；这是该字段唯一的提交路径（默认值语义由后端负责：
 * 不传不改，`false` 是合法值）。
 */
export function buildPrivacyUpdatePayload(strangerMsgEnabled: boolean): UserProfileUpdatePayload {
  return { stranger_msg_enabled: strangerMsgEnabled };
}

/**
 * 构造**可见性**载荷（票 355）。
 *
 * 只提交三个可见性开关，绝不夹带资料或隐私字段。
 */
export function buildVisibilityUpdatePayload(form: {
  favorites_visibility: boolean;
  followers_visibility: boolean;
  fans_visibility: boolean;
}): UserProfileUpdatePayload {
  return {
    favorites_visibility: form.favorites_visibility,
    followers_visibility: form.followers_visibility,
    fans_visibility: form.fans_visibility,
  };
}

/**
 * 账号设置的六个分栏（票 355 + ADR-0035）。
 * 顺序即侧栏子项顺序，也即页面上的 tab 顺序。
 */
export const SETTINGS_SECTION_TABS = [
  { key: "profile", label: "个人资料" },
  { key: "security", label: "账号安全" },
  { key: "notify", label: "消息偏好" },
  { key: "visibility", label: "可见性" },
  { key: "privacy", label: "隐私" },
  { key: "moderation", label: "违规记录" },
] as const;

export type SettingsSection = (typeof SETTINGS_SECTION_TABS)[number]["key"];

/** 不认识的 section 一律回落到「个人资料」，不显示空白页。 */
export function resolveSettingsSection(raw: unknown): SettingsSection {
  const value = typeof raw === "string" ? raw : "profile";
  return (
    SETTINGS_SECTION_TABS.some((tab) => tab.key === value) ? value : "profile"
  ) as SettingsSection;
}

export function maskEmail(email: string): string {
  const normalized = email.trim();
  if (!normalized || !normalized.includes("@")) {
    return "********(填入真实邮箱)";
  }
  const [localPart, domain = ""] = normalized.split("@");
  if (!localPart) {
    return "********(填入真实邮箱)";
  }
  const visiblePrefix = localPart.slice(0, Math.min(2, localPart.length));
  return `${visiblePrefix}${"*".repeat(6)}@${domain}`;
}

export function maskPhone(phone: string): string {
  const normalized = phone.trim();
  if (!normalized) {
    return "********(未绑定)";
  }
  if (normalized.length !== 11) {
    return "***";
  }
  return `${normalized.slice(0, 3)}****${normalized.slice(7)}`;
}

export interface SettingsNotifier {
  success: (content: string) => unknown;
  warning: (content: string) => unknown;
  error: (content: string) => unknown;
}

export type SettingsActionNotice =
  | { ok: true; message: string }
  | { ok: false; level: "warning" | "error"; message: string };

/** 把账号设置动作的执行结果统一分发到消息条（success / warning / error）。 */
export function notifySettingsResult(
  notifier: SettingsNotifier,
  result: SettingsActionNotice,
): void {
  if (result.ok) {
    notifier.success(result.message);
  } else if (result.level === "warning") {
    notifier.warning(result.message);
  } else {
    notifier.error(result.message);
  }
}
