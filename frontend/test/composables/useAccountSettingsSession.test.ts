import { describe, expect, it } from "vitest";
import {
  useAccountSettingsSession,
  type AccountSettingsPort,
} from "~/composables/useAccountSettingsSession";
import type { MessagePreference, UserProfileUpdatePayload, UserSelfDetail } from "~/types/api";

function makeProfile(overrides: Partial<UserSelfDetail> = {}): UserSelfDetail {
  return {
    id: "1001",
    username: "reader",
    nickname: "读者甲",
    avatar: "https://cdn.example.com/a.png",
    avatar_image_id: "501",
    abstract: "hello",
    email: "alice@example.com",
    phone: "13800138000",
    has_password: true,
    like_tag_ids: ["10"],
    favorites_visibility: true,
    followers_visibility: true,
    fans_visibility: true,
    stranger_msg_enabled: true,
    mute_until: null,
    ...overrides,
  } as UserSelfDetail;
}

function makePreference(overrides: Partial<MessagePreference> = {}): MessagePreference {
  return {
    digg_notice_enabled: true,
    comment_notice_enabled: false,
    favor_notice_enabled: true,
    private_chat_notice_enabled: true,
    ...overrides,
  };
}

interface FakeSettingsHarness {
  profile: UserSelfDetail;
  preference: MessagePreference;
  tagOptions: Array<{ label: string; value: string }>;
  profileUpdates: UserProfileUpdatePayload[];
  preferenceUpdates: MessagePreference[];
  emailBinds: Array<{ email_id: string; email_code: string }>;
  phoneBinds: Array<{ phone: string; code: string }>;
  passwordRenews: Array<{ old_password: string; new_password: string }>;
  passwordSets: Array<{ phone: string; code: string; new_password: string }>;
  syncUserCalls: number;
  port: AccountSettingsPort;
}

function createFakePort(initialProfile = makeProfile()): FakeSettingsHarness {
  const harness: FakeSettingsHarness = {
    profile: initialProfile,
    preference: makePreference(),
    tagOptions: [
      { label: "Go", value: "10" },
      { label: "Vue", value: "11" },
    ],
    profileUpdates: [],
    preferenceUpdates: [],
    emailBinds: [],
    phoneBinds: [],
    passwordRenews: [],
    passwordSets: [],
    syncUserCalls: 0,
    port: {
      getSelfUserDetail: async () => ({ ...harness.profile }),
      getMessagePreference: async () => ({ ...harness.preference }),
      getTagOptions: async () => [...harness.tagOptions],
      updateUserProfile: async (payload) => {
        harness.profileUpdates.push(payload);
        harness.profile = { ...harness.profile, ...payload } as UserSelfDetail;
      },
      updateMessagePreference: async (payload) => {
        harness.preferenceUpdates.push(payload);
        harness.preference = { ...payload };
      },
      bindUserEmail: async (payload) => {
        harness.emailBinds.push(payload);
        harness.profile = { ...harness.profile, email: "bound@example.com" } as UserSelfDetail;
      },
      bindPhone: async (payload) => {
        harness.phoneBinds.push(payload);
        harness.profile = { ...harness.profile, phone: payload.phone } as UserSelfDetail;
      },
      renewPasswordByEmail: async (payload) => {
        harness.passwordRenews.push(payload);
      },
      setAccountPassword: async (payload) => {
        harness.passwordSets.push(payload);
        harness.profile = { ...harness.profile, has_password: true } as UserSelfDetail;
      },
      syncCurrentUser: async () => {
        harness.syncUserCalls += 1;
      },
    },
  };
  return harness;
}

