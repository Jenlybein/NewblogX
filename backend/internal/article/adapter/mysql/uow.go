package mysql

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"myblogx/internal/article/app"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/collection"
	"myblogx/internal/article/domain/favorite"
	"myblogx/internal/article/domain/grouping"
	"myblogx/internal/article/domain/hottop"
	"myblogx/internal/article/domain/outline"
	"myblogx/internal/article/domain/project"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/article/domain/risk"
	"myblogx/internal/article/domain/taxonomy"
	"myblogx/internal/article/domain/top"
	"myblogx/internal/article/domain/viewhistory"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/idgen"
	redis_service "myblogx/internal/platform/redis"
)

// errNilDB 表示装配期漏传了数据库连接。
//
// 不 panic：启动期错误应该尽早暴露，但不该在装配阶段直接杀死进程难以定位。
// 文案用英文：这是运维/开发者看的错误，不面向终端用户（R8 的目标是后者）。
var errNilDB = errors.New("article/mysql: database not initialized")

// TxManager 是 app.TxManager 的实现。
//
// 关键点：事务句柄只在本包内流转。app 拿到的是 repos（一组仓储接口），
// 因此 app 里不可能出现 SQL，也不可能绕过事务直接落库。
type TxManager struct {
	db             *gorm.DB
	counterOptions redis_service.Options
	// authorStats 是写作者统计的实现（归 user 模块）。
	//
	// 用函数注入而不是 import 对方的包：统计写入必须在文章侧的事务里执行
	// （删文章与作者文章数 -1 要么同时成功要么同时回滚），但"怎么写 user_stat"
	// 是 user 模块的知识。装配层把两者接起来，本包只负责把当前事务句柄递过去。
	authorStats AuthorStatsApplier
}

// AuthorStatsApplier 是写作者统计的签名。
type AuthorStatsApplier func(tx *gorm.DB, authorID uint64, articleDelta, viewDelta int) error

// NewTxManager 构造事务管理器。
//
// counterOptions 允许零值（无 Redis 时计数退化为 no-op）。
//
// 不再接收 outbox：事件出口现在是**事务内的 outbox 表**，
// 由 repos 用当前事务句柄现场构造（见 repos.Outbox），
// 因此事件落库必然与业务写入同事务，不可能绕过事务。
func NewTxManager(db *gorm.DB, counterOptions redis_service.Options, authorStats AuthorStatsApplier) *TxManager {
	return &TxManager{db: db, counterOptions: counterOptions, authorStats: authorStats}
}

// WithinTx 在一个事务里执行 fn，并用同一个句柄构造全部仓储。
func (m *TxManager) WithinTx(ctx context.Context, fn func(ctx context.Context, r app.Repos) error) error {
	if m == nil || m.db == nil {
		return errNilDB
	}
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(ctx, m.repos(tx))
	})
}

// ReadOnly 在无显式事务的情况下执行纯读用例，省去 BEGIN / COMMIT 两次 RTT
// 且不在等待外部读（如 Redis 账本）时占住事务连接。
func (m *TxManager) ReadOnly(ctx context.Context, fn func(ctx context.Context, r app.Repos) error) error {
	if m == nil || m.db == nil {
		return errNilDB
	}
	return fn(ctx, m.repos(m.db.WithContext(ctx)))
}

// repos 用指定事务句柄构造仓储集合。
func (m *TxManager) repos(tx *gorm.DB) *repos {
	return &repos{
		db:          tx,
		counter:     NewCounterPort(m.counterOptions),
		authorStats: m.authorStats,
	}
}

// repos 实现 app.Repos。
//
// 每个 Getter 现场构造一个轻量仓储（只是把 db 包起来），不做缓存：
// 这样"同一个 repos 实例 == 同一个事务句柄"的语义不会被破坏。
type repos struct {
	db          *gorm.DB
	counter     app.CounterPort
	authorStats AuthorStatsApplier
}

