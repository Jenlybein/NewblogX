import { computed, reactive, ref } from "vue";
import { bindPhone, setAccountPassword } from "~/services/auth";
import { getTagOptions } from "~/services/search";
import {
  bindUserEmail,
  getMessagePreference,
  renewPasswordByEmail,
  updateMessagePreference,
  updateUserProfile,
} from "~/services/studio";
import { getSelfUserDetail } from "~/services/user";
import type {
  MessagePreference,
  OptionItem,
  UserProfileUpdatePayload,
  UserSelfDetail,
} from "~/types/api";
import { errorMessage } from "~/utils/errorMessage";
import { muteNotice } from "~/utils/mute";
import {
  buildPrivacyUpdatePayload,
  buildProfileUpdatePayload,
  buildVisibilityUpdatePayload,
  maskEmail,
  maskPhone,
} from "~/utils/studioSettings";

export interface AccountSettingsPort {
  getSelfUserDetail: () => Promise<UserSelfDetail>;
  getMessagePreference: () => Promise<MessagePreference>;
  getTagOptions: () => Promise<OptionItem[]>;
  updateUserProfile: (payload: UserProfileUpdatePayload) => Promise<unknown>;
  updateMessagePreference: (payload: MessagePreference) => Promise<unknown>;
  bindUserEmail: (payload: { email_id: string; email_code: string }) => Promise<unknown>;
  bindPhone: (payload: { phone: string; code: string }) => Promise<unknown>;
  renewPasswordByEmail: (payload: { old_password: string; new_password: string }) => Promise<unknown>;
  setAccountPassword: (payload: { phone: string; code: string; new_password: string }) => Promise<unknown>;
  syncCurrentUser: () => Promise<unknown>;
  getAuthUserEmail?: () => string;
}

export type SettingsActionResult =
  | { ok: true; message: string }
  | { ok: false; level: "warning" | "error"; message: string };

function createDefaultPort(): AccountSettingsPort {
  return {
    getSelfUserDetail: () => getSelfUserDetail(),
    getMessagePreference: () => getMessagePreference(),
    getTagOptions: () => getTagOptions(),
    updateUserProfile: (payload) => updateUserProfile(payload),
    updateMessagePreference: (payload) => updateMessagePreference(payload),
    bindUserEmail: (payload) => bindUserEmail(payload),
    bindPhone: (payload) => bindPhone(payload),
    renewPasswordByEmail: (payload) => renewPasswordByEmail(payload),
    setAccountPassword: (payload) => setAccountPassword(payload),
    syncCurrentUser: () => useAuthStore().fetchCurrentUser(),
    getAuthUserEmail: () => ((useAuthStore().currentUser as { email?: string } | null)?.email ?? ""),
  };
}

/**
 * 账号设置页的深会话模块：
 * - 初始加载并发拉取资料 / 消息偏好 / 标签选项（遵循 ADR-0016 约束 22，消除 3 段串行 await）
 * - 持有表单与账号身份派生视图（脱敏邮箱/手机、是否设密码、禁言横幅）
 * - 收口互斥写路径（资料 / 可见性 / 隐私 / 消息偏好 / 绑定邮箱 / 绑定手机 / 修改或首设密码）
 */
