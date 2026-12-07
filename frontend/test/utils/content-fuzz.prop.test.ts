import fc from "fast-check";
import MarkdownIt from "markdown-it";
import { effectScope, ref } from "vue";
import { afterEach, describe, expect, it, vi } from "vitest";
import { propParams } from "../helpers/proptest";
import { readListPayload } from "~/utils/listPayload";
import { matchOptionByText, toOptionItems } from "~/utils/taxonomyOptions";
import {
  markCurrentOutlineRows,
  parseOutlineExpanded,
  serializeOutlineExpanded,
  visibleOutlineRows,
} from "~/utils/outlineState";
import type { OutlineTreeRow } from "~/utils/outlineTree";
import { splitHighlight, stripHighlight } from "~/utils/highlight";
import { hasMathExpression, markdownMath, normalizeMathBlocks, renderMath } from "~/utils/markdownMath";
import {
  computeQetag,
  getQiniuUploadHost,
  uploadImageWithTransport,
  type ImageUploadPurpose,
  type ImageUploadTransport,
} from "~/utils/imageUploadCore";
import { usePagedResourceCache } from "~/composables/usePagedResourceCache";
import { useArticleComments } from "~/composables/useArticleComments";
import { getRelationActionLabel, getRelationLabel, isFollowedBy, isFollowing, isMutualFollow } from "~/utils/relation";
import type { ImageAuditStatus } from "~/types/api";

const scopes: Array<ReturnType<typeof effectScope>> = [];

afterEach(() => {
  while (scopes.length) {
    scopes.pop()?.stop();
  }
});

const idArb = fc.stringMatching(/^[1-9][0-9]{0,18}$/);
const wsArb = fc.array(fc.constantFrom(" ", "\t"), { maxLength: 3 }).map((a) => a.join(""));

describe("BUG-170: listPayload and taxonomyOptions {list, count} mapping properties", () => {
  it("normalizes arbitrary {list, count} envelopes and skips entries missing trimmed id or title", () => {
    const rawItemArb = fc.oneof(
      fc.constant(null),
      fc.record(
        {
          id: fc.oneof(idArb, wsArb, fc.constant("")),
          title: fc.oneof(fc.stringMatching(/^[A-Za-z0-9\u4e00-\u9fa5_-]{1,12}$/), wsArb, fc.constant("")),
        },
        { requiredKeys: [] },
      ),
    );

    fc.assert(
      fc.property(
        fc.array(rawItemArb, { maxLength: 20 }),
        fc.option(fc.integer({ min: 0, max: 10_000 }), { nil: undefined }),
        (items, count) => {
          const read = readListPayload({ list: items, count });
          expect(read.list).toEqual(items);
          expect(read.count).toBe(count ?? items.length);

          const mapped = toOptionItems({ list: items });
          const expected = items
            .map((it) => ({ value: it?.id?.trim() ?? "", label: it?.title?.trim() ?? "" }))
            .filter((it) => it.value.length > 0 && it.label.length > 0);
          expect(mapped).toEqual(expected);

          // Every mapped option can be matched back by exact ID or case-insensitive trimmed title.
          for (const opt of mapped) {
            expect(matchOptionByText(mapped, { id: opt.value })).toBe(opt.value);
            const byTitle = matchOptionByText(mapped, { title: `  ${opt.label.toUpperCase()} ` });
            expect(byTitle).not.toBeNull();
          }
          expect(matchOptionByText(mapped, { title: "__nonexistent_taxonomy__" })).toBeNull();
        },
      ),
      propParams(),
    );

    expect(readListPayload(null)).toEqual({ list: [], count: 0 });
    expect(readListPayload(undefined)).toEqual({ list: [], count: 0 });
    expect(toOptionItems(null)).toEqual([]);
  });
});

