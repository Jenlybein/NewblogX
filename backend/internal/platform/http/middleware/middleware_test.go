package middleware_test

import (
	"encoding/json"
	"io"
	"myblogx/conf"
	"myblogx/internal/kernel/enum"
	sitecfg "myblogx/internal/platform/config"
	"myblogx/internal/platform/http/middleware"
	redis_service "myblogx/internal/platform/redis"
	redisEmail "myblogx/internal/platform/redis/redis_email"
	redisJWT "myblogx/internal/platform/redis/redis_jwt"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"
	"myblogx/utils/jwts"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type bindReq struct {
	Name string `json:"name" form:"name" uri:"name" binding:"required"`
}

func performReq(r *gin.Engine, method, path, body, token string, hasJSON bool) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if hasJSON {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("token", token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func postJSON(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	return performReq(r, http.MethodPost, path, body, "", true)
}

func hasBizCode(w *httptest.ResponseRecorder, code int) bool {
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		return false
	}
	v, ok := resp["code"].(float64)
	return ok && int(v) == code
}

func TestBindMiddlewares(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/json", middleware.BindJson[bindReq], func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"name": middleware.GetBindJson[bindReq](c).Name})
	})
	r.GET("/query", middleware.BindQuery[bindReq], func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"name": middleware.GetBindQuery[bindReq](c).Name})
	})
	r.GET("/uri/:name", middleware.BindUri[bindReq], func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"name": middleware.GetBindUri[bindReq](c).Name})
	})

	cases := []struct {
		name, method, path, body, wantSub string
		jsonCT                            bool
		wantBiz                           int
	}{
		{"json ok", http.MethodPost, "/json", `{"name":"alice"}`, `"alice"`, true, 0},
		{"json empty", http.MethodPost, "/json", "", "请求体不能为空，请在 Body 中传 JSON 参数", true, 1002},
		{"query ok", http.MethodGet, "/query?name=bob", "", `"bob"`, false, 0},
		{"uri ok", http.MethodGet, "/uri/cindy", "", `"cindy"`, false, 0},
	}
	for _, tc := range cases {
		w := performReq(r, tc.method, tc.path, tc.body, "", tc.jsonCT)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", tc.name, w.Code, w.Body.String())
		}
		if tc.wantBiz != 0 && !hasBizCode(w, tc.wantBiz) {
			t.Fatalf("%s: want biz=%d body=%s", tc.name, tc.wantBiz, w.Body.String())
		}
		if tc.wantSub != "" && !strings.Contains(w.Body.String(), tc.wantSub) {
			t.Fatalf("%s: body=%s missing %q", tc.name, w.Body.String(), tc.wantSub)
		}
	}
}

func setupAuthEnv(t *testing.T) {
	t.Helper()
	_ = testutil.SetupMiniRedis(t)
	_ = testutil.SetupSQLite(t, &schema.UserRow{}, &schema.RuntimeConfigRow{})
	testutil.SetConfig(&conf.Config{Jwt: conf.Jwt{Expire: 1, Secret: "secret", Issuer: "issuer"}})
}

func testRedisOptions() redis_service.Options {
	return redis_service.Options{Client: testutil.Redis(), Logger: testutil.Logger()}
}

func newMiddlewareEngineWithSite(t *testing.T, defaults conf.RuntimeDefaults) *gin.Engine {
	t.Helper()
	if err := testutil.DB().Unscoped().Where("1 = 1").Delete(&schema.RuntimeConfigRow{}).Error; err != nil {
		t.Fatalf("清空运行时配置失败: %v", err)
	}
	defaults.Log = testutil.Config().Log
	runtimeSvc := sitecfg.NewRuntimeConfigService(defaults, testutil.Logger(), testutil.DB())
	if err := runtimeSvc.InitRuntimeConfig(); err != nil {
		t.Fatalf("初始化中间件运行时配置失败: %v", err)
	}
	runtimeMw := middleware.NewRuntime(middleware.RuntimeOptions{
		Verifier:          testutil.AuthVerifier{Config: testutil.Config().Jwt, Redis: testRedisOptions()},
		DB:                testutil.DB(),
		Redis:             testutil.Redis(),
		JWT:               testutil.Config().Jwt,
		Log:               testutil.Config().Log,
		Logger:            testutil.Logger(),
		RuntimeSite:       runtimeSvc,
		ImageCaptchaStore: testutil.ImageCaptchaStore(),
		System:            testutil.Config().System,
		ClickHouseConfig:  testutil.Config().ClickHouse,
	})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("_middleware_runtime", runtimeMw)
		c.Next()
	})
	return r
}

