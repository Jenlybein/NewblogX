package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	mediahttp "myblogx/internal/media/adapter/http"
	mediaapp "myblogx/internal/media/app"
	mediaapptest "myblogx/internal/media/apptest"
	"myblogx/internal/media/domain"
	"myblogx/utils/jwts"
)

type uploadTestStorage struct {
	mediaapptest.Storage
	hash       string
	suggestion string
	censorErr  error
}

func (s *uploadTestStorage) Stat(_, _ string) (domain.ObjectInfo, error) {
	return domain.ObjectInfo{Hash: s.hash, Size: 1}, nil
}

func (s *uploadTestStorage) ImageInfo(_ string) (domain.ImageInfo, error) {
	return domain.ImageInfo{Format: "png", Width: 1600, Height: 900, Size: 1}, nil
}

func (s *uploadTestStorage) Censor(_ context.Context, _, _ string) (string, error) {
	return s.suggestion, s.censorErr
}

type testEnvelope[T any] struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data T      `json:"data"`
}

func newUploadTestEnv(storage *uploadTestStorage, cfg domain.Config) (*gin.Engine, *mediaapptest.Repo) {
	gin.SetMode(gin.TestMode)
	repo := mediaapptest.NewRepo()
	svc := mediaapp.New(
		repo,
		mediaapptest.NewTaskStore(),
		mediaapptest.NewAuditStore(),
		storage,
		&mediaapptest.IDs{},
		mediaapptest.Clock{},
		nil,
		func() domain.Config { return cfg },
	)
	handler := mediahttp.NewHandler(svc, nil)

	engine := gin.New()
	auth := func(c *gin.Context) {
		c.Set("claims", &jwts.MyClaims{Claims: jwts.Claims{
			UserID:    ctype.NewID(1),
			SessionID: ctype.NewID(1),
			Role:      enum.RoleUser,
		}})
	}
	engine.POST("/images/upload-tasks", auth, handler.CreateUploadTask)
	engine.POST("/images/upload-tasks/complete", auth, handler.CompleteUploadTask)
	engine.GET("/images/upload-tasks/:id", auth, handler.UploadTaskStatus)
	engine.POST("/images/qiniu/callback", handler.QiniuCallback)
	engine.POST("/images/qiniu/audit/callback", handler.QiniuAuditCallback)
	return engine, repo
}

func baseUploadCfg() domain.Config {
	return domain.Config{
		Enabled:          true,
		Bucket:           "bucket",
		Prefix:           "myblogx",
		Region:           "z0",
		SizeMB:           5,
		ExpirySeconds:    3600,
		CallbackURL:      "https://example.com/api/images/qiniu/callback",
		Whitelist:        []string{"png"},
		AuditEnabled:     true,
		AuditGateEnabled: true,
		AuditAutoDelete:  true,
	}
}

func doJSON[T any](t *testing.T, engine *gin.Engine, method, path string, body any) testEnvelope[T] {
	t.Helper()
	var reader *strings.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = strings.NewReader(string(raw))
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)

	var env testEnvelope[T]
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal response: %v (raw=%s)", err, rec.Body.String())
	}
	return env
}

func TestCreateUploadTask_InstantHitRespectsAuditStatus(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		status     domain.Status
		wantAudit  string
		wantHasURL bool
	}{
		{"pass返回URL", domain.StatusPass, "pass", true},
		{"pending隐藏URL", domain.StatusPending, "pending", false},
		{"block隐藏URL", domain.StatusBlocked, "block", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			storage := &uploadTestStorage{hash: "hash-hit"}
			engine, repo := newUploadTestEnv(storage, baseUploadCfg())

			img := domain.Image{
				UserID:    ctype.NewID(1),
				Provider:  domain.ProviderQiniu,
				Bucket:    "bucket",
				ObjectKey: "myblogx/images/20261130/hash-hit",
				URL:       "https://example.com/myblogx/images/20261130/hash-hit",
				Hash:      "hash-hit",
				Status:    tc.status,
			}
			if err := repo.Create(context.Background(), &img); err != nil {
				t.Fatalf("seed image: %v", err)
			}

			got := doJSON[mediahttp.CreateTaskResponse](t, engine, http.MethodPost, "/images/upload-tasks", map[string]any{
				"file_name": "a.png",
				"size":      1,
				"mime_type": "image/png",
				"hash":      "hash-hit",
			})
			if got.Code != 0 {
				t.Fatalf("unexpected code=%d msg=%s", got.Code, got.Msg)
			}
			if !got.Data.SkipUpload || got.Data.Status != "ready" {
				t.Fatalf("expected skip_upload=true & status=ready, got %+v", got.Data)
			}
			if got.Data.AuditStatus != tc.wantAudit {
				t.Fatalf("audit_status=%q want %q", got.Data.AuditStatus, tc.wantAudit)
			}
			if (got.Data.URL != "") != tc.wantHasURL {
				t.Fatalf("url=%q wantHasURL=%v", got.Data.URL, tc.wantHasURL)
			}
		})
	}
}

