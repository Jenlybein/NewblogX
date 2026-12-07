package sms

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	dypns "github.com/alibabacloud-go/dypnsapi-20170525/v2/client"
	"github.com/alibabacloud-go/tea/tea"
	"pgregory.net/rapid"

	"myblogx/internal/apperr"
	"myblogx/internal/testkit/proptest"
)

// TestTemplateParamContractProperty verifies BUG-107:
// for any ttlMinutes (including <= 0 fallback to 5), templateParam produces
// valid JSON with exact 2 template variables: code="##code##" and numeric min.
func TestTemplateParamContractProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		ttl := rapid.IntRange(-120, 1440).Draw(rt, "ttl")
		raw := templateParam(ttl)

		var parsed map[string]string
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			rt.Fatalf("templateParam(%d) = %q is invalid JSON: %v", ttl, raw, err)
		}
		if len(parsed) != 2 {
			rt.Fatalf("templateParam(%d) must have exact 2 keys (code, min), got %v", ttl, parsed)
		}
		if parsed["code"] != "##code##" {
			rt.Fatalf("templateParam(%d) code=%q want ##code##", ttl, parsed["code"])
		}
		wantMin := ttl
		if wantMin <= 0 {
			wantMin = 5
		}
		if parsed["min"] != strconv.Itoa(wantMin) {
			rt.Fatalf("templateParam(%d) min=%q want %d", ttl, parsed["min"], wantMin)
		}
	})
}

// TestAssertSendOKNeverLeaksVerifyCodeProperty verifies BUG-108:
// assertSendOK accepts iff body != nil && Code == "OK" && Success == true;
// on any failure it exposes Code, Message, and RequestId for diagnostics while
// NEVER leaking Model.VerifyCode (plaintext OTP) into the returned error string.
func TestAssertSendOKNeverLeaksVerifyCodeProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		code := rapid.SampledFrom([]string{"", "OK", "isv.BUSINESS_LIMIT_CONTROL", "isv.INVALID_PARAMETERS", "isp.SYSTEM_ERROR"}).Draw(rt, "code")
		successNil := rapid.Bool().Draw(rt, "successNil")
		successVal := rapid.Bool().Draw(rt, "successVal")
		otpSecret := rapid.StringMatching(`OTP-[0-9]{6}-[A-Z]{4}`).Draw(rt, "otpSecret")
		reqID := rapid.StringMatching(`REQ-[0-9a-f]{8}`).Draw(rt, "reqID")
		msg := rapid.SampledFrom([]string{"ok", "rate limit reached", "template mismatch"}).Draw(rt, "msg")

		body := &dypns.SendSmsVerifyCodeResponseBody{
			Code:    tea.String(code),
			Message: tea.String(msg),
			Model: &dypns.SendSmsVerifyCodeResponseBodyModel{
				VerifyCode: tea.String(otpSecret),
				RequestId:  tea.String(reqID),
			},
		}
		if !successNil {
			body.Success = tea.Bool(successVal)
		}

		err := assertSendOK(body)
		wantOK := code == "OK" && !successNil && successVal
		if wantOK {
			if err != nil {
				rt.Fatalf("expected nil for OK+true, got %v", err)
			}
			return
		}
		if err == nil {
			rt.Fatalf("expected error for code=%q successNil=%v success=%v", code, successNil, successVal)
		}
		if !apperr.IsCode(err, apperr.CodeUserSmsSendFailed) {
			rt.Fatalf("expected CodeUserSmsSendFailed, got %v", err)
		}
		cause := errors.Unwrap(err)
		if cause == nil {
			rt.Fatalf("expected wrapped diagnostic error cause, got %v", err)
		}
		errText := err.Error() + "\n" + cause.Error()
		if strings.Contains(errText, otpSecret) {
			rt.Fatalf("SECURITY: plaintext VerifyCode %q leaked into error: %s", otpSecret, errText)
		}
		if !strings.Contains(cause.Error(), reqID) || !strings.Contains(cause.Error(), msg) {
			rt.Fatalf("cause missing diagnostic request_id=%q or message=%q: %s", reqID, msg, cause.Error())
		}
	})
}
