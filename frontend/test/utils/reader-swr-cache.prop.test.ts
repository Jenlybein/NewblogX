import fc from "fast-check";
import { effectScope } from "vue";
import { flushPromises } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { propParams } from "../helpers/proptest";
import { installAwaitableAsyncData } from "../mocks/awaitableAsyncData";
import {
  READER_PRIVATE_FIELDS,
  pickArticlePrivateState,
  withoutPrivateFields,
  withoutPrivateFieldsFromItems,
} from "~/utils/readerPrivateFields";
import {
  readerArticleAuthorBaseCacheKey,
  readerArticleAuthorInfoCacheKey,
  readerArticleCacheKey,
  readerArticleCommentsCacheKey,
  readerArticlePrivateCacheKey,
  readerArticleScoreCacheKey,
} from "~/utils/readerCacheKeys";
import { READER_SWR_TTL_MS, createReaderSwrCache } from "~/utils/readerSwrCache";
import { applyArticleFavoriteResult } from "~/utils/articleFavorite";
import { describeArticleAction } from "~/utils/articleActions";
import { useReaderSwrAsyncData } from "~/composables/useReaderSwrAsyncData";
import {
  SSR_ANONYMOUS_CACHE_TTL_MS,
  anonymousCacheKey,
  cacheRequestShape,
  createSsrAnonymousCacheStore,
  isStorableAnonymousSsrResponse,
} from "../../server/utils/ssrAnonymousCache";

const scopes: Array<ReturnType<typeof effectScope>> = [];

afterEach(() => {
  while (scopes.length) {
    scopes.pop()?.stop();
  }
});

const idArb = fc.stringMatching(/^[1-9][0-9]{0,18}$/);
const safePublicKeyArb = fc
  .stringMatching(/^[a-z][a-z0-9_]{0,14}$/)
  .filter(
    (k) =>
      !READER_PRIVATE_FIELDS.includes(k as (typeof READER_PRIVATE_FIELDS)[number]) &&
      !Object.prototype.hasOwnProperty.call(Object.prototype, k),
  );

