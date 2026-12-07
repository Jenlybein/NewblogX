import katex from "katex";
import type MarkdownIt from "markdown-it";

import { errorMessage } from "~/utils/errorMessage";
import {
  createMarkdownMathPlugin,
  hasMathExpression,
  hasRenderedMath,
  normalizeMathBlocks,
} from "~/utils/markdownMathSyntax";

export { createMarkdownMathPlugin, hasMathExpression, hasRenderedMath, normalizeMathBlocks };

/**
 * 正文数学公式（`$…$` 行内、`$$…$$` 块级）。
 *
 * # 为什么自己写而不用 `markdown-it-katex`
 *
 * 那个包停在 2019 年，`dependencies` 里写死 `katex@^0.6.0` —— pnpm 会为此**另装一份
 * 0.6**，于是页面上出现了两件坏事：
 *
 * 1. 渲染用的是 0.6 的富文本结构（`.base textstyle uncramped` / `.mathit` /
 *    `fontsize-ensurer`），而站点加载的 CSS 是 0.16 的 —— 两代类名对不上，公式排版塌成
 *    一排散字；这就是"公式看起来像乱码"的真因；
 * 2. 0.6 不认识 `\tag`（正文里每个 `$$` 公式都带 `\tag{3.x}`），解析直接抛错，而那个包
 *    在 catch 里 **把 LaTeX 源码原样吐回页面** —— 读者看到的就是 `y = \sigma(\vec{w}^T
 *    \cdot \vec{x}) \quad \tag{3.1}` 这种源码。
 *
 * 这里不复刻它的分隔符判定，而是用 markdown-it 自己的 `ruler` 挂两个规则，渲染统一走
 * 站点依赖的 `katex@0.16`。解析失败时**不再吐源码**，而是给一段带 `math-error` 标记的
 * 降级文本：作者能看出"这里有问题"，读者也不会被 LaTeX 源码糊一脸。
 */

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

/**
 * 把一段 LaTeX 渲染成 KaTeX 的 HTML。
 *
 * `strict: "ignore"`：正文里有中文 `\text{}`、`\ ` 之类的宽松写法，0.16 默认会往
 * 服务端日志刷几百条警告；这里只要结果正确，不评审写法。
 *
 * 失败时降级成 `.math-error`：保留源码文本（读者至少能看懂式子），但带上虚线标记与
 * `title`，让"这里有语法错误"变得可诊断 —— 之前的做法是把源码当正文吐出来，谁也看不出
 * 是该改文章还是该改渲染器。
 */
export function renderMath(latex: string, displayMode: boolean): string {
  try {
    return katex.renderToString(latex, {
      displayMode,
      throwOnError: true,
      strict: "ignore",
      trust: false,
    });
  } catch (error) {
    const message = errorMessage(error, "公式解析失败");
    const tone = displayMode ? " math-error--display" : "";
    return `<span class="math-error${tone}" role="note" title="${escapeHtml(message)}">${escapeHtml(
      latex,
    )}</span>`;
  }
}

const katexPlugin = createMarkdownMathPlugin(renderMath);

/** 注册到 markdown-it 实例上。 */
export function markdownMath(md: MarkdownIt): void {
  katexPlugin(md);
}
