import fc from "fast-check";
import { createPinia, defineStore, setActivePinia } from "pinia";
import { ref, shallowRef } from "vue";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { propParams } from "../helpers/proptest";
import {
  DEFAULT_THEME_MODE,
  buildThemeInitScript,
  parseThemeCookie,
  resolveThemeMode,
  resolveThemePreference,
} from "~/utils/themePreference";
import { themeBodyClass, themeHtmlClass, themeRootClass } from "~/utils/themeClass";
import { isPlaceholderSiteIcon, siteIconLinks, siteIconType } from "~/utils/siteIcon";
import { absoluteUrl, articleJsonLd, canonicalArticleUrl, webSiteJsonLd } from "~/utils/seo";
import { SIDEBAR_CARD_KINDS, sidebarCardViews, tagCloudWeight } from "~/utils/sidebarCards";
import type { LoginCapabilities, SiteRuntimeConfig, SiteSidebarCardItem } from "~/types/api";

const { siteServiceMock } = vi.hoisted(() => ({
  siteServiceMock: {
    getLoginCapabilities: vi.fn(),
    getSiteRuntimeConfig: vi.fn(),
    getSiteSeo: vi.fn(),
    getSiteAiInfo: vi.fn(),
    getSiteDecoConfig: vi.fn(),
  },
}));

vi.mock("~/services/site", () => siteServiceMock);

beforeEach(() => {
  vi.stubGlobal("defineStore", defineStore);
  vi.stubGlobal("ref", ref);
  vi.stubGlobal("shallowRef", shallowRef);
});

const wsArb = fc.array(fc.constantFrom(" ", "\t", "\n"), { maxLength: 4 }).map((a) => a.join(""));

