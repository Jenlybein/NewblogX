import fc from "fast-check";
import { describe, expect, it } from "vitest";
import { propParams } from "../helpers/proptest";
import {
  PUBLISH_DRAFT,
  PUBLISH_PENDING,
  PUBLISH_PUBLISHED,
  PUBLISH_REJECTED,
  VISIBILITY_PENDING_REVIEW,
  isAdminHidden,
  isPendingReview,
  publishLabel,
  visibilityLabel,
} from "~/utils/articleLabels";
import { normalizeRichTextLink } from "~/utils/richTextLink";
import {
  ROLE_ADMIN,
  ROLE_GUEST,
  ROLE_UNKNOWN,
  ROLE_USER,
  STATUS_ACTIVE,
  STATUS_BANNED,
  STATUS_DISABLED,
  roleLabel,
  roleOptions,
  statusLabel,
  statusOptions,
} from "~/utils/roles";
import type { components } from "~/types/openapi";

type VisibilityStatus = components["schemas"]["myblogx_internal_search_domain.VisibilityStatus"];

describe("BUG-201: role and status mapping monotonicity and unknown fallback properties", () => {
  it("locks backend enum polarity (1=admin, 2=user, 3=guest) and never escalates unknown roles", () => {
    expect(ROLE_ADMIN).toBe(1);
    expect(ROLE_USER).toBe(2);
    expect(ROLE_GUEST).toBe(3);
    expect(ROLE_UNKNOWN).toBe(0);

    // Options never invert admin/user values.
    expect(roleOptions.map((o) => o.value)).toEqual([1, 2, 3]);
    expect(roleOptions.find((o) => o.label === "管理员")?.value).toBe(1);
    expect(roleOptions.find((o) => o.label === "注册用户")?.value).toBe(2);

    fc.assert(
      fc.property(
        fc.oneof(
          fc.integer({ min: -100_000, max: 100_000 }),
          fc.double({ min: -1000, max: 1000 }),
          fc.constant(undefined),
        ),
        (value) => {
          const label = roleLabel(value);
          if (value === ROLE_ADMIN) {
            expect(label).toBe("管理员");
          } else if (value === ROLE_USER) {
            expect(label).toBe("注册用户");
          } else if (value === ROLE_GUEST) {
            expect(label).toContain("受限");
            expect(label).not.toBe("注册用户");
            expect(label).not.toBe("管理员");
          } else {
            // Unknown/missing roles must default to lowest privilege, never admin or user.
            expect(label).toContain("受限");
            expect(label).not.toBe("管理员");
            expect(label).not.toBe("注册用户");
          }
        },
      ),
      propParams(),
    );
  });

  it("maps status enum values bijectively and falls back unknown statuses to active label", () => {
    expect(statusOptions.map((o) => o.value)).toEqual([STATUS_ACTIVE, STATUS_DISABLED, STATUS_BANNED]);

    fc.assert(
      fc.property(
        fc.oneof(fc.integer({ min: -100_000, max: 100_000 }), fc.constant(undefined)),
        (value) => {
          const label = statusLabel(value);
          if (value === STATUS_DISABLED) {
            expect(label).toBe("禁用");
          } else if (value === STATUS_BANNED) {
            expect(label).toBe("封禁");
          } else {
            expect(label).toBe("正常");
          }
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-212: article publish and visibility label/predicate properties", () => {
  const knownPublish = new Map<number, string>([
    [PUBLISH_DRAFT, "草稿"],
    [PUBLISH_PENDING, "待审核"],
    [PUBLISH_PUBLISHED, "已发布"],
    [PUBLISH_REJECTED, "已驳回"],
  ]);

  const knownVisibility = new Map<string, string>([
    ["visible", "公开"],
    ["user_hidden", "作者隐藏"],
    ["admin_hidden", "后台隐藏"],
    [VISIBILITY_PENDING_REVIEW, "待可见"],
  ]);

  it("distinguishes pending_review from visible and keeps predicates mutually exclusive", () => {
    expect(visibilityLabel("pending_review")).toBe("待可见");
    expect(visibilityLabel("pending_review")).not.toBe("公开");

    const visibilityArb = fc.oneof(
      fc.constantFrom("visible", "user_hidden", "admin_hidden", "pending_review"),
      fc
        .string({ minLength: 0, maxLength: 32 })
        .filter((s) => !Object.prototype.hasOwnProperty.call(Object.prototype, s)),
      fc.constant(null),
      fc.constant(undefined),
    );

    fc.assert(
      fc.property(visibilityArb, (value) => {
        const label = visibilityLabel(value);
        const expected = value == null ? "公开" : (knownVisibility.get(value) ?? "公开");
        expect(label).toBe(expected);

        const pending = isPendingReview((value ?? undefined) as VisibilityStatus | undefined);
        const hidden = isAdminHidden((value ?? undefined) as VisibilityStatus | undefined);
        expect(pending).toBe(value === "pending_review");
        expect(hidden).toBe(value === "admin_hidden");
        expect(pending && hidden).toBe(false);
      }),
      propParams(),
    );
  });

  it("maps known publish statuses to Chinese labels, nullish to '-', and unknown ints verbatim", () => {
    fc.assert(
      fc.property(
        fc.oneof(
          fc.integer({ min: -10_000, max: 10_000 }),
          fc.constant(null),
          fc.constant(undefined),
        ),
        (value) => {
          const label = publishLabel(value);
          if (value == null) {
            expect(label).toBe("-");
          } else {
            expect(label).toBe(knownPublish.get(value) ?? String(value));
          }
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-213: normalizeRichTextLink scheme allowlist and idempotence properties", () => {
  const wsArb = fc.array(fc.constantFrom(" ", "\t", "\n"), { maxLength: 3 }).map((a) => a.join(""));
  const safePathArb = fc
    .stringMatching(/^[A-Za-z0-9._~:/?#[\]@!$&'()*+,;=-]{1,40}$/)
    .filter((s) => !s.startsWith("/"));
  const hostArb = fc.stringMatching(/^[a-z0-9](?:[a-z0-9-]{0,12}\.)+[a-z]{2,6}$/);

  it("rejects empty/whitespace and every non-allowlisted URI scheme regardless of letter casing", () => {
    const disallowedSchemeArb = fc.oneof(
      fc.constantFrom("javascript", "JavaScript", "JAVASCRIPT", "data", "DATA", "vbscript", "file", "blob", "ftp"),
      fc
        .stringMatching(/^[a-zA-Z][a-zA-Z0-9+.-]{0,10}$/)
        .filter((s) => !/^(?:https?|mailto|tel)$/i.test(s)),
    );

    fc.assert(
      fc.property(wsArb, wsArb, (lead, trail) => {
        expect(normalizeRichTextLink(`${lead}${trail}`).ok).toBe(false);
      }),
      propParams(),
    );

    fc.assert(
      fc.property(wsArb, disallowedSchemeArb, safePathArb, wsArb, (lead, scheme, rest, trail) => {
        const res = normalizeRichTextLink(`${lead}${scheme}:${rest}${trail}`);
        expect(res.ok).toBe(false);
        if (!res.ok) {
          expect(res.error.length).toBeGreaterThan(0);
        }
      }),
      propParams(),
    );
  });

  it("preserves user URLs (never substituting example.com), upgrades bare hosts/protocol-relative URLs, and is idempotent", () => {
    const allowedSchemeArb = fc.constantFrom("http", "https", "HTTP", "HTTPS", "mailto", "MailTo", "tel", "TEL");
    const validInputArb = fc.oneof(
      fc.tuple(allowedSchemeArb, safePathArb).map(([s, rest]) => `${s}:${rest}`),
      safePathArb.map((p) => `/${p}`),
      safePathArb.map((h) => `#${h}`),
      hostArb.map((h) => `//${h}/docs`),
      hostArb.filter((h) => !h.includes("example.com")),
    );

    fc.assert(
      fc.property(wsArb, validInputArb, wsArb, (lead, raw, trail) => {
        const res = normalizeRichTextLink(`${lead}${raw}${trail}`);
        expect(res.ok).toBe(true);
        if (!res.ok) return;

        // Trimmed, never hardcoded to example.com unless present in caller input.
        expect(res.url).toBe(res.url.trim());
        if (!raw.toLowerCase().includes("example.com")) {
          expect(res.url.toLowerCase()).not.toContain("example.com");
        }
        // Protocol-relative & bare hosts always become https://.
        if (raw.startsWith("//")) {
          expect(res.url).toBe(`https:${raw}`);
        } else if (raw.startsWith("/") || raw.startsWith("#")) {
          expect(res.url).toBe(raw);
        } else if (!/^[a-z][a-z0-9+.-]*:/i.test(raw)) {
          expect(res.url).toBe(`https://${raw}`);
        } else {
          expect(res.url).toBe(raw);
        }

        // Strict idempotence: normalizing an accepted URL produces the exact same URL.
        expect(normalizeRichTextLink(res.url)).toEqual(res);
      }),
      propParams(),
    );
  });
});
