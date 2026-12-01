<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from "vue";

import {
  buildMarkdownThemeCss,
  buildMermaidConfig,
  type MarkdownThemeMode,
} from "~/utils/markdownTheme";
import { MARKDOWN_THEME_CSS } from "~/utils/markdownThemeCss";
import { prefersReducedMotionFrom } from "~/utils/motion";
import { readShadowSelection, type ShadowSelectionSnapshot } from "~/utils/shadowSelection";
import { REDUCED_MOTION_QUERY } from "~/composables/useMotionPreference";

const props = withDefaults(
  defineProps<{
    html: string;
    /**
     * 附加样式（katex 基线字体 / 分数的排版依赖）。
     *
     * 主题本身只有一套：shadow root 内置的 token 主题（见下方 MARKDOWN_THEME_STYLE）。
     * 没有任何"换一部外部主题"的入口 —— 创作预览与阅读页看到的是同一份渲染（票 212）。
     */
    extraStyleHrefs?: string[];
    articleClass?: string;
    /**
     * tokens.css 的源码（mermaid themeVariables 的取值来源）。
     *
     * 为什么要传进来：本组件的消费方横跨正文页 / 私信 / AI 面板 / 创作区预览，
     * 不该为了取 CSS 去 import 具体页面的资源路径，也不该 import uiStore 去猜
     * 当前明暗（那样就把一个纯展示组件和全局 store 焊死了）。缺 SSR 环境的调用方
     * 可以不传，此时 mermaid 不接 token 主题（退回 base 默认配色）。
     */
    tokensCss?: string;
    /** 明暗模式：与站点根类同源，决定 themeVariables 取哪一份取值。 */
    themeMode?: MarkdownThemeMode;
  }>(),
  {
    extraStyleHrefs: () => [],
    articleClass: "markdown-body",
    tokensCss: "",
    themeMode: "light",
  },
);

const emit = defineEmits<{
  "selection-change": [value: ShadowSelectionSnapshot | null];
}>();

// 主题 CSS 在模块级构建一次；shadow root 里注入的是字符串，不产生全局样式。
const MARKDOWN_THEME_STYLE = buildMarkdownThemeCss(MARKDOWN_THEME_CSS);

const hostRef = ref<HTMLDivElement | null>(null);

type MermaidRuntime = {
  initialize: (config: ReturnType<typeof buildMermaidConfig>) => void;
  render: (id: string, text: string) => Promise<{
    svg: string;
    bindFunctions?: (element: Element) => void;
  }>;
};

let shadowRootRef: ShadowRoot | null = null;
let shadowSelectionBound = false;
let lastEmittedSelectionKey = "";
let themeStyleRef: HTMLStyleElement | null = null;
let articleRef: HTMLElement | null = null;
let extraStyleLinks: HTMLLinkElement[] = [];
let mermaidRef: MermaidRuntime | null = null;
/** 上一次 initialize 用的模式：与当前 props 不同就要重新 initialize（换肤要跟手）。 */
let mermaidModeRef: MarkdownThemeMode | null = null;
let renderTicket = 0;
let highlightTimer: ReturnType<typeof setTimeout> | null = null;
let highlightedHeading: HTMLElement | null = null;
const HEADING_HIGHLIGHT_DURATION_MS = 1800;
const HEADING_HIGHLIGHT_CLASS = "jelly-heading-highlight";
const MERMAID_CACHE_LIMIT = 120;
const mermaidSvgCache = new Map<string, string>();

function hashMermaidDefinition(source: string) {
  let hash = 2166136261;
  for (let index = 0; index < source.length; index += 1) {
    hash ^= source.charCodeAt(index);
    hash += (hash << 1) + (hash << 4) + (hash << 7) + (hash << 8) + (hash << 24);
  }
  return `m${(hash >>> 0).toString(36)}`;
}

