package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v7"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/search/domain"
	"myblogx/utils/markdown"
)

type benchCounterReader struct {
	totalIDs atomic.Int64
}

func (r *benchCounterReader) Batch(ids []ctype.ID) domain.Counts {
	r.totalIDs.Add(int64(len(ids)))
	out := domain.Counts{
		View:    make(map[ctype.ID]int, len(ids)),
		Digg:    make(map[ctype.ID]int, len(ids)),
		Favor:   make(map[ctype.ID]int, len(ids)),
		Comment: make(map[ctype.ID]int, len(ids)),
	}
	for _, id := range ids {
		out.View[id] = 3
		out.Digg[id] = 1
	}
	return out
}

func buildBenchESHits(n int, includeContentParts bool) []byte {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).Format(time.RFC3339)
	parts := make([]markdown.ContentPart, 0, 10)
	for p := 0; p < 10; p++ {
		parts = append(parts, markdown.ContentPart{
			Order:   p,
			Level:   2,
			Title:   "性能剖析与调优章节",
			Path:    []string{"总纲", "性能剖析与调优章节"},
			Content: strings.Repeat("这是 ES 索引里的分段正文内容，用于全文检索与 AI 问答引用。", 8),
		})
	}

	hits := make([]map[string]any, 0, n)
	for i := 1; i <= n; i++ {
		id := ctype.NewID(uint64(1000 + i)).String()
		src := map[string]any{
			"id":                id,
			"created_at":        now,
			"updated_at":        now,
			"title":             "Go 后端搜索读路径基准测试文章",
			"abstract":          "评估 ES _source 字段裁剪与 has_more 截断顺序对延迟与分配的影响。",
			"content_head":      "这是文章正文前 150 字预览文本，用于列表展示与摘要兜底。",
			"cover":             "https://image.example.com/myblogx/images/20261201/cover.png",
			"view_count":        120 + i,
			"digg_count":        15 + i,
			"comment_count":     5,
			"favor_count":       9,
			"comments_toggle":   true,
			"publish_status":    3,
			"visibility_status": "visible",
			"author_id":         "101",
			"author":            map[string]any{"id": "101", "nickname": "作者", "avatar": "/avatar.png"},
			"author_is_admin":   true,
			"category_id":       "201",
			"category":          map[string]any{"id": "201", "title": "后端"},
			"tags":              []map[string]any{{"id": "1", "title": "Go"}, {"id": "2", "title": "ES"}},
		}
		if includeContentParts {
			src["content_parts"] = parts
		}
		hits = append(hits, map[string]any{
			"_score":  12.5 - float64(i)*0.1,
			"_source": src,
			"highlight": map[string]any{
				"title":                 []string{"<em>Go</em> 后端搜索读路径基准测试文章"},
				"content_parts.content": []string{"这是 ES 索引里的 <em>Go</em> 分段高亮摘要"},
			},
		})
	}
	payload := map[string]any{
		"hits": map[string]any{
			"total": map[string]any{"value": 100},
			"hits":  hits,
		},
	}
	raw, _ := json.Marshal(payload)
	return raw
}

func BenchmarkSearchRegular_20HitsHasMore(b *testing.B) {
	withParts := buildBenchESHits(21, true)
	withoutParts := buildBenchESHits(21, false)
	var respBytes atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Source []string `json:"_source"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		wantParts := false
		for _, field := range body.Source {
			if field == "content_parts" {
				wantParts = true
				break
			}
		}
		payload := withoutParts
		if wantParts {
			payload = withParts
		}
		respBytes.Add(int64(len(payload)))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	esClient, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{srv.URL},
	})
	if err != nil {
		b.Fatalf("NewClient failed: %v", err)
	}

	counters := &benchCounterReader{}
	req := domain.Request{
		PageInfo: domain.PageInfo{Page: 1, Limit: 20},
		Type:     1,
		Sort:     1,
		PageMode: domain.PageModeHasMore,
		Key:      "Go 搜索",
	}

	// Warmup
	res, err := Search(req, nil, nil, counters, esClient, "article_index")
	if err != nil || len(res.List) != 20 || !res.Pagination.HasMore {
		b.Fatalf("warmup Search failed: err=%v len=%d hasMore=%v", err, len(res.List), res.Pagination.HasMore)
	}

	bytesBefore := respBytes.Load()
	idsBefore := counters.totalIDs.Load()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := Search(req, nil, nil, counters, esClient, "article_index")
		if err != nil || len(out.List) != 20 {
			b.Fatalf("Search failed: err=%v len=%d", err, len(out.List))
		}
	}
	b.StopTimer()

	b.ReportMetric(float64(respBytes.Load()-bytesBefore)/float64(b.N), "es-resp-bytes/op")
	b.ReportMetric(float64(counters.totalIDs.Load()-idsBefore)/float64(b.N), "counter-ids/op")
}
