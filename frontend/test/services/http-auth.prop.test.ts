import fc from "fast-check";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { propParams } from "../helpers/proptest";
import { withRequestTimeout } from "~/services/http/client";
import {
  ApiBusinessError,
  ApiTimeoutError,
  isApiTimeoutError,
  isAuthLikeError,
  shouldRetryAuth,
} from "~/services/http/errors";

const { authServiceMock, userServiceMock } = vi.hoisted(() => ({
  authServiceMock: {
    loginWithPassword: vi.fn(),
    loginWithPhone: vi.fn(),
    loginWithEmailCode: vi.fn(),
    registerWithEmail: vi.fn(),
    logoutCurrentSession: vi.fn(),
  },
  userServiceMock: {
    getSelfUserDetail: vi.fn(),
  },
}));

vi.mock("~/services/auth", () => authServiceMock);
vi.mock("~/services/user", () => userServiceMock);

const pathArb = fc.stringMatching(/^\/api\/[a-z0-9/_-]{1,32}$/);
const timeoutMsArb = fc.integer({ min: 1, max: 60_000 });
const tokenArb = fc.stringMatching(/^[A-Za-z0-9._-]{4,40}$/);
const userIdArb = fc.stringMatching(/^[1-9][0-9]{0,18}$/);
const writeMethodArb = fc.constantFrom("POST", "PUT", "PATCH", "DELETE", "post", "put", "patch", "delete");
const readMethodArb = fc.constantFrom("GET", "get", "Get", undefined);

const authKeywordArb = fc.constantFrom(
  "未登录",
  "请先登录",
  "令牌无效",
  "token invalid",
  "鉴权失败",
  "session expired",
  "need refresh",
);

const neutralMessageArb = fc
  .stringMatching(/^[a-z0-9 _.:-]{1,32}$/)
  .filter((s) => !/(?:token|expired|refresh)/i.test(s));

const nonAuthBizCodeArb = fc
  .integer({ min: 1, max: 9999 })
  .filter((c) => c !== 1003 && c !== 401 && c !== 403);

async function makeFreshAuthStore() {
  setActivePinia(createPinia());
  const { useAuthStore } = await import("~/stores/auth");
  return useAuthStore();
}

beforeEach(() => {
  localStorage.clear();
  vi.clearAllMocks();
  vi.stubGlobal("__useRuntimeConfigMock", () => ({
    public: { apiBase: "/api" },
  }));
  vi.stubGlobal("__useRequestHeadersMock", () => ({}));
  vi.stubGlobal("$fetch", vi.fn());
});

afterEach(() => {
  vi.useRealTimers();
});

