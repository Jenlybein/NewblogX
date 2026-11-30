import { describe, expect, it, vi } from "vitest";

import {
  buildPrivacyUpdatePayload,
  buildProfileUpdatePayload,
  buildVisibilityUpdatePayload,
  maskEmail,
  maskPhone,
  notifySettingsResult,
  resolveSettingsSection,
  type ProfileFormForUpdate,
} from "~/utils/studioSettings";

/**
 * 账号设置页三条 `PUT /api/users/info` 路径的载荷严格互斥：
 * - 个人资料卡（buildProfileUpdatePayload）：只提交 username / nickname / abstract / like_tag_ids / avatar_image_id
 * - 可见性卡（buildVisibilityUpdatePayload）：只提交 favorites_visibility / followers_visibility / fans_visibility
 * - 隐私卡（buildPrivacyUpdatePayload）：只提交 stranger_msg_enabled
 */

const form: ProfileFormForUpdate = {
  username: "  reader  ",
  nickname: " 读者 ",
  abstract: " 简介 ",
};

describe("buildProfileUpdatePayload：保存资料与可见性/隐私字段严格互斥", () => {
  it("载荷里不含 stranger_msg_enabled 与三个 visibility 字段（修复 Live Bug 3）", () => {
    const payload = buildProfileUpdatePayload(form, { likeTagIds: ["10", "11"] });
    const keys = Object.keys(payload);

    expect(keys).not.toContain("stranger_msg_enabled");
    expect(keys).not.toContain("favorites_visibility");
    expect(keys).not.toContain("followers_visibility");
    expect(keys).not.toContain("fans_visibility");
  });

  it("资料字段照常提交：去空白、空串变 null、标签原样带过", () => {
    const payload = buildProfileUpdatePayload(form, { likeTagIds: ["10", "11"] });

    expect(payload).toEqual({
      username: "reader",
      nickname: "读者",
      abstract: "简介",
      like_tag_ids: ["10", "11"],
    });
  });

  it("空白资料回落成 null（后端把 null 当「不设置」）", () => {
    const payload = buildProfileUpdatePayload(
      { username: "", nickname: "   ", abstract: "" },
      { likeTagIds: [] },
    );

    expect(payload.username).toBeNull();
    expect(payload.nickname).toBeNull();
    expect(payload.abstract).toBeNull();
  });

  it("头像三态：undefined = 不改（不传字段）；null = 移除；字符串 = 新图", () => {
    const unchanged = buildProfileUpdatePayload(form, { likeTagIds: [] });
    expect("avatar_image_id" in unchanged).toBe(false);

    const removed = buildProfileUpdatePayload(form, { likeTagIds: [], avatarImageId: null });
    expect(removed.avatar_image_id).toBeNull();

    const replaced = buildProfileUpdatePayload(form, { likeTagIds: [], avatarImageId: "9001" });
    expect(replaced.avatar_image_id).toBe("9001");
  });
});

describe("buildVisibilityUpdatePayload 与 buildPrivacyUpdatePayload 严格互斥", () => {
  it("可见性载荷只含三个 visibility 键，不夹带资料或隐私键", () => {
    const payload = buildVisibilityUpdatePayload({
      favorites_visibility: false,
      followers_visibility: true,
      fans_visibility: false,
    });
    expect(payload).toEqual({
      favorites_visibility: false,
      followers_visibility: true,
      fans_visibility: false,
    });
    expect(Object.keys(payload).sort()).toEqual([
      "fans_visibility",
      "favorites_visibility",
      "followers_visibility",
    ]);
  });

  it("隐私载荷只含 stranger_msg_enabled 一个键", () => {
    expect(buildPrivacyUpdatePayload(true)).toEqual({ stranger_msg_enabled: true });
    expect(buildPrivacyUpdatePayload(false)).toEqual({ stranger_msg_enabled: false });
    expect(Object.keys(buildPrivacyUpdatePayload(false))).toEqual(["stranger_msg_enabled"]);
  });

  it("三个 builder 的字段集合两两交集为空", () => {
    const profileKeys = new Set(Object.keys(buildProfileUpdatePayload(form, { likeTagIds: [], avatarImageId: "1" })));
    const visibilityKeys = new Set(
      Object.keys(
        buildVisibilityUpdatePayload({
          favorites_visibility: true,
          followers_visibility: true,
          fans_visibility: true,
        }),
      ),
    );
    const privacyKeys = new Set(Object.keys(buildPrivacyUpdatePayload(true)));

    for (const k of visibilityKeys) {
      expect(profileKeys.has(k)).toBe(false);
      expect(privacyKeys.has(k)).toBe(false);
    }
    for (const k of privacyKeys) {
      expect(profileKeys.has(k)).toBe(false);
    }
  });
});

describe("账号设置辅助函数：脱敏与分栏解析", () => {
  it("maskEmail / maskPhone 按约定格式化", () => {
    expect(maskEmail("")).toBe("********(填入真实邮箱)");
    expect(maskEmail("alice@example.com")).toBe("al******@example.com");
    expect(maskEmail("a@example.com")).toBe("a******@example.com");

    expect(maskPhone("")).toBe("********(未绑定)");
    expect(maskPhone("13800138000")).toBe("138****8000");
    expect(maskPhone("12345")).toBe("***");
  });

  it("resolveSettingsSection 对未知分栏回落 profile", () => {
    expect(resolveSettingsSection("security")).toBe("security");
    expect(resolveSettingsSection("moderation")).toBe("moderation");
    expect(resolveSettingsSection("unknown")).toBe("profile");
    expect(resolveSettingsSection(undefined)).toBe("profile");
  });

  it("notifySettingsResult 按成功 / 警告 / 错误分别分发到对应消息方法", () => {
    const notifier = {
      success: vi.fn(),
      warning: vi.fn(),
      error: vi.fn(),
    };

    notifySettingsResult(notifier, { ok: true, message: "保存成功" });
    notifySettingsResult(notifier, { ok: false, level: "warning", message: "请先补全字段" });
    notifySettingsResult(notifier, { ok: false, level: "error", message: "网络异常" });

    expect(notifier.success).toHaveBeenCalledTimes(1);
    expect(notifier.success).toHaveBeenCalledWith("保存成功");
    expect(notifier.warning).toHaveBeenCalledTimes(1);
    expect(notifier.warning).toHaveBeenCalledWith("请先补全字段");
    expect(notifier.error).toHaveBeenCalledTimes(1);
    expect(notifier.error).toHaveBeenCalledWith("网络异常");
  });
});
