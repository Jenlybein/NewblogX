import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";

import StudioMarkdownShadowPreview from "~/components/studio/MarkdownShadowPreview.vue";
import { readShadowSelection, SHADOW_SELECTION_MAX_CHARS } from "~/utils/shadowSelection";

describe("ShadowRoot 划词选择桥接（T3 阅读页伴读）", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("开放 ShadowRoot 内选中正文/代码时，getSelectionSnapshot 与 selection-change 能拿到文本与矩形", async () => {
    const wrapper = mount(StudioMarkdownShadowPreview, {
      props: {
        html: "<p>深入理解 Go 并发</p><pre><code>select { case &lt;-ctx.Done(): }</code></pre>",
      },
      attachTo: document.body,
    });
    await nextTick();

    const host = wrapper.element as HTMLDivElement;
    const shadowRoot = host.shadowRoot;
    expect(shadowRoot).not.toBeNull();
    const codeNode = shadowRoot!.querySelector("code")!.firstChild!;

    const fakeRange = {
      getBoundingClientRect: () => ({
        top: 120,
        left: 240,
        bottom: 144,
        right: 460,
        width: 220,
        height: 24,
      }),
      getClientRects: () => [],
    } as unknown as Range;

    const fakeSelection = {
      isCollapsed: false,
      rangeCount: 1,
      anchorNode: codeNode,
      focusNode: codeNode,
      toString: () => "select { case <-ctx.Done(): }",
      getRangeAt: () => fakeRange,
    } as unknown as Selection;

    // 模拟 Chromium 的 shadowRoot.getSelection()
    Object.defineProperty(shadowRoot!, "getSelection", {
      configurable: true,
      value: () => fakeSelection,
    });

    const exposed = wrapper.vm as unknown as {
      getSelectionSnapshot: () => { text: string; rect: { top: number; left: number; width: number } } | null;
    };
    const snap = exposed.getSelectionSnapshot();
    expect(snap).not.toBeNull();
    expect(snap!.text).toBe("select { case <-ctx.Done(): }");
    expect(snap!.rect.top).toBe(120);
    expect(snap!.rect.left).toBe(240);

    // 触发 shadowRoot 上的 mouseup，验证向外派发 selection-change
    shadowRoot!.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
    await nextTick();

    const emitted = wrapper.emitted("selection-change");
    expect(emitted?.length).toBeGreaterThan(0);
    expect(emitted![emitted!.length - 1]?.[0]).toMatchObject({
      text: "select { case <-ctx.Done(): }",
      rect: { top: 120, left: 240 },
    });

    wrapper.unmount();
  });

  it("忽略过短（<2 字）选区，并安全截断超过 4000 字的选区", () => {
    const host = document.createElement("div");
    const shadowRoot = host.attachShadow({ mode: "open" });
    const article = document.createElement("article");
    const textNode = document.createTextNode("测试正文");
    article.appendChild(textNode);
    shadowRoot.appendChild(article);

    const makeSel = (text: string) =>
      ({
        isCollapsed: false,
        rangeCount: 1,
        anchorNode: textNode,
        focusNode: textNode,
        toString: () => text,
        getRangeAt: () =>
          ({
            getBoundingClientRect: () => ({
              top: 10,
              left: 20,
              bottom: 30,
              right: 120,
              width: 100,
              height: 20,
            }),
            getClientRects: () => [],
          }) as unknown as Range,
      }) as unknown as Selection;

    Object.defineProperty(shadowRoot, "getSelection", {
      configurable: true,
      value: () => makeSel("啊"),
    });
    expect(readShadowSelection(shadowRoot, article, host)).toBeNull();

    Object.defineProperty(shadowRoot, "getSelection", {
      configurable: true,
      value: () => makeSel("字".repeat(SHADOW_SELECTION_MAX_CHARS + 500)),
    });
    const capped = readShadowSelection(shadowRoot, article, host);
    expect(capped?.text.length).toBe(SHADOW_SELECTION_MAX_CHARS);
  });
});
