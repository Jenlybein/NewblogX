import fc from "fast-check";
import { describe, expect, it } from "vitest";
import {
  DEFAULT_PROP_RUNS,
  DEFAULT_PROP_SEED,
  propParams,
} from "../helpers/proptest";
import { hasNextPage } from "~/utils/pagination";

describe("proptest helper (frontend_admin)", () => {
  it("uses deterministic PR defaults and honors env overrides", () => {
    expect(propParams({}, {})).toEqual({
      seed: DEFAULT_PROP_SEED,
      numRuns: DEFAULT_PROP_RUNS,
    });
    expect(propParams({}, { BLOGX_PROP_SEED: "42", BLOGX_PROP_RUNS: "500" })).toEqual({
      seed: 42,
      numRuns: 500,
    });
    expect(propParams({}, { BLOGX_PROP_SEED: "random", BLOGX_PROP_RUNS: "250" })).toEqual({
      numRuns: 250,
    });
    expect(() => propParams({}, { BLOGX_PROP_SEED: "bad" })).toThrow("BLOGX_PROP_SEED");
    expect(() => propParams({}, { BLOGX_PROP_RUNS: "-5" })).toThrow("BLOGX_PROP_RUNS");
  });
});

describe("BUG-202: hasNextPage page/count pagination properties", () => {
  const posIntArb = fc.integer({ min: 1, max: 100_000 });

  it("matches exact last-page boundary Math.ceil(total / pageSize) for all positive inputs", () => {
    fc.assert(
      fc.property(posIntArb, posIntArb, posIntArb, (page, pageSize, total) => {
        const lastPage = Math.ceil(total / pageSize);
        expect(hasNextPage(page, pageSize, total)).toBe(page < lastPage);
        expect(hasNextPage(lastPage, pageSize, total)).toBe(false);
        if (lastPage > 1) {
          expect(hasNextPage(lastPage - 1, pageSize, total)).toBe(true);
        }
      }),
      propParams(),
    );
  });

  it("is monotonic in total and anti-monotonic in page and pageSize", () => {
    fc.assert(
      fc.property(
        posIntArb,
        posIntArb,
        posIntArb,
        fc.integer({ min: 0, max: 10_000 }),
        (page, pageSize, total, delta) => {
          if (hasNextPage(page, pageSize, total)) {
            expect(hasNextPage(page, pageSize, total + delta)).toBe(true);
          }
          if (!hasNextPage(page, pageSize, total)) {
            expect(hasNextPage(page + delta, pageSize, total)).toBe(false);
            expect(hasNextPage(page, pageSize + delta, total)).toBe(false);
          }
        },
      ),
      propParams(),
    );
  });

  it("returns false for non-positive or non-finite inputs without throwing", () => {
    const invalidNumArb = fc.oneof(
      fc.integer({ min: -100_000, max: 0 }),
      fc.double({ min: -1000, max: 0.999999, noNaN: true }),
      fc.constant(Number.NaN),
      fc.constant(Number.POSITIVE_INFINITY),
      fc.constant(Number.NEGATIVE_INFINITY),
    );
    const anyNumArb = fc.oneof(posIntArb, invalidNumArb);

    fc.assert(
      fc.property(invalidNumArb, anyNumArb, anyNumArb, (bad, x, y) => {
        expect(hasNextPage(bad, x, y)).toBe(false);
        expect(hasNextPage(x, bad, y)).toBe(false);
        expect(hasNextPage(x, y, bad)).toBe(false);
      }),
      propParams(),
    );
  });
});
