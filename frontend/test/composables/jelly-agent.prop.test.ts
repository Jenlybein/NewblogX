import fc from "fast-check";
import { describe, expect, it, vi } from "vitest";
import { propParams } from "../helpers/proptest";
import { syncDomGuardAttributes } from "~/utils/jellyDomController";
import {
  DOM_SNAPSHOT_MAX_CHARS,
  DOM_SNAPSHOT_MAX_ELEMENTS,
  isForbiddenDomRoute,
  sanitizeDomSnapshot,
} from "~/utils/jellyDomGuard";
import {
  JELLY_MAX_MESSAGES_PER_SCOPE,
  createEmptyJellyBucket,
  readJellyChatBucket,
  resolveJellyScopeFromPath,
  writeJellyChatBucket,
  type JellyActionCard,
  type JellyPersistedMessage,
  type JellyStorageLike,
} from "~/utils/jellyChatSync";
import { sanitizeJellyNavigatePath, useJellyActions } from "~/composables/useJellyActions";

function createMemoryStorage(): JellyStorageLike {
  const map = new Map<string, string>();
  return {
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => {
      map.set(key, value);
    },
    removeItem: (key) => {
      map.delete(key);
    },
  };
}

const idArb = fc.stringMatching(/^[1-9][0-9]{0,16}$/);
const safeWordArb = fc.stringMatching(/^[a-zA-Z0-9_-]{1,18}$/);

describe("BUG-195: PageAgent DOM guard subtree inheritance, snapshot bounds, and cross-page bucket sync properties", () => {
  it("propagates data-page-agent-not-interactive to every descendant at arbitrary nesting depth inside ignored subtrees", () => {
    const containerKindArb = fc.constantFrom<"panel" | "launcher" | "ignore" | "auth">(
      "panel",
      "launcher",
      "ignore",
      "auth",
    );

    fc.assert(
      fc.property(
        containerKindArb,
        fc.integer({ min: 1, max: 6 }),
        fc.constantFrom("button", "a", "input", "textarea"),
        (kind, depth, leafTag) => {
          document.body.innerHTML = "";
          const root = document.createElement("div");
          if (kind === "panel") root.className = "jelly-panel";
          if (kind === "launcher") root.className = "jelly-launcher";
          if (kind === "ignore") root.setAttribute("data-agent-ignore", "true");
          if (kind === "auth") root.setAttribute("data-auth-modal", "true");

          let cursor: HTMLElement = root;
          const chain: HTMLElement[] = [root];
          for (let d = 0; d < depth; d += 1) {
            const wrapper = document.createElement("div");
            cursor.appendChild(wrapper);
            chain.push(wrapper);
            cursor = wrapper;
          }
          const leaf = document.createElement(leafTag);
          leaf.textContent = "点我";
          cursor.appendChild(leaf);
          chain.push(leaf);

          // Sibling safe read-only navigation link outside ignored subtree stays interactive.
          const outside = document.createElement("a");
          outside.setAttribute("href", "/search");
          outside.textContent = "搜索文章";

          document.body.appendChild(root);
          document.body.appendChild(outside);

          syncDomGuardAttributes(document, "read_write", "/");

          expect(root.getAttribute("data-page-agent-ignore")).toBe("true");
          for (const el of chain) {
            expect(el.getAttribute("data-page-agent-not-interactive")).toBe("true");
          }
          expect(outside.getAttribute("data-page-agent-not-interactive")).toBeNull();
        },
      ),
      propParams({ numRuns: 50 }),
    );
  });

  it("enforces DOM snapshot hard caps (<= 120 elements, <= 8000 chars) and blocks forbidden routes", () => {
    const forbiddenArb = fc.oneof(
      fc.constantFrom("/admin", "/admin/users", "/api/users", "/%61dmin", "/article/../admin", "//evil.com/x"),
      fc.constantFrom("javascript:alert(1)", "data:text/html,hi", "vbscript:x", "file:///etc/passwd"),
    );

    fc.assert(
      fc.property(forbiddenArb, (route) => {
        expect(isForbiddenDomRoute(route)).toBe(true);
        expect(sanitizeJellyNavigatePath(route)).toBeNull();
      }),
      propParams(),
    );

    fc.assert(
      fc.property(fc.integer({ min: 0, max: 200 }), fc.integer({ min: 0, max: 300 }), (count, proseLines) => {
        const elements = Array.from({ length: count }, (_, i) => ({
          index: i + 1,
          tag: "a",
          href: `/article/${i + 1}`,
          text: `文章 ${i + 1}`,
        }));
        const rawSummary = Array.from({ length: proseLines }, (_, i) => `正文段落内容重复填充行 ${i} `.repeat(3)).join("\n");
        const snap = sanitizeDomSnapshot({
          snapshot_id: "snap-1",
          url: "/search",
          title: "Search",
          summary: rawSummary,
          elements,
          mode: "read_write",
        });
        expect(snap.elements.length).toBeLessThanOrEqual(DOM_SNAPSHOT_MAX_ELEMENTS);
        expect(Array.from(snap.summary).length).toBeLessThanOrEqual(DOM_SNAPSHOT_MAX_CHARS);
      }),
      propParams({ numRuns: 30 }),
    );
  });

  it("preserves cross-page bucket messages up to cap without losing recent history when switching scopes", () => {
    fc.assert(
      fc.property(
        idArb,
        idArb,
        fc.integer({ min: 1, max: 30 }),
        (userId, articleId, msgCount) => {
          const storage = createMemoryStorage();
          const now = 1_700_000_000_000;
          const scopeInfo = resolveJellyScopeFromPath(`/article/${articleId}?from=home#top`);
          expect(scopeInfo).toEqual({ scope: `article:${articleId}`, articleId });

          const messages: JellyPersistedMessage[] = Array.from({ length: msgCount }, (_, idx) => ({
            id: `m-${idx}`,
            role: idx % 2 === 0 ? "user" : "assistant",
            content: `msg-${idx}`,
            articleId,
          }));
          const bucket = {
            ...createEmptyJellyBucket(1),
            updatedAt: now,
            lastActivityAt: now,
            messages,
          };
          writeJellyChatBucket(storage, userId, "global", bucket);

          const restored = readJellyChatBucket(storage, userId, "global", now + 1000);
          const expectedSlice = messages.slice(-JELLY_MAX_MESSAGES_PER_SCOPE);
          expect(restored.messages.map((m) => m.id)).toEqual(expectedSlice.map((m) => m.id));
          expect(restored.messages.length).toBeLessThanOrEqual(JELLY_MAX_MESSAGES_PER_SCOPE);
        },
      ),
      propParams({ numRuns: 50 }),
    );
  });
});

