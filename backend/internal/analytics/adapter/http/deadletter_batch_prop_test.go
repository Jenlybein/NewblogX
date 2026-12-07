package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"pgregory.net/rapid"

	"myblogx/internal/analytics/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/http/middleware"
	"myblogx/internal/platform/http/res"
	"myblogx/internal/testkit/proptest"
)

type stubDLQReplayer struct {
	called int
	last   []ctype.ID
}

func (s *stubDLQReplayer) Replay(_ context.Context, ids []ctype.ID) ([]domain.DeadLetterReplayResult, error) {
	s.called++
	s.last = append([]ctype.ID(nil), ids...)
	out := make([]domain.DeadLetterReplayResult, len(ids))
	for i, id := range ids {
		out[i] = domain.DeadLetterReplayResult{ID: id, Stream: "es_river", Status: "resolved", Result: "success"}
	}
	return out, nil
}

func (s *stubDLQReplayer) SupportedStreams() []string { return []string{"es_river"} }

// TestDeadLetterReplayBatchLimitProperty verifies BUG-077 (single-batch cap 100):
// POST /logs/dead-letter/replay accepts any batch of 1..100 IDs and rejects any
// batch > 100 IDs without invoking the underlying replayer.
func TestDeadLetterReplayBatchLimitProperty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	proptest.Check(t, func(rt *rapid.T) {
		count := rapid.OneOf(
			rapid.IntRange(1, 5),
			rapid.Just(maxReplayBatch-1),
			rapid.Just(maxReplayBatch),
			rapid.Just(maxReplayBatch+1),
			rapid.IntRange(maxReplayBatch+1, maxReplayBatch+40),
		).Draw(rt, "count")

		ids := make([]ctype.ID, count)
		for i := 0; i < count; i++ {
			ids[i] = ctype.NewID(uint64(10000 + i))
		}
		rep := &stubDLQReplayer{}
		h := &Handler{replayer: rep}
		r := gin.New()
		r.POST("/logs/dead-letter/replay", middleware.BindJson[DeadLetterReplayRequest], h.DeadLetterReplayView)

		body, _ := json.Marshal(map[string]any{"id_list": ids})
		req := httptest.NewRequest(http.MethodPost, "/logs/dead-letter/replay", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		var env res.Response
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			rt.Fatalf("decode response failed: %v", err)
		}
		if count > maxReplayBatch {
			if env.Code == res.SuccessCode || rep.called != 0 {
				rt.Fatalf("batch size %d > %d must be rejected without calling replayer (code=%d called=%d)",
					count, maxReplayBatch, env.Code, rep.called)
			}
			return
		}
		if env.Code != res.SuccessCode || rep.called != 1 || len(rep.last) != count {
			rt.Fatalf("batch size %d <= %d expected success with 1 replay call, got code=%d called=%d len=%d",
				count, maxReplayBatch, env.Code, rep.called, len(rep.last))
		}
	})
}
