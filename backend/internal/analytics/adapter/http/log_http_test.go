package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"myblogx/internal/analytics/adapter/clickhouse"
	"myblogx/internal/analytics/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/page"
	"myblogx/internal/platform/http/middleware"
	"myblogx/internal/platform/http/res"

	"github.com/gin-gonic/gin"
)

type stubStatsRepo struct{}

func (stubStatsRepo) Summary(context.Context, time.Time) (domain.Summary, error) {
	return domain.Summary{}, nil
}
func (stubStatsRepo) PublishedCountBetween(context.Context, time.Time, time.Time) (int, error) {
	return 0, nil
}
func (stubStatsRepo) SignupsByDay(context.Context, time.Time, time.Time) (map[string]int, error) {
	return map[string]int{}, nil
}

type stubDeadLetterReader struct {
	lastQuery domain.DeadLetterQuery
	items     []domain.DeadLetter
	byID      map[ctype.ID]domain.DeadLetter
}

func (s *stubDeadLetterReader) Query(_ context.Context, q domain.DeadLetterQuery) ([]domain.DeadLetter, error) {
	s.lastQuery = q
	return s.items, nil
}

func (s *stubDeadLetterReader) Count(_ context.Context, q domain.DeadLetterQuery) (int64, error) {
	s.lastQuery = q
	return int64(len(s.items)), nil
}

func (s *stubDeadLetterReader) Get(_ context.Context, id ctype.ID) (*domain.DeadLetter, error) {
	item, ok := s.byID[id]
	if !ok {
		return nil, domain.ErrDeadLetterNotFound
	}
	copyItem := item
	return &copyItem, nil
}

func (s *stubDeadLetterReader) Delete(_ context.Context, _ []ctype.ID) (int64, error) {
	return 0, nil
}

