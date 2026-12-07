import type { Parameters } from "fast-check";

export const DEFAULT_PROP_SEED = 20261207;
export const DEFAULT_PROP_RUNS = 100;

/**
 * Resolve dual-tier fast-check parameters (ADR-0040):
 * - PR default: fixed seed (`20261207`) and bounded runs (`100`) for 100% deterministic CI.
 * - Nightly / manual override: `BLOGX_PROP_SEED` (integer or `"random"`) and
 *   `BLOGX_PROP_RUNS` (positive integer).
 */
export function propParams<T = unknown>(
  overrides: Parameters<T> = {},
  env: Record<string, string | undefined> = process.env,
): Parameters<T> {
  const rawSeed = env.BLOGX_PROP_SEED?.trim();
  const rawRuns = env.BLOGX_PROP_RUNS?.trim();

  let seed: number | undefined = DEFAULT_PROP_SEED;
  if (rawSeed) {
    if (rawSeed.toLowerCase() === "random") {
      seed = undefined;
    } else if (/^-?\d+$/.test(rawSeed)) {
      const parsed = Number(rawSeed);
      if (!Number.isSafeInteger(parsed)) {
        throw new Error(`Invalid BLOGX_PROP_SEED: ${JSON.stringify(rawSeed)}`);
      }
      seed = parsed;
    } else {
      throw new Error(`Invalid BLOGX_PROP_SEED: ${JSON.stringify(rawSeed)}`);
    }
  }

  let numRuns = DEFAULT_PROP_RUNS;
  if (rawRuns) {
    if (/^\d+$/.test(rawRuns)) {
      const parsed = Number(rawRuns);
      if (!Number.isSafeInteger(parsed) || parsed < 1) {
        throw new Error(`Invalid BLOGX_PROP_RUNS: ${JSON.stringify(rawRuns)}`);
      }
      numRuns = parsed;
    } else {
      throw new Error(`Invalid BLOGX_PROP_RUNS: ${JSON.stringify(rawRuns)}`);
    }
  }

  const base: Parameters<T> = seed === undefined ? { numRuns } : { seed, numRuns };
  return { ...base, ...overrides };
}
