import { computed, onBeforeUnmount, onMounted, ref, type Ref } from "vue";

export const JELLY_PANEL_SIZE_STORAGE_KEY = "jelly:panel:size";
export const JELLY_PANEL_DEFAULT_WIDTH = 440;
export const JELLY_PANEL_DEFAULT_HEIGHT = 620;
export const JELLY_PANEL_MIN_WIDTH = 360;
export const JELLY_PANEL_MAX_WIDTH = 760;
export const JELLY_PANEL_MIN_HEIGHT = 420;
export const JELLY_PANEL_MAX_HEIGHT_RATIO = 0.86;
/** 桌面端顶部安全留白（高于吸顶顶栏 60px + 16px 呼吸间距），防止紧凑视口下面板遮挡右上角账户菜单。 */
export const JELLY_PANEL_TOP_CLEARANCE_PX = 76;

export type JellyResizeEdge = "w" | "n" | "nw";

export interface JellyPanelDimensions {
  width: number;
  height: number;
}

export interface JellyPanelResizeBounds {
  viewportWidth: number;
  viewportHeight: number;
  bottomOffset: number;
}

export function clampJellyPanelSize(
  size: JellyPanelDimensions,
  bounds: JellyPanelResizeBounds,
): JellyPanelDimensions {
  const vw = Math.max(320, bounds.viewportWidth || 1024);
  const vh = Math.max(480, bounds.viewportHeight || 768);
  const maxWidth = Math.max(JELLY_PANEL_MIN_WIDTH, Math.min(JELLY_PANEL_MAX_WIDTH, vw - 24));
  const minWidth = Math.min(JELLY_PANEL_MIN_WIDTH, maxWidth);
  const availableHeight = Math.max(240, vh - bounds.bottomOffset - JELLY_PANEL_TOP_CLEARANCE_PX);
  const maxHeight = Math.max(
    240,
    Math.min(Math.round(vh * JELLY_PANEL_MAX_HEIGHT_RATIO), availableHeight),
  );
  const minHeight = Math.min(JELLY_PANEL_MIN_HEIGHT, maxHeight);

  const width = Math.round(Math.min(maxWidth, Math.max(minWidth, size.width)));
  const height = Math.round(Math.min(maxHeight, Math.max(minHeight, size.height)));
  return { width, height };
}