type testEnvelope struct {
	Code res.Code        `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func TestDeadLetterListAndDetailHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	dlID := ctype.ID("10001")
	reader := &stubDeadLetterReader{
		items: []domain.DeadLetter{
			{
				ID:          dlID,
				Stream:      "es_projection",
				CdcJobID:    "job-42",
				SourceTable: "article_models",
				Action:      "update",
				TargetKey:   "article:42",
				PayloadJSON: `{"id":"42","title":"hello"}`,
				RetryCount:  2,
				Status:      "pending",
				ErrorCode:   "ES_TIMEOUT",
				ErrorMsg:    "timeout",
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
		byID: map[ctype.ID]domain.DeadLetter{},
	}
	reader.byID[dlID] = reader.items[0]

	h := NewHandler(clickhouse.Options{}, stubStatsRepo{}, nil, reader, nil)
	r := gin.New()
	r.GET("/logs/dead-letter", middleware.BindQuery[DeadLetterListRequest], h.DeadLetterListView)
	r.GET("/logs/dead-letter/:id", middleware.BindUri[IDRequest], h.DeadLetterDetailView)

	t.Run("list binds all new search filters", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodGet,
			"/logs/dead-letter?page=1&limit=20&key=timeout&stream=es_projection&status=pending&source_table=article_models&action=update&error_code=ES_TIMEOUT&start_at=2026-11-19+00:00:00&end_at=2026-11-21+00:00:00",
			nil,
		)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		var env testEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal response failed: %v", err)
		}
		if env.Code != res.SuccessCode {
			t.Fatalf("expected success code 0, got %d (%s)", env.Code, env.Msg)
		}
		if reader.lastQuery.Key != "timeout" ||
			reader.lastQuery.SourceTable != "article_models" ||
			reader.lastQuery.Action != "update" ||
			reader.lastQuery.ErrorCode != "ES_TIMEOUT" ||
			reader.lastQuery.StartAt == nil ||
			reader.lastQuery.EndAt == nil {
			t.Fatalf("unexpected bound deadletter query: %+v", reader.lastQuery)
		}
	})

	t.Run("list rejects invalid time range with validation code 1001", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodGet,
			"/logs/dead-letter?start_at=2026-11-22+00:00:00&end_at=2026-11-20+00:00:00",
			nil,
		)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		var env testEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal response failed: %v", err)
		}
		if env.Code != res.FailValidCode {
			t.Fatalf("expected FailValidCode 1001, got %d (%s)", env.Code, env.Msg)
		}
	})

	t.Run("detail returns full payload_json", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/logs/dead-letter/10001", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		var env testEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal response failed: %v", err)
		}
		if env.Code != res.SuccessCode {
			t.Fatalf("expected success code 0, got %d (%s)", env.Code, env.Msg)
		}
		var detail DeadLetterDetailResponse
		if err := json.Unmarshal(env.Data, &detail); err != nil {
			t.Fatalf("unmarshal detail failed: %v", err)
		}
		if detail.PayloadJSON != `{"id":"42","title":"hello"}` {
			t.Fatalf("expected payload_json, got %q", detail.PayloadJSON)
		}
	})

	t.Run("detail returns 1001 and dead_letter.not_found when record not found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/logs/dead-letter/99999", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		var env testEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal response failed: %v", err)
		}
		if env.Code != res.FailValidCode {
			t.Fatalf("expected FailValidCode 1001, got %d (%s)", env.Code, env.Msg)
		}
		if got := w.Header().Get("X-Error-Code"); got != "dead_letter.not_found" {
			t.Fatalf("expected X-Error-Code=dead_letter.not_found, got %q", got)
		}
	})

	t.Run("detail returns dead_letter.unavailable when reader is nil", func(t *testing.T) {
		hNil := NewHandler(clickhouse.Options{}, stubStatsRepo{}, nil, nil, nil)
		rNil := gin.New()
		rNil.GET("/logs/dead-letter/:id", middleware.BindUri[IDRequest], hNil.DeadLetterDetailView)

		req := httptest.NewRequest(http.MethodGet, "/logs/dead-letter/10001", nil)
		w := httptest.NewRecorder()
		rNil.ServeHTTP(w, req)

		if got := w.Header().Get("X-Error-Code"); got != "dead_letter.unavailable" {
			t.Fatalf("expected X-Error-Code=dead_letter.unavailable, got %q (body=%s)", got, w.Body.String())
		}
	})
}

func TestClickHouseLogEndpointsExposeFuzzyWindowError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(clickhouse.Options{}, stubStatsRepo{}, nil, &stubDeadLetterReader{}, nil)
	r := gin.New()
	r.GET("/logs/runtime", middleware.BindQuery[RuntimeLogListRequest], h.RuntimeLogListView)
	r.GET("/logs/action", middleware.BindQuery[ActionAuditListRequest], h.ActionAuditListView)
	r.GET("/logs/login", middleware.BindQuery[LoginLogListRequest], h.LoginLogListView)
	r.GET("/logs/cdc", middleware.BindQuery[CdcEventListRequest], h.CdcEventListView)
	r.GET("/logs/replay", middleware.BindQuery[ReplayEventListRequest], h.ReplayEventListView)
	r.GET("/logs/ai", middleware.BindQuery[AICallListRequest], h.AICallListView)

	for _, path := range []string{
		"/logs/runtime?key=err&start_at=2026-10-01+00:00:00&end_at=2026-10-15+00:00:00",
		"/logs/action?key=err&start_at=2026-10-01+00:00:00&end_at=2026-10-15+00:00:00",
		"/logs/login?key=err&start_at=2026-10-01+00:00:00&end_at=2026-10-15+00:00:00",
		"/logs/cdc?key=err&start_at=2026-10-01+00:00:00&end_at=2026-10-15+00:00:00",
		"/logs/replay?key=err&start_at=2026-10-01+00:00:00&end_at=2026-10-15+00:00:00",
		"/logs/ai?key=err&start_at=2026-10-01+00:00:00&end_at=2026-10-15+00:00:00",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		var env testEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("%s unmarshal failed: %v", path, err)
		}
		if env.Code != res.FailValidCode || !strings.Contains(env.Msg, "7 天") {
			t.Fatalf("%s expected code=1001 with 7 天 message, got code=%d msg=%q", path, env.Code, env.Msg)
		}
	}
}

var _ = page.PageInfo{}
