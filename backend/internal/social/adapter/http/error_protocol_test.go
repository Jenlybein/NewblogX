package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/platform/http/res"
	socialhttp "myblogx/internal/social/adapter/http"
	socialapp "myblogx/internal/social/app"
	"myblogx/internal/social/domain"
	"myblogx/utils/jwts"
)

type fakeSocialRepo struct{}

func (fakeSocialRepo) Follow(_ context.Context, _ *domain.Follow) (bool, error) { return false, nil }
func (fakeSocialRepo) Unfollow(_ context.Context, _, _ uint64) (bool, error)    { return false, nil }
func (fakeSocialRepo) ListRelations(_ context.Context, _ uint64, _ domain.RelationKind, _ domain.Page) ([]domain.Follow, bool, error) {
	return nil, false, nil
}
func (fakeSocialRepo) CountRelations(_ context.Context, _ uint64) (domain.RelationCounts, error) {
	return domain.RelationCounts{}, nil
}
func (fakeSocialRepo) RelationBatch(_ context.Context, _ uint64, _ []uint64) (map[uint64]domain.Relation, error) {
	return nil, nil
}

type fakeSocialUsers struct{}

func (fakeSocialUsers) Displays(_ context.Context, _ []uint64) (map[uint64]domain.Display, error) {
	return map[uint64]domain.Display{}, nil
}

// TestSocialValidationErrorsReturn1001 钉住 social HTTP 适配器：
// CodeFollowFanNotFound 与 CodeCommonInvalidArgument 必须返回 1001，而不是 1002。
func TestSocialValidationErrorsReturn1001(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := socialapp.New(fakeSocialRepo{}, nil, fakeSocialUsers{}, nil, nil)
	h := socialhttp.NewHandler(svc)
	claims := &jwts.MyClaims{Claims: jwts.Claims{UserID: ctype.NewID(10), Role: enum.RoleUser}}

	t.Run("ListRelations 非法 type 返回 1001", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/relations?type=bogus", nil)
		c.Set("claims", claims)
		h.ListRelations(c)

		var body struct {
			Code res.Code `json:"code"`
			Msg  string   `json:"msg"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("解码失败: %v", err)
		}
		if body.Code != res.FailValidCode {
			t.Fatalf("期望 1001，实际 %d (msg=%q)", body.Code, body.Msg)
		}
	})

	t.Run("RemoveFan 非粉丝返回 1001", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodDelete, "/relations/fans/99", nil)
		c.Params = gin.Params{{Key: "id", Value: "99"}}
		c.Set("claims", claims)
		h.RemoveFan(c)

		var body struct {
			Code res.Code `json:"code"`
			Msg  string   `json:"msg"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("解码失败: %v", err)
		}
		if body.Code != res.FailValidCode {
			t.Fatalf("期望 1001，实际 %d (msg=%q)", body.Code, body.Msg)
		}
	})
}
