package http_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	articlehttp "myblogx/internal/article/adapter/http"
	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/taxonomy"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/imagedisplay"
)

type countingDisplayPolicy struct {
	visible map[string]bool
	ids     map[string]ctype.ID
	calls   atomic.Int64
}

func (p *countingDisplayPolicy) Visible(_ context.Context, urls []string) (map[string]bool, error) {
	p.calls.Add(1)
	out := make(map[string]bool, len(urls))
	for _, u := range urls {
		if ok, exists := p.visible[u]; exists {
			out[u] = ok
		}
	}
	return out, nil
}

func (p *countingDisplayPolicy) MetaByURL(_ context.Context, urls []string) (map[string]imagedisplay.ImageMeta, error) {
	p.calls.Add(1)
	out := make(map[string]imagedisplay.ImageMeta, len(urls))
	for _, u := range urls {
		vis, hasVis := p.visible[u]
		id, hasID := p.ids[u]
		if hasVis || hasID {
			out[u] = imagedisplay.ImageMeta{ID: id, Visible: vis}
		}
	}
	return out, nil
}

func (p *countingDisplayPolicy) Sign(keyWithStyle string) string { return keyWithStyle }

type countingImageResolver struct {
	byURL map[string]ctype.ID
	calls atomic.Int64
}

func (r *countingImageResolver) FindImageIDByURL(_ context.Context, url string) (*ctype.ID, error) {
	r.calls.Add(1)
	if id, ok := r.byURL[url]; ok {
		cp := id
		return &cp, nil
	}
	return nil, nil
}

func (r *countingImageResolver) FindImageIDsByURLs(_ context.Context, urls []string) (map[string]ctype.ID, error) {
	r.calls.Add(1)
	out := make(map[string]ctype.ID, len(urls))
	for _, u := range urls {
		if id, ok := r.byURL[u]; ok {
			out[u] = id
		}
	}
	return out, nil
}

func (r *countingImageResolver) ResolveImageURLByID(_ context.Context, _ ctype.ID) (string, error) {
	return "", nil
}

func BenchmarkHandlerDetail_WithInlineImages(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)

	const (
		mediaBase = "https://image.example.com"
		coverURL  = mediaBase + "/myblogx/images/20261201/cover"
		avatarURL = mediaBase + "/myblogx/images/20261201/avatar"
		img1URL   = mediaBase + "/myblogx/images/20261201/body1"
		img2URL   = mediaBase + "/myblogx/images/20261201/body2"
		img3URL   = mediaBase + "/myblogx/images/20261201/body3"
		img4URL   = mediaBase + "/myblogx/images/20261201/body4"
	)

	content := "<p>架构说明</p>" +
		`<img src="` + img1URL + `" alt="1"><p>段落一</p>` +
		`<img src="` + img2URL + `" alt="2"><p>段落二</p>` +
		`<img src="` + img3URL + `" alt="3"><p>段落三</p>` +
		`<img src="` + img4URL + `" alt="4"><p>收尾</p>`

	repos := apptest.NewRepos()
	tx := apptest.NewTx(repos)
	authorID := ctype.NewID(101)
	catID := ctype.NewID(201)
	tagID := ctype.NewID(301)
	articleID := ctype.NewID(1001)

	repos.FakeUsers().Seed(app.AuthorView{
		ID:       authorID,
		Nickname: "作者",
		Username: "author",
		Avatar:   avatarURL,
		Admin:    true,
	})
	repos.FakeCategories().Seed(taxonomy.RestoreCategory(catID, authorID, "后端"))
	repos.FakeTags().Seed(taxonomy.RestoreTag(taxonomy.RestoreTagParams{ID: tagID, Title: "Go", Enabled: true}))
	repos.FakeArticles().Seed(domain.Restore(domain.RestoreParams{
		ID:             articleID,
		AuthorID:       authorID,
		Title:          "文章详情基准",
		Abstract:       "摘要",
		Content:        content,
		Cover:          coverURL,
		CategoryID:     &catID,
		Tags:           []domain.TagID{tagID},
		Status:         domain.StatusPublished,
		Visibility:     domain.VisibilityVisible,
		CommentsToggle: true,
		CreatedAt:      apptest.DefaultTime,
		UpdatedAt:      apptest.DefaultTime,
	}))

	policy := &countingDisplayPolicy{
		visible: map[string]bool{
			coverURL: true, avatarURL: true,
			img1URL: true, img2URL: true, img3URL: true, img4URL: true,
		},
		ids: map[string]ctype.ID{
			coverURL:  ctype.NewID(5001),
			avatarURL: ctype.NewID(5002),
		},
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
		byURL: map[string]ctype.ID{
			coverURL:  ctype.NewID(5001),
			avatarURL: ctype.NewID(5002),
		},
	}

	svc := app.New(tx, apptest.NewClock(apptest.DefaultTime), apptest.NewIDGen(9000), nil, nil, nil)
	handler := articlehttp.NewHandler(svc, nil, nil, nil, imgResolver, display)
	engine := gin.New()
	handler.Register(engine.Group("/api"), nil, nil)

	doReq := func() int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/articles/1001", nil)
		engine.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := doReq(); code != http.StatusOK {
		b.Fatalf("warmup status=%d want=200", code)
	}

	policyBefore := policy.calls.Load()
	imgBefore := imgResolver.calls.Load()
	txBefore := tx.Calls()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if code := doReq(); code != http.StatusOK {
			b.Fatalf("status=%d", code)
		}
	}
	b.StopTimer()

	totalLookups := (policy.calls.Load() - policyBefore) + (imgResolver.calls.Load() - imgBefore)
	b.ReportMetric(float64(totalLookups)/float64(b.N), "image-lookups/op")
	b.ReportMetric(float64(tx.Calls()-txBefore)/float64(b.N), "tx-begins/op")
}
