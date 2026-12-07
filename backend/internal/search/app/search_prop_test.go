package app_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/elastic/go-elasticsearch/v7"
	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/search/app"
	"myblogx/internal/search/domain"
	"myblogx/internal/testkit/proptest"
)

type captureESTripper struct {
	lastBody map[string]any
	respJSON []byte
}

func (c *captureESTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL != nil && req.URL.Path == "/" {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}, "X-Elastic-Product": []string{"Elasticsearch"}},
			Body:       io.NopCloser(bytes.NewReader([]byte(`{"version":{"number":"7.17.10"}}`))),
			Request:    req,
		}, nil
	}
	c.lastBody = nil
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		_ = req.Body.Close()
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &c.lastBody); err != nil {
				return nil, err
			}
		}
	}
	body := c.respJSON
	if len(body) == 0 {
		body = []byte(`{"hits":{"total":{"value":0},"hits":[]}}`)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}, "X-Elastic-Product": []string{"Elasticsearch"}},
		Body:       io.NopCloser(bytes.NewReader(body)),
		Request:    req,
	}, nil
}

func newStubESClient(t testing.TB, rt http.RoundTripper) *elasticsearch.Client {
	t.Helper()
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{"http://es.stub.local"},
		Transport: rt,
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	return client
}

func validReqAndViewer(rt *rapid.T) (domain.Request, *domain.Viewer) {
	reqType := int8(rapid.IntRange(1, 5).Draw(rt, "type"))
	sortMode := int8(rapid.IntRange(1, 6).Draw(rt, "sort"))
	onlyAdmin := rapid.Bool().Draw(rt, "onlyAdmin")
	authorID := ctype.NewID(rapid.Uint64Range(1, 999999).Draw(rt, "authorNum"))
	viewer := &domain.Viewer{ID: authorID, Admin: reqType == 5 || rapid.Bool().Draw(rt, "viewerAdmin")}
	req := domain.Request{
		Type:             reqType,
		Sort:             sortMode,
		OnlyAdminAuthors: onlyAdmin,
	}
	if reqType == 3 {
		req.AuthorID = authorID
	}
	if reqType == 4 || reqType == 5 {
		req.Status = rapid.SampledFrom([]domain.ArticleStatus{
			0, domain.StatusDraft, domain.StatusExamining, domain.StatusPublished, domain.StatusRejected,
		}).Draw(rt, "status")
	}
	return req, viewer
}

func extractMustSlice(body map[string]any) ([]any, bool) {
	q, ok := body["query"].(map[string]any)
	if !ok {
		return nil, false
	}
	fs, ok := q["function_score"].(map[string]any)
	if !ok {
		return nil, false
	}
	inner, ok := fs["query"].(map[string]any)
	if !ok {
		return nil, false
	}
	b, ok := inner["bool"].(map[string]any)
	if !ok {
		return nil, false
	}
	must, ok := b["must"].([]any)
	return must, ok
}

// TestVisibilityStatusAliasesKernelEnum is a gate canary for BUG-054:
// domain.VisibilityStatus must remain a type alias for enum.ArticleVisibilityStatus so OpenAPI
// never narrows visibility_status back to a single-value enum ("visible").
func TestVisibilityStatusAliasesKernelEnum(t *testing.T) {
	t.Parallel()
	var a domain.VisibilityStatus = enum.ArticleVisibilityAdminHidden
	var b enum.ArticleVisibilityStatus = a
	if reflect.TypeOf(a) != reflect.TypeOf(b) {
		t.Fatalf("domain.VisibilityStatus drifted from alias: %v vs %v", reflect.TypeOf(a), reflect.TypeOf(b))
	}
	all := []domain.VisibilityStatus{
		enum.ArticleVisibilityVisible,
		enum.ArticleVisibilityUserHidden,
		enum.ArticleVisibilityAdminHidden,
		enum.ArticleVisibilityPendingReview,
	}
	if len(all) < 4 {
		t.Fatalf("expected full kernel visibility enum")
	}
}