describe("BUG-173: visibleOutlineRows allows collapsing ancestor folders of the active article", () => {
  it("hides entire descendant subtree when any ancestor folder is collapsed regardless of currentArticleId", () => {
    const folderCountArb = fc.integer({ min: 1, max: 4 });
    const leafPerFolderArb = fc.integer({ min: 1, max: 4 });

    fc.assert(
      fc.property(
        folderCountArb,
        leafPerFolderArb,
        fc.array(fc.boolean(), { minLength: 4, maxLength: 4 }),
        fc.integer({ min: 0, max: 15 }),
        (folders, leaves, collapseFlags, activeIdx) => {
          const rows: OutlineTreeRow[] = [];
          const collapsed = new Set<string>();
          const leafIds: string[] = [];
          const leafToFolder = new Map<string, string>();

          for (let f = 0; f < folders; f += 1) {
            const folderId = `f-${f}`;
            rows.push({
              id: folderId,
              isFolder: true,
              hasChildren: true,
              label: `Folder ${f}`,
              depth: 0,
            });
            if (collapseFlags[f]) {
              collapsed.add(folderId);
            }
            for (let l = 0; l < leaves; l += 1) {
              const artId = `${f * 100 + l + 1}`;
              rows.push({
                id: `n-${artId}`,
                isFolder: false,
                hasChildren: false,
                label: `Art ${artId}`,
                depth: 1,
                href: `/article/${artId}`,
                articleId: artId,
              });
              leafIds.push(artId);
              leafToFolder.set(artId, folderId);
            }
          }

          const currentArticleId = leafIds[activeIdx % leafIds.length]!;
          const visible = visibleOutlineRows(rows, collapsed);
          const marked = markCurrentOutlineRows(visible, currentArticleId);

          // Folders themselves stay visible so user can re-expand them.
          for (let f = 0; f < folders; f += 1) {
            const row = marked.find((r) => r.id === `f-${f}`);
            expect(row).toBeDefined();
            expect(row!.isCurrent).toBe(false);
          }

          // Active article inside a collapsed folder MUST remain hidden (no forced expansion).
          const activeFolder = leafToFolder.get(currentArticleId)!;
          const activeVisible = marked.find((r) => r.articleId === currentArticleId);
          if (collapsed.has(activeFolder)) {
            expect(activeVisible).toBeUndefined();
          } else {
            expect(activeVisible?.isCurrent).toBe(true);
          }

          // Round-trip persistence of collapsed IDs is exact and deterministic.
          const encoded = serializeOutlineExpanded(collapsed);
          expect(parseOutlineExpanded(encoded)).toEqual(collapsed);
        },
      ),
      propParams(),
    );

    // Corrupted localStorage values degrade safely to empty set.
    fc.assert(
      fc.property(
        fc.string({ maxLength: 40 }).filter((s) => !s.startsWith("[")),
        (garbage) => {
          expect(parseOutlineExpanded(garbage).size).toBe(0);
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-177: highlight splitHighlight / stripHighlight fuzz safety properties", () => {
  const tokenArb = fc.oneof(
    fc.constantFrom(
      "<em>",
      "</em>",
      "&lt;em&gt;",
      "&lt;/em&gt;",
      "<script>alert(1)</script>",
      "<img src=x onerror=alert(1)>",
      "<mark>",
      "</mark>",
      "深度",
      "学习",
      " ",
    ),
    fc.string({ minLength: 0, maxLength: 12 }),
  );

  it("never throws, returns non-empty segments, and preserves non-em text verbatim across arbitrary fuzz inputs", () => {
    fc.assert(
      fc.property(fc.array(tokenArb, { maxLength: 14 }).map((parts) => parts.join("")), (input) => {
        const segments = splitHighlight(input);
        expect(segments.length).toBeGreaterThanOrEqual(1);
        for (const seg of segments) {
          expect(typeof seg.text).toBe("string");
          expect(typeof seg.hit).toBe("boolean");
        }
        const stripped = stripHighlight(input);
        expect(stripped).toBe(segments.map((s) => s.text).join(""));
        // Stripping paired <em>…</em> tags only removes open/close delimiters, never adds characters.
        expect(stripped.length).toBeLessThanOrEqual(input.length);
      }),
      propParams(),
    );
  });

  it("marks every balanced <em> or &lt;em&gt; pair as hit=true while leaving XSS payload text inert", () => {
    const plainWordArb = fc
      .stringMatching(/^[A-Za-z0-9\u4e00-\u9fa5_-]{1,12}$/)
      .filter((s) => !s.includes("em"));
    const xssArb = fc.constantFrom(
      "<script>alert(1)</script>",
      "<svg onload=alert(2)>",
      "<img src=x onerror=alert(3)>",
    );

    fc.assert(
      fc.property(plainWordArb, plainWordArb, xssArb, fc.boolean(), (before, hit, after, escaped) => {
        const open = escaped ? "&lt;em&gt;" : "<em>";
        const close = escaped ? "&lt;/em&gt;" : "</em>";
        const raw = `${before}${open}${hit}${close}${after}`;
        const segments = splitHighlight(raw);
        expect(segments).toEqual([
          { text: before, hit: false },
          { text: hit, hit: true },
          { text: after, hit: false },
        ]);
        expect(stripHighlight(raw)).toBe(`${before}${hit}${after}`);
      }),
      propParams(),
    );
  });
});

describe("BUG-181: markdownMath KaTeX 0.16 fuzz resilience and rendering properties", () => {
  const md = new MarkdownIt({ html: false });
  md.use(markdownMath);

  const validExprArb = fc.oneof(
    fc.constantFrom("x^2 + y^2 = z^2", "\\frac{a}{b}", "\\alpha + \\beta", "\\sum_{i=1}^n i", "\\sqrt{2}"),
    fc
      .tuple(
        fc.constantFrom("a", "b", "x", "y", "n"),
        fc.constantFrom("+", "-", "\\cdot"),
        fc.integer({ min: 1, max: 99 }),
      )
      .map(([v, op, k]) => `${v} ${op} ${k}`),
  );

  it("renders valid inline and tagged display formulas into KaTeX 0.16 markup without raw $$ leakage", () => {
    fc.assert(
      fc.property(validExprArb, fc.integer({ min: 1, max: 9 }), (expr, tagNum) => {
        const inlineHtml = md.render(`值 $${expr}$ 结束`);
        expect(inlineHtml).toContain("katex");
        expect(inlineHtml).not.toContain("math-error");
        expect(inlineHtml).not.toContain(`$${expr}$`);

        const blockSrc = normalizeMathBlocks(`$$\n${expr} \\tag{1.${tagNum}}\n$$`);
        const blockHtml = md.render(blockSrc);
        expect(blockHtml).toContain("katex-display");
        expect(blockHtml).not.toContain("math-error");
      }),
      propParams({ numRuns: 50 }),
    );
  });

  it("never throws on arbitrary malformed LaTeX/markdown fuzz inputs and escapes HTML in .math-error fallback", () => {
    const fuzzArb = fc.string({ maxLength: 40 });
    fc.assert(
      fc.property(fuzzArb, fc.boolean(), (raw, displayMode) => {
        const out = renderMath(raw, displayMode);
        expect(typeof out).toBe("string");
        expect(out.length).toBeGreaterThan(0);
        // Raw unescaped <script> tag can never emerge from renderMath (trust: false + escapeHtml fallback).
        expect(out.toLowerCase()).not.toContain("<script");
      }),
      propParams({ numRuns: 80 }),
    );

    const dollarTokenArb = fc.oneof(
      fc.constantFrom("$", "$$", "\\", "{", "}", "\n", "> ", "x", "100", "<script>"),
      fc.string({ maxLength: 6 }),
    );
    fc.assert(
      fc.property(fc.array(dollarTokenArb, { maxLength: 10 }).map((p) => p.join("")), (src) => {
        const normalized = normalizeMathBlocks(src);
        const html = md.render(normalized);
        expect(typeof html).toBe("string");
        expect(html.toLowerCase()).not.toContain("<script>");
        // 零漏判不变量：只要 markdownMath 产出了 KaTeX / math-error，hasMathExpression 必须为 true。
        if (html.includes('class="katex"') || html.includes("katex-display") || html.includes("math-error")) {
          expect(hasMathExpression(src)).toBe(true);
        }
      }),
      propParams({ numRuns: 60 }),
    );
  });
});

describe("BUG-187: reader imageUploadCore non-pass audit statuses and QETag properties", () => {
  const pendingStatuses: readonly ImageAuditStatus[] = ["pending", "review"];
  const rejectedStatuses: readonly ImageAuditStatus[] = ["block", "deleted", "orphaned", "unknown"];
  const allStatuses: readonly ImageAuditStatus[] = ["pass", ...pendingStatuses, ...rejectedStatuses];
  const purposeArb = fc.constantFrom<ImageUploadPurpose | null | undefined>("cover", "avatar", null, undefined);

  it("returns pending_audit/rejected without throwing missing-URL error for non-pass audit statuses", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.constantFrom(...allStatuses),
        fc.boolean(),
        idArb,
        purposeArb,
        async (auditStatus, skipUpload, imageId, purpose) => {
          const sent: Array<Record<string, unknown>> = [];
          const transport: ImageUploadTransport = {
            createTask: async (req) => {
              sent.push(req as unknown as Record<string, unknown>);
              if (skipUpload) {
                return {
                  skip_upload: true,
                  status: "ready",
                  audit_status: auditStatus,
                  image_id: imageId,
                  url: "",
                  hash: req.hash,
                };
              }
              return {
                skip_upload: false,
                upload_id: "u-1",
                upload_token: "tok",
                object_key: "uploads/a.png",
                region: "z0",
                status: "pending",
                audit_status: "pending",
                hash: req.hash,
              };
            },
            uploadToStorage: async () => undefined,
            getTaskStatus: async () => ({
              upload_id: "u-1",
              status: "ready",
              audit_status: auditStatus,
              image_id: imageId,
              url: "",
              hash: "h",
            }),
          };

          const file = new File([new Uint8Array([7, 8, 9])], "pic.png", { type: "image/png" });
          if (auditStatus === "pass") {
            await expect(
              uploadImageWithTransport(transport, file, { purpose, pollIntervalMs: 1, pollTimeoutMs: 200 }),
            ).rejects.toThrow("未返回图片 URL");
          } else {
            const res = await uploadImageWithTransport(transport, file, {
              purpose,
              pollIntervalMs: 1,
              pollTimeoutMs: 200,
            });
            expect(res.outcome).toBe(pendingStatuses.includes(auditStatus) ? "pending_audit" : "rejected");
            expect(res.skipUpload).toBe(skipUpload);
            expect(res.imageId).toBe(imageId);
          }

          if (purpose === null) {
            expect("purpose" in sent[0]!).toBe(false);
          } else {
            expect(sent[0]!.purpose).toBe(purpose ?? "cover");
          }
        },
      ),
      propParams({ numRuns: 50 }),
    );
  });

  it("computes deterministic 28-char URL-safe QETag and valid qiniup upload host", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.uint8Array({ minLength: 1, maxLength: 32 }),
        fc.oneof(fc.constantFrom("z0", "z1", "z2", "na0", "as0", "ap", undefined), fc.stringMatching(/^[a-z0-9]{1,8}$/)),
        async (bytes, region) => {
          const h1 = await computeQetag(new File([bytes], "a.png", { type: "image/png" }));
          const h2 = await computeQetag(new File([bytes], "b.png", { type: "image/png" }));
          expect(h1).toBe(h2);
          expect(h1).toMatch(/^[A-Za-z0-9_-]{28}$/);
          expect(getQiniuUploadHost(region)).toMatch(/^https:\/\/upload[a-z0-9-]*\.qiniup\.com$/);
          expect(getQiniuUploadHost("constructor")).toBe("https://upload.qiniup.com");
          expect(getQiniuUploadHost("toString")).toBe("https://upload.qiniup.com");
          expect(getQiniuUploadHost("__proto__")).toBe("https://upload.qiniup.com");
        },
      ),
      propParams({ numRuns: 50 }),
    );
  });
});