function setCachedMermaidSvg(key: string, svg: string) {
  if (mermaidSvgCache.has(key)) {
    mermaidSvgCache.delete(key);
  }
  mermaidSvgCache.set(key, svg);
  if (mermaidSvgCache.size <= MERMAID_CACHE_LIMIT) {
    return;
  }
  const oldestKey = mermaidSvgCache.keys().next().value;
  if (oldestKey) {
    mermaidSvgCache.delete(oldestKey);
  }
}

function ensureShadowRoot() {
  if (!hostRef.value || shadowRootRef) {
    return;
  }

  shadowRootRef = hostRef.value.attachShadow({ mode: "open" });

  const baseStyle = document.createElement("style");
  baseStyle.textContent = `
    :host {
      all: revert;
      display: block;
      box-sizing: border-box;
      width: 100%;
      min-height: 100%;
    }
    *, *::before, *::after {
      box-sizing: border-box;
    }
    .${HEADING_HIGHLIGHT_CLASS} {
      background: var(--color-highlight);
      border-radius: var(--radius-sm);
      outline: 2px solid var(--color-focus);
      outline-offset: 2px;
      transition:
        background-color var(--motion-base) var(--motion-ease),
        outline-color var(--motion-base) var(--motion-ease);
    }
    @media (prefers-reduced-motion: reduce) {
      .${HEADING_HIGHLIGHT_CLASS} {
        transition: none;
      }
    }
  `;

  // 自有 markdown 主题（token 驱动，明暗自动跟随站点根类，不换 <link>）。
  themeStyleRef = document.createElement("style");
  themeStyleRef.dataset.jellyMarkdown = "theme";
  themeStyleRef.textContent = MARKDOWN_THEME_STYLE;

  articleRef = document.createElement("article");
  articleRef.className = props.articleClass;

  shadowRootRef.append(baseStyle, themeStyleRef, articleRef);
}

function syncExtraStyleHrefs() {
  ensureShadowRoot();
  if (!shadowRootRef || !articleRef) {
    return;
  }

  for (const link of extraStyleLinks) {
    link.remove();
  }
  extraStyleLinks = [];

  for (const href of props.extraStyleHrefs) {
    const link = document.createElement("link");
    link.rel = "stylesheet";
    link.href = href;
    shadowRootRef.insertBefore(link, articleRef);
    extraStyleLinks.push(link);
  }
}

function syncArticleClass() {
  ensureShadowRoot();
  if (!articleRef) {
    return;
  }
  articleRef.className = props.articleClass;
}

async function syncHtml() {
  ensureShadowRoot();
  if (!articleRef) {
    return;
  }

  const currentArticle = articleRef;
  const nextArticle = document.createElement("article");
  nextArticle.className = props.articleClass;
  nextArticle.innerHTML = props.html;

  const ticket = ++renderTicket;
  await renderMermaid(nextArticle, ticket);

  if (ticket !== renderTicket) {
    return;
  }

  currentArticle.replaceWith(nextArticle);
  articleRef = nextArticle;
}

/**
 * mermaid 的 initialize 配置。
 *
 * 没传 tokensCss（SSR / 拿不到 CSS 源的调用方）时不接 token 主题 —— 只保最低限度的
 * 安全配置，不假装染色。
 */
function mermaidConfig(): ReturnType<typeof buildMermaidConfig> {
  const base = { startOnLoad: false, securityLevel: "strict" };
  if (!props.tokensCss) {
    return base;
  }
  return buildMermaidConfig(props.tokensCss, props.themeMode);
}

async function ensureMermaidInstance() {
  if (typeof window === "undefined") {
    return null;
  }
  if (mermaidRef) {
    return mermaidRef;
  }

  const mermaidModule = await import("~/services/mermaid-runtime.mjs");
  const runtime = mermaidModule.default;
  // mermaid 的配色写死在 SVG 内联样式里，消费不了 var(--color-*)；所以这里是全站唯一
  // 需要"把 token 解析成真色值再喂给第三方"的接缝 —— 由 buildMermaidConfig 负责，
  // 明暗两套各自取第二份取值（跳过了它就是第三方默认浅紫，永远不跟随换肤）。
  runtime.initialize(mermaidConfig());
  mermaidRef = runtime;
  mermaidModeRef = props.themeMode;
  return runtime;
}