// TestSearchSourceWhitelistMatchesExtractedFieldsProperty verifies BUG-055:
// across every valid search type (1..5), sort mode (1..6), and keyword state, the ES _source
// whitelist includes every active card projection field (including cover, author, author_is_admin,
// category, tags, visibility_status, counters) and faithfully round-trips them through app.Search.
// Note: cover `crop` was intentionally retired in commit 9a3dbead ("封面定形化").
func TestSearchSourceWhitelistMatchesExtractedFieldsProperty(t *testing.T) {
	requiredFields := []string{
		"id", "created_at", "updated_at", "title", "abstract", "cover",
		"view_count", "digg_count", "comment_count", "favor_count",
		"comments_toggle", "publish_status", "visibility_status",
		"tags", "author_id", "author", "author_is_admin", "category_id", "category",
	}

	proptest.Check(t, func(rt *rapid.T) {
		req, viewer := validReqAndViewer(rt)
		req.Key = rapid.SampledFrom([]string{"", "   ", "golang", "JellyBin", "架构设计"}).Draw(rt, "key")
		req.IncludeContentParts = rapid.Bool().Draw(rt, "includeParts")

		coverURL := "https://image.example.com/cover/" + rapid.StringMatching(`[a-z0-9]{4,10}`).Draw(rt, "coverSlug") + ".webp"
		artID := ctype.NewID(rapid.Uint64Range(100, 9999999).Draw(rt, "artNum"))
		nick := "作者_" + rapid.StringMatching(`[a-zA-Z0-9]{2,8}`).Draw(rt, "nick")
		vis := rapid.SampledFrom([]enum.ArticleVisibilityStatus{
			enum.ArticleVisibilityVisible,
			enum.ArticleVisibilityUserHidden,
			enum.ArticleVisibilityAdminHidden,
			enum.ArticleVisibilityPendingReview,
		}).Draw(rt, "vis")
		isAdmin := rapid.Bool().Draw(rt, "isAdmin")

		esResp, err := json.Marshal(map[string]any{
			"hits": map[string]any{
				"total": map[string]any{"value": 1},
				"hits": []any{
					map[string]any{
						"_score": 2.5,
						"_source": map[string]any{
							"id":                artID.String(),
							"title":             "测试标题",
							"abstract":          "测试摘要",
							"cover":             coverURL,
							"author_id":         viewer.ID.String(),
							"author":            map[string]any{"id": viewer.ID.String(), "nickname": nick, "avatar": "/a.png"},
							"author_is_admin":   isAdmin,
							"visibility_status": string(vis),
							"publish_status":    int(domain.StatusPublished),
							"view_count":        11,
							"digg_count":        3,
							"comment_count":     2,
							"favor_count":       4,
							"comments_toggle":   true,
						},
					},
				},
			},
		})
		if err != nil {
			rt.Fatalf("marshal stub ES response: %v", err)
		}

		stub := &captureESTripper{respJSON: esResp}
		client := newStubESClient(t, stub)

		resp, err := app.Search(req, viewer, nil, nil, client, "test_articles")
		if err != nil {
			rt.Fatalf("Search failed: %v", err)
		}

		rawSrc, ok := stub.lastBody["_source"].([]any)
		if !ok {
			rt.Fatalf("missing _source array in ES body: %#v", stub.lastBody)
		}
		srcFields := make([]string, 0, len(rawSrc))
		for _, v := range rawSrc {
			if s, ok := v.(string); ok {
				srcFields = append(srcFields, s)
			}
		}
		for _, want := range requiredFields {
			if !slices.Contains(srcFields, want) {
				rt.Fatalf("_source whitelist missing %q (type=%d sort=%d key=%q): %v", want, req.Type, req.Sort, req.Key, srcFields)
			}
		}
		if strings.TrimSpace(req.Key) != "" {
			if !slices.Contains(srcFields, "content_head") {
				rt.Fatalf("_source missing keyword field %q for key=%q", "content_head", req.Key)
			}
			hasParts := slices.Contains(srcFields, "content_parts")
			if req.IncludeContentParts && !hasParts {
				rt.Fatalf("_source missing content_parts when IncludeContentParts=true for key=%q", req.Key)
			}
			if !req.IncludeContentParts && hasParts {
				rt.Fatalf("_source must omit content_parts when IncludeContentParts=false for key=%q", req.Key)
			}
		}

		if len(resp.List) != 1 {
			rt.Fatalf("expected 1 hit, got %d", len(resp.List))
		}
		item := resp.List[0]
		if item.ID != artID || item.Cover != coverURL || item.Author.Nickname != nick || item.VisibilityStatus != vis || item.AuthorIsAdmin != isAdmin {
			rt.Fatalf("extracted item mismatch: got=%+v", item)
		}
	})
}

