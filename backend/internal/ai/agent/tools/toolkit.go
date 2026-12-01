package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// Toolkit 持有全部 7 类（8 个）无状态只读工具与共享短缓存，可在多用户并发运行间安全复用。
type Toolkit struct {
	ports ReadPorts
	cache *SingleflightCache
	all   map[string]tool.InvokableTool
}

// NewToolkit 构造无状态只读工具箱。ttl <= 0 时默认 45 秒。
func NewToolkit(ports ReadPorts, ttl time.Duration) *Toolkit {
	tk := &Toolkit{
		ports: ports,
		cache: NewSingleflightCache(ttl, defaultCacheMaxSize),
	}
	tk.all = map[string]tool.InvokableTool{
		conf.AIAgentToolSearchArticles:       &funcTool{info: searchArticlesInfo(), run: tk.runSearchArticles},
		conf.AIAgentToolGetArticleOutline:    &funcTool{info: getArticleOutlineInfo(), run: tk.runGetArticleOutline},
		conf.AIAgentToolSearchAuthors:        &funcTool{info: searchAuthorsInfo(), run: tk.runSearchAuthors},
		conf.AIAgentToolGetAuthorArticles:    &funcTool{info: getAuthorArticlesInfo(), run: tk.runGetAuthorArticles},
		conf.AIAgentToolListCollections:      &funcTool{info: listCollectionsInfo(), run: tk.runListCollections},
		conf.AIAgentToolGetCollectionOutline: &funcTool{info: getCollectionOutlineInfo(), run: tk.runGetCollectionOutline},
		conf.AIAgentToolListTags:             &funcTool{info: listTagsInfo(), run: tk.runListTags},
		conf.AIAgentToolGetHotArticles:       &funcTool{info: getHotArticlesInfo(), run: tk.runGetHotArticles},
	}
	return tk
}

// GetPublicArticle 经 singleflight + 短缓存读取单篇公开可见文章（供工具与阅读页伴读共用）。
func (tk *Toolkit) GetPublicArticle(ctx context.Context, id ctype.ID) (*PublicArticle, error) {
	if tk == nil || tk.ports.GetPublicArticle == nil {
		return nil, fmt.Errorf("public article reader unavailable")
	}
	var art *PublicArticle
	if tk.ports.SkipPublicArticleCache {
		var err error
		art, err = tk.ports.GetPublicArticle(ctx, id)
		if err != nil {
			return nil, err
		}
	} else {
		key := tk.cacheKey("public_article", id.String())
		raw, err := tk.cache.Do(ctx, key, func(loadCtx context.Context) (any, error) {
			return tk.ports.GetPublicArticle(loadCtx, id)
		})
		if err != nil {
			return nil, err
		}
		art, _ = raw.(*PublicArticle)
	}
	if art == nil {
		return nil, nil
	}
	cp := *art
	if art.Tags != nil {
		cp.Tags = append([]string(nil), art.Tags...)
	}
	return &cp, nil
}

