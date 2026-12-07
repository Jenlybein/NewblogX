import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { ApiBusinessError, ApiTimeoutError } from "~/services/http/errors";
import { formatRuntimeConfigError } from "~/utils/runtimeConfigOwnership";

const appDir = join(process.cwd(), "app");

function collectFiles(dir: string, exts: readonly string[]): string[] {
  const out: string[] = [];
  for (const ent of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, ent.name);
    if (ent.isDirectory()) {
      out.push(...collectFiles(full, exts));
    } else if (exts.some((ext) => ent.name.endsWith(ext))) {
      out.push(full);
    }
  }
  return out;
}

/** Detect PostCSS-breaking `//` single-line comments outside strings, url(), and block comments. */
export function findIllegalCssLineComments(source: string): number[] {
  const badLines: number[] = [];
  let inBlockComment = false;
  const lines = source.split(/\r?\n/u);

  for (let idx = 0; idx < lines.length; idx += 1) {
    const line = lines[idx]!;
    let quote: string | null = null;
    for (let i = 0; i < line.length; i += 1) {
      const ch = line[i]!;
      const next = line[i + 1] ?? "";
      if (inBlockComment) {
        if (ch === "*" && next === "/") {
          inBlockComment = false;
          i += 1;
        }
        continue;
      }
      if (quote) {
        if (ch === "\\") {
          i += 1;
        } else if (ch === quote) {
          quote = null;
        }
        continue;
      }
      if (ch === "'" || ch === '"') {
        quote = ch;
        continue;
      }
      if (ch === "/" && next === "*") {
        inBlockComment = true;
        i += 1;
        continue;
      }
      if (ch === "/" && next === "/") {
        const before = line.slice(0, i);
        if (!/(?:https?:|data:|url\(\s*)$/iu.test(before)) {
          badLines.push(idx + 1);
          break;
        }
      }
    }
  }
  return badLines;
}

/** Detect production cross-package imports referencing `frontend/` (breaks standalone admin Docker build). */
export function findCrossAppImports(source: string): string[] {
  const hits: string[] = [];
  const re = /(?:from|import)\s*\(?['"]([^'"]+)['"]\)?/gu;
  let m: RegExpExecArray | null;
  while ((m = re.exec(source))) {
    const spec = m[1]!;
    if (/(?:^|\/)\.\.\/(?:\.\.\/)*frontend(?:\/|$)/u.test(spec)) {
      hits.push(spec);
    }
  }
  return hits;
}

describe("BUG-205: SettingsAi save button copy avoids misleading site-level wording", () => {
  it("labels AI basics save action and toast for AI config rather than 站点级设置", () => {
    const src = readFileSync(join(appDir, "components/settings/SettingsAi.vue"), "utf8");
    expect(src).not.toContain("站点级设置");
    expect(src).toContain("保存基础与外观配置");
    expect(src).toContain("AI 基础与外观配置已保存");
  });
});

describe("BUG-208: admin production app has zero cross-package imports into reader frontend", () => {
  it("rejects synthetic ../frontend import (gate canary) and scans real app sources clean", () => {
    expect(findCrossAppImports(`import { x } from '../../../frontend/app/utils/sidebarCards'`)).toHaveLength(1);
    expect(findCrossAppImports(`import { x } from '~/utils/sidebarCardsPreview'`)).toHaveLength(0);

    const files = collectFiles(appDir, [".ts", ".mts", ".js", ".mjs", ".vue"]);
    expect(files.length).toBeGreaterThan(20);
    for (const file of files) {
      const hits = findCrossAppImports(readFileSync(file, "utf8"));
      expect(hits, `cross-app import in ${file}`).toEqual([]);
    }
  });

  it("scans frontend_admin/test sources clean of ../frontend module imports", () => {
    const testDir = join(process.cwd(), "test");
    const lineImportRe = /^\s*(?:import|export)\b[^'"\n]*['"](?:\.\.\/)+frontend(?:\/|['"])/mu;
    const files = collectFiles(testDir, [".ts", ".mts", ".js", ".mjs", ".vue"]);
    expect(files.length).toBeGreaterThan(20);
    for (const file of files) {
      expect(readFileSync(file, "utf8"), `cross-app import in ${file}`).not.toMatch(lineImportRe);
    }
  });
});

describe("BUG-215: admin CSS stylesheets contain no PostCSS-breaking // line comments", () => {
  it("catches synthetic // comments while permitting /* */ and https:// URLs (gate canary)", () => {
    const sample = [
      "/* valid block comment with // inside */",
      ".bg { background: url('https://cdn.example.com/a.png'); }",
      ".bad { color: var(--color-ink); // breaks postcss }",
      "// leading illegal comment",
    ].join("\n");
    expect(findIllegalCssLineComments(sample)).toEqual([3, 4]);
  });

  it("all frontend_admin/app/assets/css/*.css files are clean of // comments", () => {
    const cssFiles = collectFiles(join(appDir, "assets/css"), [".css"]);
    expect(cssFiles.length).toBeGreaterThan(0);
    for (const file of cssFiles) {
      expect(findIllegalCssLineComments(readFileSync(file, "utf8")), file).toEqual([]);
    }
  });
});

describe("BUG-222: content filter save preserves backend validation error message", () => {
  it("returns ApiBusinessError validation messages verbatim instead of swallowing into generic 保存失败", () => {
    const biz = new ApiBusinessError("词条「测」是单字词，不允许入表", 1001);
    expect(formatRuntimeConfigError(biz, "保存失败：词表未能写入")).toBe(
      "词条「测」是单字词，不允许入表",
    );

    const timeout = new ApiTimeoutError("/admin/site/content_filter", 120_000);
    expect(formatRuntimeConfigError(timeout, "保存失败")).toContain("120 秒");

    expect(formatRuntimeConfigError(new Error("network reset"), "保存失败")).toBe(
      "保存失败：network reset",
    );
    expect(formatRuntimeConfigError("opaque", "保存失败：词表未能写入")).toBe(
      "保存失败：词表未能写入",
    );
  });
});

describe("BUG-226: article-review nested route uses index.vue so child keywords page renders", () => {
  it("uses pages/site/article-review/index.vue without sibling article-review.vue", () => {
    expect(existsSync(join(appDir, "pages/site/article-review/index.vue"))).toBe(true);
    expect(existsSync(join(appDir, "pages/site/article-review.vue"))).toBe(false);
    const reviewSrc = readFileSync(
      join(appDir, "components/settings/SettingsArticleReview.vue"),
      "utf8",
    );
    const templateMatch = reviewSrc.match(/<template>([\s\S]*?)<\/template>/u);
    expect(templateMatch?.[1] ?? "").not.toMatch(/\*\*[^*]+\*\*/u);
  });
});

describe("BUG-230: no duplicated 票 票 ticket prefix typo remains in admin sources", () => {
  it("scans frontend_admin/app files for accidental '票 票 ' duplication", () => {
    const files = collectFiles(appDir, [".ts", ".vue", ".css"]);
    expect(files.length).toBeGreaterThan(20);
    for (const file of files) {
      expect(readFileSync(file, "utf8"), file).not.toMatch(/票\s+票\s+\d/u);
    }
  });
});
