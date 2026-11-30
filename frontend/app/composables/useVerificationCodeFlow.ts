import { computed, onScopeDispose, ref } from "vue";
import {
  sendEmailCode,
  sendSmsCode,
  type CaptchaProof,
  type EmailCodePurpose,
  type ImageCaptcha,
  type SmsCodePurpose,
} from "~/services/auth";
import { errorMessage } from "~/utils/errorMessage";
import { useCaptchaProof, type CaptchaGateScope } from "~/composables/useCaptchaProof";

/** 验证码按钮的默认锁定时间（秒），与后端发码限流窗口对齐。 */
const DEFAULT_COUNTDOWN_SECONDS = 60;

/** 与后端 domain.ValidatePhone 同一形状：11 位、1 开头、第二位 3-9。 */
export const PHONE_PATTERN = /^1[3-9]\d{9}$/;

/** 基础邮箱格式校验，与表单校验保持一致口径（具体有效性仍由服务端兜底）。 */
const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

export function isValidPhone(value: string): boolean {
  return PHONE_PATTERN.test(value.trim());
}

export function isValidEmail(value: string): boolean {
  return EMAIL_PATTERN.test(value.trim());
}

/**
 * 发码流的窄传输端口：生产默认接 `$api` 服务函数，单测可注入内存替身。
 */
export interface VerificationCodeTransport {
  isCaptchaEnabled: (scope: CaptchaGateScope) => boolean;
  fetchCaptcha: () => Promise<ImageCaptcha>;
  sendEmailCode: (payload: {
    email: string;
    purpose: EmailCodePurpose;
    captcha?: CaptchaProof;
  }) => Promise<{ id: string }>;
  sendSmsCode: (payload: {
    phone: string;
    purpose: SmsCodePurpose;
    captcha?: CaptchaProof;
  }) => Promise<unknown>;
}

export type VerificationCodeFlowOptions =
  | {
      channel: "email";
      purpose: EmailCodePurpose;
      captchaScope: CaptchaGateScope;
      countdownSeconds?: number;
      transport?: VerificationCodeTransport;
    }
  | {
      channel: "sms";
      purpose: SmsCodePurpose;
      captchaScope?: CaptchaGateScope;
      countdownSeconds?: number;
      transport?: VerificationCodeTransport;
    };

export type VerificationSendResult =
  | { ok: true; emailId: string }
  | {
      ok: false;
      reason: "busy" | "invalid_target" | "missing_captcha" | "failed";
      message: string;
      error?: unknown;
    };

/**
 * 读者站验证码发送流深模块：收口 6 处发码调用点（邮箱登录 / 邮箱注册 / 手机登录 /
 * 设置页绑定邮箱 / 绑定手机 / 首次设密码）的全部协调逻辑：
 * - 目标格式校验（手机号 / 邮箱单一事实源）
 * - 图形验证码生命周期、过期自动换图与缺码拦截
 * - 倒计时锁定与并发发码防抖
 * - 邮箱发码的 `email_id` 追踪
 * - **`finally` 强制刷新一次性图形码**（ADR-0033 `GETDEL` 语义，成功失败都不可能漏刷）
 */
export function useVerificationCodeFlow(options: VerificationCodeFlowOptions) {
  const scope: CaptchaGateScope =
    options.channel === "email" ? options.captchaScope : (options.captchaScope ?? "phone_verify");
  const countdownSeconds = options.countdownSeconds ?? DEFAULT_COUNTDOWN_SECONDS;

  const captcha = options.transport
    ? useCaptchaProof(scope, {
        isEnabled: () => options.transport!.isCaptchaEnabled(scope),
        fetchCaptcha: () => options.transport!.fetchCaptcha(),
      })
    : useCaptchaProof(scope);

  const emailId = ref("");
  const sending = ref(false);
  const remaining = ref(0);
  let timer: ReturnType<typeof setInterval> | null = null;

  function stopCountdown() {
    if (timer) {
      clearInterval(timer);
      timer = null;
    }
  }

  function startCountdown() {
    stopCountdown();
    remaining.value = countdownSeconds;
    timer = setInterval(() => {
      remaining.value -= 1;
      if (remaining.value <= 0) {
        remaining.value = 0;
        stopCountdown();
      }
    }, 1000);
  }

  onScopeDispose(stopCountdown);

  const counting = computed(() => remaining.value > 0);
  const sendDisabled = computed(() => counting.value || sending.value);
  const sendLabel = computed(() => (remaining.value > 0 ? `${remaining.value}s` : "发送验证码"));

  async function send(rawTarget: string): Promise<VerificationSendResult> {
    if (sendDisabled.value) {
      return { ok: false, reason: "busy", message: "" };
    }

    const target = rawTarget.trim();
    if (options.channel === "email") {
      if (!isValidEmail(target)) {
        return {
          ok: false,
          reason: "invalid_target",
          message: target ? "请输入有效邮箱" : "请先输入邮箱",
        };
      }
    } else if (!isValidPhone(target)) {
      return {
        ok: false,
        reason: "invalid_target",
        message: "请输入 11 位手机号",
      };
    }

    if (captcha.missing.value) {
      return {
        ok: false,
        reason: "missing_captcha",
        message: "请输入图形验证码",
      };
    }

    sending.value = true;
    try {
      const proof = captcha.payload();
      if (options.channel === "email") {
        const sendFn = options.transport?.sendEmailCode ?? sendEmailCode;
        const payload = await sendFn({
          email: target,
          purpose: options.purpose,
          captcha: proof,
        });
        emailId.value = payload.id;
      } else {
        const sendFn = options.transport?.sendSmsCode ?? sendSmsCode;
        await sendFn({
          phone: target,
          purpose: options.purpose,
          captcha: proof,
        });
      }
      startCountdown();
      return { ok: true, emailId: emailId.value };
    } catch (error) {
      return {
        ok: false,
        reason: "failed",
        message: errorMessage(error, "发送失败"),
        error,
      };
    } finally {
      sending.value = false;
      // 图形码后端为一次性 GETDEL（ADR-0033）：无论发送成功或失败都必须换新图，
      // 放在 finally 里让调用方结构上不可能遗漏。
      if (captcha.enabled.value) {
        void captcha.refresh();
      }
    }
  }

  /** 重新打开弹窗或切换账号时归零状态；可按需主动刷新图形码。 */
  function reset(resetOptions: { refreshCaptcha?: boolean } = {}) {
    stopCountdown();
    remaining.value = 0;
    emailId.value = "";
    captcha.code.value = "";
    if (resetOptions.refreshCaptcha && captcha.enabled.value) {
      void captcha.refresh();
    }
  }

  return {
    emailId,
    sending,
    remaining,
    counting,
    sendDisabled,
    sendLabel,
    captcha: {
      enabled: captcha.enabled,
      image: captcha.image,
      code: captcha.code,
      loading: captcha.loading,
      missing: captcha.missing,
      expireSeconds: captcha.expireSeconds,
      refresh: captcha.refresh,
    },
    send,
    reset,
  };
}