describe("BUG-154: reader SWR private-field stripping, cache keys, and anonymous SSR cache properties", () => {
  it("strips is_digg, is_favor, relation without mutating inputs and preserves every other public field", () => {
    const publicEntriesArb = fc.dictionary(
      safePublicKeyArb,
      fc.oneof(fc.string({ maxLength: 16 }), fc.integer(), fc.boolean()),
      { maxLength: 8 },
    );
    const privatePatchArb = fc.record(
      {
        is_digg: fc.boolean(),
        is_favor: fc.boolean(),
        relation: fc.integer({ min: 0, max: 4 }),
      },
      { requiredKeys: [] },
    );

    fc.assert(
      fc.property(publicEntriesArb, privatePatchArb, (pub, priv) => {
        const record = { ...pub, ...priv };
        const snapshot = { ...record };

        const cleaned = withoutPrivateFields(record);
        // Original object is untouched (current render still uses full state).
        expect(record).toEqual(snapshot);
        for (const field of READER_PRIVATE_FIELDS) {
          expect(Object.prototype.hasOwnProperty.call(cleaned, field)).toBe(false);
        }
        expect(cleaned).toEqual(pub);
        // Idempotence.
        expect(withoutPrivateFields(cleaned)).toEqual(cleaned);
      }),
      propParams(),
    );

    fc.assert(
      fc.property(
        fc.array(fc.tuple(publicEntriesArb, privatePatchArb), { maxLength: 12 }),
        (pairs) => {
          const items = pairs.map(([pub, priv]) => ({ ...pub, ...priv }));
          const cleaned = withoutPrivateFieldsFromItems(items);
          expect(cleaned).toHaveLength(items.length);
          cleaned.forEach((item, idx) => {
            expect(item).toEqual(pairs[idx]![0]);
          });
        },
      ),
      propParams(),
    );
  });

  it("keeps distinct cache-key namespaces per article ID and enforces exact 30s SWR TTL boundaries", () => {
    fc.assert(
      fc.property(idArb, idArb, (a, b) => {
        const keysA = [
          readerArticleCacheKey(a),
          readerArticleScoreCacheKey(a),
          readerArticleAuthorInfoCacheKey(a),
          readerArticleAuthorBaseCacheKey(a),
          readerArticleCommentsCacheKey(a),
          readerArticlePrivateCacheKey(a),
        ];
        // No collision between any two namespaces for the same article ID (esp. body vs private state).
        expect(new Set(keysA).size).toBe(keysA.length);
        if (a !== b) {
          expect(readerArticleCacheKey(a)).not.toBe(readerArticleCacheKey(b));
          expect(readerArticlePrivateCacheKey(a)).not.toBe(readerArticlePrivateCacheKey(b));
        }
      }),
      propParams(),
    );

    fc.assert(
      fc.property(
        fc.integer({ min: 0, max: 1_000_000 }),
        fc.integer({ min: 0, max: 90_000 }),
        fc.string({ minLength: 1, maxLength: 20 }),
        (t0, elapsed, val) => {
          let now = t0;
          const cache = createReaderSwrCache({ now: () => now });
          expect(cache.ttlMs).toBe(READER_SWR_TTL_MS);
          expect(cache.read("__proto__")).toEqual({ state: "miss" });

          cache.write("__proto__", val);
          now = t0 + elapsed;
          const hit = cache.read<string>("__proto__");
          expect(hit.state).toBe(elapsed >= READER_SWR_TTL_MS ? "stale" : "fresh");
          if (hit.state !== "miss") {
            expect(hit.value).toBe(val);
          }
        },
      ),
      propParams(),
    );
  });

  it("caches anonymous SSR only for GET/HEAD on / and /article/** with 200 text/html and zero Set-Cookie, bounded by maxEntries", () => {
    const privatePathArb = fc.constantFrom(
      "/studio",
      "/studio/write",
      "/studio/settings",
      "/messages",
      "/messages/chat",
      "/history",
      "/search",
      "/users/123",
      "/collections/5",
      "/projects/9",
      "/articles",
      "/api/articles",
    );
    const writeMethodArb = fc.constantFrom("POST", "PUT", "PATCH", "DELETE");

    fc.assert(
      fc.property(privatePathArb, fc.constantFrom("GET", "HEAD"), (path, method) => {
        expect(cacheRequestShape(path, "", method)).toBeNull();
      }),
      propParams(),
    );

    fc.assert(
      fc.property(
        fc.oneof(fc.constant("/"), idArb.map((id) => `/article/${id}`)),
        writeMethodArb,
        (path, method) => {
          expect(cacheRequestShape(path, "", method)).toBeNull();
        },
      ),
      propParams(),
    );

    fc.assert(
      fc.property(
        fc.integer({ min: 100, max: 599 }),
        fc.constantFrom("text/html; charset=utf-8", "application/json", "text/plain", ""),
        fc.boolean(),
        fc.string({ maxLength: 20 }),
        (statusCode, contentType, hasSetCookie, body) => {
          const headers: Record<string, string> = {};
          if (contentType) headers["Content-Type"] = contentType;
          if (hasSetCookie) headers["Set-Cookie"] = "sid=secret; HttpOnly";
          const storable = isStorableAnonymousSsrResponse({ statusCode, headers, body });
          expect(storable).toBe(
            statusCode === 200 &&
              body.length > 0 &&
              contentType.toLowerCase().includes("text/html") &&
              !hasSetCookie,
          );
        },
      ),
      propParams(),
    );

    // Store enforces maxEntries cap and expires strictly at TTL boundary.
    fc.assert(
      fc.property(
        fc.integer({ min: 1, max: 8 }),
        fc.array(idArb, { minLength: 1, maxLength: 20 }),
        fc.integer({ min: 0, max: 60_000 }),
        (maxEntries, ids, elapsed) => {
          let now = 10_000;
          const store = createSsrAnonymousCacheStore({ maxEntries, now: () => now });
          const uniqueKeys = [...new Set(ids.map((id) => anonymousCacheKey({ pathname: `/article/${id}` })))];
          for (const key of uniqueKeys) {
            store.write(key, { statusCode: 200, headers: { "content-type": "text/html" }, body: `<p>${key}</p>` });
          }
          const latestKey = uniqueKeys[uniqueKeys.length - 1]!;
          now += elapsed;
          const hit = store.read(latestKey);
          if (elapsed >= SSR_ANONYMOUS_CACHE_TTL_MS) {
            expect(hit).toBeNull();
          } else {
            expect(hit?.body).toBe(`<p>${latestKey}</p>`);
          }
          // Eviction check: earliest key evicted when unique count exceeded maxEntries.
          if (uniqueKeys.length > maxEntries && elapsed < SSR_ANONYMOUS_CACHE_TTL_MS) {
            expect(store.read(uniqueKeys[0]!)).toBeNull();
          }
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-162: favorite write patch null-safety and manual SWR refresh bypasses fresh cache", () => {
  it("applyArticleFavoriteResult never throws on incomplete payloads and returns an immutable copy on valid payloads", () => {
    const baseArticleArb = fc.record({
      id: idArb,
      title: fc.string({ maxLength: 20 }),
      is_favor: fc.boolean(),
      favor_count: fc.integer({ min: 0, max: 100_000 }),
    });
    const invalidPayloadArb = fc.oneof(
      fc.constant(null),
      fc.constant(undefined),
      fc.constant({}),
      fc.record({ is_favor: fc.boolean() }),
      fc.record({ favor_count: fc.integer({ min: 0, max: 100 }) }),
      fc.constant({ is_favor: null, favor_count: null }),
    );

    fc.assert(
      fc.property(
        baseArticleArb,
        invalidPayloadArb,
        fc.boolean(),
        fc.integer({ min: 0, max: 100_000 }),
        (article, badPayload, nextFavor, nextCount) => {
          expect(applyArticleFavoriteResult(null, { is_favor: nextFavor, favor_count: nextCount })).toBeNull();
          expect(applyArticleFavoriteResult(article, badPayload)).toBe(article);

          const before = { ...article };
          const patched = applyArticleFavoriteResult(article, {
            is_favor: nextFavor,
            favor_count: nextCount,
          });
          expect(patched).not.toBe(article);
          expect(article).toEqual(before);
          expect(patched).toEqual({ ...article, is_favor: nextFavor, favor_count: nextCount });
        },
      ),
      propParams(),
    );
  });

  it("useReaderSwrAsyncData serves fresh cache on initial navigation but ALWAYS hits handler on manual refresh()", async () => {
    await fc.assert(
      fc.asyncProperty(
        idArb,
        fc.integer({ min: 0, max: 500 }),
        fc.integer({ min: 0, max: 500 }),
        fc.boolean(),
        async (articleId, cachedCount, serverCount, serverDigg) => {
          const cache = createReaderSwrCache({ now: () => 5_000 });
          const key = readerArticleCacheKey(articleId);
          cache.write(key, { id: articleId, digg_count: cachedCount });
          installAwaitableAsyncData();

          const handler = vi.fn(async () => ({
            id: articleId,
            digg_count: serverCount,
            is_digg: serverDigg,
          }));

          const scope = effectScope();
          scopes.push(scope);
          const source = await scope.run(() =>
            useReaderSwrAsyncData({
              key,
              handler,
              mode: "navigation",
              cache,
              sanitizeForCache: withoutPrivateFields,
            }),
          )!;
          await flushPromises();

          // Initial load hits fresh cache with 0 network requests.
          expect(handler).toHaveBeenCalledTimes(0);
          expect(source.data.value).toEqual({ id: articleId, digg_count: cachedCount });

          // Explicit refresh() must NOT be short-circuited by fresh cache, and strips private fields before caching.
          await source.refresh();
          await flushPromises();
          expect(handler).toHaveBeenCalledTimes(1);
          expect(source.data.value).toEqual({
            id: articleId,
            digg_count: serverCount,
            is_digg: serverDigg,
          });
          const afterCache = cache.read<Record<string, unknown>>(key);
          expect(afterCache.state).toBe("fresh");
          if (afterCache.state !== "miss") {
            expect(afterCache.value).toEqual({ id: articleId, digg_count: serverCount });
            expect("is_digg" in afterCache.value).toBe(false);
          }
          scope.stop();
        },
      ),
      propParams({ numRuns: 40 }),
    );
  });
});

describe("BUG-164: pickArticlePrivateState syncs authoritative counts alongside booleans without NaN/negatives", () => {
  const anyCountArb = fc.oneof(
    fc.integer({ min: -10_000, max: 1_000_000 }),
    fc.double({ min: -100, max: 1000 }),
    fc.constant(Number.NaN),
    fc.constant(Number.POSITIVE_INFINITY),
    fc.constant(Number.NEGATIVE_INFINITY),
    fc.constant(null),
    fc.constant(undefined),
    fc.string({ maxLength: 8 }),
  );

  it("projects all 4 authoritative fields (is_digg, is_favor, digg_count, favor_count) and clamps invalid counts to 0", () => {
    fc.assert(
      fc.property(
        fc.boolean(),
        fc.boolean(),
        anyCountArb,
        anyCountArb,
        fc.string({ maxLength: 32 }),
        (isDigg, isFavor, rawDigg, rawFavor, body) => {
          const picked = pickArticlePrivateState({
            is_digg: isDigg,
            is_favor: isFavor,
            digg_count: rawDigg,
            favor_count: rawFavor,
            content: body,
            relation: 4,
          });

          expect(Object.keys(picked).sort()).toEqual([
            "digg_count",
            "favor_count",
            "is_digg",
            "is_favor",
          ]);
          expect(picked.is_digg).toBe(isDigg);
          expect(picked.is_favor).toBe(isFavor);
          expect(Number.isInteger(picked.digg_count) && picked.digg_count >= 0).toBe(true);
          expect(Number.isInteger(picked.favor_count) && picked.favor_count >= 0).toBe(true);

          const expectedCount = (v: unknown) => {
            const n = Number(v);
            return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
          };
          expect(picked.digg_count).toBe(expectedCount(rawDigg));
          expect(picked.favor_count).toBe(expectedCount(rawFavor));

          // Accessible action copy never emits NaN or negative numbers.
          const diggCopy = describeArticleAction({
            kind: "digg",
            count: Number(rawDigg),
            active: isDigg,
          });
          expect(diggCopy.label).not.toContain("NaN");
          expect(diggCopy.label).not.toContain("-");
        },
      ),
      propParams(),
    );
  });
});
