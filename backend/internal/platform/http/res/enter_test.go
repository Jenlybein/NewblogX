package res_test

import (
	"encoding/json"
	"errors"
	"io"
	"myblogx/internal/apperr"
	"myblogx/internal/platform/http/res"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func newGinCtx() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	return c, w
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析 JSON 失败: %v", err)
	}
	return body
}

func TestCodeString(t *testing.T) {
	if res.SuccessCode.String() == "" || res.FailValidCode.String() == "" || res.FailServiceCode.String() == "" {
		t.Fatal("Code.String() 不应为空")
	}
}

func TestOkWithData(t *testing.T) {
	c, w := newGinCtx()
	res.OkWithData(map[string]any{"a": 1}, c)
	body := decodeBody(t, w)

	if body["code"].(float64) != float64(res.SuccessCode) {
		t.Fatalf("code 错误: %v", body["code"])
	}
	if body["msg"] == "" {
		t.Fatal("msg 不应为空")
	}
}

func TestOkWithHasMoreList(t *testing.T) {
	c, w := newGinCtx()
	res.OkWithHasMoreList([]int{1, 2}, true, c)
	body := decodeBody(t, w)

	if body["code"].(float64) != float64(res.SuccessCode) {
		t.Fatalf("code 错误: %v", body["code"])
	}
	data := body["data"].(map[string]any)
	if data["has_more"] != true {
		t.Fatalf("has_more 错误: %v", data["has_more"])
	}
}

func TestFailWithMsg(t *testing.T) {
	c, w := newGinCtx()
	res.FailWithMsg("bad request", c)
	body := decodeBody(t, w)

	if body["code"].(float64) != float64(res.FailValidCode) {
		t.Fatalf("code 错误: %v", body["code"])
	}
	if body["msg"].(string) != "bad request" {
		t.Fatalf("msg 错误: %v", body["msg"])
	}
}

func TestFailWithError(t *testing.T) {
	c, w := newGinCtx()
	res.FailWithError(errors.New("boom"), c)
	body := decodeBody(t, w)

	if body["code"].(float64) != float64(res.FailServiceCode) {
		t.Fatalf("code 错误: %v", body["code"])
	}
	if body["msg"].(string) != "boom" {
		t.Fatalf("msg 错误: %v", body["msg"])
	}
}

// TestFailWithValidError 钉住"参数类失败仍是 1001、文案来自 apperr"。
//
// 与 FailWithError 的区别只在业务码：参数问题用 1002（服务异常）会让调用方
// 以为后端坏了；错误值仍必须由 apperr 产生，文案不能来自适配层的裸字符串。
func TestFailWithValidError(t *testing.T) {
	c, w := newGinCtx()
	res.FailWithValidError(apperr.New(apperr.CodeCommonInvalidArgument), c)
	body := decodeBody(t, w)

	if body["code"].(float64) != float64(res.FailValidCode) {
		t.Fatalf("参数错误应为 1001，实际 %v", body["code"])
	}
	if got := body["msg"].(string); got != apperr.Message(apperr.CodeCommonInvalidArgument) {
		t.Fatalf("msg 应来自 apperr，实际 %q", got)
	}
}

