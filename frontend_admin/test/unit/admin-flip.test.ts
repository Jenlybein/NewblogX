import { readFileSync, readdirSync } from "node:fs";
import { join, relative, sep } from "node:path";

import { describe, expect, it } from "vitest";

/**
 * 后台翻转的结构断言（#22）：
 *   - 两端 tokens.css 逐字节一致（后台特有变体已合并进主表）；
 *   - admin.css 全量走语义层、圆角从阶梯取、无克莱因蓝、无后台玻璃；
 *   - 每页都有可见主题开关（默认布局顶栏 + 登录/初始化布局）；
 *   - 暗色正式启用（app.vue 接 token 的第二份取值）。
 *
 * 这些断言读的是**真实文件**，不做 mock：它们要拦的是"改了一半"这类事故。
 */
const projectDir = process.cwd();
const appDir = join(projectDir, "app");
const repoRoot = join(projectDir, "..");

const tokensCss = readFileSync(join(appDir, "assets/css/tokens.css"), "utf8");
const readerTokensCss = readFileSync(join(repoRoot, "frontend/app/assets/css/tokens.css"), "utf8");
const adminCss = readFileSync(join(appDir, "assets/css/admin.css"), "utf8");
const nuxtConfig = readFileSync(join(projectDir, "nuxt.config.ts"), "utf8");
const appVue = readFileSync(join(appDir, "app.vue"), "utf8");
const shellVue = readFileSync(join(appDir, "components/admin/AdminShell.vue"), "utf8");
const authLayout = readFileSync(join(appDir, "layouts/auth.vue"), "utf8");
const defaultLayout = readFileSync(join(appDir, "layouts/default.vue"), "utf8");

/** 去掉注释：注释里可以提到旧 token 名/旧写法（可读性需要），不算"还在用"。 */
function stripComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//gu, "").replace(/\/\/[^\n]*/gu, "");
}

const adminCssCode = stripComments(adminCss);

/** 页面文件清单（相对 app/ 的路径）。 */
function pageFiles(): string[] {
  const pages: string[] = [];
  const walk = (dir: string) => {
    for (const name of readdirSync(dir, { withFileTypes: true })) {
      const full = join(dir, name.name);
      if (name.isDirectory()) {
        walk(full);
        continue;
      }
      if (name.name.endsWith(".vue")) pages.push(relative(appDir, full).split(sep).join("/"));
    }
  };
  walk(join(appDir, "pages"));
  return pages.sort();
}

