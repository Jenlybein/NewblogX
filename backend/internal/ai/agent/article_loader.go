package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"myblogx/internal/ai/agent/tools"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
)

const (
	// DefaultArticleCacheTTL 是热门文章伴读正文的默认内存短缓存时长（落在 30–60 秒设计区间内）。
	DefaultArticleCacheTTL = 45 * time.Second
	// DefaultArticleCacheMaxEntries 是内存缓存的最大文章条数，防止长尾缓存吃满 3.6G 单机内存。
	DefaultArticleCacheMaxEntries = 256
	// DefaultMaxArticleContentRunes 是注入提示词时的单篇文章正文字符（rune）安全上限。
	DefaultMaxArticleContentRunes = 20000
	defaultArticleFetchTimeout    = 5 * time.Second
)

var articleContextTagPattern = regexp.MustCompile(`(?i)</?article_context>`)

// PublicArticle 是阅读页伴读从文章读侧取得的「已发布且公开可见」文章快照。
type PublicArticle struct {
	ID        ctype.ID
	Title     string
	Abstract  string
	Content   string
	Author    string
	Tags      []string
	ViewCount int
}

// PublicArticleReader 是智能体读取公开文章的窄端口。
//
// 实现方必须以匿名公开读者视角查询并强制校验「已发布且公开可见」，
// 严格拒绝草稿、待审、隐藏、已删除或不存在的文章。
type PublicArticleReader interface {
	ReadPublicArticle(ctx context.Context, articleID ctype.ID) (*PublicArticle, error)
}

// ArticleLoaderOptions 配置 CachedArticleLoader 的缓存与合并策略。
type ArticleLoaderOptions struct {
	// TTL 是缓存有效期；<=0 使用 DefaultArticleCacheTTL（45 秒）。
	TTL time.Duration
	// MaxEntries 是最大缓存文章条数；<=0 使用 DefaultArticleCacheMaxEntries（256）。
	MaxEntries int
	// ScopeKey 返回当前公开读面策略标识（如站点「仅管理员作者文章」开关），
	// 用于在策略切换时立刻隔离缓存键而不返回过期的可见性结果。
	ScopeKey func() string
	// Now 是时钟函数（单测可注入假时钟）；为 nil 时使用 time.Now。
	Now func() time.Time
}

type cachedArticleEntry struct {
	article   *PublicArticle
	expiresAt time.Time
	cachedAt  time.Time
}

// CachedArticleLoader 为 PublicArticleReader 叠加 singleflight 请求合并与 30–60 秒短 TTL 内存缓存。
//
// 典型效果：50 位读者同时在热门新文章里点「30 秒看懂本文」，仅穿透 MySQL 1 次，
// 其余并发请求复用同一次回源结果，后续 45 秒内的追问直接命中进程内缓存。
type CachedArticleLoader struct {
	reader     PublicArticleReader
	ttl        time.Duration
	maxEntries int
	scopeKey   func() string
	now        func() time.Time

	group   singleflight.Group
	mu      sync.RWMutex
	entries map[string]cachedArticleEntry
}

var _ PublicArticleReader = (*CachedArticleLoader)(nil)

// NewCachedArticleLoader 构造带 singleflight 与短 TTL 缓存的公开文章加载器。
func NewCachedArticleLoader(reader PublicArticleReader, opts ArticleLoaderOptions) *CachedArticleLoader {
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = DefaultArticleCacheTTL
	}
	maxEntries := opts.MaxEntries
	if maxEntries <= 0 {
		maxEntries = DefaultArticleCacheMaxEntries
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &CachedArticleLoader{
		reader:     reader,
		ttl:        ttl,
		maxEntries: maxEntries,
		scopeKey:   opts.ScopeKey,
		now:        nowFn,
		entries:    make(map[string]cachedArticleEntry),
	}
}

// ReadPublicArticle 读取公开已发布文章（先查短缓存，未命中时经 singleflight 合并回源）。
func (l *CachedArticleLoader) ReadPublicArticle(ctx context.Context, articleID ctype.ID) (*PublicArticle, error) {
	if l == nil || l.reader == nil || articleID.IsZero() {
		return nil, apperr.New(apperr.CodeAIArticleUnavailable)
	}

	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	key := l.cacheKey(articleID)
	now := l.now()

	if cached := l.getCached(key, now); cached != nil {
		return cached, nil
	}

	ch := l.group.DoChan(key, func() (any, error) {
		// double-check：排队等待的协程若恰好在写入后进入，可直接命中。
		if hit := l.getCached(key, l.now()); hit != nil {
			return hit, nil
		}
		// 脱离单个调用方的取消信号，避免一个读者提前断开拖垮同组 singleflight 的其余读者。
		baseCtx := context.Background()
		if ctx != nil {
			baseCtx = context.WithoutCancel(ctx)
		}
		fetchCtx, cancel := context.WithTimeout(baseCtx, defaultArticleFetchTimeout)
		defer cancel()

		art, readErr := l.reader.ReadPublicArticle(fetchCtx, articleID)
		if readErr != nil {
			if apperr.IsCode(readErr, apperr.CodeArticleNotFound) ||
				apperr.IsCode(readErr, apperr.CodeAIArticleMissing) ||
				apperr.IsCode(readErr, apperr.CodeAIArticleUnavailable) {
				return nil, apperr.New(apperr.CodeAIArticleUnavailable)
			}
			return nil, readErr
		}
		if art == nil {
			return nil, apperr.New(apperr.CodeAIArticleUnavailable)
		}

		stored := clonePublicArticle(art)
		l.putCached(key, stored, l.now())
		return stored, nil
	})
	var res singleflight.Result
	if ctx == nil {
		res = <-ch
	} else {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case res = <-ch:
		}
	}
	if res.Err != nil {
		return nil, res.Err
	}
	art, ok := res.Val.(*PublicArticle)
	if !ok || art == nil {
		return nil, apperr.New(apperr.CodeAIArticleUnavailable)
	}
	return clonePublicArticle(art), nil
}

