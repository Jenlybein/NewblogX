package http_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	mediahttp "myblogx/internal/media/adapter/http"
	"myblogx/internal/media/domain"
	"myblogx/internal/testkit/proptest"
)

// TestRemoveRequestSnowflakeIDsProperty verifies BUG-110:
// RemoveRequest.IDList accepts arbitrary JSON string slices including snowflake
// IDs above JS Number.MAX_SAFE_INTEGER (2^53-1) up to math.MaxUint64 without
// binding failure or precision loss.
func TestRemoveRequestSnowflakeIDsProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 16).Draw(rt, "n")
		want := make([]ctype.ID, n)
		raw := make([]string, n)
		for i := 0; i < n; i++ {
			v := rapid.OneOf(
				rapid.Uint64Range(1, 1000),
				rapid.Uint64Range((1<<53)+1, math.MaxInt64),
				rapid.Just(uint64(math.MaxUint64)),
			).Draw(rt, "v")
			want[i] = ctype.NewID(v)
			raw[i] = want[i].String()
		}

		body, err := json.Marshal(map[string]any{"id_list": raw})
		if err != nil {
			rt.Fatalf("marshal id_list: %v", err)
		}
		var req mediahttp.RemoveRequest
		if err := json.Unmarshal(body, &req); err != nil {
			rt.Fatalf("unmarshal RemoveRequest(%s) failed: %v", body, err)
		}
		if len(req.IDList) != len(want) {
			rt.Fatalf("IDList len=%d want=%d", len(req.IDList), len(want))
		}
		for i := range want {
			if req.IDList[i] != want[i] || req.IDList[i].Uint64() != want[i].Uint64() {
				rt.Fatalf("IDList[%d] got=%q want=%q", i, req.IDList[i], want[i])
			}
		}
	})
}

// TestCreateUploadTaskInstantHitAllStatusesProperty verifies BUG-115:
// across all 7 domain.Status values (unknown, pending, pass, review, block,
// deleted, orphaned), an instant-hit upload task populates AuditStatus from the
// image's status, keeps task Status separated (never leaking image status into
// task Status), and exposes URL strictly when status.Displayable() is true.
func TestCreateUploadTaskInstantHitAllStatusesProperty(t *testing.T) {
	allStatuses := []domain.Status{
		domain.StatusUnknown,
		domain.StatusPending,
		domain.StatusPass,
		domain.StatusReviewing,
		domain.StatusBlocked,
		domain.StatusDeleted,
		domain.StatusOrphaned,
	}
	proptest.Check(t, func(rt *rapid.T) {
		st := rapid.SampledFrom(allStatuses).Draw(rt, "status")
		hash := rapid.StringMatching(`hash-[a-f0-9]{8}`).Draw(rt, "hash")

		storage := &uploadTestStorage{hash: hash}
		engine, repo := newUploadTestEnv(storage, baseUploadCfg())

		img := domain.Image{
			UserID:    ctype.NewID(1),
			Provider:  domain.ProviderQiniu,
			Bucket:    "bucket",
			ObjectKey: "myblogx/images/20261130/" + hash,
			URL:       "https://example.com/myblogx/images/20261130/" + hash,
			Hash:      hash,
			Status:    st,
		}
		if err := repo.Create(context.Background(), &img); err != nil {
			rt.Fatalf("seed image: %v", err)
		}

		resp := doJSON[mediahttp.CreateTaskResponse](t, engine, http.MethodPost, "/images/upload-tasks", map[string]any{
			"file_name": "a.png",
			"size":      1,
			"mime_type": "image/png",
			"hash":      hash,
		})
		if resp.Code != 0 {
			rt.Fatalf("status=%s unexpected code=%d msg=%s", st, resp.Code, resp.Msg)
		}
		if !resp.Data.SkipUpload {
			// Deleted/orphaned images may force fresh upload instead of instant hit;
			// either way they must never return a blocked/deleted URL.
			if resp.Data.URL != "" {
				rt.Fatalf("status=%s non-skip response leaked URL %q", st, resp.Data.URL)
			}
			return
		}
		if resp.Data.Status != "ready" {
			rt.Fatalf("status=%s task status must be ready, got %q", st, resp.Data.Status)
		}
		if resp.Data.AuditStatus != st.String() {
			rt.Fatalf("status=%s audit_status=%q want %q", st, resp.Data.AuditStatus, st.String())
		}
		if (resp.Data.URL != "") != st.Displayable() {
			rt.Fatalf("status=%s url=%q displayable=%v mismatch", st, resp.Data.URL, st.Displayable())
		}
	})
}
