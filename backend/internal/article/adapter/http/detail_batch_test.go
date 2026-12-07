package http_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	articlehttp "myblogx/internal/article/adapter/http"
	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/imagedisplay"
)

// TestDetailMergesImageLookupsIntoSingleBatch 验证文章详情将封面、头像、正文内嵌图的
// 展示派生与图库 ID 反查合并为单次批量查库，且响应字段保持逐字一致。
func TestDetailMergesImageLookupsIntoSingleBatch(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		mediaBase = "https://image.example.com"
		coverURL  = mediaBase + "/myblogx/images/20261201/cover"
		avatarURL = mediaBase + "/myblogx/images/20261201/avatar"
		bodyImg   = mediaBase + "/myblogx/images/20261201/body1"
	)

	repos := apptest.NewRepos()
	tx := apptest.NewTx(repos)
	authorID := ctype.NewID(101)
	articleID := ctype.NewID(1001)

	repos.FakeUsers().Seed(app.AuthorView{
		ID:       authorID,
		Nickname: "作者",
		Username: "author",
		Avatar:   avatarURL,
		Admin:    true,
	})
	repos.FakeArticles().Seed(domain.Restore(domain.RestoreParams{
		ID:             articleID,
		AuthorID:       authorID,
		Title:          "合并查库验证",
		Content:        `<p>正文</p><img src="` + bodyImg + `">`,
		Cover:          coverURL,
		Status:         domain.StatusPublished,
		Visibility:     domain.VisibilityVisible,
		CommentsToggle: true,
		CreatedAt:      apptest.DefaultTime,
		UpdatedAt:      apptest.DefaultTime,
	}))

	policy := &countingDisplayPolicy{
		visible: map[string]bool{coverURL: true, avatarURL: true, bodyImg: true},
		ids:     map[string]ctype.ID{coverURL: ctype.NewID(5001), avatarURL: ctype.NewID(5002)},
	}
	display := imagedisplay.New(func() imagedisplay.Config {
		return imagedisplay.Config{
			MediaBase:   mediaBase,
			Prefix:      "myblogx",
			Delimiter:   "-",
			GateEnabled: true,
			Styles: map[imagedisplay.Purpose]string{
				imagedisplay.PurposeCover:   "cover",
				imagedisplay.PurposeAvatar:  "avatar",
				imagedisplay.PurposeContent: "content",
			},
		}
	}, policy)
	imgResolver := &countingImageResolver{
		byURL: map[string]ctype.ID{coverURL: ctype.NewID(5001), avatarURL: ctype.NewID(5002)},
	}

	svc := app.New(tx, apptest.NewClock(apptest.DefaultTime), apptest.NewIDGen(9000), nil, nil, nil)

	t.Run("public_reader_uses_1_meta_lookup", func(t *testing.T) {
		policy.calls.Store(0)
		imgResolver.calls.Store(0)

		h := articlehttp.NewHandler(svc, nil, nil, nil, imgResolver, display)
		engine := gin.New()
		h.Register(engine.Group("/api"), nil, nil)

		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/articles/1001", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}

		var env struct {
			Data articlehttp.ArticleDetailResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.Cover != coverURL+"-cover" {
			t.Fatalf("cover=%q want %q", env.Data.Cover, coverURL+"-cover")
		}
		if env.Data.AuthorAvatar != avatarURL+"-avatar" {
			t.Fatalf("avatar=%q want %q", env.Data.AuthorAvatar, avatarURL+"-avatar")
		}
		if !strings.Contains(env.Data.ContentDisplay, bodyImg+"-content") {
			t.Fatalf("content_display=%q missing styled body image", env.Data.ContentDisplay)
		}
		if env.Data.CoverImageID == nil || *env.Data.CoverImageID != ctype.NewID(5001) {
			t.Fatalf("cover_image_id=%v want 5001", env.Data.CoverImageID)
		}
		if env.Data.AuthorAvatarImageID == nil || *env.Data.AuthorAvatarImageID != ctype.NewID(5002) {
			t.Fatalf("author_avatar_image_id=%v want 5002", env.Data.AuthorAvatarImageID)
		}
		if got := policy.calls.Load() + imgResolver.calls.Load(); got != 1 {
			t.Fatalf("expected 1 total image lookup, got policy=%d resolver=%d", policy.calls.Load(), imgResolver.calls.Load())
		}
	})

	t.Run("admin_viewer_uses_1_batch_id_lookup", func(t *testing.T) {
		policy.calls.Store(0)
		imgResolver.calls.Store(0)

		adminViewer := func(*gin.Context) domain.Viewer { return domain.AdminUser(authorID) }
		h := articlehttp.NewHandler(svc, nil, nil, adminViewer, imgResolver, display)
		engine := gin.New()
		h.Register(engine.Group("/api"), nil, nil)

		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/articles/1001", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data articlehttp.ArticleDetailResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.CoverImageID == nil || *env.Data.CoverImageID != ctype.NewID(5001) ||
			env.Data.AuthorAvatarImageID == nil || *env.Data.AuthorAvatarImageID != ctype.NewID(5002) {
			t.Fatalf("admin image IDs mismatch: cover=%v avatar=%v", env.Data.CoverImageID, env.Data.AuthorAvatarImageID)
		}
		if policy.calls.Load() != 0 || imgResolver.calls.Load() != 1 {
			t.Fatalf("expected policy=0 resolver=1 batch lookup, got policy=%d resolver=%d", policy.calls.Load(), imgResolver.calls.Load())
		}
	})
}
