import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";
import { defineComponent, nextTick, ref } from "vue";

import {
  clampJellyPanelSize,
  JELLY_PANEL_DEFAULT_HEIGHT,
  JELLY_PANEL_DEFAULT_WIDTH,
  JELLY_PANEL_MIN_HEIGHT,
  JELLY_PANEL_MIN_WIDTH,
  JELLY_PANEL_SIZE_STORAGE_KEY,
  JELLY_PANEL_TOP_CLEARANCE_PX,
  useJellyPanelResize,
} from "~/composables/useJellyPanelResize";

afterEach(() => {
  window.localStorage.removeItem(JELLY_PANEL_SIZE_STORAGE_KEY);
});

describe("clampJellyPanelSize", () => {
  it("按视口边界与最小/最大宽高钳位，窄屏不溢出视口", () => {
    const clampedWide = clampJellyPanelSize(
      { width: 999, height: 999 },
      { viewportWidth: 1280, viewportHeight: 800, bottomOffset: 68 },
    );
    expect(clampedWide.width).toBe(760);
    expect(clampedWide.height).toBeLessThanOrEqual(800 - 68 - JELLY_PANEL_TOP_CLEARANCE_PX);

    const clampedSmall = clampJellyPanelSize(
      { width: 120, height: 120 },
      { viewportWidth: 1280, viewportHeight: 800, bottomOffset: 68 },
    );
    expect(clampedSmall.width).toBe(JELLY_PANEL_MIN_WIDTH);
    expect(clampedSmall.height).toBe(JELLY_PANEL_MIN_HEIGHT);

    const clampedNarrow = clampJellyPanelSize(
      { width: 520, height: 600 },
      { viewportWidth: 400, viewportHeight: 700, bottomOffset: 68 },
    );
    expect(clampedNarrow.width).toBe(376);
  });
});

describe("useJellyPanelResize", () => {
  it("支持左上角 1:1 拖拽调整宽高、持久化到 localStorage，并支持双击恢复默认尺寸", async () => {
    let api!: ReturnType<typeof useJellyPanelResize>;
    const Harness = defineComponent({
      setup() {
        api = useJellyPanelResize({
          viewport: ref({ width: 1280, height: 900 }),
          isMobile: ref(false),
          bottomOffset: ref(68),
        });
        return () => null;
      },
    });

    const wrapper = mount(Harness);
    await nextTick();

    expect(api.resolvedSize.value).toEqual({
      width: JELLY_PANEL_DEFAULT_WIDTH,
      height: JELLY_PANEL_DEFAULT_HEIGHT,
    });

    api.startResize("nw", {
      pointerId: 1,
      button: 0,
      clientX: 800,
      clientY: 200,
      preventDefault: () => {},
      currentTarget: null,
    } as unknown as PointerEvent);
    expect(api.resizing.value).toBe(true);

    const moveEvent = new Event("pointermove") as PointerEvent;
    Object.defineProperties(moveEvent, {
      pointerId: { value: 1 },
      clientX: { value: 700 },
      clientY: { value: 150 },
    });
    window.dispatchEvent(moveEvent);

    expect(api.resolvedSize.value.width).toBe(JELLY_PANEL_DEFAULT_WIDTH + 100);
    expect(api.resolvedSize.value.height).toBe(JELLY_PANEL_DEFAULT_HEIGHT + 50);

    const upEvent = new Event("pointerup") as PointerEvent;
    Object.defineProperties(upEvent, {
      pointerId: { value: 1 },
      clientX: { value: 700 },
      clientY: { value: 150 },
    });
    window.dispatchEvent(upEvent);

    expect(api.resizing.value).toBe(false);
    const saved = JSON.parse(window.localStorage.getItem(JELLY_PANEL_SIZE_STORAGE_KEY) || "null");
    expect(saved).toEqual({
      width: JELLY_PANEL_DEFAULT_WIDTH + 100,
      height: JELLY_PANEL_DEFAULT_HEIGHT + 50,
    });

    api.resetSize();
    expect(api.resolvedSize.value).toEqual({
      width: JELLY_PANEL_DEFAULT_WIDTH,
      height: JELLY_PANEL_DEFAULT_HEIGHT,
    });
    expect(window.localStorage.getItem(JELLY_PANEL_SIZE_STORAGE_KEY)).toBeNull();

    wrapper.unmount();
  });
});
