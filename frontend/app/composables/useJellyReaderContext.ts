import { inject, provide, ref, type InjectionKey } from "vue";

import { SHADOW_SELECTION_MAX_CHARS } from "~/utils/shadowSelection";

export interface JellySelectedSnippet {
  articleId: string;
  text: string;
  seq: number;
}

export interface JellyActiveArticleMeta {
  articleId: string;
  title: string;
}

export interface JellyHeadingTarget {
  headingId?: string;
  headingText?: string;
}

export type JellyScrollHeadingHandler = (target: JellyHeadingTarget) => boolean;

/**
 * 阅读页与全站根层捏捏面板之间的轻量上下文桥接（票 537 / 扩展 票 539）。
 *
 * `/article/[id].vue` 渲染在 `<NuxtLayout>` 内，`<JellyAiPanel />` 挂在 `app.vue` 根壳层外；
 * 两者通过应用根层 provide/inject 共享本桥接：
 *   1. 划选文章正文/代码/公式点击「问捏捏」后，仅传递 `articleId` 与划选文本片段；
 *   2. 收到 `scroll_to_heading` 前端动作后，经本桥接调用阅读页 ShadowRoot 暴露的滚章节并高亮方法；
 *   3. 同步当前正在阅读的文章 ID 与标题，供统一会话跨篇来源标记与分隔线使用。
 */
export function createJellyReaderContext() {
  const pendingSelection = ref<JellySelectedSnippet | null>(null);
  const activeArticle = ref<JellyActiveArticleMeta | null>(null);
  let seq = 0;
  let activeScroller: { articleId: string; handler: JellyScrollHeadingHandler } | null = null;

  function setActiveArticle(articleId: string, title = "") {
    const normalizedId = String(articleId || "").trim();
    if (!normalizedId) {
      activeArticle.value = null;
      return;
    }
    activeArticle.value = {
      articleId: normalizedId,
      title: String(title || "").trim(),
    };
  }

  function clearActiveArticle(expectedArticleId?: string) {
    const expected = String(expectedArticleId || "").trim();
    if (!expected || activeArticle.value?.articleId === expected) {
      activeArticle.value = null;
    }
  }

  function setSelection(articleId: string, rawText: string): boolean {
    const normalizedArticleId = String(articleId || "").trim();
    const normalizedText = String(rawText || "").trim().slice(0, SHADOW_SELECTION_MAX_CHARS);
    if (!normalizedArticleId || !normalizedText) {
      return false;
    }
    seq += 1;
    pendingSelection.value = {
      articleId: normalizedArticleId,
      text: normalizedText,
      seq,
    };
    return true;
  }

  function clearSelection() {
    pendingSelection.value = null;
  }

  function registerHeadingScroller(articleId: string, handler: JellyScrollHeadingHandler): () => void {
    const entry = { articleId: String(articleId || "").trim(), handler };
    activeScroller = entry;
    return () => {
      if (activeScroller === entry) {
        activeScroller = null;
      }
    };
  }

  function scrollToHeading(target: JellyHeadingTarget, expectedArticleId?: string): boolean {
    if (!activeScroller) return false;
    const expected = String(expectedArticleId || "").trim();
    if (expected && activeScroller.articleId && activeScroller.articleId !== expected) {
      return false;
    }
    return activeScroller.handler(target);
  }

  return {
    pendingSelection,
    activeArticle,
    setActiveArticle,
    clearActiveArticle,
    setSelection,
    clearSelection,
    registerHeadingScroller,
    scrollToHeading,
  };
}

export type JellyReaderContextApi = ReturnType<typeof createJellyReaderContext>;

export const JELLY_READER_CONTEXT_KEY: InjectionKey<JellyReaderContextApi> = Symbol("jelly-reader-context");

export function provideJellyReaderContext(): JellyReaderContextApi {
  const context = createJellyReaderContext();
  provide(JELLY_READER_CONTEXT_KEY, context);
  return context;
}

export function useJellyReaderContext(): JellyReaderContextApi | null {
  return inject(JELLY_READER_CONTEXT_KEY, null);
}
