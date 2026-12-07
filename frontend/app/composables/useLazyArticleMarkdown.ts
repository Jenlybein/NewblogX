import { computed, ref, toRef, toValue, watch } from "vue";
import type { MaybeRefOrGetter } from "vue";
import {
  ensureArticleMathRendererLoaded,
  extractArticleHeadings,
  hasMathExpression,
  isArticleMathRendererReady,
  renderMarkdownDocument,
} from "~/utils/articleMarkdownCore";

/**
 * 面向渲染面的按需 Markdown Composable（零静态 KaTeX 依赖）：
 *
 * - 服务端（SSR）：`MarkdownShadowPreview` 仅挂载空占位 `<div>`，正文 HTML 只在客户端
 *   Shadow DOM 渲染，因此服务端只需提取目录大纲 `headings`（免跑 highlight.js / KaTeX / jsdom）；
 * - 客户端无公式文章：首帧同步渲染，完全不下载 ~270 KB 的 KaTeX chunk；
 * - 客户端含公式文章：动态 `import("~/utils/markdownMath")` 加载 KaTeX 后自动重渲染。
 */
export function useLazyArticleMarkdown(source: MaybeRefOrGetter<string | null | undefined>) {
  const sourceRef = toRef(source);
  const mathReady = ref(isArticleMathRendererReady());

  if (!import.meta.server) {
    watch(
      () => toValue(sourceRef) || "",
      (nextSource) => {
        if (mathReady.value || !hasMathExpression(nextSource)) {
          return;
        }
        void ensureArticleMathRendererLoaded().then(() => {
          mathReady.value = true;
        });
      },
      { immediate: true },
    );
  }

  const parsed = computed(() => {
    const raw = toValue(sourceRef) || "";
    if (import.meta.server) {
      return {
        html: "",
        headings: extractArticleHeadings(raw),
      };
    }
    // 建立对 mathReady 的响应式依赖：KaTeX chunk 异步加载完成后自动重渲公式。
    void mathReady.value;
    return renderMarkdownDocument(raw);
  });

  return {
    renderedHtml: computed(() => parsed.value.html),
    headings: computed(() => parsed.value.headings),
  };
}
