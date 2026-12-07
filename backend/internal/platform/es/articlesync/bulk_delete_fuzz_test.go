package articlesync

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/elastic/go-elasticsearch/v7"
	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/es"
	"myblogx/internal/testkit/proptest"
)

type esRoundTripFunc func(*http.Request) (*http.Response, error)

func (f esRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newBulkESClient(t testing.TB, respond func(attempt int, body string) (int, string)) (*elasticsearch.Client, *int) {
	t.Helper()
	var calls int
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses:    []string{"http://es.local"},
		DisableRetry: true,
		Transport: esRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			h := make(http.Header)
			h.Set("Content-Type", "application/json")
			h.Set("X-Elastic-Product", "Elasticsearch")
			if r.URL.Path == "/" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader(`{"version":{"number":"7.17.10"}}`)),
					Request:    r,
				}, nil
			}
			var rawBody string
			if r.Body != nil {
				b, _ := io.ReadAll(r.Body)
				rawBody = string(b)
			}
			calls++
			code, respBody := respond(calls, rawBody)
			return &http.Response{
				StatusCode: code,
				Header:     h,
				Body:       io.NopCloser(strings.NewReader(respBody)),
				Request:    r,
			}, nil
		}),
	})
	if err != nil {
		t.Fatalf("create mock ES client: %v", err)
	}
	return client, &calls
}

// FuzzCollectArticleBulkFailures fuzzes article bulk failure classification (BUG-082):
// delete items with result="not_found" (without an error object) or
// type="document_missing_exception" MUST be exempted as idempotent success,
// while non-exempt 4xx/5xx failures must never be swallowed.
func FuzzCollectArticleBulkFailures(f *testing.F) {
	f.Add("delete", "7", 404, "", "", "not_found")
	f.Add("delete", "7", 404, "document_missing_exception", "missing", "")
	f.Add("delete", "7", 429, "es_rejected_execution_exception", "queue full", "")
	f.Add("delete", "7", 404, "", "", "noop")
	f.Add("update", "301829212698841088", 404, "document_missing_exception", "missing", "")
	f.Add("update", "not-a-number", 404, "document_missing_exception", "missing", "")
	f.Add("index", "1", 400, "mapper_parsing_exception", "bad field", "")

	f.Fuzz(func(t *testing.T, action, docID string, status int, errType, errReason, resultStr string) {
		if status >= 200 && status < 300 {
			return
		}
		res := es_service.BulkResult{
			Total: 1,
			Failures: []es_service.BulkFailure{{
				Index:  0,
				Action: action,
				ID:     docID,
				Status: status,
				Type:   errType,
				Reason: errReason,
				Result: resultStr,
			}},
		}
		reqs := []*es_service.BulkRequest{{Action: action, ID: docID}}
		failures, missing := collectArticleBulkFailures(res, reqs, 8)
		_ = formatArticleBulkFailureSummary(failures)

		if action == es_service.ActionDelete && (errType == "document_missing_exception" || resultStr == "not_found") {
			if len(failures) != 0 {
				t.Fatalf("exempt delete not_found/missing leaked into failures: %+v", failures)
			}
			return
		}
		if action == es_service.ActionUpdate && errType == "document_missing_exception" {
			var parsed ctype.ID
			if err := parsed.UnmarshalText([]byte(docID)); err == nil && !parsed.IsZero() {
				if len(failures) != 0 || len(missing) != 1 || missing[0] != parsed {
					t.Fatalf("expected missing update id %q, got failures=%+v missing=%+v", parsed, failures, missing)
				}
				return
			}
		}
		if len(failures) != 1 {
			t.Fatalf("non-exempt failure must not be swallowed: action=%q status=%d type=%q result=%q",
				action, status, errType, resultStr)
		}
	})
}

// TestBulkRetryOnlyResendsRetryableSubsetProperty verifies BUG-081 and BUG-082
// together: 429/500/502/503/504 are retried selectively without resending 2xx or
// non-retryable 4xx items, and delete 404 result=not_found finishes without retry.
func TestBulkRetryOnlyResendsRetryableSubsetProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 10).Draw(rt, "n")
		reqs := make([]*es_service.BulkRequest, n)
		items := make([]map[string]any, n)
		wantRetryIDs := make(map[string]struct{})
		hasNonExemptFailure := false

		for i := 0; i < n; i++ {
			id := ctype.NewID(uint64(1000 + i)).String()
			action := rapid.SampledFrom([]string{es_service.ActionIndex, es_service.ActionDelete}).Draw(rt, "action")
			status := rapid.SampledFrom([]int{200, 201, 400, 404, 409, 429, 500, 502, 503, 504}).Draw(rt, "status")
			reqs[i] = &es_service.BulkRequest{Action: action, ID: id, Data: map[string]any{"title": "t"}}
			detail := map[string]any{"_id": id, "status": status}
			if action == es_service.ActionDelete && status == 404 {
				detail["result"] = "not_found"
			} else if status >= 400 {
				hasNonExemptFailure = true
				detail["error"] = map[string]any{"type": "some_error", "reason": "boom"}
			}
			if status == 429 || status == 500 || status == 502 || status == 503 || status == 504 {
				wantRetryIDs[id] = struct{}{}
			}
			items[i] = map[string]any{action: detail}
		}

		firstResp, _ := json.Marshal(map[string]any{"took": 1, "errors": true, "items": items})
		var secondBody string
		client, calls := newBulkESClient(t, func(attempt int, body string) (int, string) {
			if attempt == 1 {
				return http.StatusOK, string(firstResp)
			}
			secondBody = body
			return http.StatusOK, `{"took":1,"errors":false,"items":[]}`
		})

		out := bulkWriteWithRetry(client, reqs, n, bulkRetryPolicy{MaxAttempts: 2})
		if len(wantRetryIDs) == 0 {
			if *calls != 1 {
				rt.Fatalf("expected 1 call when no retryable status, got %d", *calls)
			}
			if !hasNonExemptFailure && len(out.failures) != 0 {
				rt.Fatalf("all 2xx / exempt delete-not_found should leave 0 failures, got %+v", out.failures)
			}
			return
		}
		if *calls != 2 {
			rt.Fatalf("expected 2 calls for retryable ids %v, got %d", wantRetryIDs, *calls)
		}
		for _, req := range reqs {
			needle := `"_id":"` + req.ID + `"`
			_, shouldRetry := wantRetryIDs[req.ID]
			if strings.Contains(secondBody, needle) != shouldRetry {
				rt.Fatalf("id=%s shouldRetry=%v body=%s", req.ID, shouldRetry, secondBody)
			}
		}
	})
}
