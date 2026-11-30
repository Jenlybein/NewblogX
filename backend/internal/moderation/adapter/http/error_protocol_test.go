package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	moderationhttp "myblogx/internal/moderation/adapter/http"
	moderationapp "myblogx/internal/moderation/app"
	"myblogx/internal/moderation/domain"
	"myblogx/internal/platform/http/res"
	"myblogx/utils/jwts"
)

type fakeEventRepo struct {
	events map[ctype.ID]domain.Event
}

func (r *fakeEventRepo) Append(_ context.Context, e domain.Event) (domain.Event, bool, error) {
	return e, true, nil
}
func (r *fakeEventRepo) ListByUser(_ context.Context, _ ctype.ID, _ int) ([]domain.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) FindByID(_ context.Context, id ctype.ID) (domain.Event, bool, error) {
	e, ok := r.events[id]
	return e, ok, nil
}
func (r *fakeEventRepo) Revoke(_ context.Context, _, _ ctype.ID, _ string, _ time.Time) error {
	return nil
}

type fakeAppealRepo struct {
	appeals   map[ctype.ID]domain.Appeal
	createErr error
}

func (r *fakeAppealRepo) Create(_ context.Context, a domain.Appeal) (domain.Appeal, error) {
	if r.createErr != nil {
		return domain.Appeal{}, r.createErr
	}
	a.ID = ctype.NewID(100)
	return a, nil
}
func (r *fakeAppealRepo) FindByEvent(_ context.Context, _ ctype.ID) (domain.Appeal, bool, error) {
	return domain.Appeal{}, false, nil
}
func (r *fakeAppealRepo) FindByID(_ context.Context, id ctype.ID) (domain.Appeal, bool, error) {
	a, ok := r.appeals[id]
	return a, ok, nil
}
func (r *fakeAppealRepo) List(_ context.Context, _ domain.AppealStatus, _ int) ([]domain.Appeal, error) {
	return nil, nil
}
func (r *fakeAppealRepo) Handle(_ context.Context, _, _ ctype.ID, _ domain.AppealStatus, _ string, _ time.Time) error {
	return nil
}

type fakeAccount struct{}

func (fakeAccount) IsAdmin(_ context.Context, _ ctype.ID) (bool, error) { return false, nil }
func (fakeAccount) IsMuted(_ context.Context, _ ctype.ID) (bool, error) { return false, nil }
func (fakeAccount) Mute(_ context.Context, _ ctype.ID, _ int) error     { return nil }
func (fakeAccount) Unmute(_ context.Context, _ ctype.ID) error          { return nil }

type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

type modEnvelope struct {
	Code res.Code `json:"code"`
	Msg  string   `json:"msg"`
}

func callModeration(t *testing.T, fn func(*gin.Context), method, path, body string, params gin.Params, claims *jwts.MyClaims) modEnvelope {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params
	if claims != nil {
		c.Set("claims", claims)
	}
	fn(c)
	var env modEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("解码响应失败: %v body=%s", err, w.Body.String())
	}
	return env
}