describe("BUG-136: HTTP withRequestTimeout aborts stalled requests into ApiTimeoutError without auth retry", () => {
  it("converts positive timeout expirations into ApiTimeoutError preserving path/timeoutMs and never marks them auth-like", async () => {
    vi.useFakeTimers();

    await fc.assert(
      fc.asyncProperty(pathArb, timeoutMsArb, async (path, timeoutMs) => {
        const pending = withRequestTimeout(path, timeoutMs, undefined, (signal) => {
          return new Promise<string>((_resolve, reject) => {
            signal.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")), {
              once: true,
            });
          });
        });

        // Attach rejection handler immediately so advancing fake timers never emits unhandledRejection.
        const settled = pending.then(
          () => null,
          (err: unknown) => err,
        );

        await vi.advanceTimersByTimeAsync(timeoutMs);
        const caught = await settled;

        expect(isApiTimeoutError(caught)).toBe(true);
        const timeoutErr = caught as ApiTimeoutError;
        expect(timeoutErr.path).toBe(path);
        expect(timeoutErr.timeoutMs).toBe(timeoutMs);
        expect(isAuthLikeError(timeoutErr)).toBe(false);
        expect(shouldRetryAuth("GET", timeoutErr, true)).toBe(false);
      }),
      propParams(),
    );
  });

  it("propagates caller-initiated AbortSignal errors verbatim (never misclassified as ApiTimeoutError) and disables timeout when <= 0", async () => {
    vi.useFakeTimers();

    await fc.assert(
      fc.asyncProperty(
        pathArb,
        fc.integer({ min: -5000, max: 0 }),
        timeoutMsArb,
        fc.string({ minLength: 1, maxLength: 24 }),
        async (path, nonPosTimeout, posTimeout, payload) => {
          // Non-positive timeout does not abort after arbitrarily long simulated stall.
          const noCap = withRequestTimeout(path, nonPosTimeout, undefined, async (signal) => {
            expect(signal.aborted).toBe(false);
            return payload;
          });
          await expect(noCap).resolves.toBe(payload);

          // Outer abort before timeout must not become ApiTimeoutError.
          const outer = new AbortController();
          const outerErr = new Error("user canceled navigation");
          const canceled = withRequestTimeout(path, posTimeout + 100, outer.signal, (signal) => {
            return new Promise<string>((_resolve, reject) => {
              signal.addEventListener("abort", () => reject(outerErr), { once: true });
            });
          });
          const settled = canceled.then(
            () => null,
            (err: unknown) => err,
          );
          outer.abort();
          const caught = await settled;
          expect(caught).toBe(outerErr);
          expect(isApiTimeoutError(caught)).toBe(false);
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-137: auth refreshSession single-flight deduplication without self-await deadlock", () => {
  it("coalesces N concurrent refreshSession calls into one POST /api/users/refresh and passes retryAuth: false to getSelfUserDetail", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.integer({ min: 1, max: 8 }),
        tokenArb,
        userIdArb,
        fc.boolean(),
        async (concurrency, nextToken, uid, detailSucceeds) => {
          localStorage.clear();
          vi.clearAllMocks();

          let resolveRefresh!: (val: { code: number; msg: string; data: string }) => void;
          const fetchMock = vi.fn(
            () =>
              new Promise<{ code: number; msg: string; data: string }>((resolve) => {
                resolveRefresh = resolve;
              }),
          );
          vi.stubGlobal("$fetch", fetchMock);

          const store = await makeFreshAuthStore();
          userServiceMock.getSelfUserDetail.mockImplementation(async (opts?: { retryAuth?: boolean }) => {
            // Regression guard: if retryAuth !== false, simulating re-entrant refreshSession() would self-deadlock.
            expect(opts?.retryAuth).toBe(false);
            if (!detailSucceeds) {
              throw new ApiBusinessError("token rejected", 1003);
            }
            return { id: uid, username: `u_${uid}`, nickname: `u_${uid}`, avatar: "" };
          });

          const calls = Array.from({ length: concurrency }, () => store.refreshSession());
          expect(fetchMock).toHaveBeenCalledTimes(1);

          resolveRefresh({ code: 0, msg: "ok", data: nextToken });
          const results = await Promise.all(calls);

          expect(results).toEqual(Array(concurrency).fill(true));
          expect(store.accessToken).toBe(nextToken);
          expect(store.isLoggedIn).toBe(true);
          expect(userServiceMock.getSelfUserDetail).toHaveBeenCalledTimes(1);
          expect(userServiceMock.getSelfUserDetail).toHaveBeenCalledWith({ retryAuth: false });

          // After settlement, refreshPromise is cleared so a subsequent refresh issues a fresh call.
          fetchMock.mockResolvedValueOnce({ code: 1003, msg: "expired", data: "" });
          const second = await store.refreshSession();
          expect(second).toBe(false);
          expect(fetchMock).toHaveBeenCalledTimes(2);
          expect(store.accessToken).toBe("");
          expect(store.isLoggedIn).toBe(false);
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-156: write methods never auto-replay, auth error classification, and concurrent 401 verify coalescing", () => {
  it("never replays write methods on any error and replays GET iff auth-like and retryAuth !== false", () => {
    const authErrArb = fc.oneof(
      fc.constantFrom(1003, 401, 403).map((code) => new ApiBusinessError("generic", code)),
      authKeywordArb.map((kw) => new Error(`prefix ${kw} suffix`)),
    );
    const nonAuthErrArb = fc.oneof(
      fc.tuple(neutralMessageArb, nonAuthBizCodeArb).map(([msg, code]) => new ApiBusinessError(msg, code)),
      neutralMessageArb.map((msg) => new Error(msg)),
      fc.tuple(pathArb, timeoutMsArb).map(([path, ms]) => new ApiTimeoutError(path, ms)),
    );

    fc.assert(
      fc.property(
        writeMethodArb,
        fc.oneof(authErrArb, nonAuthErrArb),
        fc.constantFrom(true, false, undefined),
        (method, error, retryAuth) => {
          expect(shouldRetryAuth(method, error, retryAuth)).toBe(false);
        },
      ),
      propParams(),
    );

    fc.assert(
      fc.property(
        readMethodArb,
        authErrArb,
        fc.constantFrom(true, false, undefined),
        (method, error, retryAuth) => {
          expect(isAuthLikeError(error)).toBe(true);
          expect(shouldRetryAuth(method, error, retryAuth)).toBe(retryAuth !== false);
        },
      ),
      propParams(),
    );

    fc.assert(
      fc.property(
        readMethodArb,
        nonAuthErrArb,
        fc.constantFrom(true, false, undefined),
        (method, error, retryAuth) => {
          expect(isAuthLikeError(error)).toBe(false);
          expect(shouldRetryAuth(method, error, retryAuth)).toBe(false);
        },
      ),
      propParams(),
    );
  });

  it("drops isLoggedIn immediately on markPossiblyExpired and coalesces concurrent verification calls", async () => {
    const outcomeArb = fc.constantFrom<"valid" | "auth_fail" | "network_fail">(
      "valid",
      "auth_fail",
      "network_fail",
    );

    await fc.assert(
      fc.asyncProperty(
        tokenArb,
        userIdArb,
        fc.integer({ min: 1, max: 6 }),
        outcomeArb,
        async (token, uid, concurrency, outcome) => {
          localStorage.clear();
          vi.clearAllMocks();

          let settleVerify!: () => void;
          const gate = new Promise<void>((resolve) => {
            settleVerify = resolve;
          });
          userServiceMock.getSelfUserDetail.mockImplementation(async (opts?: { retryAuth?: boolean }) => {
            expect(opts?.retryAuth).toBe(false);
            await gate;
            if (outcome === "valid") {
              return { id: uid, username: `u_${uid}`, nickname: `u_${uid}`, avatar: "" };
            }
            if (outcome === "auth_fail") {
              throw new ApiBusinessError("invalid token", 1003);
            }
            throw new Error("connection reset");
          });

          const store = await makeFreshAuthStore();
          store.setAccessToken(token);
          expect(store.isLoggedIn).toBe(true);

          const pending = Array.from({ length: concurrency }, () => store.markPossiblyExpired());
          // Immediately stops claiming logged-in even though token string is still present.
          expect(store.accessToken).toBe(token);
          expect(store.isLoggedIn).toBe(false);
          expect(userServiceMock.getSelfUserDetail).toHaveBeenCalledTimes(1);

          settleVerify();
          const results = await Promise.all(pending);

          if (outcome === "valid") {
            expect(results).toEqual(Array(concurrency).fill(true));
            expect(store.isLoggedIn).toBe(true);
            expect(store.accessToken).toBe(token);
          } else if (outcome === "auth_fail") {
            expect(results).toEqual(Array(concurrency).fill(false));
            expect(store.isLoggedIn).toBe(false);
            expect(store.accessToken).toBe("");
            expect(localStorage.getItem("blogx_access_token")).toBeNull();
          } else {
            // Transient network error restores local session instead of kicking user out.
            expect(results).toEqual(Array(concurrency).fill(false));
            expect(store.isLoggedIn).toBe(true);
            expect(store.accessToken).toBe(token);
          }
        },
      ),
      propParams(),
    );
  });
});
