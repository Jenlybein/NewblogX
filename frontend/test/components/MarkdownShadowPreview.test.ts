import { readFileSync } from "node:fs";
import { join } from "node:path";
import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { resolveMermaidTheme } from "~/utils/markdownTheme";

const tokensCss = readFileSync(join(process.cwd(), "app/assets/css/tokens.css"), "utf8");

const runtimeInitialize = vi.fn();
const runtimeRender = vi.fn();

vi.mock("~/services/mermaid-runtime.mjs", () => ({
  default: {
    initialize: runtimeInitialize,
    render: runtimeRender,
  },
}));

async function loadComponent() {
  vi.resetModules();
  const module = await import("~/components/studio/MarkdownShadowPreview.vue");
  return module.default;
}

function getShadowRoot(wrapper: ReturnType<typeof mount>) {
  return (wrapper.element as HTMLDivElement).shadowRoot;
}

function getShadowArticle(wrapper: ReturnType<typeof mount>) {
  return getShadowRoot(wrapper)?.querySelector("article");
}

function getThemeStyle(wrapper: ReturnType<typeof mount>) {
  return getShadowRoot(wrapper)?.querySelector<HTMLStyleElement>('style[data-jelly-markdown="theme"]');
}

describe("MarkdownShadowPreview", () => {
  beforeEach(() => {
    runtimeInitialize.mockReset();
    runtimeRender.mockReset();
  });

  it("renders plain html without loading the mermaid runtime", async () => {
    const MarkdownShadowPreview = await loadComponent();
    const wrapper = mount(MarkdownShadowPreview, {
      props: {
        html: "<p>纯文本内容</p>",
      },
    });

    await flushPromises();

    expect(runtimeRender).not.toHaveBeenCalled();
    expect(getShadowArticle(wrapper)?.innerHTML).toContain("纯文本内容");
  });

  it("loads the mermaid runtime only for mermaid blocks and reuses cached svg output", async () => {
    const bindFunctions = vi.fn();
    runtimeRender.mockResolvedValue({
      svg: '<svg data-test="mermaid-diagram"><text>Flow</text></svg>',
      bindFunctions,
    });

    const MarkdownShadowPreview = await loadComponent();
    const wrapper = mount(MarkdownShadowPreview, {
      props: {
        html: '<div class="mermaid">flowchart TD\nA[开始] --> B[结束]</div>',
      },
    });

    await flushPromises();

    expect(runtimeInitialize).toHaveBeenCalledTimes(1);
    expect(runtimeRender).toHaveBeenCalledTimes(1);
    expect(runtimeRender.mock.calls[0]?.[1]).toContain("flowchart TD");
    expect(bindFunctions).toHaveBeenCalledTimes(1);
    expect(getShadowArticle(wrapper)?.innerHTML).toContain('data-test="mermaid-diagram"');

    await wrapper.setProps({
      html: '<div class="mermaid">flowchart TD\nA[开始] --> B[结束]</div>',
    });
    await flushPromises();

    expect(runtimeRender).toHaveBeenCalledTimes(1);
  });

  it("注入自有 markdown 主题（token 驱动），不再依赖 github-markdown-css", async () => {
    const MarkdownShadowPreview = await loadComponent();
    const wrapper = mount(MarkdownShadowPreview, { props: { html: "<p>正文</p>" } });

    await flushPromises();

    const style = getThemeStyle(wrapper);
    expect(style).toBeTruthy();
    expect(style?.textContent).toContain("markdown 主题（JellyBin 自有）");
    expect(style?.textContent).toContain(".markdown-body pre");
    expect(style?.textContent).toContain("var(--color-ink)");
    // 正文行高在票 211 改为版式常量 1.85（语义 token 里没有 1.85，见 markdownTheme.ts 注释）。
    expect(style?.textContent).toContain("line-height: 1.85");
  });

  it("shadow root 里没有任何外部主题 <link>（明暗切换不换链接、不闪白）", async () => {
    const MarkdownShadowPreview = await loadComponent();
    const wrapper = mount(MarkdownShadowPreview, { props: { html: "<p>正文</p>" } });

    await flushPromises();

    expect(getShadowRoot(wrapper)?.querySelectorAll('link[rel="stylesheet"]').length).toBe(0);
  });

  it("不再接受外部主题地址：themeHref 已从组件接口退场（#212）", async () => {
    const MarkdownShadowPreview = await loadComponent();
    const wrapper = mount(MarkdownShadowPreview, { props: { html: "<p>正文</p>" } });

    await flushPromises();

    // 外部主题通道曾是一个 prop + 一条注入 shadow root 的 <link>；两者都必须不存在。
    expect(wrapper.props()).not.toHaveProperty("themeHref");
    expect(getShadowRoot(wrapper)?.querySelectorAll("link").length).toBe(0);
  });

  it("样式不泄漏：宿主 light DOM 为空，主题只在 shadow root 里", async () => {
    const MarkdownShadowPreview = await loadComponent();
    const wrapper = mount(MarkdownShadowPreview, { props: { html: "<p>正文</p>", articleClass: "markdown-body" } });

    await flushPromises();

    expect((wrapper.element as HTMLDivElement).innerHTML).toBe("");
    expect(document.querySelector("style[data-jelly-markdown]")).toBeNull();
    expect(getShadowRoot(wrapper)?.querySelectorAll("article.markdown-body").length).toBe(1);
  });

  // ADR-0011 决策 #11：图表配色也走 token。这条链路上最容易断的环是"组件有没有真的
  // 把 themeVariables 传下去" —— 上面的单测只覆盖 buildMermaidConfig，这里补连线。
  it("mermaid 初始化带 token 派生的 themeVariables（不是第三方默认配色）", async () => {
    const MarkdownShadowPreview = await loadComponent();
    mount(MarkdownShadowPreview, {
      props: {
        html: '<div class="mermaid">flowchart TD\nA --> B</div>',
        tokensCss,
        themeMode: "dark",
      },
    });

    await flushPromises();

    expect(runtimeInitialize).toHaveBeenCalledTimes(1);
    const config = runtimeInitialize.mock.calls[0]?.[0];
    expect(config.theme).toBe("base");
    expect(config.themeVariables).toEqual(resolveMermaidTheme(tokensCss, "dark"));
    // 第三方默认主色（浅紫）—— 留着就说明没接上。
    expect(JSON.stringify(config.themeVariables)).not.toContain("#ECECFF");
  });

  it("明暗切换时重新 initialize 并清掉旧 SVG 缓存（图表配色跟着翻）", async () => {
    const MarkdownShadowPreview = await loadComponent();
    const wrapper = mount(MarkdownShadowPreview, {
      props: {
        html: '<div class="mermaid">flowchart TD\nA --> B</div>',
        tokensCss,
        themeMode: "light",
      },
    });

    await flushPromises();
    const lightConfig = runtimeInitialize.mock.calls[0]?.[0];
    expect(lightConfig.themeVariables).toEqual(resolveMermaidTheme(tokensCss, "light"));
    expect(runtimeRender).toHaveBeenCalledTimes(1);

    await wrapper.setProps({ themeMode: "dark" });
    await flushPromises();

    expect(runtimeInitialize).toHaveBeenCalledTimes(2);
    const darkConfig = runtimeInitialize.mock.calls[1]?.[0];
    expect(darkConfig.themeVariables).toEqual(resolveMermaidTheme(tokensCss, "dark"));
    expect(darkConfig.themeVariables).not.toEqual(lightConfig.themeVariables);
    // 缓存清了才会重渲染：否则图表会一直停在上一个模式的配色上。
    expect(runtimeRender).toHaveBeenCalledTimes(2);
  });

  it("没传 tokensCss 时不假装染色（SSR / 拿不到 CSS 源的调用方）", async () => {
    const MarkdownShadowPreview = await loadComponent();
    mount(MarkdownShadowPreview, {
      props: { html: '<div class="mermaid">flowchart TD\nA --> B</div>' },
    });

    await flushPromises();

    const config = runtimeInitialize.mock.calls[0]?.[0];
    expect(config.startOnLoad).toBe(false);
    expect(config.securityLevel).toBe("strict");
    expect(config.themeVariables).toBeUndefined();
  });

  it("scrollToHeadingTarget 支持在 ShadowRoot 内按 ID 或标题文本定位并应用语义 token 短暂高亮", async () => {
    vi.useFakeTimers();
    try {
      const MarkdownShadowPreview = await loadComponent();
      const wrapper = mount(MarkdownShadowPreview, {
        props: {
          html: '<h2 id="redis-stream">Redis Stream 断点续传</h2><p>正文</p><h3 id="kv-cache">KV Cache 前缀</h3>',
        },
      });
      await flushPromises();

      const h2 = getShadowRoot(wrapper)?.getElementById("redis-stream") as HTMLElement | null;
      const h3 = getShadowRoot(wrapper)?.getElementById("kv-cache") as HTMLElement | null;
      expect(h2).toBeTruthy();
      expect(h3).toBeTruthy();

      const scrollSpyH2 = vi.fn();
      const scrollSpyH3 = vi.fn();
      h2!.scrollIntoView = scrollSpyH2;
      h3!.scrollIntoView = scrollSpyH3;

      const vm = wrapper.vm as unknown as {
        scrollToHeadingTarget: (
          target: { headingId?: string; headingText?: string },
          options?: { highlight?: boolean },
        ) => boolean;
      };

      expect(vm.scrollToHeadingTarget({ headingId: "redis-stream" }, { highlight: true })).toBe(true);
      expect(scrollSpyH2).toHaveBeenCalledWith({ behavior: "smooth", block: "start" });
      expect(h2!.classList.contains("jelly-heading-highlight")).toBe(true);

      // 按标题文本兜底匹配第二个标题，并切换高亮目标
      expect(vm.scrollToHeadingTarget({ headingText: "KV Cache 前缀" }, { highlight: true })).toBe(true);
      expect(scrollSpyH3).toHaveBeenCalledTimes(1);
      expect(h2!.classList.contains("jelly-heading-highlight")).toBe(false);
      expect(h3!.classList.contains("jelly-heading-highlight")).toBe(true);

      vi.advanceTimersByTime(2000);
      expect(h3!.classList.contains("jelly-heading-highlight")).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it("prefers-reduced-motion 下 scrollToHeadingTarget 使用即时滚动（auto）", async () => {
    const origMatchMedia = window.matchMedia;
    window.matchMedia = vi.fn().mockReturnValue({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }) as unknown as typeof window.matchMedia;

    try {
      const MarkdownShadowPreview = await loadComponent();
      const wrapper = mount(MarkdownShadowPreview, {
        props: { html: '<h2 id="intro">引言</h2>' },
      });
      await flushPromises();

      const heading = getShadowRoot(wrapper)?.getElementById("intro") as HTMLElement;
      const scrollSpy = vi.fn();
      heading.scrollIntoView = scrollSpy;

      const vm = wrapper.vm as unknown as {
        scrollToHeadingTarget: (
          target: { headingId?: string; headingText?: string },
          options?: { highlight?: boolean },
        ) => boolean;
      };
      expect(vm.scrollToHeadingTarget({ headingId: "intro" }, { highlight: true })).toBe(true);
      expect(scrollSpy).toHaveBeenCalledWith({ behavior: "auto", block: "start" });
      expect(heading.classList.contains("jelly-heading-highlight")).toBe(true);
    } finally {
      window.matchMedia = origMatchMedia;
    }
  });
});
