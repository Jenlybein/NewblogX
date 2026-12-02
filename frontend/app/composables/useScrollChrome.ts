import { computed, getCurrentInstance, getCurrentScope, onMounted, onScopeDispose, ref, watch, type Ref } from "vue";
import { useNuxtApp } from "#imports";

import {
  useMotionPreference,
  type UseMotionPreferenceOptions,
} from "~/composables/useMotionPreference";
import {
  SCROLL_CHROME_RESTING,
  nextScrollChromeState,
  type ScrollChromeState,
} from "~/utils/scrollChrome";

/** 页头滚动监听需要的最小目标接口（window 或测试注入的假对象）。 */
export interface ScrollChromeTarget {
  scrollY: number;
  addEventListener: (
    type: "scroll",
    listener: () => void,
    options?: { passive?: boolean },
  ) => void;
  removeEventListener: (type: "scroll", listener: () => void) => void;
}

export interface UseScrollChromeOptions {
  /** 滚动目标；缺省 window，SSR / 测试可注入（传 null 表示没有目标）。 */
  target?: ScrollChromeTarget | null;
  /** 转玻璃的阈值（px）。 */
  threshold?: number;
  /** 方向判定迟滞量（px）。 */
  delta?: number;
  /** 注入「减少动态」的 media（测试与 SSR 用）。 */
  motion?: UseMotionPreferenceOptions;
}

export interface ScrollChrome {
  /** 已滚动超过阈值：页头转玻璃。 */
  scrolled: Ref<boolean>;
  /** 下滚隐藏 / 上滚出现。 */
  hidden: Ref<boolean>;
  /** 是否启用（无滚动目标或「减少动态」时为 false）。 */
  enabled: Ref<boolean>;
  /** 手动同步一次（测试与首帧用）。 */
  sync: () => void;
  dispose: () => void;
}

function defaultTarget(): ScrollChromeTarget | null {
  if (typeof window === "undefined") return null;
  return window as unknown as ScrollChromeTarget;
}

/**
 * 吸顶页头的滚动方向 / 阈值接线（替代 ADR-0011 之前 layouts/default.vue 的
 * "页头不是 sticky"注释）。
 *
 * 判定逻辑在 utils/scrollChrome（纯函数 + 单测），这里只负责：监听 scroll、
 * 读 scrollY、把状态映射成 ref、在「减少动态」时整条链路不启用、销毁时摘监听。
 * 页头（AppHeader）是唯一的消费方；列表 / 卡片不许各自读 window.scrollY。
 */
export function useScrollChrome(options: UseScrollChromeOptions = {}): ScrollChrome {
  const target = options.target === undefined ? defaultTarget() : options.target;
  const { prefersReducedMotion, dispose: disposeMotion } = useMotionPreference(options.motion);

  const state = ref<ScrollChromeState>(SCROLL_CHROME_RESTING);
  const scrolled = computed(() => state.value.scrolled);
  const hidden = computed(() => state.value.hidden);

  /** 可写 ref：状态复位由下面的 sync watch 负责（系统切换减少动态时立刻归零）。 */
  const enabled = ref(Boolean(target) && !prefersReducedMotion.value);

  let lastScrollY = target ? Math.max(0, target.scrollY || 0) : 0;

  watch(
    prefersReducedMotion,
    (reduced) => {
      enabled.value = Boolean(target) && !reduced;
    },
    { flush: "sync" },
  );

  watch(
    enabled,
    (on) => {
      if (on) return;
      state.value = SCROLL_CHROME_RESTING;
      lastScrollY = target ? Math.max(0, target.scrollY || 0) : 0;
    },
    { flush: "sync" },
  );

  function sync() {
    if (!target || !enabled.value) {
      state.value = SCROLL_CHROME_RESTING;
      return;
    }

    const current = target.scrollY;
    state.value = nextScrollChromeState(state.value, lastScrollY, current, {
      threshold: options.threshold,
      delta: options.delta,
    });
    lastScrollY = Number.isFinite(current) && current > 0 ? current : 0;
  }

  target?.addEventListener("scroll", sync, { passive: true });
  // 首帧同步：若当前正处于 SSR 水合期（如浏览器自动恢复了非 0 的 scrollY），延迟到挂载后同步，
  // 防止客户端首帧比 SSR 多出 is-scrolled / glass-thin 类引发水合错配；非水合场景立即同步。
  const isHydrating = (() => {
    try {
      return Boolean(useNuxtApp().isHydrating);
    } catch {
      return false;
    }
  })();
  if (isHydrating && getCurrentInstance()) {
    onMounted(() => {
      sync();
    });
  } else {
    sync();
  }

  function dispose() {
    target?.removeEventListener("scroll", sync);
    disposeMotion();
  }

  if (getCurrentScope()) onScopeDispose(dispose);

  return { scrolled, hidden, enabled, sync, dispose };
}
