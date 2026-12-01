package http_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/platform/http/res"
	userhttp "myblogx/internal/user/adapter/http"
	"myblogx/internal/user/apptest"
	"myblogx/internal/user/domain"
	"myblogx/utils/jwts"
)

func TestAdminListFiltersRoleStatusAndMuted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	futureMute := now.Add(48 * time.Hour)
	expiredMute := now.Add(-1 * time.Hour)

	r := apptest.NewRepos(now)
	r.Users().Seed(domain.User{
		ID:       ctype.NewID(1),
		Username: "admin_one",
		Nickname: "站长",
		Role:     domain.RoleAdmin,
		Status:   domain.StatusActive,
	})
	r.Users().Seed(domain.User{
		ID:        ctype.NewID(2),
		Username:  "reader_muted",
		Nickname:  "禁言读者",
		Role:      domain.RoleUser,
		Status:    domain.StatusActive,
		MuteUntil: &futureMute,
	})
	r.Users().Seed(domain.User{
		ID:        ctype.NewID(3),
		Username:  "reader_expired_mute",
		Nickname:  "已解禁读者",
		Role:      domain.RoleUser,
		Status:    domain.StatusActive,
		MuteUntil: &expiredMute,
	})
	r.Users().Seed(domain.User{
		ID:       ctype.NewID(4),
		Username: "reader_banned",
		Nickname: "封禁读者",
		Role:     domain.RoleUser,
		Status:   domain.StatusBanned,
	})

	h := userhttp.NewHandler(r.Service())
	call := func(query string) ([]userhttp.AdminUserItemResponse, int) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/users/admin/list?"+query, nil)
		c.Set("claims", &jwts.MyClaims{Claims: jwts.Claims{UserID: ctype.NewID(1), Role: enum.RoleAdmin}})
		h.AdminList(c)

		var env struct {
			Code res.Code `json:"code"`
			Msg  string   `json:"msg"`
			Data struct {
				List  []userhttp.AdminUserItemResponse `json:"list"`
				Count int                              `json:"count"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response failed: %v body=%s", err, w.Body.String())
		}
		if env.Code != res.SuccessCode {
			t.Fatalf("expected code=0, got %d (%s)", env.Code, env.Msg)
		}
		return env.Data.List, env.Data.Count
	}

	// Filter by role=1 (admin)
	admins, count := call("page=1&limit=20&role=1")
	if count != 1 || len(admins) != 1 || admins[0].Username != "admin_one" {
		t.Fatalf("role=1 want [admin_one], got count=%d list=%+v", count, admins)
	}

	// Filter by status=3 (banned)
	banned, count := call("page=1&limit=20&status=3")
	if count != 1 || len(banned) != 1 || banned[0].Username != "reader_banned" {
		t.Fatalf("status=3 want [reader_banned], got count=%d list=%+v", count, banned)
	}

	// Filter by muted=true (only active future mute_until, not expired mute_until)
	muted, count := call("page=1&limit=20&muted=true")
	if count != 1 || len(muted) != 1 || muted[0].Username != "reader_muted" {
		t.Fatalf("muted=true want [reader_muted], got count=%d list=%+v", count, muted)
	}

	// Combined role=2 & status=1 returns both active readers (2) with server-side pagination limit=1
	activeReadersPage1, count := call("page=1&limit=1&role=2&status=1")
	if count != 2 || len(activeReadersPage1) != 1 {
		t.Fatalf("role=2&status=1&limit=1 want total=2 len=1, got total=%d len=%d", count, len(activeReadersPage1))
	}
}
