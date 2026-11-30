import { computed, onScopeDispose, ref, watch } from "vue";
import { getImageCaptcha, type CaptchaProof, type ImageCaptcha } from "~/services/auth";

/**
 * 图形验证码的入口标识，与后端 `middleware.CaptchaScope*` 一一对应。
 *
 * 四个入口各自一个闸门（`captcha.captcha_login` 等），因为登录与发码被滥用的
 * 方式不同：发码烧钱（短信按条计费），登录被撞库。一刀切会让"只想给发码加验证码"
 * 做不到，而真的只想加一处时又只能整体关掉、连带拆掉另一处的防护。
 */
export type CaptchaGateScope = "login" | "email_verify" | "phone_verify" | "register";

/** 图形验证码的数据端口：生产默认接 siteStore + getImageCaptcha，单测可注入内存替身。 */
export interface CaptchaProofPort {
  isEnabled: () => boolean;
  fetchCaptcha: () => Promise<ImageCaptcha>;
}

function resolveSiteCaptchaEnabled(scope: CaptchaGateScope): boolean {
  const siteStore = useSiteStore();
  const required = siteStore.loginCapabilities?.captcha_required;
  if (!required) return false;
  switch (scope) {
    case "email_verify":
      return required.email_verify === true;
    case "phone_verify":
      return required.phone_verify === true;
    case "register":
      return required.register === true;
    default:
      return required.login === true;
  }
}

/**
 * 图形验证码的状态：图片、输入、以及"这次要不要带"。
 *
 * 密码登录（`PasswordLoginForm`）直接消费它；6 处发码流通过深模块
 * `useVerificationCodeFlow` 组合它，不再在调用方各自手写刷新与倒计时。
 *
 * 注意验证码是**一次性**的：存储层校验成功即删（`GETDEL`，ADR-0033），
 * 所以每次提交之后都要 `refresh()`，否则第二次一定失败。
 */
export function useCaptchaProof(scope: CaptchaGateScope = "login", port?: CaptchaProofPort) {
  const resolvedPort: CaptchaProofPort = port ?? {
    isEnabled: () => resolveSiteCaptchaEnabled(scope),
    fetchCaptcha: () => getImageCaptcha(),
  };

  const enabled = computed(() => resolvedPort.isEnabled());

  const image = ref("");
  const id = ref("");
  const code = ref("");
  const loading = ref(false);
  /** 有效期（秒），由后端回显：页面据此知道多久没操作就该主动换一张。 */
  const expireSeconds = ref(0);

  let expireTimer: ReturnType<typeof setTimeout> | undefined;
  function clearExpireTimer() {
    if (expireTimer) {
      clearTimeout(expireTimer);
      expireTimer = undefined;
    }
  }

  function scheduleExpireRefresh() {
    clearExpireTimer();
    if (!enabled.value || expireSeconds.value <= 0) {
      return;
    }
    // 留 5 秒安全余量（下限 10 秒），避免卡在过期那一刻提交旧图（ADR-0033 决策 8）。
    const delay = Math.max((expireSeconds.value - 5) * 1000, 10_000);
    expireTimer = setTimeout(() => void refresh(), delay);
  }

  async function refresh() {
    if (!enabled.value) {
      clearExpireTimer();
      image.value = "";
      id.value = "";
      code.value = "";
      expireSeconds.value = 0;
      return;
    }

    loading.value = true;
    try {
      const data = await resolvedPort.fetchCaptcha();
      image.value = data.base64;
      id.value = data.captcha_id;
      expireSeconds.value = Number(data.expire_seconds ?? 0) || 0;
      // 换了图，之前的输入作废：旧字母对应的是上一张图。
      code.value = "";
      scheduleExpireRefresh();
    } catch {
      // 这里不弹提示：该 composable 出现在多个表单里，弹窗会重复。
      // 取不到图时不带验证码提交，由服务端给出一次明确的错误。
      image.value = "";
      id.value = "";
    } finally {
      loading.value = false;
    }
  }

  // 站点配置是异步取回的：闸门一到位就去取图（没开时不会发请求）。
  watch(
    enabled,
    (on) => {
      if (on) {
        void refresh();
      } else {
        clearExpireTimer();
      }
    },
    { immediate: true },
  );

  onScopeDispose(clearExpireTimer);

  /** 该入口开了验证码但没填齐：本地先挡一道，省一次必然失败的请求。 */
  const missing = computed(() => enabled.value && (!id.value || !code.value.trim()));

  /** 要摊进请求体的字段；没开或没填齐时返回 undefined（不带这两个键）。 */
  function payload(): CaptchaProof | undefined {
    if (!enabled.value || !id.value) {
      return undefined;
    }
    const value = code.value.trim();
    if (!value) {
      return undefined;
    }
    return { captcha_id: id.value, captcha_code: value };
  }

  return { enabled, image, code, loading, missing, refresh, payload, expireSeconds };
}