// TestModerationValidationErrorsReturn1001AndUserMessage 钉住 moderation HTTP 适配器：
// CodeModerationEventNotFound 与 CodeModerationAppealInvalid 必须返回 1001，
// 且 5 条受控具体文案必须原样透出到 msg，不再被 FailWithError 吞成 1002。
func TestModerationValidationErrorsReturn1001AndUserMessage(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	userID := ctype.NewID(10)
	adminID := ctype.NewID(1)
	userClaims := &jwts.MyClaims{Claims: jwts.Claims{UserID: userID, Role: enum.RoleUser}}
	adminClaims := &jwts.MyClaims{Claims: jwts.Claims{UserID: adminID, Role: enum.RoleAdmin}}

	events := &fakeEventRepo{
		events: map[ctype.ID]domain.Event{
			ctype.NewID(1): {ID: ctype.NewID(1), UserID: userID, Status: domain.StatusActive, CreatedAt: now.Add(-10 * 24 * time.Hour)},
			ctype.NewID(2): {ID: ctype.NewID(2), UserID: userID, Status: domain.StatusActive, CreatedAt: now.Add(-1 * time.Hour)},
		},
	}
	appeals := &fakeAppealRepo{
		appeals: map[ctype.ID]domain.Appeal{
			ctype.NewID(50): {ID: ctype.NewID(50), EventID: ctype.NewID(2), UserID: userID, Status: domain.AppealApproved},
		},
	}

	svc := moderationapp.New(events, fakeAccount{}, nil, fakeClock{now: now}, nil)
	svc.SetAppeals(appeals)
	h := moderationhttp.NewHandler(svc)

	t.Run("事件不存在返回 1001", func(t *testing.T) {
		got := callModeration(t, h.SubmitAppeal, http.MethodPost, "/moderation/me/appeals",
			`{"event_id":"999","reason":"误判"}`, nil, userClaims)
		if got.Code != res.FailValidCode {
			t.Fatalf("期望 1001，实际 %d (msg=%q)", got.Code, got.Msg)
		}
	})

	t.Run("空白申诉理由返回 1001 且保留具体文案", func(t *testing.T) {
		got := callModeration(t, h.SubmitAppeal, http.MethodPost, "/moderation/me/appeals",
			`{"event_id":"2","reason":"   "}`, nil, userClaims)
		if got.Code != res.FailValidCode || got.Msg != "申诉必须填写理由" {
			t.Fatalf("期望 1001 / 申诉必须填写理由，实际 %d / %q", got.Code, got.Msg)
		}
	})

	t.Run("超过 7 天申诉窗口返回 1001 且保留具体文案", func(t *testing.T) {
		got := callModeration(t, h.SubmitAppeal, http.MethodPost, "/moderation/me/appeals",
			`{"event_id":"1","reason":"误判"}`, nil, userClaims)
		if got.Code != res.FailValidCode || got.Msg != "只能对 7 天内的、仍然生效的违规事件申诉" {
			t.Fatalf("期望 1001 / 7 天窗口文案，实际 %d / %q", got.Code, got.Msg)
		}
	})

	t.Run("重复申诉返回 1001 且保留具体文案", func(t *testing.T) {
		appeals.createErr = errors.New("duplicate key")
		defer func() { appeals.createErr = nil }()
		got := callModeration(t, h.SubmitAppeal, http.MethodPost, "/moderation/me/appeals",
			`{"event_id":"2","reason":"再申诉一次"}`, nil, userClaims)
		if got.Code != res.FailValidCode || got.Msg != "这条处罚已经申诉过了" {
			t.Fatalf("期望 1001 / 这条处罚已经申诉过了，实际 %d / %q", got.Code, got.Msg)
		}
	})

	t.Run("管理员驳回不填理由返回 1001 且保留具体文案", func(t *testing.T) {
		got := callModeration(t, h.HandleAppeal, http.MethodPost, "/moderation/appeals/50/handle",
			`{"approve":false,"note":"  "}`, gin.Params{{Key: "id", Value: "50"}}, adminClaims)
		if got.Code != res.FailValidCode || got.Msg != "驳回必须填写理由" {
			t.Fatalf("期望 1001 / 驳回必须填写理由，实际 %d / %q", got.Code, got.Msg)
		}
	})

	t.Run("管理员重复处理申诉返回 1001 且保留具体文案", func(t *testing.T) {
		got := callModeration(t, h.HandleAppeal, http.MethodPost, "/moderation/appeals/50/handle",
			`{"approve":true,"note":"同意"}`, gin.Params{{Key: "id", Value: "50"}}, adminClaims)
		if got.Code != res.FailValidCode || got.Msg != "这条申诉已经处理过了" {
			t.Fatalf("期望 1001 / 这条申诉已经处理过了，实际 %d / %q", got.Code, got.Msg)
		}
	})
}
