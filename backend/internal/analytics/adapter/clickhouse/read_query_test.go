package clickhouse

import (
	"strings"
	"testing"

	"myblogx/internal/apperr"
)

func boolPtr(v bool) *bool { return &v }

func TestEnsureFuzzyTimeRange(t *testing.T) {
	t.Run("no fuzzy fields allows empty or wide range", func(t *testing.T) {
		if err := ensureFuzzyTimeRange(LogTimeRange{}); err != nil {
			t.Fatalf("expected nil, got %v", err)
		}
		if err := ensureFuzzyTimeRange(LogTimeRange{
			StartAt: "2026-01-01 00:00:00",
			EndAt:   "2026-02-01 00:00:00",
		}); err != nil {
			t.Fatalf("expected nil for exact-only 31d range, got %v", err)
		}
	})

	t.Run("fuzzy with both start and end empty falls back to default 7d window", func(t *testing.T) {
		if err := ensureFuzzyTimeRange(LogTimeRange{}, "timeout"); err != nil {
			t.Fatalf("expected nil when both bounds empty, got %v", err)
		}
	})

	t.Run("fuzzy with half-open time range returns validation error", func(t *testing.T) {
		err := ensureFuzzyTimeRange(LogTimeRange{StartAt: "2026-11-01 00:00:00"}, "timeout")
		if err == nil {
			t.Fatalf("expected error for half-open range")
		}
		if !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
			t.Fatalf("expected CodeCommonInvalidArgument, got %v", err)
		}
	})

	t.Run("fuzzy with explicit range within 7 days succeeds", func(t *testing.T) {
		err := ensureFuzzyTimeRange(LogTimeRange{
			StartAt: "2026-11-01 00:00:00",
			EndAt:   "2026-11-08 00:00:00",
		}, "timeout")
		if err != nil {
			t.Fatalf("expected nil for 7d exact boundary, got %v", err)
		}
	})

	t.Run("fuzzy with explicit range exceeding 7 days returns clear validation error", func(t *testing.T) {
		err := ensureFuzzyTimeRange(LogTimeRange{
			StartAt: "2026-11-01 00:00:00",
			EndAt:   "2026-11-09 00:00:00",
		}, "timeout")
		if err == nil {
			t.Fatalf("expected error for 8d fuzzy range")
		}
		if !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
			t.Fatalf("expected CodeCommonInvalidArgument, got %v", err)
		}
		var carrier interface{ UserMessage() string }
		if ok := errorAs(err, &carrier); !ok || !strings.Contains(carrier.UserMessage(), "7 天") {
			t.Fatalf("expected user message mentioning 7 天, got %v", err)
		}
	})

	t.Run("fuzzy with end before start returns validation error", func(t *testing.T) {
		err := ensureFuzzyTimeRange(LogTimeRange{
			StartAt: "2026-11-08 00:00:00",
			EndAt:   "2026-11-01 00:00:00",
		}, "timeout")
		if !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
			t.Fatalf("expected CodeCommonInvalidArgument, got %v", err)
		}
	})
}

func errorAs[T any](err error, target *T) bool {
	if err == nil {
		return false
	}
	v, ok := err.(T)
	if ok {
		*target = v
		return true
	}
	return false
}

func TestBuildRuntimeWhereNewFilters(t *testing.T) {
	where, args, err := buildRuntimeWhere(RuntimeLogQuery{
		Key:          "panic",
		IP:           "10.0.0.1",
		StatusCode:   502,
		StatusClass:  "5xx",
		MinLatencyMS: 300,
	})
	if err != nil {
		t.Fatalf("expected default 7d fallback to succeed, got %v", err)
	}
	for _, want := range []string{
		"AND ts >= ?",
		"AND ip = ?",
		"AND status_code = ?",
		"AND status_code >= ? AND status_code < ?",
		"AND latency_ms >= ?",
		"positionCaseInsensitive(message, ?) > 0",
	} {
		if !strings.Contains(where, want) {
			t.Fatalf("expected WHERE to contain %q, got %s", want, where)
		}
	}
	if len(args) < 6 {
		t.Fatalf("expected args to include filter values, got %v", args)
	}

	_, _, err = buildRuntimeWhere(RuntimeLogQuery{StatusClass: "9xx"})
	if !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
		t.Fatalf("expected invalid status_class to return CodeCommonInvalidArgument, got %v", err)
	}
}

func TestBuildActionWhereNewFilters(t *testing.T) {
	where, _, err := buildActionWhere(ActionAuditQuery{
		Key:            "article_delete",
		Method:         "DELETE",
		Level:          "warn",
		ActionNameLike: "delete",
	})
	if err != nil {
		t.Fatalf("expected success with default 7d window, got %v", err)
	}
	for _, want := range []string{
		"AND method = ?",
		"AND level = ?",
		"AND positionCaseInsensitive(action_name, ?) > 0",
		"positionCaseInsensitive(message, ?) > 0",
		"positionCaseInsensitive(target_type, ?) > 0",
		"positionCaseInsensitive(target_id, ?) > 0",
		"positionCaseInsensitive(path, ?) > 0",
		"positionCaseInsensitive(error_message, ?) > 0",
		"positionCaseInsensitive(request_id, ?) > 0",
		"positionCaseInsensitive(trace_id, ?) > 0",
	} {
		if !strings.Contains(where, want) {
			t.Fatalf("expected WHERE to contain %q, got %s", want, where)
		}
	}

	_, _, err = buildActionWhere(ActionAuditQuery{
		LogTimeRange: LogTimeRange{StartAt: "2026-10-01 00:00:00", EndAt: "2026-10-20 00:00:00"},
		Key:          "too-wide",
	})
	if !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
		t.Fatalf("expected fuzzy >7d guard on action key, got %v", err)
	}
}