function readPersistedSize(): JellyPanelDimensions | null {
  if (typeof window === "undefined") return null;
  try {
    const raw = window.localStorage.getItem(JELLY_PANEL_SIZE_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<JellyPanelDimensions>;
    if (
      typeof parsed.width === "number" &&
      Number.isFinite(parsed.width) &&
      typeof parsed.height === "number" &&
      Number.isFinite(parsed.height)
    ) {
      return { width: parsed.width, height: parsed.height };
    }
  } catch {
    // 隐私模式或损坏缓存静默忽略。
  }
  return null;
}

function writePersistedSize(size: JellyPanelDimensions | null): void {
  if (typeof window === "undefined") return;
  try {
    if (!size) {
      window.localStorage.removeItem(JELLY_PANEL_SIZE_STORAGE_KEY);
      return;
    }
    window.localStorage.setItem(JELLY_PANEL_SIZE_STORAGE_KEY, JSON.stringify(size));
  } catch {
    // 存储空间不足或隐私模式忽略持久化。
  }
}

export interface UseJellyPanelResizeOptions {
  viewport: Ref<{ width: number; height: number }>;
  isMobile: Ref<boolean>;
  bottomOffset: Ref<number>;
}

/**
 * 桌面端 1:1 跟手拖拽调尺寸（左边调宽、顶边调高、左上角斜向同时调宽高）。
 *
 * 严格使用 Pointer Events + setPointerCapture：
 * - 拖拽起始记下抓握坐标与当时尺寸，按指针增量 1:1 计算目标宽高；
 * - 拖拽期间 `resizing` 置真以关闭面板 CSS transition（杜绝粘滞感）；
 * - 释放时持久化到 localStorage，双击左上角握把一键恢复默认尺寸。
 */
export function useJellyPanelResize(options: UseJellyPanelResizeOptions) {
  const customSize = ref<JellyPanelDimensions | null>(null);
  const resizing = ref(false);

  const resolvedSize = computed<JellyPanelDimensions>(() => {
    const base = customSize.value ?? {
      width: JELLY_PANEL_DEFAULT_WIDTH,
      height: JELLY_PANEL_DEFAULT_HEIGHT,
    };
    return clampJellyPanelSize(base, {
      viewportWidth: options.viewport.value.width || 1024,
      viewportHeight: options.viewport.value.height || 768,
      bottomOffset: options.bottomOffset.value,
    });
  });

  let activeDrag: {
    pointerId: number;
    edge: JellyResizeEdge;
    startX: number;
    startY: number;
    startWidth: number;
    startHeight: number;
    target: HTMLElement | null;
  } | null = null;

  function applyPointerMove(clientX: number, clientY: number) {
    if (!activeDrag) return;
    const dx = activeDrag.startX - clientX;
    const dy = activeDrag.startY - clientY;
    const nextWidth =
      activeDrag.edge === "w" || activeDrag.edge === "nw"
        ? activeDrag.startWidth + dx
        : activeDrag.startWidth;
    const nextHeight =
      activeDrag.edge === "n" || activeDrag.edge === "nw"
        ? activeDrag.startHeight + dy
        : activeDrag.startHeight;

    customSize.value = clampJellyPanelSize(
      { width: nextWidth, height: nextHeight },
      {
        viewportWidth: options.viewport.value.width || 1024,
        viewportHeight: options.viewport.value.height || 768,
        bottomOffset: options.bottomOffset.value,
      },
    );
  }

  function handleWindowPointerMove(event: PointerEvent) {
    if (!activeDrag || event.pointerId !== activeDrag.pointerId) return;
    applyPointerMove(event.clientX, event.clientY);
  }

  function finishDrag(persist: boolean) {
    if (!activeDrag) return;
    try {
      activeDrag.target?.releasePointerCapture?.(activeDrag.pointerId);
    } catch {
      // 忽略已释放的 pointer capture。
    }
    activeDrag = null;
    resizing.value = false;
    if (typeof window !== "undefined") {
      window.removeEventListener("pointermove", handleWindowPointerMove);
      window.removeEventListener("pointerup", handleWindowPointerUp);
      window.removeEventListener("pointercancel", handleWindowPointerCancel);
    }
    if (persist && customSize.value) {
      writePersistedSize(customSize.value);
    }
  }

  function handleWindowPointerUp(event: PointerEvent) {
    if (!activeDrag || event.pointerId !== activeDrag.pointerId) return;
    applyPointerMove(event.clientX, event.clientY);
    finishDrag(true);
  }

  function handleWindowPointerCancel(event: PointerEvent) {
    if (!activeDrag || event.pointerId !== activeDrag.pointerId) return;
    finishDrag(false);
  }

  function startResize(edge: JellyResizeEdge, event: PointerEvent) {
    if (options.isMobile.value) return;
    if (event.button !== undefined && event.button !== 0) return;
    event.preventDefault();

    const current = resolvedSize.value;
    const target = event.currentTarget instanceof HTMLElement ? event.currentTarget : null;
    try {
      target?.setPointerCapture?.(event.pointerId);
    } catch {
      // jsdom 等无完整 pointer capture 环境安全忽略。
    }

    activeDrag = {
      pointerId: event.pointerId,
      edge,
      startX: event.clientX,
      startY: event.clientY,
      startWidth: current.width,
      startHeight: current.height,
      target,
    };
    resizing.value = true;
    if (typeof window !== "undefined") {
      window.addEventListener("pointermove", handleWindowPointerMove);
      window.addEventListener("pointerup", handleWindowPointerUp);
      window.addEventListener("pointercancel", handleWindowPointerCancel);
    }
  }

  function resetSize() {
    customSize.value = null;
    writePersistedSize(null);
  }

  onMounted(() => {
    const saved = readPersistedSize();
    if (saved) {
      customSize.value = saved;
    }
  });

  onBeforeUnmount(() => {
    finishDrag(false);
  });

  return {
    resolvedSize,
    resizing,
    startResize,
    resetSize,
  };
}
