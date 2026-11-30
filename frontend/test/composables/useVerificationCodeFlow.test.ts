import { effectScope, nextTick, ref } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  isValidEmail,
  isValidPhone,
  useVerificationCodeFlow,
  type VerificationCodeTransport,
} from "~/composables/useVerificationCodeFlow";
import type { CaptchaProof, EmailCodePurpose, SmsCodePurpose } from "~/services/auth";

interface FakeTransportHarness {
  captchaEnabled: ReturnType<typeof ref<boolean>>;
  fetchCaptchaCalls: number;
  emailSends: Array<{ email: string; purpose: EmailCodePurpose; captcha?: CaptchaProof }>;
  smsSends: Array<{ phone: string; purpose: SmsCodePurpose; captcha?: CaptchaProof }>;
  nextEmailResult: () => Promise<{ id: string }>;
  nextSmsResult: () => Promise<unknown>;
  nextCaptchaExpireSeconds: number;
  transport: VerificationCodeTransport;
}

function createFakeTransport(initialCaptchaEnabled = true): FakeTransportHarness {
  const captchaEnabled = ref(initialCaptchaEnabled);
  const harness: FakeTransportHarness = {
    captchaEnabled,
    fetchCaptchaCalls: 0,
    emailSends: [],
    smsSends: [],
    nextEmailResult: async () => ({ id: "email-id-1" }),
    nextSmsResult: async () => ({}),
    nextCaptchaExpireSeconds: 120,
    transport: {
      isCaptchaEnabled: () => captchaEnabled.value,
      fetchCaptcha: async () => {
        harness.fetchCaptchaCalls += 1;
        return {
          captcha_id: `cap-${harness.fetchCaptchaCalls}`,
          base64: `data:image/png;base64,img-${harness.fetchCaptchaCalls}`,
          expire_seconds: harness.nextCaptchaExpireSeconds,
        };
      },
      sendEmailCode: async (payload) => {
        harness.emailSends.push(payload);
        return harness.nextEmailResult();
      },
      sendSmsCode: async (payload) => {
        harness.smsSends.push(payload);
        return harness.nextSmsResult();
      },
    },
  };
  return harness;
}

async function flushMicrotasks() {
  await Promise.resolve();
  await Promise.resolve();
  await nextTick();
}

describe("verification target helpers", () => {
  it("校验手机号与邮箱格式（单一事实源）", () => {
    expect(isValidPhone("13800138000")).toBe(true);
    expect(isValidPhone(" 19912345678 ")).toBe(true);
    expect(isValidPhone("12800138000")).toBe(false);
    expect(isValidPhone("1380013800")).toBe(false);
    expect(isValidPhone("")).toBe(false);

    expect(isValidEmail("reader@example.com")).toBe(true);
    expect(isValidEmail("  user+tag@sub.example.org ")).toBe(true);
    expect(isValidEmail("not-an-email")).toBe(false);
    expect(isValidEmail("a@b")).toBe(false);
    expect(isValidEmail("")).toBe(false);
  });
});