func (l *CachedArticleLoader) cacheKey(articleID ctype.ID) string {
	id := strings.TrimSpace(articleID.String())
	if l.scopeKey == nil {
		return id
	}
	scope := strings.TrimSpace(l.scopeKey())
	if scope == "" {
		return id
	}
	return scope + ":" + id
}

func (l *CachedArticleLoader) getCached(key string, now time.Time) *PublicArticle {
	l.mu.RLock()
	entry, ok := l.entries[key]
	l.mu.RUnlock()
	if !ok || entry.article == nil || !now.Before(entry.expiresAt) {
		return nil
	}
	return clonePublicArticle(entry.article)
}

func (l *CachedArticleLoader) putCached(key string, art *PublicArticle, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.entries) >= l.maxEntries {
		// 先清过期项，若仍达上限则淘汰最早缓存的条目，保持内存严格有界。
		for k, v := range l.entries {
			if !now.Before(v.expiresAt) {
				delete(l.entries, k)
			}
		}
		if len(l.entries) >= l.maxEntries {
			var oldestKey string
			var oldestTime time.Time
			for k, v := range l.entries {
				if oldestKey == "" || v.cachedAt.Before(oldestTime) {
					oldestKey = k
					oldestTime = v.cachedAt
				}
			}
			if oldestKey != "" {
				delete(l.entries, oldestKey)
			}
		}
	}

	l.entries[key] = cachedArticleEntry{
		article:   clonePublicArticle(art),
		expiresAt: now.Add(l.ttl),
		cachedAt:  now,
	}
}

func clonePublicArticle(src *PublicArticle) *PublicArticle {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.Tags) > 0 {
		cp.Tags = append([]string(nil), src.Tags...)
	}
	return &cp
}

// TruncateArticleContent 归一化换行并按 rune 上限安全截断正文，超限时追加显式截断标记。
func TruncateArticleContent(content string, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		maxRunes = DefaultMaxArticleContentRunes
	}
	normalized := normalizeNewlines(content)
	runes := []rune(normalized)
	if len(runes) <= maxRunes {
		return normalized, false
	}
	marker := fmt.Sprintf("\n\n[文章正文已截断：仅保留前 %d 字]", maxRunes)
	return string(runes[:maxRunes]) + marker, true
}

// FormatArticleContextBlock 把公开文章确定性地组装进 <article_context>...</article_context> 边界块。
//
// 安全与缓存要求：
//   - 不含任何时间戳、请求 ID 或用户私有信息，确保同一文章对所有读者逐字节一致（跨用户 KV Cache 命中）；
//   - 转义文章正文/标题/摘要中可能出现的 <article_context> / </article_context> 标签，防止边界逃逸注入。
func FormatArticleContextBlock(article *PublicArticle, maxRunes int) string {
	if article == nil {
		return ""
	}
	title := escapeArticleContextTags(strings.TrimSpace(normalizeNewlines(article.Title)))
	author := escapeArticleContextTags(strings.TrimSpace(normalizeNewlines(article.Author)))
	abstract := escapeArticleContextTags(strings.TrimSpace(normalizeNewlines(article.Abstract)))

	truncatedContent, _ := TruncateArticleContent(article.Content, maxRunes)
	body := escapeArticleContextTags(strings.TrimSpace(truncatedContent))

	var b strings.Builder
	b.WriteString("<article_context>\n")
	if title != "" {
		b.WriteString("标题: ")
		b.WriteString(title)
		b.WriteString("\n")
	}
	if author != "" {
		b.WriteString("作者: ")
		b.WriteString(author)
		b.WriteString("\n")
	}
	if len(article.Tags) > 0 {
		cleanTags := make([]string, 0, len(article.Tags))
		for _, tag := range article.Tags {
			t := escapeArticleContextTags(strings.TrimSpace(normalizeNewlines(tag)))
			if t != "" {
				cleanTags = append(cleanTags, t)
			}
		}
		if len(cleanTags) > 0 {
			b.WriteString("标签: ")
			b.WriteString(strings.Join(cleanTags, ", "))
			b.WriteString("\n")
		}
	}
	if abstract != "" {
		b.WriteString("摘要: ")
		b.WriteString(abstract)
		b.WriteString("\n")
	}
	if headings := tools.ExtractMarkdownHeadings(article.Content); len(headings) > 0 {
		b.WriteString("章节大纲:\n")
		for _, h := range headings {
			b.WriteString(fmt.Sprintf("- H%d %s (id=%s)\n", h.Level, escapeArticleContextTags(h.Title), escapeArticleContextTags(h.ID)))
		}
	}
	b.WriteString("正文:\n")
	b.WriteString(body)
	b.WriteString("\n</article_context>")
	return b.String()
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func escapeArticleContextTags(s string) string {
	return articleContextTagPattern.ReplaceAllStringFunc(s, func(match string) string {
		return "&lt;" + match[1:len(match)-1] + "&gt;"
	})
}
