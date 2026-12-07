import MarkdownIt from "#markdown-it";
import markdownItIns from "#markdown-it-ins";
import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";
import css from "highlight.js/lib/languages/css";
import diff from "highlight.js/lib/languages/diff";
import go from "highlight.js/lib/languages/go";
import javascript from "highlight.js/lib/languages/javascript";
import json from "highlight.js/lib/languages/json";
import markdownLanguage from "highlight.js/lib/languages/markdown";
import plaintext from "highlight.js/lib/languages/plaintext";
import python from "highlight.js/lib/languages/python";
import sql from "highlight.js/lib/languages/sql";
import typescript from "highlight.js/lib/languages/typescript";
import xml from "highlight.js/lib/languages/xml";
import yaml from "highlight.js/lib/languages/yaml";

import {
  createMarkdownMathPlugin,
  hasMathExpression,
  normalizeMathBlocks,
  type MathExpressionRenderer,
} from "~/utils/markdownMathSyntax";
import { splitNoticeSegments, type NoticeSegment } from "~/utils/markdownNotice";
import { sanitizeArticleHtml } from "~/utils/sanitizeHtml";

export interface ArticleHeadingAnchor {
  id: string;
  href: string;
  title: string;
  level: number;
}

export interface RenderedArticleMarkdown {
  html: string;
  headings: ArticleHeadingAnchor[];
}

// 每套语法仅注册一次，别名走 registerAliases：
// 避免无语言标注代码块触发 `hljs.highlightAuto` 时把 bash/xml/js/ts/md/py/yml 等同一套语法重复打分 2–3 遍。
const registeredLanguages = [
  ["bash", bash, ["sh", "shell"]],
  ["css", css, []],
  ["diff", diff, []],
  ["go", go, []],
  ["javascript", javascript, ["js"]],
  ["json", json, []],
  ["markdown", markdownLanguage, ["md"]],
  ["plaintext", plaintext, ["text"]],
  ["python", python, ["py"]],
  ["sql", sql, []],
  ["typescript", typescript, ["ts"]],
  ["xml", xml, ["html", "vue"]],
  ["yaml", yaml, ["yml"]],
] as const;

for (const [name, language, aliases] of registeredLanguages) {
  hljs.registerLanguage(name, language);
  if (aliases.length > 0) {
    hljs.registerAliases([...aliases], { languageName: name });
  }
}

