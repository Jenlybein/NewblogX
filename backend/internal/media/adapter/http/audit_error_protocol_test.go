package http_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	mediahttp "myblogx/internal/media/adapter/http"
	mediaapp "myblogx/internal/media/app"
	mediaapptest "myblogx/internal/media/apptest"
	"myblogx/internal/media/domain"
	"myblogx/internal/platform/http/res"
	"myblogx/utils/jwts"
)

// TestMediaAuditValidationReturns1001AndUserMessage 钉住 media HTTP 适配器：
// CodeImageAuditInvalid 归属 ProtocolValidation（1001），且 ApproveAudit / RejectAudit 的
// 3 条受控具体文案必须原样透出到 msg。
func TestMediaAuditValidationReturns1001AndUserMessage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := mediaapptest.NewRepo()
	blockedID := domain.ImageID(ctype.NewID(101))
	passID := domain.ImageID(ctype.NewID(102))
	blocked := &domain.Image{ID: blockedID, Status: domain.StatusBlocked}
	pass := &domain.Image{ID: passID, Status: domain.StatusPass}
	_ = repo.Create(t.Context(), blocked)
	_ = repo.Create(t.Context(), pass)
	// mediaapptest.Repo.Create 默认会把 Status 置为 StatusPass，这里显式设为目标状态。
	_ = repo.UpdateStatus(t.Context(), blockedID, domain.StatusBlocked)
	_ = repo.UpdateStatus(t.Context(), passID, domain.StatusPass)

	svc := mediaapp.New(
		repo,
		mediaapptest.NewTaskStore(),
		mediaapptest.NewAuditStore(),
		&mediaapptest.Storage{},
		&mediaapptest.IDs{},
		mediaapptest.Clock{},
		nil,
		func() domain.Config { return domain.Config{} },
	)
	h := mediahttp.NewHandler(svc, nil)
	adminClaims := &jwts.MyClaims{Claims: jwts.Claims{UserID: ctype.NewID(1), Role: enum.RoleAdmin}}

	cases := []struct {
		name    string
		id      string
		action  string
		wantMsg string
	}{
		{
			name:    "已封禁图片人工放行返回 1001 且保留文案",
			id:      "101",
			action:  "approve",
			wantMsg: "该图已被判定违规（对象已删除），不能放行",
		},
		{
			name:    "已通过图片重复放行返回 1001 且保留文案",
			id:      "102",
			action:  "approve",
			wantMsg: "当前状态无需放行",
		},
		{
			name:    "已封禁图片重复驳回返回 1001 且保留文案",
			id:      "101",
			action:  "reject",
			wantMsg: "该图已被判定违规",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/images/"+tc.id+"/audit",
				strings.NewReader(`{"action":"`+tc.action+`"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "id", Value: tc.id}}
			c.Set("claims", adminClaims)

			h.Audit(c)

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
			if got.Msg != tc.wantMsg {
				t.Fatalf("期望文案 %q，实际 %q", tc.wantMsg, got.Msg)
			}
		})
	}
}
