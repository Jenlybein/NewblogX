import { computed, toRef, toValue } from "vue";
import type { MaybeRefOrGetter } from "vue";
import {
  extractArticleHeadings,
  renderMarkdownDocument,
  setArticleMathRenderer,
  type ArticleHeadingAnchor,
  type RenderedArticleMarkdown,
} from "~/utils/articleMarkdownCore";
import { renderMath } from "~/utils/markdownMath";

export type { ArticleHeadingAnchor, RenderedArticleMarkdown };
export { extractArticleHeadings };

// 同步入口（供单测与显式同步调用方使用）：保持既有行为逐字一致。
setArticleMathRenderer(renderMath);

/**
 * 把 markdown 源渲染成正文 HTML（导出供单测直接断言，不必挂载页面）。
 *
 * 提示块走 `splitNoticeSegments` 切分后逐段渲染；标题锚点在两条路径上都收集，
 * 保证提示块里的标题也能进目录。
 */
export function renderArticleMarkdown(source: string): RenderedArticleMarkdown {
  setArticleMathRenderer(renderMath);
  return renderMarkdownDocument(source);
}

export function useArticleMarkdown(source: MaybeRefOrGetter<string | null | undefined>) {
  const sourceRef = toRef(source);

  const parsed = computed(() => renderArticleMarkdown(toValue(sourceRef) || ""));

  return {
    renderedHtml: computed(() => parsed.value.html),
    headings: computed(() => parsed.value.headings),
  };
}
