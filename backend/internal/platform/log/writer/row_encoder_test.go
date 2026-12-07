package writer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	platformlog "myblogx/internal/platform/log"

	"github.com/sirupsen/logrus"
)

// 编译期验证 5 类表格式日志行均实现 LineEncoder，绕过请求路径上的 json.Marshal。
var (
	_ platformlog.LineEncoder = (*ActionAuditEvent)(nil)
	_ platformlog.LineEncoder = (*LoginEvent)(nil)
	_ platformlog.LineEncoder = (*CdcEvent)(nil)
	_ platformlog.LineEncoder = (*AICallEvent)(nil)
	_ platformlog.LineEncoder = (*RuntimeLogEvent)(nil)
)

func TestRowEncodersMatchJSONMarshal(t *testing.T) {
	fullBase := baseEvent{
		EventID:      1234567890123456789,
		TS:           "2026-12-07 12:34:56.789",
		LogKind:      "test_kind",
		Service:      "blogx",
		Env:          "production",
		Host:         "node-1",
		InstanceID:   "7",
		Level:        "warn",
		Message:      "msg \"quoted\" \\ slash \n newline \t tab 中文",
		RequestID:    "req-1",
		TraceID:      "trace-1",
		SpanID:       "span-1",
		ParentSpanID: "parent-1",
		EventName:    "evt",
		ErrorCode:    "E_CODE",
		ErrorMessage: "err \"detail\"\r\nline2",
		UserID:       301900000000000007,
		IP:           "192.0.2.99",
		ExtraJSON:    `{"k":"v\"1"}`,
	}
	sparseBase := baseEvent{
		EventID:    42,
		TS:         "2026-12-07 00:00:00.000",
		LogKind:    "sparse",
		Service:    "svc",
		Env:        "dev",
		Host:       "h",
		InstanceID: "1",
		Level:      "info",
		Message:    "ok",
	}

	cases := []struct {
		name string
		row  platformlog.LineEncoder
	}{
		{
			name: "ActionAuditEvent_full",
			row: &ActionAuditEvent{
				baseEvent:    fullBase,
				Method:       "POST",
				Path:         "/api/articles?a=1&b=2",
				StatusCode:   422,
				ActionName:   "article_create",
				TargetType:   "article",
				TargetID:     "301900000000000001",
				Success:      0,
				RequestBody:  `{"title":"hello\nworld"}`,
				ResponseBody: `{"code":1001}`,
			},
		},
		{
			name: "ActionAuditEvent_sparse",
			row: &ActionAuditEvent{
				baseEvent:  sparseBase,
				ActionName: "ping",
				Success:    1,
			},
		},
		{
			name: "LoginEvent_full",
			row: &LoginEvent{
				baseEvent: fullBase,
				Username:  "alice",
				LoginType: "email",
				Success:   1,
				Reason:    "ok",
				Addr:      "Beijing",
				UA:        "Mozilla/5.0 \"test\"",
			},
		},
		{
			name: "LoginEvent_sparse",
			row: &LoginEvent{
				baseEvent: sparseBase,
				Success:   0,
			},
		},
		{
			name: "CdcEvent_full",
			row: &CdcEvent{
				baseEvent:   fullBase,
				CdcJobID:    "es_projection:blogx.article_models:bin.1:10:0",
				Stream:      "es_projection",
				SourceTable: "blogx.article_models",
				Action:      "update",
				TargetKey:   "article:1",
				RetryCount:  3,
				Result:      "dlq",
			},
		},
		{
			name: "CdcEvent_sparse",
			row: &CdcEvent{
				baseEvent: sparseBase,
			},
		},
		{
			name: "AICallEvent_full_omits_ip",
			row: &AICallEvent{
				baseEvent:        fullBase,
				Scene:            "scoring",
				Vendor:           "openai",
				Model:            "gpt-4o-mini",
				Stream:           1,
				Success:          1,
				Attempts:         2,
				PromptTokens:     1200,
				CompletionTokens: 350,
				TotalTokens:      1550,
				CachedTokens:     400,
				ReasoningTokens:  50,
				UsageAvailable:   1,
				LatencyMS:        830,
			},
		},
		{
			name: "AICallEvent_sparse",
			row: &AICallEvent{
				baseEvent: sparseBase,
				Scene:     "chat",
				Vendor:    "anthropic",
				Model:     "claude",
			},
		},
		{
			name: "RuntimeLogEvent_full",
			row: &RuntimeLogEvent{
				EventID:      99,
				TS:           "2026-12-07 12:00:00.000",
				Level:        "error",
				TraceID:      "t",
				SpanID:       "s",
				ParentSpanID: "p",
				Service:      "blogx",
				Env:          "prod",
				InstanceID:   "1",
				EventName:    "http_request",
				ErrorCode:    "HTTP_500",
				ErrorMessage: "boom\nstack",
				Message:      "failed",
				RequestID:    "r",
				LogKind:      "runtime",
				Host:         "node-1",
				File:         "/app/main.go",
				Func:         "main.run",
				UserID:       7,
				IP:           "1.2.3.4",
				Method:       "GET",
				Path:         "/api/x",
				StatusCode:   500,
				LatencyMS:    42,
				ErrorType:    "db",
				ErrorStack:   "goroutine 1:\n\tmain.go:10",
				ExtraJSON:    `{"k":"v"}`,
			},
		},
		{
			name: "RuntimeLogEvent_sparse",
			row: &RuntimeLogEvent{
				EventID: 1,
				TS:      "2026-12-07 12:00:00.000",
				Level:   "info",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotBytes := tc.row.AppendJSON(nil)
			wantBytes, err := json.Marshal(tc.row)
			if err != nil {
				t.Fatalf("json.Marshal failed: %v", err)
			}

			var gotMap, wantMap map[string]any
			if err := json.Unmarshal(gotBytes, &gotMap); err != nil {
				t.Fatalf("AppendJSON produced invalid JSON: %v\n%s", err, string(gotBytes))
			}
			if err := json.Unmarshal(wantBytes, &wantMap); err != nil {
				t.Fatalf("json.Marshal unmarshal failed: %v", err)
			}

			if !reflect.DeepEqual(gotMap, wantMap) {
				t.Fatalf("decoded JSON mismatch:\ngot:  %s\nwant: %s", string(gotBytes), string(wantBytes))
			}
			if _, ok := tc.row.(*AICallEvent); ok {
				if _, hasIP := gotMap["ip"]; hasIP {
					t.Fatalf("AICallEvent.AppendJSON must omit ip, got: %s", string(gotBytes))
				}
			}
			if tc.row.EstimateSize() <= 0 {
				t.Fatalf("EstimateSize must be positive, got %d", tc.row.EstimateSize())
			}
		})
	}
}