function escapeHtml(raw: string) {
  return raw
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

let activeMathRenderer: MathExpressionRenderer | null = null;
let mathRendererPromise: Promise<MathExpressionRenderer> | null = null;

/** 注入同步公式渲染器（供同步 API 与按需加载完成后复用）。 */
export function setArticleMathRenderer(renderer: MathExpressionRenderer): void {
  activeMathRenderer = renderer;
}

/** 当前进程是否已就绪 KaTeX 渲染器。 */
export function isArticleMathRendererReady(): boolean {
  return activeMathRenderer !== null;
}

/** 按需动态加载 KaTeX 模块（仅含数学公式的文章触发，无公式文章零下载）。 */
export async function ensureArticleMathRendererLoaded(): Promise<MathExpressionRenderer> {
  if (activeMathRenderer) {
    return activeMathRenderer;
  }
  if (!mathRendererPromise) {
    mathRendererPromise = import("./markdownMath").then((mod) => {
      activeMathRenderer = mod.renderMath;
      return mod.renderMath;
    });
  }
  return mathRendererPromise;
}

const dynamicMathPlugin = createMarkdownMathPlugin((latex, displayMode) => {
  if (activeMathRenderer) {
    return activeMathRenderer(latex, displayMode);
  }
  const tag = displayMode ? "div" : "span";
  return `<${tag} class="math-pending">${escapeHtml(latex)}</${tag}>`;
});

const noopMathPlugin = createMarkdownMathPlugin(() => "");

interface ParsedToken {
  type: string;
  tag: string;
  info?: string;
  content: string;
  attrSet: (name: string, value: string) => void;
}

type MarkdownRuntime = MarkdownIt & {
  parse: (source: string, env: Record<string, unknown>) => ParsedToken[];
  renderer: {
    render: (tokens: unknown[], options: unknown, env: Record<string, unknown>) => string;
    rules: {
      fence?: (
        tokens: Array<{ info?: string; content: string }>,
        idx: number,
        options: unknown,
        env: unknown,
        self: { renderToken: (tokens: unknown[], idx: number, options: unknown) => string },
      ) => string;
      table_open?: (
        tokens: unknown[],
        idx: number,
        options: unknown,
        env: unknown,
        self: { renderToken: (tokens: unknown[], idx: number, options: unknown) => string },
      ) => string;
      table_close?: (
        tokens: unknown[],
        idx: number,
        options: unknown,
        env: unknown,
        self: { renderToken: (tokens: unknown[], idx: number, options: unknown) => string },
      ) => string;
    };
  };
  options: unknown;
};

const markdown = new MarkdownIt({
  breaks: true,
  linkify: true,
  // 必须开 HTML：正文里的内联 SVG 是原始 HTML，关着就只会被转义成源码文本。
  //
  // 放行原始 HTML 等于把注入面交给渲染层，所以下面**必须**过一遍消毒
  // （sanitizeArticleHtml），两者是配套的一对，不能只改一边。
  html: true,
  highlight(code, language) {
    if (language && hljs.getLanguage(language)) {
      const highlighted = hljs.highlight(code, { language, ignoreIllegals: true }).value;
      return `<pre><code class="hljs language-${language}">${highlighted}</code></pre>`;
    }

    const highlighted = hljs.highlightAuto(code).value;
    return `<pre><code class="hljs">${highlighted}</code></pre>`;
  },
});
markdown.use(dynamicMathPlugin);
markdown.use(markdownItIns);

const markdownRuntime = markdown as MarkdownRuntime;

// 仅解析目录用实例：与主实例共享完全相同的语法规则，但不跑 highlight.js / KaTeX / DOMPurify，
// 用于 SSR 阶段提取文章大纲（MarkdownShadowPreview 在服务端不渲染正文 HTML）。
const headingParser = new MarkdownIt({
  breaks: true,
  linkify: true,
  html: true,
});
headingParser.use(noopMathPlugin);
headingParser.use(markdownItIns);
const headingRuntime = headingParser as MarkdownRuntime;

const defaultFenceRenderer = markdownRuntime.renderer.rules.fence?.bind(markdownRuntime.renderer.rules);
markdownRuntime.renderer.rules.fence = (tokens, idx, options, env, self) => {
  const token = tokens[idx];
  if (!token) {
    return "";
  }
  const language = token?.info?.trim().split(/\s+/u)[0]?.toLowerCase();
  if (language === "mermaid") {
    return `<div class="mermaid">${escapeHtml(token.content || "")}</div>\n`;
  }
  if (defaultFenceRenderer) {
    return defaultFenceRenderer(tokens, idx, options, env, self);
  }
  return self.renderToken(tokens as unknown[], idx, options);
};

const defaultTableOpenRenderer = markdownRuntime.renderer.rules.table_open?.bind(markdownRuntime.renderer.rules);
markdownRuntime.renderer.rules.table_open = (tokens, idx, options, env, self) => {
  const opened = defaultTableOpenRenderer
    ? defaultTableOpenRenderer(tokens, idx, options, env, self)
    : self.renderToken(tokens, idx, options);
  return `<div class="markdown-table-wrap">${opened}`;
};

const defaultTableCloseRenderer = markdownRuntime.renderer.rules.table_close?.bind(markdownRuntime.renderer.rules);
markdownRuntime.renderer.rules.table_close = (tokens, idx, options, env, self) => {
  const closed = defaultTableCloseRenderer
    ? defaultTableCloseRenderer(tokens, idx, options, env, self)
    : self.renderToken(tokens, idx, options);
  return `${closed}</div>\n`;
};

function createHeadingId(title: string, serial: number, usedIds: Map<string, number>) {
  const normalized = title
    .toLowerCase()
    .trim()
    .replace(/[^\p{L}\p{N}\u4e00-\u9fa5]+/gu, "-")
    .replace(/^-+|-+$/g, "");

  const base = normalized || `section-${serial}`;
  const currentCount = usedIds.get(base) || 0;
  usedIds.set(base, currentCount + 1);
  return currentCount === 0 ? base : `${base}-${currentCount + 1}`;
}

interface RenderState {
  headings: ArticleHeadingAnchor[];
  usedIds: Map<string, number>;
  headingSerial: number;
}

/** 给标题 token 补 id 并登记目录项（h1~h4）。 */
function collectHeadings(tokens: ParsedToken[], state: RenderState) {
  for (let index = 0; index < tokens.length; index += 1) {
    const token = tokens[index];
    if (!token || token.type !== "heading_open") {
      continue;
    }

    const inlineToken = tokens[index + 1];
    if (!inlineToken || inlineToken.type !== "inline") {
      continue;
    }

    state.headingSerial += 1;
    const level = Number(token.tag.slice(1));
    const title = inlineToken.content.trim() || `章节 ${state.headingSerial}`;
    const id = createHeadingId(title, state.headingSerial, state.usedIds);
    token.attrSet("id", id);

    if (level >= 1 && level <= 4) {
      state.headings.push({
        id,
        href: `#${id}`,
        title,
        level,
      });
    }
  }
}

function preprocessMarkdownSource(source: string): string {
  const withUnderline =
    source.includes("<u") || source.includes("<U")
      ? source.replace(/<u>([\s\S]*?)<\/u>/gi, "++$1++")
      : source;
  return normalizeMathBlocks(withUnderline);
}

function renderSegment(segment: NoticeSegment, state: RenderState): string {
  const tokens = markdownRuntime.parse(segment.source, {});
  collectHeadings(tokens, state);
  const rendered = markdownRuntime.renderer.render(tokens, markdownRuntime.options, {});

  if (segment.type === "markdown") {
    return rendered;
  }

  const title = segment.title
    ? `<p class="markdown-notice__title">${escapeHtml(segment.title)}</p>`
    : "";

  return `<div class="markdown-notice markdown-notice--${segment.tone}">${title}${rendered}</div>\n`;
}

/**
 * 仅提取正文标题大纲（h1~h4），跳过代码高亮、KaTeX 与 DOMPurify。
 * 与 `renderMarkdownDocument(source).headings` 严格等价。
 */
export function extractArticleHeadings(source: string): ArticleHeadingAnchor[] {
  if (!source.trim()) {
    return [];
  }

  const normalizedSource = preprocessMarkdownSource(source);
  const state: RenderState = {
    headings: [],
    usedIds: new Map<string, number>(),
    headingSerial: 0,
  };

  for (const segment of splitNoticeSegments(normalizedSource)) {
    const tokens = headingRuntime.parse(segment.source, {});
    collectHeadings(tokens, state);
  }

  return state.headings;
}

/**
 * 渲染正文 Markdown（不静态引入 KaTeX；若已加载公式渲染器则同步产出 KaTeX HTML）。
 */
export function renderMarkdownDocument(source: string): RenderedArticleMarkdown {
  if (!source.trim()) {
    return {
      html: "<p>暂无正文内容。</p>",
      headings: [],
    };
  }

  const normalizedSource = preprocessMarkdownSource(source);
  const state: RenderState = {
    headings: [],
    usedIds: new Map<string, number>(),
    headingSerial: 0,
  };

  const html = splitNoticeSegments(normalizedSource)
    .map((segment) => renderSegment(segment, state))
    .join("");

  return {
    // 所有渲染路径（含提示块、mermaid、katex）都经过同一次消毒，
    // 避免某条分支漏掉。
    html: sanitizeArticleHtml(html),
    headings: state.headings,
  };
}

export { hasMathExpression };