// Tools 按白名单筛选启用的只读工具，并按工具名字典序严格排序（确保上游 KV Cache 前缀字节级稳定）。
func (tk *Toolkit) Tools(enabled []string) ([]tool.BaseTool, []*schema.ToolInfo, error) {
	if tk == nil || len(enabled) == 0 {
		return nil, nil, nil
	}
	seen := make(map[string]struct{}, len(enabled))
	names := make([]string, 0, len(enabled))
	for _, raw := range enabled {
		name := strings.TrimSpace(raw)
		if _, ok := tk.all[name]; !ok {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	sort.Strings(names)

	baseTools := make([]tool.BaseTool, 0, len(names))
	infos := make([]*schema.ToolInfo, 0, len(names))
	for _, name := range names {
		t := tk.all[name]
		info, err := t.Info(context.Background())
		if err != nil {
			return nil, nil, err
		}
		baseTools = append(baseTools, t)
		infos = append(infos, info)
	}
	return baseTools, infos, nil
}

func (tk *Toolkit) cacheKey(parts ...string) string {
	scope := "all"
	if tk.ports.CacheScope != nil {
		if s := strings.TrimSpace(tk.ports.CacheScope()); s != "" {
			scope = s
		}
	}
	return scope + "|" + strings.Join(parts, "|")
}

// funcTool 是无状态 eino InvokableTool 封装。
type funcTool struct {
	info *schema.ToolInfo
	run  func(ctx context.Context, argumentsInJSON string) (string, error)
}

func (t *funcTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

func (t *funcTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	return t.run(ctx, argumentsInJSON)
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"error":"serialize_failed"}`
	}
	return string(b)
}

func clampLimit(limit, defVal, maxVal int) int {
	if limit <= 0 {
		return defVal
	}
	if limit > maxVal {
		return maxVal
	}
	return limit
}

// toolErrorFeedback 把底层端口错误翻译成模型可读的反馈；若是单工具超时则明确告知超时。
func toolErrorFeedback(ctx context.Context, err error, fallback string) (string, error) {
	if errors.Is(err, context.Canceled) {
		return "", err
	}
	if errors.Is(err, context.DeadlineExceeded) || (ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return "工具查询超时，请缩小查询范围、换用更精确的关键词或直接基于已有信息回答。", nil
	}
	return fallback, nil
}

// ── 1. search_articles ──────────────────────────────────────────

func searchArticlesInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: conf.AIAgentToolSearchArticles,
		Desc: "按关键词或标签检索本站已发布且公开可见的文章，返回标题、摘要、作者昵称、标签、阅读量与站内链接。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"query": {Type: schema.String, Desc: "搜索关键词，可为空（若提供了 tag）"},
			"tag":   {Type: schema.String, Desc: "可选：按标签名过滤"},
			"sort":  {Type: schema.String, Desc: "可选排序：default / latest / views / digg / comment / favor", Enum: []string{"default", "latest", "views", "digg", "comment", "favor"}},
			"limit": {Type: schema.Integer, Desc: "返回条数，默认 5，最大 10"},
		}),
	}
}

func (tk *Toolkit) runSearchArticles(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Query string `json:"query"`
		Tag   string `json:"tag"`
		Sort  string `json:"sort"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "参数解析失败：search_articles 需要 JSON 对象，例如 {\"query\":\"Go 并发\",\"limit\":5}。", nil
	}
	query := strings.TrimSpace(args.Query)
	tag := strings.TrimSpace(args.Tag)
	sortKey := strings.ToLower(strings.TrimSpace(args.Sort))
	if sortKey == "" {
		sortKey = "default"
	}
	limit := clampLimit(args.Limit, 5, 10)
	if query == "" && tag == "" {
		return "参数提示：query 或 tag 至少需要提供一个，请补充检索关键词或标签名后重试。", nil
	}
	if tk.ports.SearchArticles == nil {
		return "站内文章检索服务当前未就绪，请直接告知用户稍后再试。", nil
	}

	key := tk.cacheKey("search_articles", strings.ToLower(query), strings.ToLower(tag), sortKey, fmt.Sprintf("%d", limit))
	val, err := tk.cache.Do(ctx, key, func(loadCtx context.Context) (any, error) {
		return tk.ports.SearchArticles(loadCtx, query, tag, sortKey, limit)
	})
	if err != nil {
		return toolErrorFeedback(ctx, err, "文章检索暂时不可用，请稍后重试或换其它只读工具查询。")
	}
	items, _ := val.([]ArticleBrief)
	if len(items) == 0 {
		return fmt.Sprintf("未找到匹配（query=%q, tag=%q）的公开文章。建议换用更宽泛的关键词、去掉过细的限定词，或先调用 list_tags 查看本站可用标签。", query, tag), nil
	}
	return mustJSON(map[string]any{"articles": items}), nil
}

// ── 2. get_article_outline ──────────────────────────────────────

func getArticleOutlineInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: conf.AIAgentToolGetArticleOutline,
		Desc: "查询单篇公开文章的标题、摘要与 H1–H3 章节大纲（含可跳转章节 ID），避免把整篇长文塞进探索上下文。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"article_id": {Type: schema.String, Desc: "文章雪花 ID（字符串）", Required: true},
		}),
	}
}