describe("useVerificationCodeFlow", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("图形码关闭时直接发码、记录 emailId 并启动倒计时锁定", async () => {
    const fake = createFakeTransport(false);
    const scope = effectScope();
    const flow = scope.run(() =>
      useVerificationCodeFlow({
        channel: "email",
        purpose: "login",
        captchaScope: "email_verify",
        countdownSeconds: 30,
        transport: fake.transport,
      }),
    )!;

    await flushMicrotasks();
    expect(fake.fetchCaptchaCalls).toBe(0);
    expect(flow.captcha.enabled.value).toBe(false);

    const res = await flow.send("  reader@example.com ");
    expect(res).toEqual({ ok: true, emailId: "email-id-1" });
    expect(flow.emailId.value).toBe("email-id-1");
    expect(fake.emailSends).toEqual([
      { email: "reader@example.com", purpose: "login", captcha: undefined },
    ]);
    expect(flow.counting.value).toBe(true);
    expect(flow.sendDisabled.value).toBe(true);
    expect(flow.sendLabel.value).toBe("30s");

    // 倒计时期间再次发送被拦截（防止连续刷码）
    const blocked = await flow.send("reader@example.com");
    expect(blocked).toMatchObject({ ok: false, reason: "busy" });
    expect(fake.emailSends).toHaveLength(1);

    vi.advanceTimersByTime(30_000);
    expect(flow.counting.value).toBe(false);
    expect(flow.sendLabel.value).toBe("发送验证码");
    scope.stop();
  });

  it("图形码开启时：缺码短路；发码成功与失败都必须在 finally 刷新图形码（修复 Live Bug 1）", async () => {
    const fake = createFakeTransport(true);
    const scope = effectScope();
    const flow = scope.run(() =>
      useVerificationCodeFlow({
        channel: "sms",
        purpose: "login",
        captchaScope: "phone_verify",
        transport: fake.transport,
      }),
    )!;

    await flushMicrotasks();
    expect(fake.fetchCaptchaCalls).toBe(1);
    expect(flow.captcha.image.value).toContain("img-1");

    // 没填图形码直接短路，不发短信也不刷图
    const missingRes = await flow.send("13800138000");
    expect(missingRes).toMatchObject({ ok: false, reason: "missing_captcha" });
    expect(fake.smsSends).toHaveLength(0);
    expect(fake.fetchCaptchaCalls).toBe(1);

    // 失败场景：后端报错后仍必须刷新一次性图形码（避免旧图卡死界面）
    flow.captcha.code.value = "ABCD";
    fake.nextSmsResult = async () => {
      throw new Error("短信频率受限");
    };
    const failRes = await flow.send("13800138000");
    await flushMicrotasks();
    expect(failRes).toMatchObject({ ok: false, reason: "failed", message: "短信频率受限" });
    expect(flow.counting.value).toBe(false);
    expect(fake.fetchCaptchaCalls).toBe(2);
    expect(flow.captcha.code.value).toBe("");

    // 成功场景：发送成功且刷新图形码 + 启动倒计时
    flow.captcha.code.value = "EFGH";
    fake.nextSmsResult = async () => ({});
    const okRes = await flow.send("13800138000");
    await flushMicrotasks();
    expect(okRes).toEqual({ ok: true, emailId: "" });
    expect(fake.smsSends[1]).toEqual({
      phone: "13800138000",
      purpose: "login",
      captcha: { captcha_id: "cap-2", captcha_code: "EFGH" },
    });
    expect(flow.counting.value).toBe(true);
    expect(fake.fetchCaptchaCalls).toBe(3);
    scope.stop();
  });

  it("非法邮箱或非法手机号短路：不发请求、不刷图、不启动倒计时", async () => {
    const fake = createFakeTransport(true);
    const scope = effectScope();
    const emailFlow = scope.run(() =>
      useVerificationCodeFlow({
        channel: "email",
        purpose: "bindEmail",
        captchaScope: "email_verify",
        transport: fake.transport,
      }),
    )!;
    const smsFlow = scope.run(() =>
      useVerificationCodeFlow({
        channel: "sms",
        purpose: "passwordProof",
        captchaScope: "phone_verify",
        transport: fake.transport,
      }),
    )!;

    await flushMicrotasks();
    const beforeCalls = fake.fetchCaptchaCalls;

    expect(await emailFlow.send("")).toMatchObject({ ok: false, reason: "invalid_target" });
    expect(await emailFlow.send("bad-email")).toMatchObject({ ok: false, reason: "invalid_target" });
    expect(await smsFlow.send("12345")).toMatchObject({ ok: false, reason: "invalid_target" });
    expect(fake.emailSends).toHaveLength(0);
    expect(fake.smsSends).toHaveLength(0);
    expect(fake.fetchCaptchaCalls).toBe(beforeCalls);
    expect(emailFlow.counting.value).toBe(false);
    expect(smsFlow.counting.value).toBe(false);
    scope.stop();
  });

  it("reset({ refreshCaptcha: true }) 清空倒计时/emailId/输入并主动换图（修复 Live Bug 2）", async () => {
    const fake = createFakeTransport(true);
    const scope = effectScope();
    const flow = scope.run(() =>
      useVerificationCodeFlow({
        channel: "email",
        purpose: "bindEmail",
        captchaScope: "email_verify",
        transport: fake.transport,
      }),
    )!;

    await flushMicrotasks();
    flow.captcha.code.value = "1234";
    await flow.send("new@example.com");
    await flushMicrotasks();
    expect(flow.emailId.value).toBe("email-id-1");
    expect(flow.counting.value).toBe(true);
    const callsBeforeReset = fake.fetchCaptchaCalls;

    flow.reset({ refreshCaptcha: true });
    await flushMicrotasks();
    expect(flow.emailId.value).toBe("");
    expect(flow.counting.value).toBe(false);
    expect(flow.remaining.value).toBe(0);
    expect(flow.captcha.code.value).toBe("");
    expect(fake.fetchCaptchaCalls).toBe(callsBeforeReset + 1);
    scope.stop();
  });

  it("按后端 expire_seconds - 5s（下限 10s）自动换图，且销毁作用域后停止定时器", async () => {
    const fake = createFakeTransport(true);
    fake.nextCaptchaExpireSeconds = 20;
    const scope = effectScope();
    scope.run(() =>
      useVerificationCodeFlow({
        channel: "email",
        purpose: "register",
        captchaScope: "register",
        transport: fake.transport,
      }),
    );

    await flushMicrotasks();
    expect(fake.fetchCaptchaCalls).toBe(1);

    // 20 - 5 = 15s
    vi.advanceTimersByTime(14_999);
    await flushMicrotasks();
    expect(fake.fetchCaptchaCalls).toBe(1);

    vi.advanceTimersByTime(1);
    await flushMicrotasks();
    expect(fake.fetchCaptchaCalls).toBe(2);

    scope.stop();
    vi.advanceTimersByTime(60_000);
    await flushMicrotasks();
    expect(fake.fetchCaptchaCalls).toBe(2);
  });
});