async function renderMermaid(targetArticle: HTMLElement, ticket: number) {
  const nodes = Array.from(targetArticle.querySelectorAll<HTMLElement>(".mermaid"));
  if (!nodes.length) {
    return;
  }

  const mermaid = await ensureMermaidInstance();
  if (!mermaid || ticket !== renderTicket) {
    return;
  }

  for (const [index, node] of nodes.entries()) {
    const definition = node.textContent?.trim();
    if (!definition) {
      continue;
    }

    const cacheKey = hashMermaidDefinition(definition);
    const cachedSvg = mermaidSvgCache.get(cacheKey);
    if (cachedSvg) {
      node.innerHTML = cachedSvg;
      continue;
    }

    try {
      const renderId = `studio-mermaid-${ticket}-${index}`;
      const { svg, bindFunctions } = await mermaid.render(renderId, definition);
      if (ticket !== renderTicket) {
        return;
      }
      node.innerHTML = svg;
      setCachedMermaidSvg(cacheKey, svg);
      bindFunctions?.(node);
    } catch {
      // Keep raw mermaid text as fallback if render fails.
    }
  }
}

function clearHeadingHighlight() {
  if (highlightTimer !== null) {
    clearTimeout(highlightTimer);
    highlightTimer = null;
  }
  if (highlightedHeading) {
    highlightedHeading.classList.remove(HEADING_HIGHLIGHT_CLASS);
    delete highlightedHeading.dataset.jellyHighlighted;
    highlightedHeading = null;
  }
}

function isReducedMotionPreferred() {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    prefersReducedMotionFrom(window.matchMedia(REDUCED_MOTION_QUERY))
  );
}

function findHeadingByTarget(target: { headingId?: string; headingText?: string }): HTMLElement | null {
  if (!shadowRootRef) {
    return null;
  }
  const headingId = String(target.headingId || "").trim();
  if (headingId) {
    const exact = shadowRootRef.getElementById(headingId) as HTMLElement | null;
    if (exact) {
      return exact;
    }
  }

  const headings = Array.from(
    shadowRootRef.querySelectorAll<HTMLElement>("h1, h2, h3, h4, h5, h6"),
  );
  if (headingId) {
    const normalizedId = headingId.toLowerCase();
    const byIdCaseInsensitive = headings.find((el) => el.id.toLowerCase() === normalizedId);
    if (byIdCaseInsensitive) {
      return byIdCaseInsensitive;
    }
  }

  const needle = String(target.headingText || headingId || "")
    .trim()
    .toLowerCase();
  if (!needle) {
    return null;
  }

  const exactTextMatch = headings.find(
    (el) => (el.textContent || "").trim().toLowerCase() === needle,
  );
  if (exactTextMatch) {
    return exactTextMatch;
  }

  return headings.find((el) => (el.textContent || "").trim().toLowerCase().includes(needle)) ?? null;
}

function scrollToHeading(id: string) {
  return scrollToHeadingTarget({ headingId: id }, { highlight: false });
}

function scrollToHeadingTarget(
  target: { headingId?: string; headingText?: string },
  options: { highlight?: boolean } = {},
) {
  const heading = findHeadingByTarget(target);
  if (!heading) {
    return false;
  }

  // 点击目录跳转或 AI 伴读滚章节都尊重"减少动效"偏好：该偏好下直接定位，不做平滑动画。
  const reduceMotion = isReducedMotionPreferred();
  heading.scrollIntoView({
    behavior: reduceMotion ? "auto" : "smooth",
    block: "start",
  });

  if (options.highlight) {
    clearHeadingHighlight();
    heading.classList.add(HEADING_HIGHLIGHT_CLASS);
    heading.dataset.jellyHighlighted = "true";
    highlightedHeading = heading;
    highlightTimer = setTimeout(() => {
      clearHeadingHighlight();
    }, HEADING_HIGHLIGHT_DURATION_MS);
  }
  return true;
}

