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

	"myblogx/conf"
	commenthttp "myblogx/internal/comment/adapter/http"
	commentapp "myblogx/internal/comment/app"
	"myblogx/internal/comment/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/platform/http/res"
	userdomain "myblogx/internal/user/domain"
	"myblogx/utils/jwts"
)

type fakeCommentRepo struct{ domain.Repository }

type fakeCommentUsers struct{}

func (fakeCommentUsers) Displays(_ context.Context, _ []uint64) (map[uint64]domain.Display, error) {
	return map[uint64]domain.Display{}, nil
}

type fakeCommentArticleInfo struct{}

func (fakeCommentArticleInfo) ByID(_ context.Context, id uint64) (domain.Article, error) {
	return domain.Article{ID: ctype.NewID(id), AuthorID: ctype.NewID(1), CommentsToggle: true}, nil
}
func (fakeCommentArticleInfo) TitlesByIDs(_ context.Context, _ []ctype.ID) (map[ctype.ID]string, error) {
	return nil, nil
}

type fakeCommentIDGen struct{}

func (fakeCommentIDGen) NextCommentID() domain.CommentID { return domain.CommentID(ctype.NewID(500)) }

type fakePublishGate struct{ err error }

func (g fakePublishGate) EnsureCanPublish(_ context.Context, _ ctype.ID) error { return g.err }

type blockingCommentFilter struct{}

func (blockingCommentFilter) Filter(_ context.Context, _ domain.FilterRequest) (domain.FilterResult, error) {
	return domain.FilterResult{Masked: "***", FilteredCount: 1, BlockTierMasked: true}, nil
}

// TestCommentValidationErrorsReturn1001 钉住 comment HTTP 适配器：
// CodeCommentContentBlocked 与 CodeUserMuted 必须返回 1001（与 handler_admin.go 一致），
// 且禁言错误必须保留带到期时间的动态文案。
func TestCommentValidationErrorsReturn1001(t *testing.T) {
	gin.SetMode(gin.TestMode)
	claims := &jwts.MyClaims{Claims: jwts.Claims{UserID: ctype.NewID(10), Role: enum.RoleUser}}

	t.Run("禁言用户发表评论返回 1001 且保留到期文案", func(t *testing.T) {
		until := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		svc := commentapp.New(fakeCommentRepo{}, nil, nil, nil, fakeCommentUsers{}, fakeCommentArticleInfo{}, nil, nil, fakeCommentIDGen{}, nil).
			WithPublishGate(fakePublishGate{err: userdomain.NewMuteError(until, now)})
		h := commenthttp.NewHandler(svc)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/comments", strings.NewReader(`{"content":"hello","article_id":"1"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("claims", claims)

		h.Create(c)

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
		if !strings.Contains(got.Msg, "2026-12-10 12:00") {
			t.Fatalf("期望保留禁言到期时间文案，实际 %q", got.Msg)
		}
	})

	t.Run("命中拦截词发表评论返回 1001", func(t *testing.T) {
		svc := commentapp.New(fakeCommentRepo{}, nil, nil, nil, fakeCommentUsers{}, fakeCommentArticleInfo{}, nil, nil, fakeCommentIDGen{}, nil).
			WithContentFilter(blockingCommentFilter{}).
			WithFilterDisposition(func() string { return conf.ContentFilterActionReject })
		h := commenthttp.NewHandler(svc)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/comments", strings.NewReader(`{"content":"bad","article_id":"1"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("claims", claims)

		h.Create(c)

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
	})
}