describe("useAccountSettingsSession", () => {
  it("并行发起初始三路请求（ADR-0016 约束 22），不串行阻塞", async () => {
    const started: string[] = [];
    let resolveProfile!: (v: UserSelfDetail) => void;
    let resolvePref!: (v: MessagePreference) => void;
    let resolveTags!: (v: Array<{ label: string; value: string }>) => void;

    const fake = createFakePort();
    fake.port.getSelfUserDetail = () => {
      started.push("profile");
      return new Promise((r) => {
        resolveProfile = r;
      });
    };
    fake.port.getMessagePreference = () => {
      started.push("preference");
      return new Promise((r) => {
        resolvePref = r;
      });
    };
    fake.port.getTagOptions = () => {
      started.push("tags");
      return new Promise((r) => {
        resolveTags = r;
      });
    };

    const session = useAccountSettingsSession({ port: fake.port });
    const pending = session.loadInitial();

    // 在任何一个请求 resolve 之前，三个请求必须已经同时发出
    expect(started).toEqual(["profile", "preference", "tags"]);

    resolveProfile(makeProfile());
    resolvePref(makePreference());
    resolveTags([{ label: "Go", value: "10" }]);
    await pending;

    expect(session.profileForm.nickname).toBe("读者甲");
    expect(session.preferenceForm.comment_notice_enabled).toBe(false);
    expect(session.tagOptions.value).toEqual([{ label: "Go", value: "10" }]);
  });

  it("标签选项加载失败时降级为空数组，不阻塞资料与偏好初始化", async () => {
    const fake = createFakePort();
    fake.port.getTagOptions = async () => {
      throw new Error("tag service down");
    };

    const session = useAccountSettingsSession({ port: fake.port });
    await session.loadInitial();

    expect(session.profileForm.username).toBe("reader");
    expect(session.tagOptions.value).toEqual([]);
  });

  it("保存资料 / 保存可见性 / 保存隐私提交严格互斥的字段，互不覆盖", async () => {
    const fake = createFakePort();
    const session = useAccountSettingsSession({ port: fake.port });
    await session.loadInitial();

    // 先改资料
    session.profileForm.nickname = "新昵称";
    session.profileForm.favorites_visibility = false;
    session.profileForm.stranger_msg_enabled = false;

    const profileRes = await session.saveProfile();
    expect(profileRes).toEqual({ ok: true, message: "个人资料已更新" });
    expect(fake.profileUpdates[0]).toEqual({
      username: "reader",
      nickname: "新昵称",
      abstract: "hello",
      like_tag_ids: ["10"],
      avatar_image_id: "501",
    });
    expect("favorites_visibility" in fake.profileUpdates[0]!).toBe(false);
    expect("stranger_msg_enabled" in fake.profileUpdates[0]!).toBe(false);
    expect(fake.syncUserCalls).toBe(1);

    // 再保存可见性
    session.profileForm.favorites_visibility = false;
    const visRes = await session.saveVisibility();
    expect(visRes).toEqual({ ok: true, message: "可见性设置已更新" });
    expect(fake.profileUpdates[1]).toEqual({
      favorites_visibility: false,
      followers_visibility: true,
      fans_visibility: true,
    });
    expect("nickname" in fake.profileUpdates[1]!).toBe(false);

    // 再保存隐私
    session.profileForm.stranger_msg_enabled = false;
    const privacyRes = await session.savePrivacy();
    expect(privacyRes).toEqual({ ok: true, message: "隐私设置已保存" });
    expect(fake.profileUpdates[2]).toEqual({ stranger_msg_enabled: false });
    expect("favorites_visibility" in fake.profileUpdates[2]!).toBe(false);
  });

  it("saveProfile 自动剔除失效标签并提示确认，且拦截非法 avatar_image_id", async () => {
    const fake = createFakePort();
    const session = useAccountSettingsSession({ port: fake.port });
    await session.loadInitial();

    session.profileForm.avatar_image_id = "bad-id";
    const badAvatar = await session.saveProfile();
    expect(badAvatar).toMatchObject({ ok: false, level: "error" });
    expect(fake.profileUpdates).toHaveLength(0);

    session.profileForm.avatar_image_id = "501";
    session.profileForm.like_tag_ids = ["10", "999-disabled"];
    const pruned = await session.saveProfile();
    expect(pruned).toMatchObject({ ok: false, level: "warning" });
    expect(session.profileForm.like_tag_ids).toEqual(["10"]);
    expect(fake.profileUpdates).toHaveLength(0);
  });

  it("绑定邮箱 / 绑定手机 / 首次设密码与修改密码 状态机迁移正确", async () => {
    const fake = createFakePort(
      makeProfile({
        email: "",
        phone: "",
        has_password: false,
      }),
    );
    const session = useAccountSettingsSession({ port: fake.port });
    await session.loadInitial();

    expect(session.hasBoundEmail.value).toBe(false);
    expect(session.hasBoundPhone.value).toBe(false);
    expect(session.hasBoundPassword.value).toBe(false);

    // 绑定邮箱
    const emailRes = await session.bindEmail({ email_id: "eid-1", email_code: "123456" });
    expect(emailRes).toEqual({ ok: true, message: "邮箱已绑定" });
    expect(session.hasBoundEmail.value).toBe(true);
    expect(session.maskedEmailText.value).toBe("bo******@example.com");

    // 绑定手机
    const phoneRes = await session.bindUserPhone({ phone: "13912345678", code: "654321" });
    expect(phoneRes).toEqual({ ok: true, message: "手机号已绑定" });
    expect(session.hasBoundPhone.value).toBe(true);
    expect(session.maskedPhoneText.value).toBe("139****5678");

    // 首次设密码：缺短信码拦截
    const missingSms = await session.updatePassword({
      old_password: "",
      new_password: "new-password-1",
      phone: "13912345678",
      sms_code: "   ",
    });
    expect(missingSms).toMatchObject({ ok: false, level: "warning" });
    expect(fake.passwordSets).toHaveLength(0);

    // 首次设密码成功 → hasBoundPassword 翻转为 true
    const setPwdRes = await session.updatePassword({
      old_password: "",
      new_password: "new-password-1",
      phone: "13912345678",
      sms_code: "888888",
    });
    expect(setPwdRes.ok).toBe(true);
    expect(fake.passwordSets).toHaveLength(1);
    expect(session.hasBoundPassword.value).toBe(true);

    // 已有密码后走修改密码通道
    const renewRes = await session.updatePassword({
      old_password: "new-password-1",
      new_password: "new-password-2",
      phone: "13912345678",
      sms_code: "",
    });
    expect(renewRes.ok).toBe(true);
    expect(fake.passwordRenews).toEqual([
      { old_password: "new-password-1", new_password: "new-password-2" },
    ]);
  });
});