func (tk *Toolkit) runGetArticleOutline(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		ArticleID string `json:"article_id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "参数解析失败：get_article_outline 需要 {\"article_id\":\"...\"}。", nil
	}
	id := ctype.ID(strings.TrimSpace(args.ArticleID))
	if id.IsZero() {
		return "参数提示：article_id 不能为空且必须是有效的文章 ID。", nil
	}
	art, err := tk.GetPublicArticle(ctx, id)
	if err != nil || art == nil {
		return fmt.Sprintf("未找到公开文章（article_id=%s），可能不存在、尚未发布或已隐藏。请先通过 search_articles 获取真实文章 ID。", id.String()), nil
	}
	headings := ExtractMarkdownHeadings(art.Content)
	if headings == nil {
		headings = []Heading{}
	}
	return mustJSON(map[string]any{
		"id":          art.ID,
		"title":       art.Title,
		"abstract":    art.Abstract,
		"author_name": art.AuthorName,
		"url":         art.URL,
		"headings":    headings,
	}), nil
}

// ── 3. search_authors ───────────────────────────────────────────

func searchAuthorsInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: conf.AIAgentToolSearchAuthors,
		Desc: "按昵称关键词检索本站公开作者，返回脱敏后的 ID、昵称、简介、公开文章数与主页链接。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"keyword": {Type: schema.String, Desc: "作者昵称关键词", Required: true},
			"limit":   {Type: schema.Integer, Desc: "返回条数，默认 5，最大 10"},
		}),
	}
}

func (tk *Toolkit) runSearchAuthors(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Keyword string `json:"keyword"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "参数解析失败：search_authors 需要 {\"keyword\":\"...\"}。", nil
	}
	keyword := strings.TrimSpace(args.Keyword)
	if keyword == "" {
		return "参数提示：keyword 不能为空，请提供作者昵称关键词。", nil
	}
	limit := clampLimit(args.Limit, 5, 10)
	if tk.ports.SearchAuthors == nil {
		return "作者检索服务当前未就绪。", nil
	}

	key := tk.cacheKey("search_authors", strings.ToLower(keyword), fmt.Sprintf("%d", limit))
	val, err := tk.cache.Do(ctx, key, func(loadCtx context.Context) (any, error) {
		return tk.ports.SearchAuthors(loadCtx, keyword, limit)
	})
	if err != nil {
		return toolErrorFeedback(ctx, err, "作者检索暂时不可用，请稍后再试。")
	}
	authors, _ := val.([]PublicAuthor)
	if len(authors) == 0 {
		return fmt.Sprintf("未找到昵称匹配 %q 的公开作者，建议缩短或更换关键词重试。", keyword), nil
	}
	// 二次投影保证绝对只输出公开字段，零 PII 泄露。
	sanitized := make([]PublicAuthor, 0, len(authors))
	for _, a := range authors {
		profileURL := a.ProfileURL
		if profileURL == "" && !a.ID.IsZero() {
			profileURL = "/users/" + a.ID.String()
		}
		sanitized = append(sanitized, PublicAuthor{
			ID:           a.ID,
			Nickname:     a.Nickname,
			Abstract:     a.Abstract,
			ArticleCount: a.ArticleCount,
			ProfileURL:   profileURL,
		})
	}
	return mustJSON(map[string]any{"authors": sanitized}), nil
}

// ── 4. get_author_articles ──────────────────────────────────────

func getAuthorArticlesInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: conf.AIAgentToolGetAuthorArticles,
		Desc: "查询指定作者已发布且公开可见的代表作或最新文章列表。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"user_id": {Type: schema.String, Desc: "作者雪花 ID（字符串）", Required: true},
			"limit":   {Type: schema.Integer, Desc: "返回条数，默认 5，最大 10"},
		}),
	}
}

func (tk *Toolkit) runGetAuthorArticles(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		UserID string `json:"user_id"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "参数解析失败：get_author_articles 需要 {\"user_id\":\"...\"}。", nil
	}
	uid := ctype.ID(strings.TrimSpace(args.UserID))
	if uid.IsZero() {
		return "参数提示：user_id 不能为空且必须是有效的作者 ID。", nil
	}
	limit := clampLimit(args.Limit, 5, 10)
	if tk.ports.GetAuthorArticles == nil {
		return "作者文章查询服务当前未就绪。", nil
	}

	key := tk.cacheKey("author_articles", uid.String(), fmt.Sprintf("%d", limit))
	val, err := tk.cache.Do(ctx, key, func(loadCtx context.Context) (any, error) {
		return tk.ports.GetAuthorArticles(loadCtx, uid, limit)
	})
	if err != nil {
		return toolErrorFeedback(ctx, err, "查询作者文章暂时不可用，请稍后再试。")
	}
	items, _ := val.([]ArticleBrief)
	if len(items) == 0 {
		return fmt.Sprintf("作者（user_id=%s）暂无公开可见的文章。", uid.String()), nil
	}
	return mustJSON(map[string]any{"user_id": uid, "articles": items}), nil
}

// ── 5. list_collections ─────────────────────────────────────────

func listCollectionsInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: conf.AIAgentToolListCollections,
		Desc: "列出本站公开展示中的合集（collection）或项目（project）列表。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"kind":  {Type: schema.String, Desc: "类型：collection（合集）或 project（项目）", Enum: []string{"collection", "project"}, Required: true},
			"limit": {Type: schema.Integer, Desc: "返回条数，默认 10，最大 20"},
		}),
	}
}

func (tk *Toolkit) runListCollections(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Kind  string `json:"kind"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "参数解析失败：list_collections 需要 {\"kind\":\"collection\"|\"project\"}。", nil
	}
	kind := strings.ToLower(strings.TrimSpace(args.Kind))
	if kind == "" {
		kind = "collection"
	}
	if kind != "collection" && kind != "project" {
		return "参数提示：kind 只能是 collection（合集）或 project（项目）。", nil
	}
	limit := clampLimit(args.Limit, 10, 20)
	if tk.ports.ListCollections == nil {
		return "合集与项目查询服务当前未就绪。", nil
	}

	key := tk.cacheKey("list_collections", kind, fmt.Sprintf("%d", limit))
	val, err := tk.cache.Do(ctx, key, func(loadCtx context.Context) (any, error) {
		return tk.ports.ListCollections(loadCtx, kind, limit)
	})
	if err != nil {
		return toolErrorFeedback(ctx, err, "查询合集或项目列表暂时不可用，请稍后再试。")
	}
	items, _ := val.([]PublicCollection)
	if len(items) == 0 {
		return fmt.Sprintf("当前站点暂无公开展示的 %s。", kind), nil
	}
	return mustJSON(map[string]any{"kind": kind, "items": items}), nil
}

// ── 6. get_collection_outline ───────────────────────────────────

func getCollectionOutlineInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: conf.AIAgentToolGetCollectionOutline,
		Desc: "查询指定公开合集或项目的完整章节目录树与文章链接。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"kind": {Type: schema.String, Desc: "类型：collection 或 project", Enum: []string{"collection", "project"}, Required: true},
			"id":   {Type: schema.String, Desc: "合集或项目 ID（字符串）", Required: true},
		}),
	}
}

