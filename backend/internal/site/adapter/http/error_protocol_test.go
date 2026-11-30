package http_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"myblogx/conf"
	"myblogx/internal/platform/http/res"
	sitehttp "myblogx/internal/site/adapter/http"
	sitetest "myblogx/internal/site/apptest"
)

// TestSiteAIDailyLimitInvalidReturns1001 钉住 site HTTP 适配器：
// CodeSiteAIDailyLimitInvalid 归属 ProtocolValidation（1001），不再返回 1002。
func TestSiteAIDailyLimitInvalidReturns1001(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env := sitetest.NewEnv(conf.Site{}, conf.AI{}, "test", "")
	h := sitehttp.NewHandler(env.Service, nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/site/ai",
		strings.NewReader(`{"daily_limits":{"scoring":99999}}`))
	c.Request.Header.Set("Content-Type", "application/json")

	h.UpdateAiSection(c)

	var got struct {
		Code res.Code `json:"code"`
		Msg  string   `json:"msg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("解码失败: %v body=%s", err, w.Body.String())
	}
	if got.Code != res.FailValidCode {
		t.Fatalf("期望 1001，实际 %d (msg=%q)", got.Code, got.Msg)
	}
}