describe("BUG-139: theme preference precedence, root class symmetry, and init script properties", () => {
  const invalidCookieArb = fc.oneof(
    fc.string({ maxLength: 24 }).filter((s) => s !== "light" && s !== "dark"),
    fc.constant(null),
    fc.constant(undefined),
    fc.integer(),
    fc.boolean(),
  );

  it("enforces cookie > systemPrefersDark > default light across arbitrary inputs", () => {
    fc.assert(
      fc.property(
        fc.constantFrom("light", "dark"),
        fc.constantFrom(true, false, undefined),
        (cookie, sys) => {
          const pref = resolveThemePreference({ cookie, systemPrefersDark: sys });
          expect(pref).toEqual({ theme: cookie, source: "user" });
          expect(resolveThemeMode({ cookie, systemPrefersDark: sys })).toBe(cookie);
        },
      ),
      propParams(),
    );

    fc.assert(
      fc.property(
        invalidCookieArb,
        fc.constantFrom(true, false, undefined),
        (cookie, sys) => {
          expect(parseThemeCookie(cookie)).toBeNull();
          const pref = resolveThemePreference({ cookie, systemPrefersDark: sys });
          if (typeof sys === "boolean") {
            expect(pref).toEqual({ theme: sys ? "dark" : "light", source: "system" });
          } else {
            expect(pref).toEqual({ theme: DEFAULT_THEME_MODE, source: "default" });
          }
          expect(resolveThemeMode({ cookie, systemPrefersDark: sys })).toBe(pref.theme);
        },
      ),
      propParams(),
    );
  });

  it("keeps html/body Tailwind dark class in lockstep with .theme-* and emits valid pre-paint script", () => {
    fc.assert(
      fc.property(fc.constantFrom<"light" | "dark">("light", "dark"), (mode) => {
        const root = themeRootClass(mode);
        const body = themeBodyClass(mode);
        const html = themeHtmlClass(mode);
        expect(html).toBe(body);
        expect(body.split(" ").includes(root)).toBe(true);
        expect(body.split(" ").includes("dark")).toBe(mode === "dark");
      }),
      propParams(),
    );

    const hexArb = fc.stringMatching(/^#[0-9a-f]{6}$/);
    fc.assert(
      fc.property(hexArb, hexArb, (light, dark) => {
        const script = buildThemeInitScript({ light, dark });
        expect(script).toContain("blogx-theme=(dark|light)");
        expect(script).toContain("(prefers-color-scheme: dark)");
        expect(script).toContain(light);
        expect(script).toContain(dark);
      }),
      propParams(),
    );
  });
});

describe("BUG-141: siteIconLinks suppresses empty/placeholder icons and infers MIME by extension", () => {
  const knownExtEntries: ReadonlyArray<readonly [string, string]> = [
    ["svg", "image/svg+xml"],
    ["ico", "image/x-icon"],
    ["png", "image/png"],
    ["webp", "image/webp"],
    ["gif", "image/gif"],
    ["jpg", "image/jpeg"],
    ["jpeg", "image/jpeg"],
  ];

  it("returns empty link list for nullish, whitespace, or /xxx.png placeholder values", () => {
    const placeholderArb = fc.oneof(
      fc.constant(null),
      fc.constant(undefined),
      wsArb,
      fc.tuple(wsArb, wsArb).map(([a, b]) => `${a}/xxx.png${b}`),
    );

    fc.assert(
      fc.property(placeholderArb, (raw) => {
        expect(isPlaceholderSiteIcon(raw)).toBe(true);
        expect(siteIconLinks(raw)).toEqual([]);
      }),
      propParams(),
    );
  });

  it("emits trimmed override link with MIME type ignoring query/hash suffixes and extension casing", () => {
    const pathStemArb = fc.stringMatching(/^\/brand\/[a-z0-9_-]{1,18}$/);
    const suffixArb = fc.oneof(
      fc.constant(""),
      fc.stringMatching(/^\?v=[a-z0-9]{1,8}$/),
      fc.stringMatching(/^#[a-z0-9]{1,8}$/),
      fc.stringMatching(/^\?v=[0-9]{1,6}#[a-z]{1,4}$/),
    );
    const knownExtArb = fc.constantFrom(...knownExtEntries);

    fc.assert(
      fc.property(
        wsArb,
        pathStemArb,
        knownExtArb,
        fc.boolean(),
        suffixArb,
        wsArb,
        (lead, stem, [ext, mime], upper, suffix, trail) => {
          const renderedExt = upper ? ext.toUpperCase() : ext;
          const clean = `${stem}.${renderedExt}${suffix}`;
          const links = siteIconLinks(`${lead}${clean}${trail}`);
          expect(isPlaceholderSiteIcon(clean)).toBe(false);
          expect(siteIconType(clean)).toBe(mime);
          expect(links).toEqual([{ rel: "icon", type: mime, href: clean }]);
        },
      ),
      propParams(),
    );

    const unknownExtArb = fc
      .stringMatching(/^[a-z0-9]{2,6}$/)
      .filter(
        (ext) =>
          !knownExtEntries.some(([k]) => k === ext) &&
          !Object.prototype.hasOwnProperty.call(Object.prototype, ext),
      );

    fc.assert(
      fc.property(pathStemArb, unknownExtArb, suffixArb, (stem, ext, suffix) => {
        const href = `${stem}.${ext}${suffix}`;
        expect(siteIconType(href)).toBeUndefined();
        expect(siteIconLinks(href)).toEqual([{ rel: "icon", href }]);
      }),
      propParams(),
    );
  });
});

describe("BUG-147: site runtime config bootstrap preserves partial success and sidebar card projections", () => {
  it("projects fulfilled backend SiteRuntimeConfig fields without wiping cached segments on partial failure", async () => {
    const titleArb = fc.stringMatching(/^[A-Za-z0-9 _-]{1,20}$/);
    const logoArb = fc.stringMatching(/^https:\/\/cdn\.example\.com\/[a-z0-9_-]{1,12}\.png$/);
    const beianArb = fc.stringMatching(/^京ICP备[0-9]{6,10}号$/);

    await fc.assert(
      fc.asyncProperty(
        fc.tuple(fc.boolean(), fc.boolean(), fc.boolean(), fc.boolean(), fc.boolean()),
        titleArb,
        logoArb,
        beianArb,
        async ([okRuntime, okSeo, okAi, okDeco, okLogin], title, logo, beian) => {
          vi.clearAllMocks();
          setActivePinia(createPinia());

          const runtimePayload = {
            site_info: { title, logo, beian },
          } as unknown as SiteRuntimeConfig;
          const prevRuntime = {
            site_info: { title: "prev", logo: "/prev.png", beian: "prev-icp" },
          } as unknown as SiteRuntimeConfig;
          const loginPayload = {
            login_methods: { username_pwd: true, email: true, phone: false, qq: false },
            captcha_required: {},
          } as unknown as LoginCapabilities;

          siteServiceMock.getSiteRuntimeConfig.mockImplementation(() =>
            okRuntime ? Promise.resolve(runtimePayload) : Promise.reject(new Error("fail")),
          );
          siteServiceMock.getSiteSeo.mockImplementation(() =>
            okSeo ? Promise.resolve({ title }) : Promise.reject(new Error("fail")),
          );
          siteServiceMock.getSiteAiInfo.mockImplementation(() =>
            okAi ? Promise.resolve({ enable: true }) : Promise.reject(new Error("fail")),
          );
          siteServiceMock.getSiteDecoConfig.mockImplementation(() =>
            okDeco ? Promise.resolve({ charm: { enable: false } }) : Promise.reject(new Error("fail")),
          );
          siteServiceMock.getLoginCapabilities.mockImplementation(() =>
            okLogin ? Promise.resolve(loginPayload) : Promise.reject(new Error("fail")),
          );

          const { useSiteStore } = await import("~/stores/site");
          const store = useSiteStore();
          store.runtimeConfig = prevRuntime;

          // Concurrent callers coalesce into one batch via single-flight gate.
          await Promise.all([store.ensurePublicBootstrap(), store.ensurePublicBootstrap()]);
          expect(siteServiceMock.getSiteRuntimeConfig).toHaveBeenCalledTimes(1);
          expect(store.fetched).toBe(true);
          expect(store.runtimeConfig).toEqual(okRuntime ? runtimePayload : prevRuntime);
          expect(store.loginCapabilities).toEqual(okLogin ? loginPayload : null);
        },
      ),
      propParams(),
    );
  });

  it("drops unknown sidebar card kinds, dedupes pinned hot articles, and bounds tag cloud weights to [0, 1]", () => {
    const idArb = fc.stringMatching(/^[1-9][0-9]{0,12}$/);
    const unknownKindArb = fc
      .stringMatching(/^[a-z_]{2,16}$/)
      .filter((k) => !(SIDEBAR_CARD_KINDS as readonly string[]).includes(k));

    fc.assert(
      fc.property(
        fc.array(idArb, { minLength: 1, maxLength: 6 }),
        fc.array(idArb, { maxLength: 4 }),
        unknownKindArb,
        (hotIds, pinnedIds, unknownKind) => {
          const cards: SiteSidebarCardItem[] = [
            { kind: unknownKind, title: "ghost", sort_order: 1 } as unknown as SiteSidebarCardItem,
            {
              kind: "hot_articles",
              title: " ",
              sort_order: 2,
              hot_articles: hotIds.map((id) => ({ id, title: `Art ${id}`, digg_count: 1, view_count: 2 })),
            } as unknown as SiteSidebarCardItem,
          ];
          const views = sidebarCardViews(cards, { pinnedArticleIds: pinnedIds });
          const pinnedSet = new Set(pinnedIds);
          const expectedIds = hotIds.filter((id) => !pinnedSet.has(id));
          if (expectedIds.length === 0) {
            expect(views).toEqual([]);
          } else {
            expect(views).toHaveLength(1);
            expect(views[0]!.title).toBe("热门文章");
            expect(views[0]!.articles.map((a) => a.id)).toEqual(expectedIds);
          }
        },
      ),
      propParams(),
    );

    fc.assert(
      fc.property(
        fc.integer({ min: -100, max: 1000 }),
        fc.integer({ min: -100, max: 1000 }),
        (count, max) => {
          const w = tagCloudWeight(count, max);
          expect(w).toBeGreaterThanOrEqual(0);
          expect(w).toBeLessThanOrEqual(1);
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-148: login capabilities boolean matrix projects exact backend json tags", () => {
  it("preserves every combination of backend login_methods flags through siteStore.ensurePublicBootstrap", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.boolean(),
        fc.boolean(),
        fc.boolean(),
        fc.boolean(),
        async (usernamePwd, email, phone, qq) => {
          vi.clearAllMocks();
          setActivePinia(createPinia());

          const caps = {
            login_methods: {
              username_pwd: usernamePwd,
              email,
              phone,
              qq,
            },
            captcha_required: {},
          } as unknown as LoginCapabilities;

          siteServiceMock.getSiteRuntimeConfig.mockResolvedValue({});
          siteServiceMock.getSiteSeo.mockResolvedValue({});
          siteServiceMock.getSiteAiInfo.mockResolvedValue({});
          siteServiceMock.getSiteDecoConfig.mockResolvedValue({});
          siteServiceMock.getLoginCapabilities.mockResolvedValue(caps);

          const { useSiteStore } = await import("~/stores/site");
          const store = useSiteStore();
          await store.ensurePublicBootstrap();

          const methods = store.loginCapabilities?.login_methods;
          expect(methods?.username_pwd).toBe(usernamePwd);
          expect(methods?.email).toBe(email);
          expect(methods?.phone).toBe(phone);
          expect(methods?.qq).toBe(qq);
        },
      ),
      propParams({ numRuns: 32 }),
    );
  });
});

describe("BUG-167: article SEO / JSON-LD and canonical URLs omit empty/whitespace author, tags, and query strings", () => {
  const originArb = fc.constantFrom("https://blog.example.com", "https://blog.example.com/", "http://localhost:3000");
  const blankOrNullArb = fc.oneof(fc.constant(null), fc.constant(undefined), wsArb);
  const nonBlankTokenArb = fc.stringMatching(/^[A-Za-z0-9_-]{1,16}$/);

  it("never emits empty author, keywords, description, image, or articleSection when facts are blank/missing", () => {
    fc.assert(
      fc.property(
        originArb,
        nonBlankTokenArb,
        blankOrNullArb,
        blankOrNullArb,
        blankOrNullArb,
        blankOrNullArb,
        fc.array(wsArb, { maxLength: 6 }),
        (siteUrl, title, abstract, cover, authorName, categoryName, blankTags) => {
          const ld = articleJsonLd({
            url: canonicalArticleUrl(siteUrl, "42"),
            siteUrl,
            siteName: "BlogX",
            title,
            abstract,
            cover,
            authorName,
            tags: blankTags,
            categoryName,
          });
          expect("author" in ld).toBe(false);
          expect("keywords" in ld).toBe(false);
          expect("description" in ld).toBe(false);
          expect("image" in ld).toBe(false);
          expect("articleSection" in ld).toBe(false);
        },
      ),
      propParams(),
    );
  });

  it("produces query-free canonical URLs and filters blank entries from mixed tag arrays", () => {
    fc.assert(
      fc.property(
        originArb,
        fc.oneof(blankOrNullArb, nonBlankTokenArb),
        fc.array(fc.oneof(nonBlankTokenArb, wsArb), { maxLength: 8 }),
        nonBlankTokenArb,
        (siteUrl, articleId, mixedTags, author) => {
          const canonical = canonicalArticleUrl(siteUrl, articleId);
          expect(canonical.includes("?")).toBe(false);
          expect(canonical.includes("#")).toBe(false);
          const trimmedId = String(articleId ?? "").trim();
          if (trimmedId) {
            expect(canonical.endsWith(`/article/${encodeURIComponent(trimmedId)}`)).toBe(true);
          } else {
            expect(canonical.endsWith("/")).toBe(true);
          }

          const ld = articleJsonLd({
            url: canonical,
            siteUrl,
            siteName: "BlogX",
            title: "T",
            authorName: `  ${author} `,
            tags: mixedTags,
          });
          expect(ld.author).toEqual({ "@type": "Person", name: author });

          const expectedTags = mixedTags.map((t) => t.trim()).filter(Boolean);
          if (expectedTags.length === 0) {
            expect("keywords" in ld).toBe(false);
          } else {
            expect(ld.keywords).toBe(expectedTags.join(", "));
          }

          const ws = webSiteJsonLd({ siteName: "BlogX", siteUrl });
          expect(JSON.stringify(ws)).toContain("/search?key={search_term_string}");
          expect(absoluteUrl(siteUrl, "   ")).toBe("");
        },
      ),
      propParams(),
    );
  });
});