describe("INV-RUNHUB-010: cross-tab confirmation card deduplication via executedActionIds", () => {
  it("never executes a tier-3 write card twice when actionId is already synced into executedActionIds even if local card.status is still pending", async () => {
    const writeActionArb = fc.constantFrom<JellyActionCard["action"]>(
      "like_article",
      "bookmark_article",
      "follow_author",
      "create_draft_with_outline",
    );

    await fc.assert(
      fc.asyncProperty(safeWordArb, idArb, writeActionArb, async (actionSuffix, targetId, action) => {
        const executed = new Set<string>();
        const likeArticle = vi.fn(async () => undefined);
        const bookmarkArticle = vi.fn(async () => undefined);
        const followAuthor = vi.fn(async () => undefined);
        const createDraft = vi.fn(async () => ({ id: "draft-1" }));
        const navigate = vi.fn(async () => undefined);

        const sharedDeps = {
          getExecutedActionIds: () => [...executed],
          markActionExecuted: (id: string) => {
            executed.add(id);
          },
          ensureLoggedIn: async () => true,
          requestLogin: vi.fn(),
          likeArticle,
          bookmarkArticle,
          followAuthor,
          createDraft,
          navigate,
        };

        const tabA = useJellyActions(sharedDeps);
        const tabB = useJellyActions(sharedDeps);

        const params: Record<string, unknown> =
          action === "follow_author"
            ? { user_id: targetId }
            : action === "create_draft_with_outline"
              ? { title: `Title ${targetId}`, outline_markdown: "# H1" }
              : { article_id: targetId };

        const makePendingCard = (): JellyActionCard => ({
          actionId: `act_${actionSuffix}`,
          action,
          label: "确认执行",
          params,
          status: "pending",
        });

        // Tab A executes once and broadcasts action_executed into shared executedActionIds.
        const resA = await tabA.executeConfirmationCard(makePendingCard());
        expect(resA.status).toBe("confirmed");

        // Tab B still holds a stale local card with status: "pending" and clicks confirm.
        const resB = await tabB.executeConfirmationCard(makePendingCard());
        expect(resB.status).toBe("confirmed");

        const totalWrites =
          likeArticle.mock.calls.length +
          bookmarkArticle.mock.calls.length +
          followAuthor.mock.calls.length +
          createDraft.mock.calls.length;
        expect(totalWrites).toBe(1);
      }),
      propParams({ numRuns: 40 }),
    );
  });
});
