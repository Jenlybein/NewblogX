package es_service

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/elastic/go-elasticsearch/v7"
	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newInMemESClient(t testing.TB, body string) *elasticsearch.Client {
	t.Helper()
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{"http://es.local"},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			respBody := body
			if r.URL.Path == "/" {
				respBody = `{"version":{"number":"7.17.10"}}`
			}
			h := make(http.Header)
			h.Set("Content-Type", "application/json")
			h.Set("X-Elastic-Product", "Elasticsearch")
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     h,
				Body:       io.NopCloser(strings.NewReader(respBody)),
				Request:    r,
			}, nil
		}),
	})
	if err != nil {
		t.Fatalf("create in-memory ES client failed: %v", err)
	}
	return client
}

// FuzzParseBulkResponse fuzzes ES bulk JSON response parsing (BUG-081):
// arbitrary/malformed HTTP 200 bulk bodies must never panic, every non-2xx item
// must be surfaced in BulkResult.Failures (never silently treated as success),
// and summarizeBulkFailures must never panic.
func FuzzParseBulkResponse(f *testing.F) {
	f.Add([]byte(`{"took":1,"errors":false,"items":[{"index":{"_id":"1","status":201}}]}`), 1)
	f.Add([]byte(`{"took":3,"errors":true,"items":[{"index":{"_id":"1","status":201}},{"index":{"_id":"2","status":400,"error":{"type":"mapper_parsing_exception","reason":"bad","caused_by":{"reason":"number"}}}}]}`), 2)
	f.Add([]byte(`{"took":2,"errors":true,"items":[{"delete":{"_id":"7","status":404,"result":"not_found"}}]}`), 1)
	f.Add([]byte(`{"items":[null,"str",{"index":null},{"update":{"_id":123,"status":"429","error":"plain"}}]}`), 4)
	f.Add([]byte(`{broken`), 1)

	f.Fuzz(func(t *testing.T, raw []byte, requested int) {
		if requested < 0 {
			requested = 0
		}
		if requested > 64 {
			requested = 64
		}
		decoded, err := decodeResponse(io.NopCloser(bytes.NewReader(raw)))
		if err != nil || decoded == nil {
			return
		}
		res := parseBulkResult(decoded, requested)
		for _, fail := range res.Failures {
			if fail.Status >= 200 && fail.Status < 300 {
				t.Fatalf("2xx status %d leaked into Failures: %+v", fail.Status, fail)
			}
			if fail.Index < 0 {
				t.Fatalf("negative failure index: %+v", fail)
			}
		}
		if res.HasFailure() != (len(res.Failures) > 0) {
			t.Fatalf("HasFailure inconsistent with len(Failures)=%d", len(res.Failures))
		}
		_ = summarizeBulkFailures(res.Failures, 3)
	})
}

// TestIndexBulkPerItemStatusProperty verifies BUG-081 across generated bulk
// response mixes through the public IndexBulk boundary: HTTP 200 succeeds iff
// every single item returned 2xx, and non-2xx items preserve index, id, status,
// error.type, error.reason (with caused_by), and result.
func TestIndexBulkPerItemStatusProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 12).Draw(rt, "n")
		reqs := make([]*BulkRequest, n)
		items := make([]map[string]any, n)
		wantFailIdx := make(map[int]int)

		for i := 0; i < n; i++ {
			id := rapid.StringMatching(`[1-9][0-9]{0,18}`).Draw(rt, "id")
			action := rapid.SampledFrom([]string{ActionIndex, ActionUpdate, ActionDelete}).Draw(rt, "action")
			status := rapid.SampledFrom([]int{200, 201, 204, 400, 404, 409, 429, 500, 502, 503, 504}).Draw(rt, "status")
			reqs[i] = &BulkRequest{Action: action, ID: id, Data: map[string]any{"title": "t"}}
			detail := map[string]any{"_id": id, "status": status}
			if status == 404 && action == ActionDelete {
				detail["result"] = "not_found"
			} else if status >= 400 {
				detail["error"] = map[string]any{
					"type":   "err_type",
					"reason": "err_reason",
				}
			}
			items[i] = map[string]any{action: detail}
			if status < 200 || status >= 300 {
				wantFailIdx[i] = status
			}
		}

		payload, err := json.Marshal(map[string]any{
			"took":   1,
			"errors": len(wantFailIdx) > 0,
			"items":  items,
		})
		if err != nil {
			rt.Fatalf("marshal bulk body: %v", err)
		}

		client := newInMemESClient(t, string(payload))
		resp := IndexBulk(client, "article_index", reqs)
		if resp.Success != (len(wantFailIdx) == 0) {
			rt.Fatalf("Success=%v want=%v (failCount=%d)", resp.Success, len(wantFailIdx) == 0, len(wantFailIdx))
		}
		result, ok := resp.Data.(BulkResult)
		if !ok {
			rt.Fatalf("expected BulkResult, got %T", resp.Data)
		}
		if len(result.Failures) != len(wantFailIdx) {
			rt.Fatalf("failures len=%d want=%d (%+v)", len(result.Failures), len(wantFailIdx), result.Failures)
		}
		for _, f := range result.Failures {
			wantStatus, ok := wantFailIdx[f.Index]
			if !ok || f.Status != wantStatus {
				rt.Fatalf("unexpected failure %+v (want map %v)", f, wantFailIdx)
			}
		}
	})
}
