import { computed, onScopeDispose, ref, shallowRef } from "vue";
import { defineStore } from "pinia";
import { useNuxtApp } from "#imports";
import type { ThemeMode } from "~/types/api";
import { THEME_COOKIE_NAME, THEME_MEDIA_QUERY, resolveThemeMode } from "~/utils/themePreference";

export const useUiStore = defineStore("ui", () => {
  /**
   * cookie 的默认值**必须是 null（"没选过"）**。
   *
   * 历史上默认写成 "light"，于是永远分不清"用户选了浅色"与"从没选过"，
   * 首次访问也就无法跟随系统偏好（issue #12 的第一条验收）。
   * 名字沿用 `blogx-theme`：改名会让老用户已保存的选择作废。
   */
  const themeCookie = useCookie<ThemeMode | null>(THEME_COOKIE_NAME, {
    default: () => null,
  });

  const authModalOpen = shallowRef(false);

  /** 系统偏好只在浏览器里可读；SSR 时保持 false，水合完成后由首屏脚本与挂载钩子对齐。 */
  const systemPrefersDark = ref(false);
  /**
   * 30s 匿名 SSR 缓存（`server/plugins/ssrAnonymousCache.ts`）按 URL 键共享整页 HTML，
   * 不按 Cookie 分桶（ADR-0016 约束 3）。若 SSR 或客户端水合首帧直接读取 `blogx-theme` cookie，
   * 暗色 cookie 访问者命中浅色缓存 HTML（或反之）会立即触发 `themeRootClass` / 主题切换按钮图标 /
   * Naive UI `NConfigProvider` 水合错配。
   * 因此 SSR 与水合首帧统一按浅色基线渲染（首屏防闪白已由 `<head>` 前置脚本 `jelly-theme-init`
   * 在绘制前同步钉好 `<html>` 类与 `theme-color`），客户端在 `<Suspense>` 水合彻底完成
   * （`app:suspense:resolve`）后再对齐 cookie 与系统偏好。
   */
  const clientThemeReady = ref(!import.meta.server);

  if (!import.meta.server) {
    interface HydratingNuxtAppLike {
      isHydrating?: boolean;
      hook?: (name: string, fn: () => void) => unknown;
      hooks?: { hookOnce?: (name: string, fn: () => void) => unknown };
    }

    let nuxtApp: HydratingNuxtAppLike | null;
    try {
      nuxtApp = useNuxtApp() as HydratingNuxtAppLike;
    } catch {
      nuxtApp = null;
    }

    const query =
      typeof window !== "undefined" && typeof window.matchMedia === "function"
        ? window.matchMedia(THEME_MEDIA_QUERY)
        : null;

    const syncClientTheme = () => {
      clientThemeReady.value = true;
      if (query) {
        systemPrefersDark.value = query.matches;
      }
    };

    const canDeferUntilSuspenseResolve =
      typeof nuxtApp?.hooks?.hookOnce === "function" || typeof nuxtApp?.hook === "function";

    if (nuxtApp?.isHydrating && canDeferUntilSuspenseResolve) {
      // 必须等 `app:suspense:resolve` 而不能用 `app:mounted`：
      // 首页与文章页含顶层 `await`，`entry.js` 在 `vueApp.mount()` 返回后立即触发 `app:mounted`，
      // 此时 `<Suspense>` 尚未水合页头与页面组件；若提前切到暗色会直接触发水合错配。
      clientThemeReady.value = false;
      if (typeof nuxtApp.hooks?.hookOnce === "function") {
        nuxtApp.hooks.hookOnce("app:suspense:resolve", syncClientTheme);
      } else if (typeof nuxtApp.hook === "function") {
        let settled = false;
        nuxtApp.hook("app:suspense:resolve", () => {
          if (settled) return;
          settled = true;
          syncClientTheme();
        });
      }
    } else {
      syncClientTheme();
    }

    if (query) {
      const onSystemChange = (event: MediaQueryListEvent) => {
        systemPrefersDark.value = event.matches;
      };
      query.addEventListener("change", onSystemChange);
      onScopeDispose(() => query.removeEventListener("change", onSystemChange));
    }
  }

  /**
   * 最终主题：用户选择（cookie）优先；没有选择时跟随系统；两者都没有才兜底浅色。
   * SSR 与客户端水合首帧统一以浅色为基线，确保 30s 匿名 SSR 缓存不因访问者主题 cookie 污染或错配。
   * 只读：写入口是 `setTheme` / `toggleTheme`（保证"此后以用户选择为准"）。
   */
  const theme = computed<ThemeMode>(() =>
    resolveThemeMode({
      cookie: clientThemeReady.value ? themeCookie.value : null,
      systemPrefersDark: systemPrefersDark.value,
    }),
  );

  function setTheme(next: ThemeMode | "system") {
    clientThemeReady.value = true;
    if (next === "system") {
      themeCookie.value = null;
      return;
    }
    themeCookie.value = next;
  }

  /** 清除显式主题选择，恢复跟随系统 prefers-color-scheme。 */
  function resetThemePreference() {
    clientThemeReady.value = true;
    themeCookie.value = null;
  }

  function openAuthModal() {
    authModalOpen.value = true;
  }

  function closeAuthModal() {
    authModalOpen.value = false;
  }

  function toggleTheme() {
    setTheme(theme.value === "dark" ? "light" : "dark");
  }

  return {
    authModalOpen,
    theme,
    setTheme,
    resetThemePreference,
    openAuthModal,
    closeAuthModal,
    toggleTheme,
  };
});
