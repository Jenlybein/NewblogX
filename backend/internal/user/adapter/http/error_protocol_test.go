package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/platform/http/res"
	userhttp "myblogx/internal/user/adapter/http"
	userapp "myblogx/internal/user/app"
	"myblogx/internal/user/apptest"
	"myblogx/internal/user/domain"
	"myblogx/utils/jwts"
)

type blockingProfileFilter struct{}

func (blockingProfileFilter) FilterNicknameText(_ context.Context, _ userapp.FilterText) (userapp.FilteredText, error) {
	return userapp.FilteredText{Masked: "***", FilteredCount: 1}, nil
}

// TestUserProfileNameBlockedReturns1001WithFieldLabel 钉住 user HTTP 适配器：
// CodeProfileNameBlocked 必须返回 1001，并保留字段名具体文案（例如「昵称包含不当内容...」）。
func TestUserProfileNameBlockedReturns1001WithFieldLabel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := apptest.NewRepos(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	r.Users().Seed(domain.User{
		ID:       ctype.NewID(42),
		Username: "alice",
		Nickname: "Alice",
		Role:     domain.RoleUser,
		Status:   domain.StatusActive,
	})
	svc := r.ServiceWith(userapp.WithContentFilter(blockingProfileFilter{}, nil, nil))

	h := userhttp.NewHandler(svc)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/users/info", strings.NewReader(`{"nickname":"badword"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("claims", &jwts.MyClaims{Claims: jwts.Claims{UserID: ctype.NewID(42), Role: enum.RoleUser}})

	h.UpdateInfo(c)

	var body struct {
		Code res.Code `json:"code"`
		Msg  string   `json:"msg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("解码响应失败: %v body=%s", err, w.Body.String())
	}
	if body.Code != res.FailValidCode {
		t.Fatalf("期望 1001，实际 %d (msg=%q)", body.Code, body.Msg)
	}
	if !strings.Contains(body.Msg, "昵称") {
		t.Fatalf("期望保留字段名受控文案（含「昵称」），实际 %q", body.Msg)
	}
}