export function useAccountSettingsSession(options: { port?: AccountSettingsPort } = {}) {
  const port = options.port ?? createDefaultPort();

  const profile = ref<UserSelfDetail | null>(null);
  const preference = ref<MessagePreference | null>(null);
  const tagOptions = ref<OptionItem[]>([]);
  const avatarDirty = ref(false);

  const profileForm = reactive({
    username: "",
    nickname: "",
    avatar: "",
    avatar_image_id: null as string | null,
    abstract: "",
    like_tag_ids: [] as string[],
    favorites_visibility: true,
    followers_visibility: true,
    fans_visibility: true,
    // 允许陌生人给我发私信（后端两级判定的个人一级，默认开启）。
    stranger_msg_enabled: true,
  });

  const preferenceForm = reactive<MessagePreference>({
    digg_notice_enabled: true,
    comment_notice_enabled: true,
    favor_notice_enabled: true,
    private_chat_notice_enabled: true,
  });

  function applyProfile(value: UserSelfDetail | null) {
    profile.value = value;
    if (!value) return;
    profileForm.username = value.username ?? "";
    profileForm.nickname = value.nickname ?? "";
    profileForm.avatar = value.avatar ?? "";
    profileForm.avatar_image_id = value.avatar_image_id ?? null;
    avatarDirty.value = false;
    profileForm.abstract = value.abstract ?? "";
    profileForm.like_tag_ids = [...(value.like_tag_ids ?? [])];
    profileForm.favorites_visibility = value.favorites_visibility ?? true;
    profileForm.followers_visibility = value.followers_visibility ?? true;
    profileForm.fans_visibility = value.fans_visibility ?? true;
    // 默认开启：老账号没有这条配置行时后端也按允许处理，前端不能显示成关闭。
    profileForm.stranger_msg_enabled = value.stranger_msg_enabled ?? true;
  }

  function applyPreference(value: MessagePreference | null) {
    preference.value = value;
    if (!value) return;
    preferenceForm.digg_notice_enabled = value.digg_notice_enabled ?? false;
    preferenceForm.comment_notice_enabled = value.comment_notice_enabled ?? false;
    preferenceForm.favor_notice_enabled = value.favor_notice_enabled ?? false;
    preferenceForm.private_chat_notice_enabled = value.private_chat_notice_enabled ?? false;
  }

  /** 并行拉取三路初始数据（ADR-0016 约束 22）。 */
  async function loadInitial() {
    const [detail, pref, tags] = await Promise.all([
      port.getSelfUserDetail(),
      port.getMessagePreference(),
      port.getTagOptions().catch(() => [] as OptionItem[]),
    ]);
    applyProfile(detail);
    applyPreference(pref);
    tagOptions.value = tags;
    return { profile: detail, preference: pref, tagOptions: tags };
  }

  async function refreshProfile() {
    const detail = await port.getSelfUserDetail();
    applyProfile(detail);
    return detail;
  }

  async function refreshPreference() {
    const pref = await port.getMessagePreference();
    applyPreference(pref);
    return pref;
  }

  const muteNoticeText = computed(() => muteNotice(profile.value?.mute_until ?? null));

  const enabledTagIdSet = computed(() => {
    const set = new Set<string>();
    for (const option of tagOptions.value ?? []) {
      const raw = option?.value;
      if (raw == null) continue;
      const id = String(raw).trim();
      if (!id) continue;
      set.add(id);
    }
    return set;
  });

  const currentEmail = computed(() => {
    const maybeProfileEmail = (profile.value as { email?: string } | null)?.email ?? "";
    const maybeAuthEmail = port.getAuthUserEmail?.() ?? "";
    for (const item of [maybeProfileEmail, maybeAuthEmail]) {
      const normalized = item.trim();
      if (normalized && normalized.includes("@")) {
        return normalized;
      }
    }
    return "";
  });

  const hasBoundEmail = computed(() => Boolean(currentEmail.value));
  const maskedEmailText = computed(() => maskEmail(currentEmail.value));

  const hasBoundPassword = computed(() => {
    const user = profile.value as { has_password?: boolean; password_bound?: boolean } | null;
    if (typeof user?.has_password === "boolean") {
      return user.has_password;
    }
    if (typeof user?.password_bound === "boolean") {
      return user.password_bound;
    }
    return true;
  });

  const maskedPasswordText = computed(() => (hasBoundPassword.value ? "******" : "******(未设置)"));

  const currentPhone = computed(() => {
    const user = profile.value as { phone?: string | null } | null;
    return (user?.phone ?? "").trim();
  });
  const hasBoundPhone = computed(() => currentPhone.value.length > 0);
  const maskedPhoneText = computed(() => maskPhone(currentPhone.value));

  async function saveProfile(): Promise<SettingsActionResult> {
    try {
      const trimmedAvatarImageId = (profileForm.avatar_image_id ?? "").trim();
      const hasAvatarImageId = Boolean(trimmedAvatarImageId);
      if (hasAvatarImageId && !/^\d+$/.test(trimmedAvatarImageId)) {
        return {
          ok: false,
          level: "error",
          message: "头像标识格式不合法，请重新上传头像后再保存。",
        };
      }

      const normalizedLikeTagIds = profileForm.like_tag_ids
        .map((id) => String(id).trim())
        .filter((id) => Boolean(id) && enabledTagIdSet.value.has(id));
      if (normalizedLikeTagIds.length !== profileForm.like_tag_ids.length) {
        profileForm.like_tag_ids = normalizedLikeTagIds;
        return {
          ok: false,
          level: "warning",
          message: "已自动移除不存在或停用的偏好标签，请确认后再次保存。",
        };
      }

      const payload = buildProfileUpdatePayload(
        {
          username: profileForm.username,
          nickname: profileForm.nickname,
          abstract: profileForm.abstract,
        },
        {
          likeTagIds: normalizedLikeTagIds,
          // 三种头像状态：上传了新图 → 传新标识；点过"移除" → null；否则不传（不改）。
          ...(hasAvatarImageId
            ? { avatarImageId: trimmedAvatarImageId }
            : avatarDirty.value
              ? { avatarImageId: null }
              : {}),
        },
      );

      await port.updateUserProfile(payload);
      await Promise.all([refreshProfile(), port.syncCurrentUser()]);
      avatarDirty.value = false;
      return { ok: true, message: "个人资料已更新" };
    } catch (error) {
      return { ok: false, level: "error", message: errorMessage(error, "保存资料失败") };
    }
  }

  async function saveVisibility(): Promise<SettingsActionResult> {
    try {
      await port.updateUserProfile(
        buildVisibilityUpdatePayload({
          favorites_visibility: profileForm.favorites_visibility,
          followers_visibility: profileForm.followers_visibility,
          fans_visibility: profileForm.fans_visibility,
        }),
      );
      await refreshProfile();
      return { ok: true, message: "可见性设置已更新" };
    } catch (error) {
      return { ok: false, level: "error", message: errorMessage(error, "保存可见性失败") };
    }
  }

  async function savePrivacy(): Promise<SettingsActionResult> {
    try {
      await port.updateUserProfile(buildPrivacyUpdatePayload(profileForm.stranger_msg_enabled));
      await refreshProfile();
      return { ok: true, message: "隐私设置已保存" };
    } catch (error) {
      return { ok: false, level: "error", message: errorMessage(error, "保存隐私设置失败") };
    }
  }

  async function savePreference(): Promise<SettingsActionResult> {
    try {
      await port.updateMessagePreference({ ...preferenceForm });
      await refreshPreference();
      return { ok: true, message: "消息偏好已保存" };
    } catch (error) {
      return { ok: false, level: "error", message: errorMessage(error, "保存消息偏好失败") };
    }
  }

  async function bindEmail(payload: {
    email_id: string;
    email_code: string;
  }): Promise<SettingsActionResult> {
    try {
      await port.bindUserEmail({
        email_id: payload.email_id,
        email_code: payload.email_code.trim(),
      });
      await Promise.all([refreshProfile(), port.syncCurrentUser()]);
      return { ok: true, message: "邮箱已绑定" };
    } catch (error) {
      return { ok: false, level: "error", message: errorMessage(error, "绑定邮箱失败") };
    }
  }

  async function bindUserPhone(payload: {
    phone: string;
    code: string;
  }): Promise<SettingsActionResult> {
    try {
      await port.bindPhone({
        phone: payload.phone.trim(),
        code: payload.code.trim(),
      });
      await Promise.all([refreshProfile(), port.syncCurrentUser()]);
      return { ok: true, message: "手机号已绑定" };
    } catch (error) {
      return { ok: false, level: "error", message: errorMessage(error, "绑定手机号失败") };
    }
  }

  async function updatePassword(payload: {
    old_password: string;
    new_password: string;
    phone: string;
    sms_code: string;
  }): Promise<SettingsActionResult> {
    try {
      let successMsg: string;
      if (hasBoundPassword.value) {
        await port.renewPasswordByEmail({
          old_password: payload.old_password,
          new_password: payload.new_password,
        });
        successMsg = "密码已更新，请留意旧登录态可能会失效";
      } else {
        const trimmedCode = payload.sms_code.trim();
        if (!trimmedCode) {
          return { ok: false, level: "warning", message: "请先输入短信验证码" };
        }
        await port.setAccountPassword({
          phone: payload.phone,
          code: trimmedCode,
          new_password: payload.new_password,
        });
        successMsg = "密码已设置，现在可以用「用户名 + 密码」登录";
      }
      await Promise.all([refreshProfile(), port.syncCurrentUser()]);
      return { ok: true, message: successMsg };
    } catch (error) {
      return {
        ok: false,
        level: "error",
        message: errorMessage(error, hasBoundPassword.value ? "更新密码失败" : "设置密码失败"),
      };
    }
  }

  return {
    profile,
    preference,
    tagOptions,
    avatarDirty,
    profileForm,
    preferenceForm,
    muteNoticeText,
    currentEmail,
    hasBoundEmail,
    maskedEmailText,
    hasBoundPassword,
    maskedPasswordText,
    currentPhone,
    hasBoundPhone,
    maskedPhoneText,
    loadInitial,
    refreshProfile,
    refreshPreference,
    saveProfile,
    saveVisibility,
    savePrivacy,
    savePreference,
    bindEmail,
    bindUserPhone,
    updatePassword,
  };
}
