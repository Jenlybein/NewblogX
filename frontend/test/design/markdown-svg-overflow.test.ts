import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import { MARKDOWN_THEME_CSS } from "~/utils/markdownThemeCss";

/**
 * 正文字内联 SVG 的横向兜底（`svg 图突破网页`）。
 *
 * 为什么是静态门禁：正文渲染在 Shadow DOM 里，样式来自 `MARKDOWN_THEME_CSS`，
 * 而 happy-dom 没有布局引擎 —— 「820px 的图会不会画到列外面」在单测里量不出来，
 * 只能约束**规则本身**必须存在，几何由真浏览器验（见本文件末尾的说明）。
 *
 * 事故形状（线上 387631490596343809）：作者（或模型起草）把三张图画成
 * `<svg width="820" height="424">`，正文列 `--type-measure` 是 92ch ≈ 818px，
 * 桌面 1250 窗口只差 2px、窄一档就差 100px+ —— 图压过右栏间隙、把文档撑出
 * 横向滚动条。而主题里当时只有 `img` / `.mermaid` / 表格有兜底，裸 SVG 一条没有。
 *
 * 这里钉住四件事：图容器自己滚、图本身缩放、窄屏有可读下限、不许用「裁掉」冒充修复。
 */
const projectDir = process.cwd();
const repoRoot = join(projectDir, "..");
const css = MARKDOWN_THEME_CSS;

/** 取一条规则花括号里的声明块（按选择器文本定位，够用且比正则好读）。 */
function ruleBody(selector: string): string {
  const start = css.indexOf(selector);
  if (start < 0) {
    throw new Error(`MARKDOWN_THEME_CSS 里找不到规则：${selector}`);
  }
  const open = css.indexOf("{", start);
  const close = css.indexOf("}", open);
  if (open < 0 || close < 0) {
    throw new Error(`规则没有闭合：${selector}`);
  }
  return css.slice(open + 1, close);
}

describe("正文里的内联 SVG 不许画到正文列外面", () => {
  it(".svg-block 是滚动容器：宽度跟随列，横向溢出自己吞", () => {
    const body = ruleBody(".markdown-body .svg-block {");

    expect(body).toMatch(/overflow-x:\s*auto/u);
    // 只给 overflow-y 时规范会把另一轴的 visible 算成 auto，这里显式钉住。
    expect(body).toMatch(/overflow-y:\s*hidden/u);
    expect(body).toMatch(/max-width:\s*100%/u);
    // 滚动容器必须能被列宽约束住，否则它自己就是溢出的那一层。
    expect(body).toMatch(/width:\s*100%/u);
  });

  it("图本身缩放到容器宽：max-width + height:auto 都要带 !important", () => {
    const body = ruleBody(".markdown-body svg {");

    // payload 里的 `style="width:820px"` 只有 !important 压得住；height:auto 保证
    // viewBox 存在时按比例缩、不被写死的 height="424" 拉变形。
    expect(body).toMatch(/max-width:\s*100%\s*!important/u);
    expect(body).toMatch(/height:\s*auto\s*!important/u);
  });

  it("图例式 SVG 是块级内容：独占一行，不挂在行盒上留基线缝", () => {
    const body = ruleBody(".markdown-body .svg-block > svg,\n.markdown-body > svg,");

    expect(body).toMatch(/display:\s*block/u);
    expect(body).toMatch(/margin-inline:\s*auto/u);
  });

  it("≤640px 有可读下限：缩到 560 就停，剩下的交给 .svg-block 横滚", () => {
    const mediaStart = css.indexOf("@media (max-width: 640px)");
    expect(mediaStart).toBeGreaterThan(-1);

    const media = css.slice(mediaStart);
    const body = ruleBody(".markdown-body .svg-block > svg {");

    // 只给 .svg-block 里的图（作者显式声明的图例），别把正文小图标一起撑大。
    expect(media).toContain(".markdown-body .svg-block > svg {");
    expect(body).toMatch(/min-width:\s*560px/u);
    // min > max 时由 min 生效 —— 这条是"整图可见"与"字还读得清"的分界，写清楚理由。
    expect(media).toMatch(/min-width\s*>\s*max-width|min > max/u);
  });

  it("不许用裁掉冒充修复：正文与 shadow 宿主都不加 overflow 裁切", () => {
    const markdownBody = ruleBody(".markdown-body {");
    expect(markdownBody).not.toMatch(/overflow(-x|-y)?:/u);

    const shadowSource = readFileSync(join(projectDir, "app/components/studio/MarkdownShadowPreview.vue"), "utf8");
    const hostStart = shadowSource.indexOf(":host {");
    expect(hostStart).toBeGreaterThan(-1);
    const hostBlock = shadowSource.slice(hostStart, shadowSource.indexOf("}", hostStart));
    // 裁掉只是"看不见"，图的内容和右栏遮挡都还在（2161 那条老账本同理）。
    expect(hostBlock).not.toMatch(/overflow/u);
  });

  it("已有兜底不回归：mermaid 与表格仍然各自滚动", () => {
    expect(ruleBody(".markdown-body .mermaid {")).toMatch(/overflow-x:\s*auto/u);
    expect(ruleBody(".markdown-body .mermaid svg {")).toMatch(/max-width:\s*100%/u);
    expect(ruleBody(".markdown-body .markdown-table-wrap {")).toMatch(/overflow-x:\s*auto/u);
  });
});

describe("仓库自己的图例必须写响应式宽度（靠规范别只靠兜底）", () => {
  it("docs 下的每张内联 SVG 图例都带 width:100% 的 style", () => {
    const docsRoot = join(repoRoot, "docs");
    const files = (readdirSync(docsRoot, { recursive: true }) as string[])
      .filter((name) => name.endsWith(".md"))
      .map((name) => join(docsRoot, name));

    const offenders: string[] = [];
    for (const path of files) {
      // 文档里讨论 `<svg>` 本身（ADR-0017 就在讲这个标签）不算图例：
      // 先去掉围栏代码块与行内代码，再只认带 viewBox 的、真正的图。
      const source = readFileSync(path, "utf8")
        .replace(/^```[\s\S]*?^```/gmu, "")
        .replace(/`[^`\n]*`/gu, "");

      for (const tag of source.match(/<svg\b[^>]*>/giu) ?? []) {
        if (!/viewbox/iu.test(tag)) {
          continue;
        }
        // 兜底只管"不突破版面"，整图可读还得靠作者写对：width:100% + 合理的 max-width。
        if (!/style="[^"]*width:\s*100%/u.test(tag)) {
          offenders.push(`${path.replace(repoRoot, "..").replace(/\\/gu, "/")} → ${tag.slice(0, 90)}`);
        }
      }
    }

    expect(offenders).toEqual([]);
  });
});