// TestFailTableDriven 覆盖 res.Fail 唯一错误出口的全部分支：
// ProtocolValidation（静态 / UserMessage）、ProtocolAuth、ProtocolService（不透出 UserMessage）、
// 绑定/校验错误（validator / json.SyntaxError / json.UnmarshalTypeError / io.EOF / ErrUnexpectedEOF）、
// apperr.Wrap 包裹 JSON 错不误判为绑定错、未知原始错误（不泄漏原文）与 nil 错误。
func TestFailTableDriven(t *testing.T) {
	type sampleReq struct {
		Title string `json:"title" binding:"required" label:"标题"`
		Count int    `json:"count"`
	}

	makeBindErr := func(body string) error {
		c, _ := newGinCtx()
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		var req sampleReq
		return c.ShouldBindJSON(&req)
	}

	validationErr := makeBindErr(`{}`)
	syntaxErr := makeBindErr(`{bad`)
	typeErr := makeBindErr(`{"title":"ok","count":"not-a-number"}`)

	cases := []struct {
		name        string
		err         error
		wantCode    res.Code
		wantMsg     string
		wantContain string
		wantNot     string
		wantDataKey string
	}{
		{
			name:     "ProtocolValidation 使用目录文案",
			err:      apperr.New(apperr.CodeCommonInvalidArgument),
			wantCode: res.FailValidCode,
			wantMsg:  apperr.Message(apperr.CodeCommonInvalidArgument),
		},
		{
			name:     "ProtocolValidation 透出 UserMessage",
			err:      apperr.NewWithMessage(apperr.CodeModerationAppealInvalid, "申诉必须填写理由"),
			wantCode: res.FailValidCode,
			wantMsg:  "申诉必须填写理由",
		},
		{
			name:     "ProtocolAuth 返回 1003",
			err:      apperr.New(apperr.CodeAuthRequired),
			wantCode: res.FailAuthCode,
			wantMsg:  apperr.Message(apperr.CodeAuthRequired),
		},
		{
			name:     "ProtocolService 返回 1002 且忽略 UserMessage",
			err:      apperr.NewWithMessage(apperr.CodeCommonServiceFailed, "sql: connection refused"),
			wantCode: res.FailServiceCode,
			wantMsg:  apperr.Message(apperr.CodeCommonServiceFailed),
			wantNot:  "connection refused",
		},
		{
			name:        "validator.ValidationErrors 返回 1001 并带字段详情",
			err:         validationErr,
			wantCode:    res.FailValidCode,
			wantContain: "标题",
			wantDataKey: "title",
		},
		{
			name:        "json.SyntaxError 返回 1001 并带 body 详情",
			err:         syntaxErr,
			wantCode:    res.FailValidCode,
			wantContain: "JSON 格式错误",
			wantDataKey: "body",
		},
		{
			name:        "json.UnmarshalTypeError 返回 1001 并带字段详情",
			err:         typeErr,
			wantCode:    res.FailValidCode,
			wantContain: "count",
			wantDataKey: "count",
		},
		{
			name:        "io.EOF 返回 1001",
			err:         io.EOF,
			wantCode:    res.FailValidCode,
			wantContain: "请求体不能为空",
			wantDataKey: "body",
		},
		{
			name:        "io.ErrUnexpectedEOF 返回 1001",
			err:         io.ErrUnexpectedEOF,
			wantCode:    res.FailValidCode,
			wantContain: "JSON 格式不完整",
			wantDataKey: "body",
		},
		{
			name:     "apperr.Wrap 包裹 JSON 错按 apperr 协议码路由，不误判为入参错",
			err:      apperr.Wrap(apperr.CodeAIJSONInvalid, syntaxErr),
			wantCode: res.FailServiceCode,
			wantMsg:  apperr.Message(apperr.CodeAIJSONInvalid),
		},
		{
			name:     "未知原始错误返回 1002 且屏蔽内部细节",
			err:      errors.New("dial tcp 10.0.0.5:3306: i/o timeout"),
			wantCode: res.FailServiceCode,
			wantMsg:  apperr.Message(apperr.CodeCommonServiceFailed),
			wantNot:  "3306",
		},
		{
			name:     "nil 错误兜底返回 1002",
			err:      nil,
			wantCode: res.FailServiceCode,
			wantMsg:  apperr.Message(apperr.CodeCommonServiceFailed),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, w := newGinCtx()
			res.Fail(tc.err, c)
			body := decodeBody(t, w)

			if got := res.Code(body["code"].(float64)); got != tc.wantCode {
				t.Fatalf("code 期望 %d，实际 %d (body=%s)", tc.wantCode, got, w.Body.String())
			}
			msg := body["msg"].(string)
			if tc.wantMsg != "" && msg != tc.wantMsg {
				t.Fatalf("msg 期望 %q，实际 %q", tc.wantMsg, msg)
			}
			if tc.wantContain != "" && !strings.Contains(msg, tc.wantContain) {
				t.Fatalf("msg 期望包含 %q，实际 %q", tc.wantContain, msg)
			}
			if tc.wantNot != "" && strings.Contains(msg, tc.wantNot) {
				t.Fatalf("msg 不得包含 %q，实际 %q", tc.wantNot, msg)
			}
			if tc.wantDataKey != "" {
				data, ok := body["data"].(map[string]any)
				if !ok {
					t.Fatalf("data 应为对象，实际 %T", body["data"])
				}
				if _, exists := data[tc.wantDataKey]; !exists {
					t.Fatalf("data 应包含键 %q，实际 %v", tc.wantDataKey, data)
				}
			}
		})
	}
}
