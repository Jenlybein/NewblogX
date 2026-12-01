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

  if (!import.meta.server && typeof window !== "undefined" && typeof window.matchMedia === "function") {
    const query = window.matchMedia(THEME_MEDIA_QUERY);
    let nuxtApp: { isHydrating?: boolean; hook?: (name: string, fn: () => void) => unknown } | null;
    try {
      nuxtApp = useNuxtApp() as { isHydrating?: boolean; hook?: (name: string, fn: () => void) => unknown };
    } catch {
      nuxtApp = null;
    }

    if (nuxtApp?.isHydrating && typeof nuxtApp.hook === "function") {
      // 水合阶段先与 SSR 保持一致（首屏背景已由 head 前置脚本按系统偏好钉好，不闪白），
      // 挂载完成后立刻对齐系统偏好，避免 themeRootClass / 主题按钮图标触发水合错配。
      nuxtApp.hook("app:mounted", () => {
        systemPrefersDark.value = query.matches;
      });
    } else {
      systemPrefersDark.value = query.matches;
    }

    const onSystemChange = (event: MediaQueryListEvent) => {
      systemPrefersDark.value = event.matches;
    };
    query.addEventListener("change", onSystemChange);
    onScopeDispose(() => query.removeEventListener("change", onSystemChange));
  }

  /**
   * 最终主题：用户选择（cookie）优先；没有选择时跟随系统；两者都没有才兜底浅色。
   * 只读：写入口是 `setTheme` / `toggleTheme`（保证"此后以用户选择为准"）。
   */
  const theme = computed<ThemeMode>(() =>
    resolveThemeMode({ cookie: themeCookie.value, systemPrefersDark: systemPrefersDark.value }),
  );

  function setTheme(next: ThemeMode | "system") {
    if (next === "system") {
      themeCookie.value = null;
      return;
    }
    themeCookie.value = next;
  }

  /** 清除显式主题选择，恢复跟随系统 prefers-color-scheme。 */
  function resetThemePreference() {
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