func (r *repos) Articles() domain.Repository             { return NewArticleRepo(r.db) }
func (r *repos) Categories() taxonomy.CategoryRepository { return NewCategoryRepo(r.db) }
func (r *repos) Tags() taxonomy.TagRepository            { return NewTagRepo(r.db) }
func (r *repos) Favorites() favorite.Repository          { return NewFavoriteRepo(r.db) }
func (r *repos) Tops() top.Repository                    { return NewTopRepo(r.db) }
func (r *repos) HotTops() hottop.Repository              { return NewHotTopRepo(r.db) }
func (r *repos) ViewHistory() viewhistory.Repository     { return NewViewHistoryRepo(r.db) }
func (r *repos) Reviews() review.Repository              { return NewReviewRepo(r.db) }
func (r *repos) AuthorStats() app.AuthorStatsPort {
	return &authorStats{db: r.db, apply: r.authorStats}
}

// Risks 现场构造合规记录仓储（票 312 / ADR-0024），与其它 Getter 同一做法。
func (r *repos) Risks() risk.Repository { return NewRiskRepo(r.db) }

// Outbox 用当前事务句柄构造写入器：事件行写进本事务，随业务一起提交/回滚。
func (r *repos) Outbox() app.OutboxPort    { return NewOutboxWriter(r.db) }
func (r *repos) Counters() app.CounterPort { return r.counter }
func (r *repos) Comments() app.CommentPort { return &commentPort{db: r.db} }
func (r *repos) Users() app.UserPort       { return NewUserPort(r.db) }
func (r *repos) Diggs() app.DiggPort       { return &diggPort{db: r.db} }

// Collections 现场构造合集仓储（与 HotTops 同一做法：只把事务句柄包起来，
// 这样"同一个 repos 实例 == 同一个事务句柄"的语义不会被破坏）。
func (r *repos) Collections() collection.Repository { return NewCollectionRepo(r.db) }

// Projects 现场构造项目仓储（与 Collections 同一做法）。
//
// 项目与合集是两套表、两套数据，仓储各自独立；共用的是分层与读口径。
func (r *repos) Projects() project.Repository { return NewProjectRepo(r.db) }

// NamedOutlineFor 按实体返回自己的具名树表仓储。
//
// 用当前事务句柄现场构造，整树提交与业务写必然同事务；两张表由表名表达
// 归属，SQL 只写一份。实现的是 app.NamedOutlineRepository（端口由使用方定义）。
func (r *repos) NamedOutlineFor(_ context.Context, kind outline.OwnerKind) outline.Repository {
	if kind == outline.OwnerProject {
		return NewProjectOutlineRepo(r.db)
	}
	return NewCollectionOutlineRepo(r.db)
}

// GroupsFor 按实体返回自己的分组仓储（ADR-0019）。
//
// 实现的是 app.GroupRepositoryFor（端口由使用方定义）。少了这个方法，
// 分组端点会在**生产**装配下走"端口不满足"的分支、全部返回 not_found ——
// 而单测用的是满足端口的 fake，所以这条只在真装配里才暴露（评审抓到过一次）。
func (r *repos) GroupsFor(_ context.Context, kind outline.OwnerKind) grouping.Repository {
	if kind == outline.OwnerProject {
		return NewProjectGroupRepo(r.db, func() ctype.ID { return r.nextGroupItemID() })
	}
	return NewCollectionGroupRepo(r.db, func() ctype.ID { return r.nextGroupItemID() })
}

// nextGroupItemID 给条目归属行发主键。
//
// 归属行不是内容实体，不需要跨模块可辨认的 ID；用雪花保证唯一即可。
func (r *repos) nextGroupItemID() ctype.ID {
	id, err := idgen.Next()
	if err != nil {
		// 与其它 ID 生成同一口径：失败说明装配有问题，早暴露比写 0 号行好。
		panic("article: 雪花 ID 生成失败: " + err.Error())
	}
	return id
}
