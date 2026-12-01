import { inject, provide, ref, type InjectionKey } from "vue";

import { SHADOW_SELECTION_MAX_CHARS } from "~/utils/shadowSelection";

export interface JellySelectedSnippet {
  articleId: string;
  text: string;
  seq: number;
}

/**
 * 阅读页与全站根层捏捏面板之间的轻量划词桥接（票 537）。
 *
 * `/article/[id].vue` 渲染在 `<NuxtLayout>` 内，`<JellyAiPanel />` 挂在 `app.vue` 根壳层外；
 * 两者通过应用根层 provide/inject 共享本桥接：划选文章正文/代码/公式点击「问捏捏」后，
 * 仅传递 `articleId` 与划选文本片段（绝不传递整篇正文），面板立即挂载成引用胶囊。
 */
export function createJellyReaderContext() {
  const pendingSelection = ref<JellySelectedSnippet | null>(null);
  let seq = 0;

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

  return {
    pendingSelection,
    setSelection,
    clearSelection,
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
