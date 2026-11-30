import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";

import BrandWordmark from "~/components/brand/Wordmark.vue";

function stubMatchMedia(reducedMotion: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: reducedMotion && query === "(prefers-reduced-motion: reduce)",
    media: query,
    onchange: null,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    dispatchEvent: vi.fn(),
  }));
}

function stubRaf() {
  const queue = new Map<number, FrameRequestCallback>();
  let nextId = 1;
  const request = vi.fn((cb: FrameRequestCallback) => {
    const id = nextId++;
    queue.set(id, cb);
    return id;
  });
  const cancel = vi.fn((id: number) => {
    queue.delete(id);
  });
  vi.stubGlobal("requestAnimationFrame", request);
  vi.stubGlobal("cancelAnimationFrame", cancel);

  const step = () => {
    const batch = [...queue.entries()];
    queue.clear();
    for (const [, cb] of batch) cb(performance.now());
  };

  return { queue, request, cancel, step };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("BrandWordmark", () => {
  it("默认静止态直接渲染纯文本，不拆逐字 span", () => {
    const wrapper = mount(BrandWordmark, { props: { size: "md" } });

    expect(wrapper.findAll(".wordmark-char")).toHaveLength(0);
    expect(wrapper.text()).toContain("JellyBin");
    expect(wrapper.text()).toContain("果冻盒");

    wrapper.unmount();
  });

  it("interactive=true 时仅拆分英文字母为逐字 span，中文副标保持静止且读屏名称完整", () => {
    const wrapper = mount(BrandWordmark, { props: { size: "md", interactive: true } });

    const primary = wrapper.get('[aria-label="JellyBin"]');
    const chars = primary.findAll(".wordmark-char");
    expect(chars).toHaveLength(8);
    expect(chars.map((node) => node.text()).join("")).toBe("JellyBin");
    for (const charNode of chars) {
      expect(charNode.attributes("aria-hidden")).toBe("true");
    }

    const secondary = wrapper.find(".font-cjk");
    expect(secondary.exists()).toBe(true);
    expect(secondary.text()).toBe("果冻盒");
    expect(secondary.findAll(".wordmark-char")).toHaveLength(0);

    wrapper.unmount();
  });

  it("悬停或按下英文字母后触发弹簧形变，回稳后自动停帧（零空闲 CPU）", async () => {
    stubMatchMedia(false);
    const raf = stubRaf();
    const wrapper = mount(BrandWordmark, { props: { size: "md", interactive: true } });

    // 静止时不启动 rAF。
    expect(raf.request).not.toHaveBeenCalled();

    const firstChar = wrapper.findAll(".wordmark-char")[0]!;
    await firstChar.trigger("pointerenter");
    expect(raf.request).toHaveBeenCalledTimes(1);

    // 推进一帧：首字母产生 scale 形变，其余字母静止。
    raf.step();
    expect((firstChar.element as HTMLElement).style.transform).toMatch(/^scale\(/u);

    // 按下施加更强脉冲。
    await firstChar.trigger("pointerdown");
    let frames = 0;
    while (raf.queue.size > 0 && frames < 200) {
      raf.step();
      frames += 1;
    }

    // 所有字母回稳后，rAF 队列清空且内联 transform 清除。
    expect(raf.queue.size).toBe(0);
    expect((firstChar.element as HTMLElement).style.transform).toBe("");

    wrapper.unmount();
  });

  it("prefers-reduced-motion: reduce 下静止不动，不启动 rAF", async () => {
    stubMatchMedia(true);
    const raf = stubRaf();
    const wrapper = mount(BrandWordmark, { props: { size: "md", interactive: true } });

    const firstChar = wrapper.findAll(".wordmark-char")[0]!;
    await firstChar.trigger("pointerenter");
    await firstChar.trigger("pointerdown");

    expect(raf.request).not.toHaveBeenCalled();
    expect((firstChar.element as HTMLElement).style.transform).toBe("");

    wrapper.unmount();
  });

  it("动画进行中卸载组件时取消未完成的 rAF", async () => {
    stubMatchMedia(false);
    const raf = stubRaf();
    const wrapper = mount(BrandWordmark, { props: { size: "md", interactive: true } });

    await wrapper.findAll(".wordmark-char")[0]!.trigger("pointerenter");
    expect(raf.queue.size).toBe(1);

    wrapper.unmount();
    expect(raf.cancel).toHaveBeenCalledTimes(1);
    expect(raf.queue.size).toBe(0);
  });
});