func TestBuildLoginWhereNewFilters(t *testing.T) {
	where, _, err := buildLoginWhere(LoginEventQuery{
		Key:   "alice",
		Level: "error",
		Addr:  "北京",
	})
	if err != nil {
		t.Fatalf("expected success with default 7d window, got %v", err)
	}
	for _, want := range []string{
		"AND level = ?",
		"AND positionCaseInsensitive(addr, ?) > 0",
		"positionCaseInsensitive(username, ?) > 0",
		"positionCaseInsensitive(ip, ?) > 0",
		"positionCaseInsensitive(reason, ?) > 0",
		"positionCaseInsensitive(ua, ?) > 0",
		"positionCaseInsensitive(request_id, ?) > 0",
		"positionCaseInsensitive(trace_id, ?) > 0",
	} {
		if !strings.Contains(where, want) {
			t.Fatalf("expected WHERE to contain %q, got %s", want, where)
		}
	}

	_, _, err = buildLoginWhere(LoginEventQuery{
		LogTimeRange: LogTimeRange{StartAt: "2026-10-01 00:00:00", EndAt: "2026-10-20 00:00:00"},
		Addr:         "上海",
	})
	if !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
		t.Fatalf("expected fuzzy >7d guard on login addr, got %v", err)
	}
}

func TestBuildCdcAndReplayWhereNewFilters(t *testing.T) {
	cdcWhere, _, err := buildPipelineWhere(CdcEventQuery{
		Key:       "es_timeout",
		TargetKey: "article:42",
	})
	if err != nil {
		t.Fatalf("expected cdc where success, got %v", err)
	}
	for _, want := range []string{
		"AND positionCaseInsensitive(target_key, ?) > 0",
		"positionCaseInsensitive(cdc_job_id, ?) > 0",
		"positionCaseInsensitive(source_table, ?) > 0",
		"positionCaseInsensitive(error_code, ?) > 0",
	} {
		if !strings.Contains(cdcWhere, want) {
			t.Fatalf("expected cdc WHERE to contain %q, got %s", want, cdcWhere)
		}
	}

	replayWhere, _, err := buildPipelineWhere(ReplayEventQuery{
		Key:       "unsupported",
		TargetKey: "article:99",
	})
	if err != nil {
		t.Fatalf("expected replay where success, got %v", err)
	}
	if !strings.Contains(replayWhere, "AND positionCaseInsensitive(target_key, ?) > 0") {
		t.Fatalf("expected replay target_key filter, got %s", replayWhere)
	}
	if !strings.Contains(replayWhere, "positionCaseInsensitive(cdc_job_id, ?) > 0") {
		t.Fatalf("expected replay keyword filter, got %s", replayWhere)
	}

	_, _, err = buildPipelineWhere(ReplayEventQuery{
		LogTimeRange: LogTimeRange{StartAt: "2026-10-01 00:00:00", EndAt: "2026-10-20 00:00:00"},
		Key:          "too-wide",
	})
	if !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
		t.Fatalf("expected fuzzy >7d guard on replay key, got %v", err)
	}
}

func TestBuildAIWhereNewFilters(t *testing.T) {
	where, args, err := buildAIWhere(AICallQuery{
		Key:             "deepseek",
		ModelLike:       "gpt-4",
		RequestID:       "req-123",
		RequestIDPrefix: true,
		TraceID:         "tr-999",
		TraceIDPrefix:   false,
		Stream:          boolPtr(true),
		MinLatencyMS:    1200,
		ErrorMessage:    "rate limit",
	})
	if err != nil {
		t.Fatalf("expected ai where success, got %v", err)
	}
	for _, want := range []string{
		"AND positionCaseInsensitive(model, ?) > 0",
		"AND startsWith(request_id, ?)",
		"AND trace_id = ?",
		"AND stream = ?",
		"AND latency_ms >= ?",
		"AND positionCaseInsensitive(error_message, ?) > 0",
		"positionCaseInsensitive(scene, ?) > 0",
		"positionCaseInsensitive(vendor, ?) > 0",
	} {
		if !strings.Contains(where, want) {
			t.Fatalf("expected AI WHERE to contain %q, got %s", want, where)
		}
	}
	if len(args) < 10 {
		t.Fatalf("expected args for AI query, got %v", args)
	}

	_, _, err = buildAIWhere(AICallQuery{
		LogTimeRange: LogTimeRange{StartAt: "2026-10-01 00:00:00", EndAt: "2026-10-20 00:00:00"},
		ModelLike:    "claude",
	})
	if !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
		t.Fatalf("expected fuzzy >7d guard on AI model_like, got %v", err)
	}
}
