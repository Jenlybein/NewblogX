import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ref } from "vue";

const cookieRef = ref<"light" | "dark" | null>(null);

async function createUiStore() {
  vi.resetModules();
  setActivePinia(createPinia());
  const module = await import("~/stores/ui");
  return module.useUiStore();
}

describe("ui store · 主题切换（light / dark / system）与弹窗", () => {
  beforeEach(() => {
    cookieRef.value = null;
    vi.stubGlobal("useCookie", () => cookieRef);
    vi.stubGlobal("__useNuxtAppMock", undefined);
  });

  it("支持显式设置 light / dark，并在设置 system 或 resetThemePreference 后清除 cookie 恢复跟随系统", async () => {
    const store = await createUiStore();

    store.setTheme("dark");
    expect(cookieRef.value).toBe("dark");
    expect(store.theme).toBe("dark");

    store.setTheme("light");
    expect(cookieRef.value).toBe("light");
    expect(store.theme).toBe("light");

    store.setTheme("system");
    expect(cookieRef.value).toBeNull();

    store.setTheme("dark");
    expect(store.theme).toBe("dark");

    store.resetThemePreference();
    expect(cookieRef.value).toBeNull();
  });

  it("openAuthModal / closeAuthModal 控制登录弹窗状态", async () => {
    const store = await createUiStore();
    expect(store.authModalOpen).toBe(false);
    store.openAuthModal();
    expect(store.authModalOpen).toBe(true);
    store.closeAuthModal();
    expect(store.authModalOpen).toBe(false);
  });

  it("水合首帧延迟同步系统暗色偏好：水合期与 SSR 一致，app:suspense:resolve 后切到系统暗色", async () => {
    let resolveHook: (() => void) | null = null;
    vi.stubGlobal("__useNuxtAppMock", () => ({
      isHydrating: true,
      hooks: {
        hookOnce: (name: string, fn: () => void) => {
          if (name === "app:suspense:resolve") resolveHook = fn;
        },
      },
    }));
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: true,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));

    const store = await createUiStore();
    // 水合阶段无 cookie 时与 SSR 保持浅色一致（首屏背景已由前置脚本钉暗，不闪白也不水合报错）。
    expect(store.theme).toBe("light");

    expect(resolveHook).toBeTypeOf("function");
    resolveHook!();
    expect(store.theme).toBe("dark");
  });

  it("水合首帧延迟同步暗色 cookie：避免 app:mounted 抢先切暗导致异步页水合错配", async () => {
    cookieRef.value = "dark";
    let resolveHook: (() => void) | null = null;
    let mountedHook: (() => void) | null = null;
    vi.stubGlobal("__useNuxtAppMock", () => ({
      isHydrating: true,
      hook: (name: string, fn: () => void) => {
        if (name === "app:suspense:resolve") resolveHook = fn;
        if (name === "app:mounted") mountedHook = fn;
      },
    }));
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));

    const store = await createUiStore();
    expect(store.theme).toBe("light");
    // 不应挂在 app:mounted（顶层 await 页面此时尚未水合）
    expect(mountedHook).toBeNull();

    expect(resolveHook).toBeTypeOf("function");
    resolveHook!();
    expect(store.theme).toBe("dark");
  });
});
