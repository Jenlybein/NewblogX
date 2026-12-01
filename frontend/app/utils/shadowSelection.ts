export interface ShadowSelectionRect {
  top: number;
  left: number;
  bottom: number;
  right: number;
  width: number;
  height: number;
}

export interface ShadowSelectionSnapshot {
  text: string;
  rect: ShadowSelectionRect;
}

export const SHADOW_SELECTION_MIN_CHARS = 2;
export const SHADOW_SELECTION_MAX_CHARS = 4000;

interface SelectionCapableShadowRoot extends ShadowRoot {
  getSelection?: () => Selection | null;
}

function isNodeInsideShadowOrHost(
  node: Node | null,
  shadowRoot: ShadowRoot,
  articleRoot: HTMLElement | null,
  hostEl: HTMLElement | null,
): boolean {
  if (!node) return false;
  if (articleRoot && (node === articleRoot || articleRoot.contains(node))) {
    return true;
  }
  if (node === shadowRoot || shadowRoot.contains(node)) {
    return true;
  }
  if (hostEl && (node === hostEl || hostEl.contains(node))) {
    return true;
  }
  // 跨 ShadowRoot 向上追溯 getRootNode()：Firefox / Safari 下 anchorNode 可能指向 shadow 内文本节点。
  const root = typeof node.getRootNode === "function" ? node.getRootNode() : null;
  return root === shadowRoot;
}

function readRangeRect(range: Range): ShadowSelectionRect | null {
  const primary = range.getBoundingClientRect();
  if (primary && (primary.width > 0 || primary.height > 0)) {
    return {
      top: primary.top,
      left: primary.left,
      bottom: primary.bottom,
      right: primary.right,
      width: primary.width,
      height: primary.height,
    };
  }
  const firstClientRect = range.getClientRects?.()[0];
  if (firstClientRect && (firstClientRect.width > 0 || firstClientRect.height > 0)) {
    return {
      top: firstClientRect.top,
      left: firstClientRect.left,
      bottom: firstClientRect.bottom,
      right: firstClientRect.right,
      width: firstClientRect.width,
      height: firstClientRect.height,
    };
  }
  return null;
}

/**
 * 从开放 ShadowRoot（文章 Markdown 渲染容器）中安全读取当前划选文本与屏幕定位矩形。
 *
 * 兼容性：
 *   - Chromium 支持 `shadowRoot.getSelection()`，优先使用以拿到精确 Shadow DOM Range；
 *   - Firefox / Safari 回落到 `window.getSelection()` 并核验锚点落在当前 shadowRoot / host 内；
 *   - 折叠选区、少于 2 字、或落在文章正文外部的选区一律返回 null。
 */
export function readShadowSelection(
  shadowRoot: ShadowRoot | null,
  articleRoot: HTMLElement | null,
  hostEl: HTMLElement | null,
): ShadowSelectionSnapshot | null {
  if (!shadowRoot || typeof window === "undefined") {
    return null;
  }

  const shadowSelection = (shadowRoot as SelectionCapableShadowRoot).getSelection?.() ?? null;
  const selection =
    shadowSelection && !shadowSelection.isCollapsed && shadowSelection.toString().trim()
      ? shadowSelection
      : window.getSelection?.() ?? null;

  if (!selection || selection.isCollapsed || selection.rangeCount === 0) {
    return null;
  }

  const inside =
    isNodeInsideShadowOrHost(selection.anchorNode, shadowRoot, articleRoot, hostEl) ||
    isNodeInsideShadowOrHost(selection.focusNode, shadowRoot, articleRoot, hostEl);
  if (!inside) {
    return null;
  }

  const rawText = selection.toString().trim();
  if (rawText.length < SHADOW_SELECTION_MIN_CHARS) {
    return null;
  }

  const range = selection.getRangeAt(0);
  const rect = readRangeRect(range) ?? (hostEl
    ? (() => {
        const fallback = hostEl.getBoundingClientRect();
        return {
          top: fallback.top,
          left: fallback.left,
          bottom: fallback.bottom,
          right: fallback.right,
          width: fallback.width,
          height: fallback.height,
        };
      })()
    : { top: 0, left: 0, bottom: 0, right: 0, width: 0, height: 0 });

  return {
    text: rawText.slice(0, SHADOW_SELECTION_MAX_CHARS),
    rect,
  };
}