function getHeadingElement(id: string) {
  if (!shadowRootRef || !id) {
    return null;
  }
  return shadowRootRef.getElementById(id) as HTMLElement | null;
}

function getSelectionSnapshot(): ShadowSelectionSnapshot | null {
  return readShadowSelection(shadowRootRef, articleRef, hostRef.value);
}

function emitSelectionSnapshot() {
  const snapshot = getSelectionSnapshot();
  const nextKey = snapshot
    ? `${snapshot.text}|${Math.round(snapshot.rect.top)}|${Math.round(snapshot.rect.left)}`
    : "";
  if (nextKey === lastEmittedSelectionKey) {
    return;
  }
  lastEmittedSelectionKey = nextKey;
  emit("selection-change", snapshot);
}

function handleShadowSelectionPointerEnd() {
  emitSelectionSnapshot();
}

function handleDocumentSelectionChange() {
  // 仅当选区已清空时同步消掉浮标；拖选过程中等 mouseup/keyup/touchend 落定再弹出，避免拖拽闪烁。
  if (!getSelectionSnapshot() && lastEmittedSelectionKey !== "") {
    lastEmittedSelectionKey = "";
    emit("selection-change", null);
  }
}

function bindShadowSelectionListeners() {
  if (!shadowRootRef || shadowSelectionBound || typeof document === "undefined") {
    return;
  }
  shadowRootRef.addEventListener("mouseup", handleShadowSelectionPointerEnd);
  shadowRootRef.addEventListener("keyup", handleShadowSelectionPointerEnd);
  shadowRootRef.addEventListener("touchend", handleShadowSelectionPointerEnd);
  document.addEventListener("selectionchange", handleDocumentSelectionChange);
  shadowSelectionBound = true;
}

function unbindShadowSelectionListeners() {
  if (!shadowSelectionBound) {
    return;
  }
  shadowRootRef?.removeEventListener("mouseup", handleShadowSelectionPointerEnd);
  shadowRootRef?.removeEventListener("keyup", handleShadowSelectionPointerEnd);
  shadowRootRef?.removeEventListener("touchend", handleShadowSelectionPointerEnd);
  if (typeof document !== "undefined") {
    document.removeEventListener("selectionchange", handleDocumentSelectionChange);
  }
  shadowSelectionBound = false;
}

defineExpose({
  scrollToHeading,
  scrollToHeadingTarget,
  getHeadingElement,
  getSelectionSnapshot,
});

onMounted(() => {
  ensureShadowRoot();
  bindShadowSelectionListeners();
  syncExtraStyleHrefs();
  syncArticleClass();
  void syncHtml();
});

onBeforeUnmount(() => {
  clearHeadingHighlight();
  unbindShadowSelectionListeners();
});

watch(
  () => props.extraStyleHrefs,
  () => syncExtraStyleHrefs(),
  { deep: true },
);

watch(
  () => props.articleClass,
  () => syncArticleClass(),
);

watch(
  () => props.html,
  () => {
    void syncHtml();
  },
);

// 明暗切换：mermaid 的配色已经烙进 SVG 内联样式，token 的第二份取值救不了它 ——
// 必须重新 initialize + 清掉旧缓存并重渲染，否则图表会一直停在上一个模式的配色上。
watch(
  () => props.themeMode,
  () => {
    if (!mermaidRef || !mermaidModeRef) {
      return;
    }
    if (mermaidModeRef === props.themeMode) {
      return;
    }

    mermaidRef.initialize(mermaidConfig());
    mermaidModeRef = props.themeMode;
    mermaidSvgCache.clear();
    void syncHtml();
  },
);
</script>

<template>
  <div ref="hostRef" />
</template>
