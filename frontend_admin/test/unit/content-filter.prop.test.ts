import fc from "fast-check";
import { describe, expect, it } from "vitest";
import { propParams } from "../helpers/proptest";
import {
  CONTENT_FILTER_ACTION_OPTIONS,
  CONTENT_FILTER_STATUS_OPTIONS,
  CONTENT_FILTER_SURFACE_ACTIONS,
  CONTENT_FILTER_SURFACE_OPTIONS,
  contentFilterActionLabel,
  contentFilterCategoryLabel,
  contentFilterStatusLabel,
  contentFilterStatusTagType,
  contentFilterSurfaceLabel,
  contentFilterTierMeta,
  splitContentFilterSnippet,
} from "~/utils/contentFilterRisk";

const unicodeRuneArb = fc.oneof(
  fc.string({ minLength: 1, maxLength: 1 }),
  fc.constantFrom(
    "中",
    "文",
    "冰",
    "毒",
    "😀",
    "🚀",
    "👩🏽‍💻",
    "𠀀",
    "é",
    "{",
    "}",
    '"',
    ":",
    " ",
    "\n",
  ),
);

const unicodeTextArb = fc.array(unicodeRuneArb, { minLength: 0, maxLength: 40 }).map((parts) => parts.join(""));

describe("BUG-220: splitContentFilterSnippet rune-safe partitioning properties", () => {
  it("losslessly partitions arbitrary Unicode text (incl. astral emoji and JSON-like chars) by clamped rune indices", () => {
    fc.assert(
      fc.property(
        unicodeTextArb,
        fc.integer({ min: -100, max: 100 }),
        fc.integer({ min: -100, max: 100 }),
        (text, start, end) => {
          const runes = [...text];
          const expectedFrom = Math.max(0, Math.min(start, runes.length));
          const expectedTo = Math.max(expectedFrom, Math.min(end, runes.length));

          const { before, hit, after } = splitContentFilterSnippet(text, start, end);

          // Exact lossless reconstruction without corrupting surrogate pairs or injecting raw JSON syntax.
          expect(before + hit + after).toBe(text);
          expect([...before]).toHaveLength(expectedFrom);
          expect([...hit]).toHaveLength(expectedTo - expectedFrom);
          expect([...after]).toHaveLength(runes.length - expectedTo);

          if (end <= start) {
            expect(hit).toBe("");
          }
          if (!text.includes('{"start":')) {
            expect(before + hit + after).not.toContain('{"start":');
          }
        },
      ),
      propParams(),
    );
  });

  it("never splits UTF-16 surrogate pairs when slicing before, inside, or after astral code points", () => {
    const astralOnlyArb = fc
      .array(fc.constantFrom("😀", "🎉", "🔥", "𠀀", "𠮷", "🧪"), { minLength: 1, maxLength: 20 })
      .map((chars) => chars.join(""));

    fc.assert(
      fc.property(
        astralOnlyArb,
        fc.integer({ min: 0, max: 25 }),
        fc.integer({ min: 0, max: 25 }),
        (text, start, end) => {
          const { before, hit, after } = splitContentFilterSnippet(text, start, end);
          // Every returned segment must be well-formed UTF-16 (no lone surrogates).
          const loneSurrogate = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/u;
          expect(loneSurrogate.test(before)).toBe(false);
          expect(loneSurrogate.test(hit)).toBe(false);
          expect(loneSurrogate.test(after)).toBe(false);
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-229: content filter surface/status/category/action registry consistency properties", () => {
  const knownSurfaces = new Set<string>(CONTENT_FILTER_SURFACE_OPTIONS.map((o) => o.value));
  const knownStatuses = new Set<string>(CONTENT_FILTER_STATUS_OPTIONS.map((o) => o.value));
  const knownActions = new Set<string>(CONTENT_FILTER_ACTION_OPTIONS.map((o) => o.value));
  const knownCategories = new Set<string>([
    "drugs",
    "gambling",
    "fraud",
    "porn",
    "fake_docs",
    "politics",
    "violence",
  ]);

  it("registers label and disposal action metadata for every declared surface including username", () => {
    expect(knownSurfaces.has("username")).toBe(true);
    expect(contentFilterSurfaceLabel("username")).toBe("用户名");
    // Backend filter/app/handle.go resets profile for nickname, username, and abstract.
    expect(CONTENT_FILTER_SURFACE_ACTIONS.username).toEqual({
      deleteLabel: "重置资料",
      deletable: true,
    });

    fc.assert(
      fc.property(fc.constantFrom(...CONTENT_FILTER_SURFACE_OPTIONS), (option) => {
        expect(contentFilterSurfaceLabel(option.value)).toBe(option.label);
        expect(option.label).not.toBe(option.value);
        const actionMeta = CONTENT_FILTER_SURFACE_ACTIONS[option.value];
        expect(actionMeta, `missing CONTENT_FILTER_SURFACE_ACTIONS for ${option.value}`).toBeDefined();
        expect(actionMeta!.deleteLabel.length).toBeGreaterThan(0);
        expect(actionMeta!.deletable).toBe(option.value !== "chat");
      }),
      propParams(),
    );
  });

  it("echoes unknown non-empty codes verbatim and maps null/undefined/empty to '-' without throwing", () => {
    const unknownCodeArb = fc
      .string({ minLength: 1, maxLength: 32 })
      .filter(
        (s) =>
          !knownSurfaces.has(s) &&
          !knownStatuses.has(s) &&
          !knownActions.has(s) &&
          !knownCategories.has(s) &&
          s !== "block" &&
          s !== "watch" &&
          !Object.prototype.hasOwnProperty.call(Object.prototype, s),
      );

    fc.assert(
      fc.property(unknownCodeArb, (code) => {
        expect(contentFilterSurfaceLabel(code)).toBe(code);
        expect(contentFilterStatusLabel(code)).toBe(code);
        expect(contentFilterCategoryLabel(code)).toBe(code);
        expect(contentFilterActionLabel(code)).toBe(code);
        expect(contentFilterStatusTagType(code)).toBe("default");
        expect(contentFilterTierMeta(code).type).toBe("warning");
        expect(contentFilterTierMeta(code).label).toBe("观察词");
      }),
      propParams(),
    );

    expect(contentFilterSurfaceLabel(null)).toBe("-");
    expect(contentFilterSurfaceLabel("")).toBe("-");
    expect(contentFilterStatusLabel(undefined)).toBe("-");
    expect(contentFilterCategoryLabel("")).toBe("-");
    expect(contentFilterActionLabel(null)).toBe("-");
  });
});