func mustCreateUser(t *testing.T, username string, role enum.RoleType) (*schema.UserRow, string) {
	t.Helper()
	u := &schema.UserRow{Username: username, Password: "x", Role: role}
	if err := testutil.DB().Create(u).Error; err != nil {
		t.Fatalf("创建用户 %s 失败: %v", username, err)
	}
	return u, testutil.IssueAccessToken(t, u)
}

func TestAuthAndAdminMiddleware(t *testing.T) {
	setupAuthEnv(t)
	r := newMiddlewareEngineWithSite(t, conf.RuntimeDefaults{})
	r.GET("/auth", middleware.AuthMiddleware, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"user": jwts.MustGetClaimsByGin(c).Username})
	})
	r.GET("/admin", middleware.AuthMiddleware, middleware.AdminMiddleware, func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	_, userToken := mustCreateUser(t, "u1", enum.RoleUser)
	_, adminToken := mustCreateUser(t, "admin", enum.RoleAdmin)

	if w := performReq(r, http.MethodGet, "/auth", "", userToken, false); w.Code != http.StatusOK {
		t.Fatalf("AuthMiddleware 应通过, code=%d", w.Code)
	}
	if w := performReq(r, http.MethodGet, "/admin", "", userToken, false); !hasBizCode(w, 1001) {
		t.Fatalf("普通用户访问 admin 应返回 1001, body=%s", w.Body.String())
	}
	if w := performReq(r, http.MethodGet, "/admin", "", adminToken, false); w.Code != http.StatusOK {
		t.Fatalf("管理员应通过, code=%d", w.Code)
	}
	redisJWT.SetTokenBlack(testRedisOptions(), testutil.Config().Jwt, userToken, redisJWT.UserBlackType)
	if w := performReq(r, http.MethodGet, "/auth", "", userToken, false); !hasBizCode(w, 1003) {
		t.Fatalf("黑名单 token 应返回鉴权专属码 1003, body=%s", w.Body.String())
	}
}

func TestOptionalAuthMiddleware(t *testing.T) {
	setupAuthEnv(t)
	r := newMiddlewareEngineWithSite(t, conf.RuntimeDefaults{})
	r.GET("/optional-auth", middleware.OptionalAuthMiddleware, func(c *gin.Context) {
		name := ""
		if claims := jwts.GetClaimsByGin(c); claims != nil {
			name = claims.Username
		}
		c.JSON(http.StatusOK, gin.H{"user": name})
	})

	user, userToken := mustCreateUser(t, "optional_user", enum.RoleUser)
	for _, tc := range []struct{ name, token, want string }{
		{"no token", "", `"user":""`},
		{"valid token", userToken, user.Username},
		{"invalid token", "invalid-token", `"user":""`},
	} {
		w := performReq(r, http.MethodGet, "/optional-auth", "", tc.token, false)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("%s: code=%d body=%s want=%q", tc.name, w.Code, w.Body.String(), tc.want)
		}
	}
}

func registerCaptchaEmailRoutes(r *gin.Engine) {
	r.POST("/captcha", middleware.CaptchaGate(middleware.CaptchaScopeLogin), func(c *gin.Context) { c.Status(http.StatusOK) })
	r.POST("/email", middleware.EmailVerifyMiddleware, func(c *gin.Context) {
		email, _ := c.Get("email")
		c.JSON(http.StatusOK, gin.H{"email": email})
	})
}