func (tk *Toolkit) runGetCollectionOutline(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "参数解析失败：get_collection_outline 需要 {\"kind\":\"collection\"|\"project\",\"id\":\"...\"}。", nil
	}
	kind := strings.ToLower(strings.TrimSpace(args.Kind))
	if kind != "collection" && kind != "project" {
		return "参数提示：kind 只能是 collection（合集）或 project（项目）。", nil
	}
	id := ctype.ID(strings.TrimSpace(args.ID))
	if id.IsZero() {
		return "参数提示：id 不能为空且必须是有效的合集或项目 ID。", nil
	}
	if tk.ports.GetCollectionOutline == nil {
		return "目录树查询服务当前未就绪。", nil
	}

	key := tk.cacheKey("collection_outline", kind, id.String())
	val, err := tk.cache.Do(ctx, key, func(loadCtx context.Context) (any, error) {
		return tk.ports.GetCollectionOutline(loadCtx, kind, id)
	})
	if err != nil || val == nil {
		return fmt.Sprintf("未找到公开的 %s（id=%s），可能不存在或未对外展示。可先调用 list_collections 获取真实 ID。", kind, id.String()), nil
	}
	outline, _ := val.(*PublicCollectionOutline)
	if outline == nil {
		return fmt.Sprintf("未找到公开的 %s（id=%s）。", kind, id.String()), nil
	}
	return mustJSON(outline), nil
}

// ── 7a. list_tags ───────────────────────────────────────────────

func listTagsInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: conf.AIAgentToolListTags,
		Desc: "列出本站当前已启用的文章标签列表，便于按主题推荐或配合 search_articles 精准过滤。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"limit": {Type: schema.Integer, Desc: "返回条数，默认 20，最大 20"},
		}),
	}
}

func (tk *Toolkit) runListTags(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if strings.TrimSpace(rawArgs) != "" {
		_ = json.Unmarshal([]byte(rawArgs), &args)
	}
	limit := clampLimit(args.Limit, 20, 20)
	if tk.ports.ListTags == nil {
		return "标签查询服务当前未就绪。", nil
	}

	key := tk.cacheKey("list_tags", fmt.Sprintf("%d", limit))
	val, err := tk.cache.Do(ctx, key, func(loadCtx context.Context) (any, error) {
		return tk.ports.ListTags(loadCtx, limit)
	})
	if err != nil {
		return toolErrorFeedback(ctx, err, "标签列表暂时不可用，请稍后再试。")
	}
	tags, _ := val.([]string)
	if len(tags) == 0 {
		return "当前站点暂无已启用的标签。", nil
	}
	return mustJSON(map[string]any{"tags": tags}), nil
}

// ── 7b. get_hot_articles ────────────────────────────────────────

func getHotArticlesInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: conf.AIAgentToolGetHotArticles,
		Desc: "查询本站首页热门置顶与高阅读量的公开文章列表。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"limit": {Type: schema.Integer, Desc: "返回条数，默认 8，最大 20"},
		}),
	}
}

func (tk *Toolkit) runGetHotArticles(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if strings.TrimSpace(rawArgs) != "" {
		_ = json.Unmarshal([]byte(rawArgs), &args)
	}
	limit := clampLimit(args.Limit, 8, 20)
	if tk.ports.GetHotArticles == nil {
		return "热门文章查询服务当前未就绪。", nil
	}

	key := tk.cacheKey("hot_articles", fmt.Sprintf("%d", limit))
	val, err := tk.cache.Do(ctx, key, func(loadCtx context.Context) (any, error) {
		return tk.ports.GetHotArticles(loadCtx, limit)
	})
	if err != nil {
		return toolErrorFeedback(ctx, err, "热门文章查询暂时不可用，请稍后再试。")
	}
	items, _ := val.([]ArticleBrief)
	if len(items) == 0 {
		return "当前暂无热门公开文章。", nil
	}
	return mustJSON(map[string]any{"articles": items}), nil
}
