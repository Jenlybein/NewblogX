package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/sirupsen/logrus"
	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/apperr"
	"myblogx/internal/platform/mail"
	redis_service "myblogx/internal/platform/redis"
	"myblogx/internal/platform/sms"
	"myblogx/internal/testkit/proptest"
	userapptest "myblogx/internal/user/apptest"
	userdomain "myblogx/internal/user/domain"
)

// TestEmailCodeBridgePurposeMatrixProperty verifies BUG-103:
// across arbitrary emails, registration existence states, and purpose codes
// (valid 1..4 plus out-of-range int8 values), emailCodeBridge.Send never
// silently skips sending and reports success: mismatched states return the
// exact domain error code with 0 emails dispatched, and matched states always
// dispatch exactly 1 template message with a non-empty verification code.
func TestEmailCodeBridgePurposeMatrixProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		local := rapid.StringMatching(`[a-z][a-z0-9]{2,10}`).Draw(rt, "local")
		target := fmt.Sprintf("%s@example.com", local)
		exists := rapid.Bool().Draw(rt, "exists")
		kind := rapid.OneOf(
			rapid.Just(int8(mail.KindRegister)),
			rapid.Just(int8(mail.KindResetPassword)),
			rapid.Just(int8(mail.KindBindEmail)),
			rapid.Just(int8(mail.KindLogin)),
			rapid.Int8Range(-3, 8),
		).Draw(rt, "kind")

		users := userapptest.NewUsers()
		if exists {
			e := target
			users.Seed(userdomain.User{Username: "u_" + local, Email: &e})
		}
		sender := &recordingSender{}
		bridge := newTestEmailCodeBridge(users, sender)

		id, err := bridge.Send(context.Background(), kind, target, "1.2.3.4")

		var wantReject apperr.Code
		switch mail.Kind(kind) {
		case mail.KindRegister:
			if exists {
				wantReject = apperr.CodeUserEmailRegistered
			}
		case mail.KindBindEmail:
			if exists {
				wantReject = apperr.CodeUserEmailTaken
			}
		case mail.KindResetPassword, mail.KindLogin:
			if !exists {
				wantReject = apperr.CodeUserEmailUnregistered
			}
		default:
			wantReject = apperr.CodeUserMailSendFailed
		}

		if wantReject != "" {
			if id != "" {
				rt.Fatalf("rejected kind=%d exists=%v must return empty id, got %q", kind, exists, id)
			}
			if !apperr.IsCode(err, wantReject) {
				rt.Fatalf("kind=%d exists=%v expected %s, got %v", kind, exists, wantReject, err)
			}
			if len(sender.sent) != 0 {
				rt.Fatalf("rejected kind=%d exists=%v must send 0 emails, got %d", kind, exists, len(sender.sent))
			}
			return
		}

		if len(sender.sent) != 1 {
			rt.Fatalf("matched kind=%d exists=%v must dispatch 1 email, got %d (err=%v)", kind, exists, len(sender.sent), err)
		}
		msg := sender.sent[0]
		if msg.To != target || msg.Vars["code"] == "" || msg.Vars["action"] == "" {
			rt.Fatalf("dispatched email missing fields: %+v", msg)
		}
	})
}

type stubSMSSender struct {
	sendErr error
}

func (s stubSMSSender) Send(_ context.Context, _ conf.SMS, _ string, _ sms.Kind, _, _ int) error {
	return s.sendErr
}

func (s stubSMSSender) Check(_ context.Context, _ conf.SMS, _, _ string) (bool, error) {
	return false, nil
}

// TestSmsCodeBridgePreservesNotConfigured verifies BUG-106:
// smsCodeBridge.Send preserves user.sms_not_configured instead of overwriting
// it with generic user.sms_send_failed, while collapsing other provider errors
// to user.sms_send_failed.
func TestSmsCodeBridgePreservesNotConfigured(t *testing.T) {
	t.Parallel()
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	unconfigured := &smsCodeBridge{
		sender: stubSMSSender{sendErr: apperr.New(apperr.CodeUserSmsNotConfigured)},
		conf:   func() conf.SMS { return conf.SMS{} },
		redis:  redis_service.Options{},
		logger: logger,
	}
	err := unconfigured.Send(context.Background(), int8(sms.KindAuth), "13800001234", "1.2.3.4")
	if !apperr.IsCode(err, apperr.CodeUserSmsNotConfigured) {
		t.Fatalf("expected %s, got %v", apperr.CodeUserSmsNotConfigured, err)
	}

	upstreamErr := &smsCodeBridge{
		sender: stubSMSSender{sendErr: errors.New("upstream timeout")},
		conf:   func() conf.SMS { return conf.SMS{} },
		redis:  redis_service.Options{},
		logger: logger,
	}
	err = upstreamErr.Send(context.Background(), int8(sms.KindAuth), "13800001234", "1.2.3.4")
	if !apperr.IsCode(err, apperr.CodeUserSmsSendFailed) {
		t.Fatalf("expected %s for upstream failure, got %v", apperr.CodeUserSmsSendFailed, err)
	}
}