func TestCaptchaAndEmailVerifyMiddleware(t *testing.T) {
	setupAuthEnv(t)
	r := newMiddlewareEngineWithSite(t, conf.RuntimeDefaults{})
	registerCaptchaEmailRoutes(r)
	if w := postJSON(r, "/captcha", `{}`); w.Code != http.StatusOK {
		t.Fatalf("验证码关闭时应通过, code=%d", w.Code)
	}

	r = newMiddlewareEngineWithSite(t, conf.RuntimeDefaults{Captcha: conf.Captcha{Captcha: true, CaptchaLogin: true}})
	registerCaptchaEmailRoutes(r)
	_ = testutil.ImageCaptchaStore().Set("cid", "1234")
	if w := postJSON(r, "/captcha", `{"captcha_id":"cid","captcha_code":"1234"}`); w.Code != http.StatusOK {
		t.Fatalf("正确验证码应通过, code=%d", w.Code)
	}
	_ = testutil.ImageCaptchaStore().Set("cid2", "5678")
	if w := postJSON(r, "/captcha", `{"captcha_id":"cid2","captcha_code":"wrong"}`); !hasBizCode(w, 1001) {
		t.Fatalf("错误验证码应失败, body=%s", w.Body.String())
	}
	if err := redisEmail.Store(testRedisOptions(), "eid", "u@example.com", "8888", 1, 3); err != nil {
		t.Fatalf("存储邮箱验证码失败: %v", err)
	}
	if w := postJSON(r, "/email", `{"email_id":"eid","email_code":"8888"}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "u@example.com") {
		t.Fatalf("邮箱验证码应通过并写入 email, code=%d body=%s", w.Code, w.Body.String())
	}
}

func setupCaptchaGateEngine(t *testing.T, cfg conf.Captcha) (*gin.Engine, []string) {
	t.Helper()
	setupAuthEnv(t)
	r := newMiddlewareEngineWithSite(t, conf.RuntimeDefaults{Captcha: cfg})
	scopes := []string{
		middleware.CaptchaScopeLogin,
		middleware.CaptchaScopeEmailVerify,
		middleware.CaptchaScopePhoneVerify,
		middleware.CaptchaScopeRegister,
	}
	paths := make([]string, len(scopes))
	for i, s := range scopes {
		scope := s
		paths[i] = "/gate/" + scope
		r.POST(paths[i], middleware.CaptchaGate(scope), func(c *gin.Context) { c.Status(http.StatusOK) })
	}
	r.POST("/gate/unknown_scope", middleware.CaptchaGate("unknown_scope"), func(c *gin.Context) { c.Status(http.StatusOK) })
	return r, paths
}

func TestCaptchaGateMatrix(t *testing.T) {
	allOn := conf.Captcha{Captcha: true, CaptchaLogin: true, CaptchaEmailVerify: true, CaptchaPhoneVerify: true, CaptchaRegister: true}

	t.Run("master_off_opens_all", func(t *testing.T) {
		cfg := allOn
		cfg.Captcha = false
		r, paths := setupCaptchaGateEngine(t, cfg)
		for _, p := range paths {
			if w := postJSON(r, p, `{}`); w.Code != http.StatusOK {
				t.Fatalf("%s 应放行, code=%d body=%s", p, w.Code, w.Body.String())
			}
		}
	})
	t.Run("all_on_rejects_missing_and_allows_valid", func(t *testing.T) {
		r, paths := setupCaptchaGateEngine(t, allOn)
		for _, p := range paths {
			if w := postJSON(r, p, `{}`); !hasBizCode(w, 1001) {
				t.Fatalf("%s 缺 captcha_id 应返回 1001, body=%s", p, w.Body.String())
			}
			id := strings.TrimPrefix(p, "/gate/") + "-ok"
			_ = testutil.ImageCaptchaStore().Set(id, "1234")
			if w := postJSON(r, p, `{"captcha_id":"`+id+`","captcha_code":"1234"}`); w.Code != http.StatusOK {
				t.Fatalf("%s 正确验证码应放行, code=%d body=%s", p, w.Code, w.Body.String())
			}
		}
		if w := postJSON(r, "/gate/unknown_scope", `{}`); w.Code != http.StatusOK {
			t.Fatalf("未知 scope 应放行, code=%d body=%s", w.Code, w.Body.String())
		}
	})
	t.Run("scope_gates_off_skips_all", func(t *testing.T) {
		r, paths := setupCaptchaGateEngine(t, conf.Captcha{Captcha: true})
		for _, p := range paths {
			if w := postJSON(r, p, `{}`); w.Code != http.StatusOK {
				t.Fatalf("%s 闸门关闭应放行, code=%d body=%s", p, w.Code, w.Body.String())
			}
		}
	})
	t.Run("scopes_independent", func(t *testing.T) {
		r, _ := setupCaptchaGateEngine(t, conf.Captcha{Captcha: true, CaptchaLogin: true})
		if w := postJSON(r, "/gate/"+middleware.CaptchaScopeLogin, `{}`); !hasBizCode(w, 1001) {
			t.Fatalf("登录闸门开着应返回 1001, body=%s", w.Body.String())
		}
		for _, p := range []string{"/gate/" + middleware.CaptchaScopeEmailVerify, "/gate/" + middleware.CaptchaScopePhoneVerify} {
			if w := postJSON(r, p, `{}`); w.Code != http.StatusOK {
				t.Fatalf("%s 未开启应放行, code=%d body=%s", p, w.Code, w.Body.String())
			}
		}
	})
}