describe("BUG-191: usePagedResourceCache unwrapped boolean pagination boundary properties", () => {
  it("exposes primitive boolean hasPreviousPage / hasNextPage matching exact page boundaries", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.integer({ min: 1, max: 20 }),
        fc.integer({ min: 1, max: 20 }),
        async (rawPage, totalPages) => {
          const initialPage = Math.min(rawPage, totalPages);
          const scope = effectScope();
          scopes.push(scope);
          const pager = await scope.run(() =>
            usePagedResourceCache({
              cacheKey: `search:q:${totalPages}`,
              pageSize: 10,
              initialPage,
              swrCache: null,
              fetchPage: async (p) => ({
                items: [`item-${p}`],
                hasMore: p < totalPages,
              }),
            }),
          )!;

          // Unwrapped values are strict booleans (passing raw Ref to :disabled would always be truthy).
          expect(typeof pager.hasPreviousPage.value).toBe("boolean");
          expect(typeof pager.hasNextPage.value).toBe("boolean");
          expect(pager.hasPreviousPage.value).toBe(initialPage > 1);
          expect(pager.hasNextPage.value).toBe(initialPage < totalPages);
          scope.stop();
        },
      ),
      propParams({ numRuns: 40 }),
    );
  });
});

describe("BUG-193: useArticleComments in-flight locks, draft preservation on failure, and relation labels", () => {
  it("coalesces concurrent comment submissions and returns false (keeping draft) on blank input or server failure", async () => {
    await fc.assert(
      fc.asyncProperty(
        idArb,
        fc.stringMatching(/^[A-Za-z0-9\u4e00-\u9fa5]{1,24}$/),
        fc.integer({ min: 2, max: 5 }),
        fc.boolean(),
        async (articleId, content, concurrentClicks, shouldFail) => {
          let release!: () => void;
          const gate = new Promise<void>((resolve) => {
            release = resolve;
          });
          const createComment = vi.fn(async () => {
            await gate;
            if (shouldFail) throw new Error("server error");
            return { filtered_count: 0 };
          });
          const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() };
          const pager = {
            currentItems: ref([]),
            reset: vi.fn(),
            loadPage: vi.fn(async () => undefined),
            refreshCurrentPage: vi.fn(async () => undefined),
          };

          const scope = effectScope();
          scopes.push(scope);
          const api = scope.run(() =>
            useArticleComments({
              articleId: () => articleId,
              requireLogin: async () => true,
              diggComment: vi.fn(async () => undefined),
              deleteComment: vi.fn(async () => undefined),
              createComment,
              listReplies: vi.fn(async () => ({ list: [], hasMore: false })),
              notify,
              pager,
              refreshArticle: vi.fn(async () => undefined),
            }),
          )!;

          // Whitespace-only input returns false without hitting network.
          expect(await api.handleCreateComment("   \t  ")).toBe(false);
          expect(createComment).toHaveBeenCalledTimes(0);

          // Concurrent clicks while in-flight invoke createComment exactly once.
          const pending = Array.from({ length: concurrentClicks }, () => api.handleCreateComment(content));
          await Promise.resolve();
          expect(createComment).toHaveBeenCalledTimes(1);
          release();
          const results = await Promise.all(pending);

          expect(results.slice(1)).toEqual(Array(concurrentClicks - 1).fill(false));
          expect(results[0]).toBe(!shouldFail);
          expect(api.submitting.value).toBe(false);
          if (shouldFail) {
            expect(notify.error).toHaveBeenCalledTimes(1);
          } else {
            expect(notify.success).toHaveBeenCalledTimes(1);
          }
          scope.stop();
        },
      ),
      propParams({ numRuns: 40 }),
    );
  });

  it("blocks duplicate in-flight comment diggs per commentId and keeps relation predicates consistent", async () => {
    await fc.assert(
      fc.asyncProperty(idArb, fc.integer({ min: 2, max: 5 }), fc.boolean(), async (commentId, clicks, wasDigg) => {
        let release!: () => void;
        const gate = new Promise<void>((resolve) => {
          release = resolve;
        });
        const diggComment = vi.fn(async () => {
          await gate;
        });
        const scope = effectScope();
        scopes.push(scope);
        const api = scope.run(() =>
          useArticleComments({
            articleId: () => "101",
            requireLogin: async () => true,
            diggComment,
            deleteComment: vi.fn(async () => undefined),
            createComment: vi.fn(async () => ({ filtered_count: 0 })),
            listReplies: vi.fn(async () => ({ list: [], hasMore: false })),
            notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
            pager: {
              currentItems: ref([]),
              reset: vi.fn(),
              loadPage: vi.fn(async () => undefined),
              refreshCurrentPage: vi.fn(async () => undefined),
            },
            refreshArticle: vi.fn(async () => undefined),
          }),
        )!;

        const pending = Array.from({ length: clicks }, () => api.handleCommentDigg(commentId, wasDigg));
        await Promise.resolve();
        expect(diggComment).toHaveBeenCalledTimes(1);
        release();
        await Promise.all(pending);
        expect(api.diggingIds.value).toEqual([]);
        scope.stop();
      }),
      propParams({ numRuns: 30 }),
    );

    fc.assert(
      fc.property(fc.oneof(fc.integer({ min: -5, max: 10 }), fc.constant(null), fc.constant(undefined)), (rel) => {
        expect(isMutualFollow(rel)).toBe(isFollowing(rel) && isFollowedBy(rel));
        expect(getRelationLabel(rel).length).toBeGreaterThan(0);
        expect(getRelationActionLabel(rel)).toBe(
          isFollowing(rel) ? "取消关注" : rel === 3 ? "回关" : "关注",
        );
      }),
      propParams(),
    );
  });
});
