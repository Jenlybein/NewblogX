import { vi } from "vitest";

export interface FakeRect {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface FakeStyle {
  overflowX?: string;
  overflowY?: string;
  borderWidth?: number;
  radius?: number;
  ink?: boolean;
  opacity?: string;
  display?: string;
  visibility?: string;
}

const realGetComputedStyle = window.getComputedStyle.bind(window);

export function rectOf({ left, top, width, height }: FakeRect): DOMRect {
  return {
    left,
    top,
    width,
    height,
    right: left + width,
    bottom: top + height,
    x: left,
    y: top,
    toJSON: () => ({ left, top, width, height }),
  } as DOMRect;
}

export function createOccluderStageHarness() {
  let cleanup: Array<() => void> = [];

  function stage(boxes: Record<string, FakeRect>, styles: Record<string, FakeStyle> = {}) {
    const host = document.createElement("div");
    host.innerHTML = Object.keys(boxes)
      .map((key) => `<div data-test="${key}"></div>`)
      .join("");
    document.body.append(host);

    const byKey = (key: string) => {
      const el = host.querySelector<HTMLElement>(`[data-test="${key}"]`);
      if (!el) throw new Error(`stage 缺少节点 ${key}`);
      return el;
    };

    for (const [key, box] of Object.entries(boxes)) {
      byKey(key).getBoundingClientRect = () => rectOf(box);
    }

    const spy = vi.spyOn(window, "getComputedStyle").mockImplementation((el) => {
      const key = (el as HTMLElement).dataset?.test;
      const fake = key ? styles[key] : undefined;
      if (!fake) return realGetComputedStyle(el as Element);
      const border = fake.borderWidth ?? 0;
      return {
        overflowX: fake.overflowX ?? "visible",
        overflowY: fake.overflowY ?? "visible",
        borderTopWidth: `${border}px`,
        borderRightWidth: `${border}px`,
        borderBottomWidth: `${border}px`,
        borderLeftWidth: `${border}px`,
        borderTopLeftRadius: `${fake.radius ?? 0}px`,
        display: fake.display ?? "block",
        visibility: fake.visibility ?? "visible",
        opacity: fake.opacity ?? "1",
        backgroundColor: fake.ink ? "rgb(28, 27, 25)" : "rgba(0, 0, 0, 0)",
        boxShadow: "none",
        textContent: "",
      } as unknown as CSSStyleDeclaration;
    });

    cleanup.push(() => {
      spy.mockRestore();
      host.remove();
    });

    return { host, byKey, nest: (parent: string, child: string) => byKey(parent).append(byKey(child)) };
  }

  function reset() {
    for (const fn of cleanup) fn();
    cleanup = [];
  }

  return { stage, reset };
}