// TestSearchKeywordMatchesAuthorNicknameProperty verifies BUG-056 (#363):
// any non-whitespace search keyword emits multi_match including author.nickname alongside title,
// abstract, and content_parts.content; whitespace-only keywords emit match_all.
func TestSearchKeywordMatchesAuthorNicknameProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		req, viewer := validReqAndViewer(rt)
		rawKey := rapid.OneOf(
			rapid.SampledFrom([]string{"", "   ", "\t\n"}),
			rapid.StringMatching(` ?[a-zA-Z0-9\p{Han}]{1,12} ?`),
		).Draw(rt, "key")
		req.Key = rawKey

		stub := &captureESTripper{}
		client := newStubESClient(t, stub)
		if _, err := app.Search(req, viewer, nil, nil, client, "test_articles"); err != nil {
			rt.Fatalf("Search failed: %v", err)
		}

		must, ok := extractMustSlice(stub.lastBody)
		if !ok || len(must) != 1 {
			rt.Fatalf("unexpected must clause: %#v", stub.lastBody)
		}
		clause, _ := must[0].(map[string]any)
		trimmed := strings.TrimSpace(rawKey)
		if trimmed == "" {
			if _, ok := clause["match_all"]; !ok {
				rt.Fatalf("empty key should emit match_all, got %#v", clause)
			}
			return
		}
		mm, ok := clause["multi_match"].(map[string]any)
		if !ok {
			rt.Fatalf("non-empty key %q should emit multi_match, got %#v", trimmed, clause)
		}
		if mm["query"] != trimmed {
			rt.Fatalf("multi_match.query: want=%q got=%#v", trimmed, mm["query"])
		}
		rawFields, _ := mm["fields"].([]any)
		fields := make([]string, 0, len(rawFields))
		for _, f := range rawFields {
			if s, ok := f.(string); ok {
				fields = append(fields, s)
			}
		}
		for _, want := range []string{"title", "abstract", "content_parts.content", "author.nickname"} {
			if !slices.Contains(fields, want) {
				rt.Fatalf("multi_match.fields missing %q for type=%d key=%q: %v", want, req.Type, trimmed, fields)
			}
		}
	})
}

// TestSearchHighlightContractProperty verifies BUG-057 (#383):
// non-empty keywords request <em>/</em> highlights across title, abstract, and content_parts.content,
// and highlight extraction enforces abstract > content_head > content_parts.content precedence.
func TestSearchHighlightContractProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		req, viewer := validReqAndViewer(rt)
		kw := rapid.StringMatching(`[a-zA-Z]{2,8}`).Draw(rt, "kw")
		req.Key = kw

		hlTitle := rapid.Bool().Draw(rt, "hlTitle")
		hlAbstract := rapid.Bool().Draw(rt, "hlAbstract")
		hlHead := rapid.Bool().Draw(rt, "hlHead")
		hlPart := rapid.Bool().Draw(rt, "hlPart")

		hlMap := map[string]any{}
		if hlTitle {
			hlMap["title"] = []any{"T <em>" + kw + "</em>"}
		}
		if hlAbstract {
			hlMap["abstract"] = []any{"ABS <em>" + kw + "</em>"}
		}
		if hlHead {
			hlMap["content_head"] = []any{"HEAD <em>" + kw + "</em>"}
		}
		if hlPart {
			hlMap["content_parts.content"] = []any{"PART <em>" + kw + "</em>"}
		}

		esResp, err := json.Marshal(map[string]any{
			"hits": map[string]any{
				"total": map[string]any{"value": 1},
				"hits": []any{
					map[string]any{
						"_score":    1.0,
						"_source":   map[string]any{"id": "1001", "title": "raw", "abstract": "raw"},
						"highlight": hlMap,
					},
				},
			},
		})
		if err != nil {
			rt.Fatalf("marshal: %v", err)
		}

		stub := &captureESTripper{respJSON: esResp}
		client := newStubESClient(t, stub)
		resp, err := app.Search(req, viewer, nil, nil, client, "test_articles")
		if err != nil {
			rt.Fatalf("Search failed: %v", err)
		}

		hlReq, _ := stub.lastBody["highlight"].(map[string]any)
		preTags, _ := hlReq["pre_tags"].([]any)
		postTags, _ := hlReq["post_tags"].([]any)
		if len(preTags) != 1 || preTags[0] != "<em>" || len(postTags) != 1 || postTags[0] != "</em>" {
			rt.Fatalf("unexpected highlight tags: %#v", hlReq)
		}
		fieldsMap, _ := hlReq["fields"].(map[string]any)
		for _, want := range []string{"title", "abstract", "content_parts.content"} {
			if _, ok := fieldsMap[want]; !ok {
				rt.Fatalf("highlight.fields missing %q: %#v", want, fieldsMap)
			}
		}

		item := resp.List[0]
		wantAny := hlTitle || hlAbstract || hlHead || hlPart
		if !wantAny {
			if item.Highlight != nil {
				rt.Fatalf("expected nil Highlight when ES returns none, got %+v", item.Highlight)
			}
			return
		}
		if item.Highlight == nil {
			rt.Fatalf("expected non-nil Highlight when fragments exist")
		}
		if hlTitle && item.Highlight.Title != "T <em>"+kw+"</em>" {
			rt.Fatalf("highlight.Title mismatch: %q", item.Highlight.Title)
		}
		wantAbs := ""
		switch {
		case hlAbstract:
			wantAbs = "ABS <em>" + kw + "</em>"
		case hlHead:
			wantAbs = "HEAD <em>" + kw + "</em>"
		case hlPart:
			wantAbs = "PART <em>" + kw + "</em>"
		}
		if item.Highlight.Abstract != wantAbs {
			rt.Fatalf("highlight.Abstract precedence mismatch: want=%q got=%q", wantAbs, item.Highlight.Abstract)
		}
	})
}
