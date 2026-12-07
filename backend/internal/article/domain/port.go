package domain

import (
	"context"
	"time"
)

// Repository 是文章聚合根的持久化契约。
//
// 只声明"业务需要什么"，不描述"用哪条 SQL 实现"。
// 实现放在 adapter/mysql，测试用 apptest 里的有状态 fake。
type Repository interface {
	// Find 按 ID 读取；不存在时返回 ErrArticleNotFound。
	Find(ctx context.Context, id ArticleID) (*Article, error)

	// FindForUpdate 在写事务内加排他行锁读取（SELECT ... FOR UPDATE，零 DDL）；
	// 用于在 InnoDB REPEATABLE READ 下串行化同一篇文章的并发状态迁移与转人工任务创建（INV-PUB-007）。
	FindForUpdate(ctx context.Context, id ArticleID) (*Article, error)

	// FindIncludingDeleted 按 ID 读取，**包含已软删的文章**。
	//
	// 只给"关系行还在、文章已被删"的后台读面用（旧扁平 LEFT JOIN 的等价物）：
	// 后台树要能标出 deleted 并保留标题，而不是退化成一行 missing 空白。
	// 普通读路径仍必须用 Find——否则已删文章会被当成可展示内容。
	FindIncludingDeleted(ctx context.Context, id ArticleID) (*Article, error)

	// FindMany 批量读取，缺失的 ID 直接跳过（列表页容忍脏 ID）。
	FindMany(ctx context.Context, ids []ArticleID) ([]*Article, error)

	// List 按条件分页查询，返回当页数据与总数。
	List(ctx context.Context, f Filter, p Page) ([]*Article, int64, error)

	// Create 插入新文章；ID 必须由调用方给好。
	Create(ctx context.Context, a *Article) error

	// Update 保存已有文章的变更；文章必须已存在。
	Update(ctx context.Context, a *Article) error

	// SoftDelete 标记删除（不物理删）。
	SoftDelete(ctx context.Context, id ArticleID) error

	// AuthorContentStats 一次读出某作者的内容概览（票 354）。
	//
	// 一条 SQL 同时给出各发布态的数量与四个互动计数之和：个人数据概览要在
	// 首屏把这七个数字全显示出来，逐个查就是七次往返。
	AuthorContentStats(ctx context.Context, authorID UserID) (ContentStats, error)

	// ListRecentByAuthor 按创建时间倒序列出某作者最近的文章。
	ListRecentByAuthor(ctx context.Context, authorID UserID, limit int) ([]*Article, error)

	// ListTopByAuthor 按阅读量倒序列出某作者的文章（个人概览的"阅读 Top 5"）。
	ListTopByAuthor(ctx context.Context, authorID UserID, limit int) ([]*Article, error)

	// ListStaleExaminingWithoutPendingTask 列出「审核中 + 无待处理审核任务 + updated_at < before」的文章 ID
	// （ADR-0028 额度延迟重审每日兜底扫描用）。
	ListStaleExaminingWithoutPendingTask(ctx context.Context, before time.Time, limit int) ([]ArticleID, error)
}

// ContentStats 是某作者内容的聚合数字（票 354）。
//
// 只含**未软删**的文章：删掉的文章不该继续算在"我有多少内容"里。
type ContentStats struct {
	// StatusCounts 是各发布态的文章数（key 是发布态）。
	StatusCounts map[Status]int64
	// SumView / SumDigg / SumComment / SumFavor 是四个互动计数之和。
	SumView    int64
	SumDigg    int64
	SumComment int64
	SumFavor   int64
}

// Filter 是列表查询条件。
//
// 用结构体而不是变参：调用点少写一堆 Where，实现侧也只需要拼一次条件。
type Filter struct {
	// AuthorID 非 nil 时只返回该作者的文章。
	AuthorID *UserID
	// Statuses 非空时只返回这些状态。
	Statuses []Status
	// CategoryID 非 nil 时只返回该分类。
	CategoryID *CategoryID
	// TagIDs 非空时要求文章至少命中其中一个标签。
	TagIDs []TagID
	// OnlyPublic 为真时只返回"匿名可见"的文章（已发布 + visible）。
	//
	// 匿名列表页必须置真：否则草稿会泄漏到前台。
	OnlyPublic bool
	// Keyword 非空时按标题/摘要模糊匹配。
	Keyword string
}

// Page 是分页参数。
//
// 用 Offset 而不是游标：与现有接口的 page/page_size 语义保持一致，
// 换游标会改变前端契约（golden 会红）。
type Page struct {
	Offset int
	Limit  int
}

// Normalize 收敛非法分页参数，避免 limit=0 时查出全表或空集。
func (p Page) Normalize() Page {
	if p.Limit <= 0 {
		p.Limit = 10
	}
	if p.Limit > 100 {
		p.Limit = 100
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	return p
}
