import fc from "fast-check";
import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { propParams } from "../helpers/proptest";
import { useAuthStore } from "~/stores/auth";

const { authApi } = vi.hoisted(() => ({
  authApi: {
    getSelfUserDetail: vi.fn(),
    loginWithPassword: vi.fn(),
    logoutCurrentSession: vi.fn(),
    refreshAccessToken: vi.fn(),
    getLoginCaptcha: vi.fn(),
    getPublicSiteLoginFlags: vi.fn(),
  },
}));

vi.mock("~/services/auth", () => authApi);

const TOKEN_KEY = "blogx_admin_access_token";
const PROFILE_KEY = "blogx_admin_profile_snapshot";

const nonEmptyTokenArb = fc.stringMatching(/^[A-Za-z0-9._-]{4,48}$/);
const userIdArb = fc.stringMatching(/^[1-9][0-9]{0,18}$/);
const usernameArb = fc.stringMatching(/^[a-zA-Z0-9_]{2,20}$/);
const roleArb = fc.oneof(
  fc.constant(1),
  fc.constantFrom(0, 2, 3, -1, 4, 99),
  fc.integer({ min: -10_000, max: 10_000 }),
);

beforeEach(() => {
  vi.clearAllMocks();
  setActivePinia(createPinia());
  localStorage.clear();
  authApi.logoutCurrentSession.mockResolvedValue(undefined);
});

describe("BUG-210: admin auth gate rejects every non-admin role and forwards captcha fields", () => {
  it("grants initializeSession iff profile.role === 1 and wipes shared localStorage otherwise", async () => {
    await fc.assert(
      fc.asyncProperty(nonEmptyTokenArb, userIdArb, usernameArb, roleArb, async (token, id, username, role) => {
        vi.clearAllMocks();
        setActivePinia(createPinia());
        localStorage.clear();
        localStorage.setItem(TOKEN_KEY, token);
        authApi.getSelfUserDetail.mockResolvedValue({
          id,
          username,
          nickname: username,
          avatar: "",
          role,
        });

        const auth = useAuthStore();
        const ok = await auth.initializeSession();

        if (role === 1) {
          expect(ok).toBe(true);
          expect(auth.isAdmin).toBe(true);
          expect(auth.accessToken).toBe(token);
          expect(auth.deniedReason).toBe("");
          expect(JSON.parse(localStorage.getItem(PROFILE_KEY) ?? "{}")).toMatchObject({ id, role: 1 });
        } else {
          expect(ok).toBe(false);
          expect(auth.isAdmin).toBe(false);
          expect(auth.accessToken).toBe("");
          expect(auth.currentUser).toBeNull();
          expect(auth.deniedReason).toBe("not-admin");
          expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
          expect(localStorage.getItem(PROFILE_KEY)).toBeNull();
        }
      }),
      propParams(),
    );
  });

  it("enforces role === 1 on both login (preserving captcha payload) and refreshSession", async () => {
    const captchaArb = fc.option(
      fc.record({
        captcha_id: fc.stringMatching(/^[a-z0-9-]{4,24}$/),
        captcha_code: fc.stringMatching(/^[A-Za-z0-9]{4,8}$/),
      }),
      { nil: undefined },
    );

    await fc.assert(
      fc.asyncProperty(
        nonEmptyTokenArb,
        usernameArb,
        nonEmptyTokenArb,
        roleArb,
        captchaArb,
        async (token, username, password, role, captcha) => {
          vi.clearAllMocks();
          setActivePinia(createPinia());
          localStorage.clear();

          authApi.loginWithPassword.mockResolvedValue(token);
          authApi.refreshAccessToken.mockResolvedValue({ code: 0, data: token });
          authApi.getSelfUserDetail.mockResolvedValue({
            id: "1001",
            username,
            nickname: username,
            avatar: "",
            role,
          });

          const auth = useAuthStore();
          const payload = { username, password, ...(captcha ?? {}) };
          const loginOk = await auth.login(payload);
          expect(authApi.loginWithPassword).toHaveBeenCalledWith(payload);
          expect(loginOk).toBe(role === 1);
          if (role !== 1) {
            expect(auth.accessToken).toBe("");
            expect(auth.deniedReason).toBe("not-admin");
            expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
          }

          setActivePinia(createPinia());
          localStorage.setItem(TOKEN_KEY, "prev-token");
          const auth2 = useAuthStore();
          const refreshOk = await auth2.refreshSession();
          expect(refreshOk).toBe(role === 1);
          if (role !== 1) {
            expect(auth2.accessToken).toBe("");
            expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
          }
        },
      ),
      propParams(),
    );
  });
});
