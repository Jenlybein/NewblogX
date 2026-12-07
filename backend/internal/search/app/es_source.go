// Package app 的 ES 响应取值层：把 _source 里的任意 JSON 值收敛成强类型。
//
// 从 search.go 拆出来（R6 单文件 800 行）：这一组函数只回答"ES 返回的
// 数字/字符串/时间怎么写进 domain.Item"，与 DSL 编译、请求体组装无关，
// 而后者才是 search.go 的主题。
package app

import (
	"encoding/json"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/search/domain"
	"myblogx/utils/markdown"
)

// ── 强类型 ES 响应结构（跳过 map[string]any 中间层，消除每次搜索数千次 map 分配） ──

type esSearchResponse struct {
	Hits *esHitsEnvelope `json:"hits"`
}

type esHitsEnvelope struct {
	Total esTotalHits `json:"total"`
	Hits  []esRawHit  `json:"hits"`
}

type esTotalHits struct {
	Value int `json:"value"`
}

type esRawHit struct {
	Score     float64             `json:"_score"`
	Source    *esArticleSource    `json:"_source"`
	Highlight map[string][]string `json:"highlight"`
}

type esArticleSource struct {
	ID               ctype.ID          `json:"id"`
	CreatedAt        esFlexTime        `json:"created_at"`
	UpdatedAt        esFlexTime        `json:"updated_at"`
	Title            string            `json:"title"`
	Abstract         string            `json:"abstract"`
	ContentHead      string            `json:"content_head"`
	ContentParts     []esContentPart   `json:"content_parts"`
	Cover            string            `json:"cover"`
	ViewCount        int               `json:"view_count"`
	DiggCount        int               `json:"digg_count"`
	CommentCount     int               `json:"comment_count"`
	FavorCount       int               `json:"favor_count"`
	CommentsToggle   esFlexBool        `json:"comments_toggle"`
	PublishStatus    int               `json:"publish_status"`
	VisibilityStatus string            `json:"visibility_status"`
	Tags             []esTagSource     `json:"tags"`
	AuthorID         ctype.ID          `json:"author_id"`
	Author           *esAuthorSource   `json:"author"`
	AuthorIsAdmin    esFlexBool        `json:"author_is_admin"`
	CategoryID       ctype.ID          `json:"category_id"`
	Category         *esCategorySource `json:"category"`
}

type esContentPart struct {
	Level int      `json:"level"`
	Title string   `json:"title"`
	Path  []string `json:"path"`
}

type esTagSource struct {
	ID    ctype.ID `json:"id"`
	Title string   `json:"title"`
}

type esAuthorSource struct {
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

type esCategorySource struct {
	Title string `json:"title"`
}

// esFlexBool 兼容 ES 布尔与历史 0/1 整数写法。
type esFlexBool bool

func (b *esFlexBool) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		*b = false
		return nil
	}
	var v bool
	if err := json.Unmarshal(data, &v); err == nil {
		*b = esFlexBool(v)
		return nil
	}
	var n float64
	if err := json.Unmarshal(data, &n); err == nil {
		*b = esFlexBool(n != 0)
		return nil
	}
	*b = false
	return nil
}

// esFlexTime 兼容 RFC3339Nano / RFC3339 与空串/null。
type esFlexTime time.Time

func (t *esFlexTime) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" || string(data) == `""` {
		*t = esFlexTime(time.Time{})
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil || s == "" {
		*t = esFlexTime(time.Time{})
		return nil
	}
	if parsed, err := time.Parse(time.RFC3339Nano, s); err == nil {
		*t = esFlexTime(parsed)
		return nil
	}
	if parsed, err := time.Parse(time.RFC3339, s); err == nil {
		*t = esFlexTime(parsed)
		return nil
	}
	*t = esFlexTime(time.Time{})
	return nil
}

func extractTypedHits(counters domain.CounterReader, hits []esRawHit) []domain.Item {
	list := make([]domain.Item, 0, len(hits))
	for i := range hits {
		hit := &hits[i]
		src := hit.Source
		if src == nil {
			continue
		}
		var categoryTitle string
		if src.Category != nil {
			categoryTitle = src.Category.Title
		}
		var nickname, avatar string
		if src.Author != nil {
			nickname = src.Author.Nickname
			avatar = src.Author.Avatar
		}

		contentHead := src.ContentHead
		if values := hit.Highlight["content_head"]; len(values) > 0 {
			contentHead = values[0]
		} else if values := hit.Highlight["content_parts.content"]; len(values) > 0 {
			contentHead = values[0]
		}

		var parts []markdown.ContentPart
		if len(src.ContentParts) > 0 {
			parts = make([]markdown.ContentPart, 0, len(src.ContentParts))
			for _, p := range src.ContentParts {
				if p.Title == "" && len(p.Path) == 0 && p.Level == 0 {
					continue
				}
				parts = append(parts, markdown.ContentPart{
					Level: p.Level,
					Title: p.Title,
					Path:  p.Path,
				})
			}
		}

		var tags []domain.Tag
		if len(src.Tags) > 0 {
			tags = make([]domain.Tag, 0, len(src.Tags))
			for _, t := range src.Tags {
				if t.Title == "" && t.ID.IsZero() {
					continue
				}
				tags = append(tags, domain.Tag{ID: t.ID, Title: t.Title})
			}
		}

		list = append(list, domain.Item{
			ID:               src.ID,
			CreatedAt:        time.Time(src.CreatedAt),
			UpdatedAt:        time.Time(src.UpdatedAt),
			Title:            src.Title,
			Abstract:         src.Abstract,
			Content:          contentHead,
			Part:             parts,
			Cover:            src.Cover,
			ViewCount:        src.ViewCount,
			DiggCount:        src.DiggCount,
			CommentCount:     src.CommentCount,
			FavorCount:       src.FavorCount,
			CommentsToggle:   bool(src.CommentsToggle),
			PublishStatus:    domain.ArticleStatus(src.PublishStatus),
			VisibilityStatus: domain.VisibilityStatus(src.VisibilityStatus),
			Tags:             tags,
			AuthorIsAdmin:    bool(src.AuthorIsAdmin),
			Category: &domain.Category{
				ID:    src.CategoryID,
				Title: categoryTitle,
			},
			Author: domain.Author{
				ID:       src.AuthorID,
				Nickname: nickname,
				Avatar:   avatar,
			},
			CategoryTitle: categoryTitle,
			UserNickname:  nickname,
			UserAvatar:    avatar,
			Highlight:     buildTypedHighlight(hit.Highlight),
			Score:         hit.Score,
		})
	}
	return normalizeMeta(counters, list)
}

func buildTypedHighlight(highlightMap map[string][]string) *domain.Highlight {
	if len(highlightMap) == 0 {
		return nil
	}
	highlight := &domain.Highlight{}
	if values := highlightMap["title"]; len(values) > 0 {
		highlight.Title = values[0]
	}
	if values := highlightMap["abstract"]; len(values) > 0 {
		highlight.Abstract = values[0]
	} else if values := highlightMap["content_head"]; len(values) > 0 {
		highlight.Abstract = values[0]
	} else if values := highlightMap["content_parts.content"]; len(values) > 0 {
		highlight.Abstract = values[0]
	}
	if highlight.Title == "" && highlight.Abstract == "" {
		return nil
	}
	return highlight
}
