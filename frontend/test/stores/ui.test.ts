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
});