func TestEmitAllKindsViaLineEncoderEndToEnd(t *testing.T) {
	root := t.TempDir()
	deps := testOptions(t, root)
	mustInit(t, PipelineConfig{Options: deps})

	EmitActionAudit(deps, ActionAuditInput{
		ActionName: "article_create",
		Success:    true,
		UserID:     ctype.NewID(11),
		Extra:      map[string]string{"k1": "v1", "k2": `v"2`},
	})
	EmitLoginEvent(deps, LoginEventInput{
		EventName: "login",
		Username:  "bob",
		LoginType: enum.EmailLoginType,
		Success:   true,
		UserID:    ctype.NewID(11),
		Extra:     map[string]string{"device": "web"},
	})
	EmitCDCEvent(deps, CdcEventInput{
		Level:       "error",
		Message:     "cdc failed",
		CdcJobID:    "job-1",
		Stream:      "es_projection",
		SourceTable: "blogx.article_models",
		Action:      "update",
		Result:      "dlq",
		ErrorType:   "es_error",
		ErrorStack:  "line1\nline2",
		CauseChain:  []string{"a", "b"},
		Extra:       map[string]string{"attempt": "3"},
	})
	EmitAICallLog(deps, AICallLogInput{
		Scene:          "scoring",
		Vendor:         "openai",
		Model:          "gpt-4o-mini",
		Success:        true,
		Attempts:       1,
		UsageAvailable: false,
		UserID:         ctype.NewID(11),
		Extra:          map[string]string{"article_id": "99"},
	})
	EmitRuntimeLog(root, "app", &logrus.Entry{
		Logger:  logrus.New(),
		Time:    time.Now(),
		Level:   logrus.InfoLevel,
		Message: "rt-msg",
		Data:    logrus.Fields{"method": "GET", "path": "/health", "status_code": 200},
	})

	if err := CloseStructuredLog(context.Background()); err != nil {
		t.Fatalf("close pipeline: %v", err)
	}

	day := time.Now().Format("2006-01-02")
	readSingle := func(dirName string) map[string]any {
		t.Helper()
		p := filepath.Join(root, dirName, day, "app.log")
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		line := strings.TrimSpace(strings.Split(string(data), "\n")[0])
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("invalid JSON in %s: %v\n%s", dirName, err, line)
		}
		return obj
	}

	aiObj := readSingle(AICallLogDirName)
	if _, hasIP := aiObj["ip"]; hasIP {
		t.Fatalf("ai_call_logs must omit ip: %+v", aiObj)
	}
	var aiExtra map[string]any
	if err := json.Unmarshal([]byte(aiObj["extra_json"].(string)), &aiExtra); err != nil {
		t.Fatalf("ai extra_json invalid: %v", err)
	}
	if aiExtra["usage_source"] != "missing" || aiExtra["article_id"] != "99" {
		t.Fatalf("unexpected ai extra_json: %+v", aiExtra)
	}

	cdcObj := readSingle(CdcEventLogDirName)
	var cdcExtra map[string]any
	if err := json.Unmarshal([]byte(cdcObj["extra_json"].(string)), &cdcExtra); err != nil {
		t.Fatalf("cdc extra_json invalid: %v", err)
	}
	if cdcExtra["error.type"] != "es_error" || cdcExtra["error.cause_chain"] != "a->b" || cdcExtra["attempt"] != "3" {
		t.Fatalf("unexpected cdc extra_json: %+v", cdcExtra)
	}

	auditObj := readSingle(ActionAuditLogDirName)
	var auditExtra map[string]string
	if err := json.Unmarshal([]byte(auditObj["extra_json"].(string)), &auditExtra); err != nil {
		t.Fatalf("audit extra_json invalid: %v", err)
	}
	if auditExtra["k1"] != "v1" || auditExtra["k2"] != `v"2` {
		t.Fatalf("unexpected audit extra_json: %+v", auditExtra)
	}

	rtObj := readSingle(RuntimeLogDirName)
	if rtObj["method"] != "GET" || rtObj["path"] != "/health" {
		t.Fatalf("unexpected runtime row: %+v", rtObj)
	}
}
