// Package tools 提供全站智能体的 7 类（8 个）无向量、严格脱敏的只读数据工具与热读缓存。
//
// 安全与性能不变量：
//   - 所有读端口强制仅返回「已发布且公开可见」的内容，严禁泄露手机号、邮箱、IP、草稿、审核中或隐藏文章；
//   - 高复用只读查询统一套用 singleflight 请求合并 + 有界短 TTL 缓存（30–60s），并按站点可见性作用域分区；
//   - 工具查无结果或参数非法时不抛底层错误中断对话，而是返回清晰可读的 ToolResult 反馈供模型调整关键词重试；
//   - 暴露给模型的工具列表严格按工具名字典序排序，确保上游 KV Cache 前缀字节级稳定。
package tools

import (
	"context"

	"myblogx/internal/kernel/ctype"
)

// Heading 描述公开文章 Markdown 中的一条 H1–H3 章节标题及其前端可滚动锚点 ID。
type Heading struct {
	Level int    `json:"level"`
	Title string `json:"title"`
	ID    string `json:"id"`
}

// PublicArticle 是严格校验过公开可见性的文章快照（供大纲工具与阅读页伴读共用）。
type PublicArticle struct {
	ID         ctype.ID `json:"id"`
	Title      string   `json:"title"`
	Abstract   string   `json:"abstract"`
	Content    string   `json:"content,omitempty"`
	AuthorName string   `json:"author_name"`
	Tags       []string `json:"tags,omitempty"`
	ViewCount  int      `json:"view_count"`
	URL        string   `json:"url"`
}

// ArticleBrief 是工具返回给模型的精简文章条目（严禁包含草稿状态或内部风控字段）。
type ArticleBrief struct {
	ID         ctype.ID `json:"id"`
	Title      string   `json:"title"`
	Abstract   string   `json:"abstract,omitempty"`
	AuthorName string   `json:"author_name,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	ViewCount  int      `json:"view_count,omitempty"`
	URL        string   `json:"url"`
}

// PublicAuthor 是严格脱敏后的公开作者信息（仅含昵称/简介/文章数/主页链接，零 PII）。
type PublicAuthor struct {
	ID           ctype.ID `json:"id"`
	Nickname     string   `json:"nickname"`
	Abstract     string   `json:"abstract,omitempty"`
	ArticleCount int      `json:"article_count"`
	ProfileURL   string   `json:"profile_url"`
}

// PublicCollection 是公开展示中的合集或项目卡片摘要。
type PublicCollection struct {
	ID           ctype.ID `json:"id"`
	Kind         string   `json:"kind"`
	Title        string   `json:"title"`
	Description  string   `json:"description,omitempty"`
	ArticleCount int      `json:"article_count"`
	URL          string   `json:"url"`
}

// CollectionOutlineNode 是公开合集或项目目录树中的单个节点（文件夹或公开文章）。
type CollectionOutlineNode struct {
	Kind      string                  `json:"kind"`
	Title     string                  `json:"title"`
	ArticleID ctype.ID                `json:"article_id,omitempty"`
	URL       string                  `json:"url,omitempty"`
	Children  []CollectionOutlineNode `json:"children,omitempty"`
}

// PublicCollectionOutline 是公开合集或项目的完整章节目录树。
type PublicCollectionOutline struct {
	ID           ctype.ID                `json:"id"`
	Kind         string                  `json:"kind"`
	Title        string                  `json:"title"`
	Description  string                  `json:"description,omitempty"`
	ArticleCount int                     `json:"article_count"`
	URL          string                  `json:"url"`
	Tree         []CollectionOutlineNode `json:"tree"`
}

// ReadPorts 汇总只读工具箱所需的窄读端口，由 backend/app/ai_wiring.go 装配注入，
// 避免 internal/ai 直接 import 其它业务模块的 adapter（archcheck R11）。
type ReadPorts struct {
	SearchArticles       func(ctx context.Context, query, tag, sort string, limit int) ([]ArticleBrief, error)
	GetPublicArticle     func(ctx context.Context, id ctype.ID) (*PublicArticle, error)
	SearchAuthors        func(ctx context.Context, keyword string, limit int) ([]PublicAuthor, error)
	GetAuthorArticles    func(ctx context.Context, userID ctype.ID, limit int) ([]ArticleBrief, error)
	ListCollections      func(ctx context.Context, kind string, limit int) ([]PublicCollection, error)
	GetCollectionOutline func(ctx context.Context, kind string, id ctype.ID) (*PublicCollectionOutline, error)
	ListTags             func(ctx context.Context, limit int) ([]string, error)
	GetHotArticles       func(ctx context.Context, limit int) ([]ArticleBrief, error)
	// CacheScope 返回当前可见性缓存分区键（例如 "admin_only" vs "all"），
	// 确保管理员切换 show_non_admin_articles 后工具缓存立即按新口径隔离。
	CacheScope func() string
	// SkipPublicArticleCache 表示 GetPublicArticle 已对接共享的 CachedArticleLoader，
	// Toolkit 不再重复缓存一份正文快照，避免内存翻倍与可见性口径漂移。
	SkipPublicArticleCache bool
}