func TestCompleteUploadTaskAndUploadTaskStatus(t *testing.T) {
	t.Parallel()

	storage := &uploadTestStorage{hash: "hash-complete", suggestion: "pass"}
	engine, _ := newUploadTestEnv(storage, baseUploadCfg())

	created := doJSON[mediahttp.CreateTaskResponse](t, engine, http.MethodPost, "/images/upload-tasks", map[string]any{
		"file_name": "a.png",
		"size":      1,
		"mime_type": "image/png",
		"hash":      "hash-complete",
	})
	if created.Code != 0 || created.Data.SkipUpload {
		t.Fatalf("create failed: %+v", created)
	}

	completed := doJSON[mediahttp.CompleteTaskResponse](t, engine, http.MethodPost, "/images/upload-tasks/complete", map[string]any{
		"upload_id":  created.Data.UploadID,
		"object_key": created.Data.ObjectKey,
	})
	if completed.Code != 0 {
		t.Fatalf("complete failed: %+v", completed)
	}
	if completed.Data.Status != "ready" || completed.Data.AuditStatus != "pass" || completed.Data.URL == "" {
		t.Fatalf("unexpected complete response: %+v", completed.Data)
	}

	polled := doJSON[mediahttp.TaskStatusResponse](t, engine, http.MethodGet, "/images/upload-tasks/"+string(created.Data.UploadID), nil)
	if polled.Code != 0 {
		t.Fatalf("status failed: %+v", polled)
	}
	if polled.Data.Status != "ready" || polled.Data.AuditStatus != "pass" || polled.Data.URL != completed.Data.URL {
		t.Fatalf("unexpected status response: %+v", polled.Data)
	}
}

func TestQiniuCallbackAndQiniuAuditCallback(t *testing.T) {
	t.Parallel()

	storage := &uploadTestStorage{hash: "hash-cb", censorErr: context.DeadlineExceeded}
	engine, repo := newUploadTestEnv(storage, baseUploadCfg())

	created := doJSON[mediahttp.CreateTaskResponse](t, engine, http.MethodPost, "/images/upload-tasks", map[string]any{
		"file_name": "cb.png",
		"size":      1,
		"mime_type": "image/png",
		"hash":      "hash-cb",
	})
	if created.Code != 0 {
		t.Fatalf("create failed: %+v", created)
	}

	cb := doJSON[mediahttp.CompleteTaskResponse](t, engine, http.MethodPost, "/images/qiniu/callback", map[string]any{
		"key":    created.Data.ObjectKey,
		"hash":   "hash-cb",
		"bucket": "bucket",
		"fsize":  1,
	})
	if cb.Code != 0 {
		t.Fatalf("qiniu callback failed: %+v", cb)
	}
	if cb.Data.Status != "ready" || cb.Data.AuditStatus != "pending" || cb.Data.URL != "" {
		t.Fatalf("pending image must hide URL on callback: %+v", cb.Data)
	}

	auditResp := doJSON[map[string]any](t, engine, http.MethodPost, "/images/qiniu/audit/callback", map[string]any{
		"inputKey": created.Data.ObjectKey,
		"result": map[string]any{
			"result": map[string]any{"suggestion": "pass"},
		},
	})
	if auditResp.Code != 0 {
		t.Fatalf("audit callback failed: %+v", auditResp)
	}

	img, ok, _ := repo.FindByObjectKey(context.Background(), created.Data.ObjectKey)
	if !ok || img.Status != domain.StatusPass {
		t.Fatalf("expected image status=pass after audit callback, got ok=%v status=%s", ok, img.Status)
	}

	polled := doJSON[mediahttp.TaskStatusResponse](t, engine, http.MethodGet, "/images/upload-tasks/"+string(created.Data.UploadID), nil)
	if polled.Data.AuditStatus != "pass" || polled.Data.URL == "" {
		t.Fatalf("expected visible URL after audit pass, got %+v", polled.Data)
	}
}
