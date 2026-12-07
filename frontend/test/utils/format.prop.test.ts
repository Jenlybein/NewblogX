import fc from "fast-check";
import { describe, expect, it } from "vitest";
import {
  DEFAULT_PROP_RUNS,
  DEFAULT_PROP_SEED,
  propParams,
} from "../helpers/proptest";
import { chatDateSeparatorLabel, fullChatTimestamp } from "~/utils/chatTimeline";
import {
  SITE_TIME_ZONE,
  formatDateLabel,
  formatSiteMinuteTimestamp,
  formatSiteTimestamp,
  siteCalendarDayDiff,
  siteDateKey,
  siteDateParts,
} from "~/utils/format";

// China ended DST after 1991, so Asia/Shanghai is strictly UTC+08:00 across [1992, 2100].
const SHANGHAI_OFFSET_MS = 8 * 60 * 60 * 1000;
const DAY_MS = 24 * 60 * 60 * 1000;
const MIN_EPOCH_MS = Date.UTC(1992, 0, 1, 0, 0, 0);
const MAX_EPOCH_MS = Date.UTC(2099, 11, 31, 23, 59, 59);

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

/** Independent arithmetic oracle for UTC+08:00 (does not call Intl.DateTimeFormat). */
function expectedUtcPlus8(epochMs: number) {
  const shifted = new Date(epochMs + SHANGHAI_OFFSET_MS);
  const year = shifted.getUTCFullYear();
  const month = shifted.getUTCMonth() + 1;
  const day = shifted.getUTCDate();
  const hour = shifted.getUTCHours();
  const minute = shifted.getUTCMinutes();
  const second = shifted.getUTCSeconds();
  const dateKey = `${year}-${pad2(month)}-${pad2(day)}`;
  return {
    year,
    month,
    day,
    dateKey,
    dateLabel: `${year}/${pad2(month)}/${pad2(day)}`,
    minuteTimestamp: `${dateKey} ${pad2(hour)}:${pad2(minute)}`,
    fullTimestamp: `${dateKey} ${pad2(hour)}:${pad2(minute)}:${pad2(second)}`,
  };
}

describe("proptest helper (frontend)", () => {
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
    expect(() => propParams({}, { BLOGX_PROP_SEED: "not-a-number" })).toThrow("BLOGX_PROP_SEED");
    expect(() => propParams({}, { BLOGX_PROP_RUNS: "0" })).toThrow("BLOGX_PROP_RUNS");
  });
});

describe("BUG-182: Asia/Shanghai fixed-timezone formatting properties", () => {
  const epochArb = fc.integer({ min: MIN_EPOCH_MS, max: MAX_EPOCH_MS });

  it("matches exact UTC+08:00 across all post-DST timestamps including UTC rollover hours", () => {
    expect(SITE_TIME_ZONE).toBe("Asia/Shanghai");

    fc.assert(
      fc.property(epochArb, (epochMs) => {
        const date = new Date(epochMs);
        const want = expectedUtcPlus8(epochMs);

        expect(siteDateKey(date)).toBe(want.dateKey);
        expect(siteDateParts(date)).toEqual({
          year: want.year,
          month: want.month,
          day: want.day,
        });
        expect(formatSiteTimestamp(date)).toBe(want.fullTimestamp);
        expect(formatSiteMinuteTimestamp(date)).toBe(want.minuteTimestamp);
        expect(formatDateLabel(date.toISOString())).toBe(want.dateLabel);
        expect(fullChatTimestamp(date.toISOString())).toBe(want.fullTimestamp);
      }),
      propParams(),
    );
  });

  it("shifts calendar date forward by 1 day during 16:00-23:59 UTC (00:00-07:59 CST)", () => {
    const dayArb = fc.integer({ min: 0, max: 30_000 });
    const lateUtcSecondArb = fc.integer({ min: 16 * 3600, max: 24 * 3600 - 1 });

    fc.assert(
      fc.property(dayArb, lateUtcSecondArb, (dayOffset, secOfDay) => {
        const epochMs = MIN_EPOCH_MS + dayOffset * DAY_MS + secOfDay * 1000;
        const date = new Date(epochMs);
        const utcDay = date.toISOString().slice(0, 10);
        const shanghaiDay = siteDateKey(date);

        expect(shanghaiDay).not.toBe(utcDay);
        expect(shanghaiDay).toBe(expectedUtcPlus8(epochMs).dateKey);
      }),
      propParams(),
    );
  });

  it("satisfies siteCalendarDayDiff algebraic laws and chatDateSeparatorLabel labels", () => {
    const shiftDaysArb = fc.integer({ min: -3650, max: 3650 });

    fc.assert(
      fc.property(epochArb, epochArb, shiftDaysArb, (aMs, bMs, k) => {
        const a = new Date(aMs);
        const b = new Date(bMs);

        // Reflexive & antisymmetric (avoid JS `-0` under Object.is)
        expect(siteCalendarDayDiff(a, a)).toBe(0);
        expect(siteCalendarDayDiff(a, b) + siteCalendarDayDiff(b, a)).toBe(0);

        // Shift equivariance when staying inside post-DST range
        const shiftedMs = aMs + k * DAY_MS;
        if (shiftedMs >= MIN_EPOCH_MS && shiftedMs <= MAX_EPOCH_MS) {
          expect(siteCalendarDayDiff(new Date(shiftedMs), a)).toBe(k);
        }

        // Chat separator agrees with calendar day diff
        const diff = siteCalendarDayDiff(a, b);
        const label = chatDateSeparatorLabel(b.toISOString(), a);
        if (diff === 0) {
          expect(label).toBe("今天");
        } else if (diff === 1) {
          expect(label).toBe("昨天");
        } else {
          expect(label).not.toBe("今天");
          expect(label).not.toBe("昨天");
          expect(label.length).toBeGreaterThan(0);
        }
      }),
      propParams(),
    );
  });
});