describe("两端 tokens.css 逐字节一致（后台特有变体合并进主表）", () => {
  it("内容完全相同（同源义务，不是两份可漂移的配置）", () => {
    expect(tokensCss).toBe(readerTokensCss);
  });

  it("后台特有的语义变体也在同一张表里（合并而不是各留一份）", () => {
    for (const token of [
      "--color-surface-glass",
      "--color-on-strong-line",
      "--color-on-strong-soft",
      "--font-mono",
    ]) {
      expect(tokensCss).toContain(`${token}:`);
    }
  });

  it("克莱因蓝与旧蓝档全部消失（后台旧值随读者站取中性石墨阶）", () => {
    expect(stripComments(tokensCss)).not.toMatch(/--jelly-blue/iu);
    expect(tokensCss).not.toMatch(/#002fa7/iu);
    expect(tokensCss).not.toMatch(/rgb\(0\s*47\s*167/iu);
  });

  it("后台额定语义 token 与读者站同名同值（明暗两份都在）", () => {
    for (const token of [
      "--color-ink",
      "--color-bg-page",
      "--color-surface",
      "--color-focus",
      "--color-danger-ink",
    ]) {
      const pattern = new RegExp(`${token}\\s*:\\s*([^;]+);`, "gu");

      // 明暗各一份：同一组名字出现两处（值可以相同表达式、由基底翻转决定实际色）。
      expect([...tokensCss.matchAll(pattern)].length, token).toBeGreaterThanOrEqual(2);
    }

    // 取值本身是中性石墨阶（不是旧的蓝档）。
    expect(tokensCss).toContain("--color-ink: #1c1b19;");
    expect(tokensCss).toContain("--color-ink: #f5f5f7;");
    expect(tokensCss).toContain("--color-bg-page: #161617;");
  });
});

describe("admin.css 全量走语义层（后台颜色只有一个来源）", () => {
  it("不再消费任何原始层色相（--jelly-* 全部退出后台样式）", () => {
    expect(adminCssCode).not.toMatch(/var\(--jelly-/u);
  });

  it("圆角从五档阶梯取：没有 `border-radius: 0` 反例，也不许字面量", () => {
    const radiusValues = [...adminCssCode.matchAll(/border-radius:\s*([^;]+);/gu)].map((match) =>
      match[1]!.replace(/\s+/gu, " ").trim(),
    );

    expect(radiusValues.length).toBeGreaterThan(8);
    for (const value of radiusValues) {
      expect(value).toMatch(/^var\(--radius-(?:sm|md|lg|xl|pill)\)$/u);
    }
    expect(adminCssCode).not.toMatch(/border-radius:\s*0/u);
  });

  it("圆角映射到正确的档位：卡片/面板 20、控件 8、胶囊 pill", () => {
    expect(adminCssCode).toMatch(/\.admin-card\s*\{[^}]*border-radius: var\(--radius-lg\)/u);
    expect(adminCssCode).toMatch(/\.admin-stat-card\s*\{[^}]*border-radius: var\(--radius-lg\)/u);
    expect(adminCssCode).toMatch(/\.admin-user-pill\s*\{[^}]*border-radius: var\(--radius-pill\)/u);
    expect(adminCssCode).toMatch(/\.admin-chart\s*\{[^}]*border-radius: var\(--radius-lg\)/u);
    expect(adminCssCode).toMatch(/\.admin-login-hero\s*\{[^}]*border-radius: var\(--radius-lg\)/u);
  });

  it("不做后台玻璃：侧栏 / 顶栏 / 登录卡都不再上 backdrop-filter", () => {
    expect(adminCssCode).not.toMatch(/backdrop-filter/u);
    expect(adminCssCode).not.toMatch(/var\(--glass-/u);
  });

  it("登录页 hero 是固定深墨面（亮暗两态都用深墨 + 浅字，不随主题翻转）", () => {
    // 验收反馈「亮暗色用反了」的病根：以前拿会翻转的 --color-ink 当背景、
    // --color-on-strong 当字色，暗色主题里就变成刺眼的亮面板。改回固定深墨面。
    expect(adminCssCode).toMatch(/\.admin-login-hero\s*\{[^}]*background: linear-gradient\(135deg, var\(--color-surface-inverse\)/u);
    expect(adminCssCode).toMatch(/\.admin-login-hero\s*\{[^}]*color: var\(--color-on-inverse\)/u);
    expect(adminCssCode).toMatch(/\.admin-login-hero \.muted,[\s\S]{0,80}color: var\(--color-on-inverse-muted\)/u);
    // 会随主题翻转的两枚 token 不得再出现在这个 hero 上。
    const heroBlock = /\.admin-login-hero\s*\{([^}]*)\}/u.exec(adminCssCode)?.[1] ?? "";
    expect(heroBlock).not.toContain("var(--color-on-strong)");
    expect(heroBlock).not.toContain("background: linear-gradient(135deg, var(--color-ink)");
    expect(heroBlock).not.toContain("var(--color-ink-muted)");
    // 旧的「蓝 → 暖灰」渐变必须整段消失。
    expect(adminCssCode).not.toMatch(/var\(--jelly-warm\)/u);
  });

  it("暗色蒙层用 --color-surface-inverse 而非 --color-ink（防止暗色下反白成乳白雾）", () => {
    for (const selector of [".entity-tile__hover", ".collection-overlay__scrim", ".admin-sider-scrim"]) {
      const pattern = new RegExp(`${selector.replace(/\./gu, "\\.")}\\s*\\{([^}]*)\\}`, "gu");
      const combined = [...adminCssCode.matchAll(pattern)].map((m) => m[1]).join("\n");
      expect(combined, `${selector} 必须存在`).not.toBe("");
      expect(combined, `${selector} 应使用 --color-surface-inverse`).toContain("var(--color-surface-inverse)");
      expect(combined, `${selector} 不得用 --color-ink 混蒙层`).not.toContain("var(--color-ink)");
    }
  });

  it("设置面板支持宽变体（1080px），默认字段上限不覆盖显式 .admin-field--* 类", () => {
    expect(adminCssCode).toMatch(/\.admin-settings-panel--wide\s*\{[^}]*max-width:\s*1080px/u);
    expect(adminCssCode).toMatch(/\.admin-field--select\s*\{[^}]*min-width:/u);
    // 默认上限规则必须排除显式 .admin-field--* 类，避免 520px 覆盖 560px 的 --long / --url。
    expect(adminCssCode).toMatch(/:not\(\[class\*=['"]admin-field--['"]\]\)/u);
  });

  it("全站不再引用未定义的 --border-subtle 变量", () => {
    const walk = (dir: string, out: string[] = []): string[] => {
      for (const entry of readdirSync(dir, { withFileTypes: true })) {
        const full = join(dir, entry.name);
        if (entry.isDirectory()) {
          walk(full, out);
          continue;
        }
        if (entry.name.endsWith(".vue") || entry.name.endsWith(".css")) {
          if (readFileSync(full, "utf8").includes("--border-subtle")) {
            out.push(relative(appDir, full).split(sep).join("/"));
          }
        }
      }
      return out;
    };
    expect(walk(appDir)).toEqual([]);
  });

  it("登录 / 初始化页的字标明确要求 inverse（深墨面上必须浅字，两态都不隐身）", () => {
    for (const page of ["app/pages/login.vue", "app/pages/setup.vue"]) {
      const source = readFileSync(join(projectDir, page), "utf8");
      expect(source, page).toContain('tone="inverse"');
      expect(source, `${page} 不再残留重复「运营后台」文案`).not.toContain("运营后台");
    }
    expect(readFileSync(join(projectDir, "app/pages/login.vue"), "utf8")).not.toContain(
      "请输入管理员账号与密码",
    );
    expect(readFileSync(join(projectDir, "app/pages/setup.vue"), "utf8")).not.toContain(
      "这是唯一一次不需要登录就能建账号的机会",
    );
    // 组件默认仍是 page（顶栏等浅/暗底上随主题翻转），别把默认值改坏。
    const wordmark = readFileSync(join(appDir, "components/admin/BrandWordmark.vue"), "utf8");
    expect(wordmark).toContain('tone?: "page" | "inverse"');
    expect(wordmark).toContain('{ size: "md", layout: "inline", tone: "page" }');
    expect(wordmark).toContain('"text-inverse"');
    expect(wordmark).toContain('"text-inverse-muted"');
  });

  it("动效收口：hover 规则受精确指针媒体查询守护，减弱动态效果下位移归零", () => {
    // ThemeToggle 使用图标切换过渡。
    const toggle = readFileSync(join(appDir, "components/admin/ThemeToggle.vue"), "utf8");
    expect(toggle).toContain("<Transition");
    expect(toggle).toContain("admin-theme-swap");

    // 关键 hover 选择器必须位于 @media (hover: hover) and (pointer: fine) 内部（按大括号配对抽取完整块）。
    const extractMediaBodies = (css: string, headerRe: RegExp): string => {
      const bodies: string[] = [];
      for (const match of css.matchAll(headerRe)) {
        const openBrace = css.indexOf("{", match.index!);
        if (openBrace < 0) continue;
        let depth = 0;
        for (let i = openBrace; i < css.length; i += 1) {
          if (css[i] === "{") depth += 1;
          else if (css[i] === "}") {
            depth -= 1;
            if (depth === 0) {
              bodies.push(css.slice(openBrace + 1, i));
              break;
            }
          }
        }
      }
      return bodies.join("\n");
    };

    const hoverMediaMatches = extractMediaBodies(
      adminCssCode,
      /@media\s*\(hover:\s*hover\)\s*and\s*\(pointer:\s*fine\)\s*\{/gu,
    );
    for (const selector of [
      ".tag-card:hover",
      ".grouped-grid__collapse:hover",
      ".entity-tile__action:hover",
      ".admin-breadcrumb__link:hover",
    ]) {
      expect(hoverMediaMatches, `${selector} 必须包在 fine pointer 媒体查询内`).toContain(selector);
    }

    // prefers-reduced-motion 必须把交互位移归零（包含 .tag-card:hover）。
    const reducedBlock = extractMediaBodies(
      adminCssCode,
      /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{/gu,
    );
    expect(reducedBlock).toContain(".tag-card:hover");
    expect(reducedBlock).toContain("transform: none");
  });

  it("图表颜色只从设计 token 解析（手写图的柱 / 折线样式已退场）", () => {
    // 票 349：手写柱状图与折线图换成 ECharts，所以 CSS 里不再有柱 / 线的样式。
    // 等价门禁落到组件上：图表只能通过 token 探针取色，源码里不许出现裸色值。
    expect(adminCssCode).not.toMatch(/\.admin-chart__bar\s*\{/u);
    expect(adminCssCode).not.toMatch(/\.admin-token-line__line\s*\{/u);

    const chart = readFileSync(join(appDir, "components/admin/TrendChart.vue"), "utf8");
    // 取色只经 token 探针：`var(--color-*)` 由浏览器算成具体颜色再交给图表库。
    expect(chart).toMatch(/probe\.style\.color = `var\(\$\{name\}\)`/u);
    expect(chart).toContain("token('--color-ink')");
    expect(chart).toContain("token('--color-line')");
    // 图表也不许用焦点蓝当数据色（焦点色只留给焦点环）。
    expect(chart).not.toContain("'--color-focus'");
    // 没有裸色值：十六进制 / rgb() 都不许出现（设计 token 门禁同一条）。
    expect(chart).not.toMatch(/#[0-9a-fA-F]{3,8}/u);
    expect(chart).not.toMatch(/rgba?\(/u);
  });

  it("图表容器只负责尺寸与底色（不画柱子）", () => {
    const block = /\.admin-chart\s*\{([^}]*)\}/u.exec(adminCssCode)?.[1] ?? "";
    expect(block).toContain("var(--radius-lg)");
    expect(block).not.toMatch(/grid-flow-col|auto-cols-fr/u);
  });

  it("功能蓝只保留在焦点环与链接上（不再当按钮/悬停字的颜色）", () => {
    const focusUses = [...adminCssCode.matchAll(/var\(--color-focus\)/gu)].length;

    // 只剩 `:focus-visible` 的 outline 这一处（链接文字在 .vue 模板里走 text-focus 类）。
    expect(focusUses).toBe(1);
    expect(adminCssCode).toMatch(/:focus-visible\s*\{[^}]*outline: 2px solid var\(--color-focus\)/u);
  });

  it("暗色下仍只剩语义层：没有任何硬编码 alpha（rgba 常量）", () => {
    expect(adminCssCode).not.toMatch(/\brgba\(/u);
  });
});

describe("每页都有可见且可用的主题开关", () => {
  it("默认布局的顶栏放开关（AdminShell 渲染默认布局的全部页面）", () => {
    expect(defaultLayout).toContain("AdminShell");
    expect(shellVue).toContain("AdminThemeToggle");
    expect(shellVue).toMatch(/<AdminThemeToggle[^>]*\/>/u);
  });

  it("登录 / 初始化布局也放开关（auth.vue 是这两页的落点）", () => {
    expect(authLayout).toContain("AdminThemeToggle");
    expect(authLayout).toMatch(/<AdminThemeToggle/u);
  });

  it("开关可切换：调用 store 的 toggleTheme，并有说清结果的 aria-label", () => {
    const toggle = readFileSync(join(appDir, "components/admin/ThemeToggle.vue"), "utf8");

    expect(toggle).toMatch(/useThemeStore/u);
    expect(toggle).toMatch(/toggleTheme/u);
    expect(toggle).toMatch(/:aria-label=/u);
    expect(toggle).toMatch(/IconSun|IconMoon/u);
  });

  it("所有路由页面全部被两种布局覆盖（不存在没有开关的页面）", () => {
    const pages = pageFiles();

    // 非空哨兵：路由总数与双向对账由 `menu.test.ts` 的 `reconcileAdminRoutes` 守住。
    expect(pages.length).toBeGreaterThan(0);
    for (const page of pages) {
      const source = readFileSync(join(appDir, page), "utf8");
      const usesAuthLayout = /definePageMeta\(\{ layout: 'auth' \}\)/u.test(source);

      // 要么走 auth 布局（login/setup，它自带开关），要么走默认布局（AdminShell 顶栏）。
      // 第三选项"两处都不走"会让页面没有开关 —— 那正是本票要排除的事故。
      expect(!usesAuthLayout || page.endsWith("login.vue") || page.endsWith("setup.vue"), page).toBe(
        true,
      );
    }
  });
});

describe("后台暗色正式启用（此前只有映射、没有开关）", () => {
  it("app.vue 按当前主题切换 Naive 的明暗基础主题与 token 覆盖", () => {
    expect(appVue).toMatch(/darkTheme/u);
    expect(appVue).toMatch(/parseThemePalette\(tokensCss,\s*themeStore\.theme\)/u);
    expect(appVue).toMatch(/:theme=/u);
  });

  it("首屏防白闪脚本与暗色初始背景前移至 nuxt.config.ts app.head，app.vue 不重复注入", () => {
    expect(nuxtConfig).toMatch(/buildThemeInitScript\(\)/u);
    expect(nuxtConfig).toMatch(/html\.dark,\s*html\.theme-dark\s*\{[^}]*background:\s*#161617/u);
    expect(nuxtConfig).toMatch(/color-scheme:\s*dark/u);
    expect(appVue).toMatch(/themeBodyClass\(themeStore\.theme\)/u);
    expect(appVue).toMatch(/htmlAttrs/u);
    expect(appVue).toMatch(/bodyAttrs/u);
    expect(appVue).not.toMatch(/buildThemeInitScript\(\)/u);
  });

  it("store 用与读者站同一个 cookie（切过一次之后两端选择一致）", () => {
    const store = readFileSync(join(appDir, "stores/theme.ts"), "utf8");

    expect(store).toContain("THEME_COOKIE_NAME");
    expect(store).toMatch(/toggleTheme/u);
  });
});

/**
 * 封面兜底退场（#210）：后台列表的封面格也不能再画 "NO COVER"。
 *
 * 规则与读者站同一条：缺封面 / 加载失败只留一块与所在容器同底色的空白，
 * 无文字、无纹理、对辅助技术隐藏，且不改变这一列的盒尺寸（行高不跳）。
 * 采样的是真实页面源码与 admin.css —— 后台没有页面级挂载测试的先例，
 * 决定逻辑另有 `test/unit/articleCover.test.ts`，这里锁"文案与装饰不再回来"。
 */
describe("封面兜底退场（#210）：后台列表只留空白", () => {
  /** 后台 app/ 下所有 .vue 源码（页面 + 组件）。 */
  function appVueSources(): { file: string; text: string }[] {
    const walk = (dir: string, out: { file: string; text: string }[]) => {
      for (const entry of readdirSync(dir, { withFileTypes: true })) {
        const full = join(dir, entry.name);
        if (entry.isDirectory()) {
          walk(full, out);
          continue;
        }
        if (!entry.name.endsWith(".vue")) continue;
        out.push({
          file: relative(appDir, full).split(sep).join("/"),
          text: readFileSync(full, "utf8"),
        });
      }
      return out;
    };
    return walk(appDir, []);
  }

  it("后台源码里不再出现 NO COVER 文案，也不再朗读「暂无封面」", () => {
    const offenders = appVueSources()
      .filter(({ text }) => /NO COVER|暂无封面/u.test(text))
      .map(({ file }) => file);

    expect(offenders).toEqual([]);
  });

  it("封面兜底块是空白：没有渐变、没有发丝网格、没有徽标与文案规则", () => {
    const block = /\.admin-article-cover__fallback\s*\{([^}]*)\}/u.exec(adminCssCode)?.[1] ?? "";

    expect(block).toContain("background: transparent");
    expect(block).not.toMatch(/gradient|background-image/u);
    expect(adminCssCode).not.toMatch(/\.admin-article-cover__fallback::before/u);
    expect(adminCssCode).not.toMatch(/admin-article-cover__badge/u);
    expect(adminCssCode).not.toMatch(/\.admin-article-cover__fallback strong/u);
  });

  it("封面格本身不改盒尺寸：空白占位仍吃 .admin-cover 的 h-20 / w-28（行高不跳）", () => {
    expect(adminCssCode).toMatch(/\.admin-cover\s*\{[^}]*h-20 w-28/u);
    expect(adminCssCode).toMatch(/\.admin-article-cover__fallback\s*\{[^}]*height: 100%/u);
  });

  it("空占位对辅助技术隐藏：aria-hidden，且不包 role / aria-label", () => {
    const page = readFileSync(join(appDir, "pages/articles/index.vue"), "utf8");
    const attrs = /class: 'admin-article-cover__fallback'([^}]*)\}/u.exec(page)?.[1] ?? "";

    expect(attrs).toContain("'aria-hidden': 'true'");
    expect(attrs).not.toMatch(/\brole\b/u);
    expect(attrs).not.toMatch(/aria-label/u);
  });

  it("这一页不再为兜底引入品牌字标（BRAND 只在真封面时才有意义）", () => {
    const page = readFileSync(join(appDir, "pages/articles/index.vue"), "utf8");

    expect(page).not.toMatch(/from '~\/utils\/brand'/u);
    expect(page).not.toMatch(/BRAND\./u);
  });
});








