package apptest

import (
	"context"
	"myblogx/internal/kernel/ctype"
	"sync"
	"time"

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
)

// Repos 把各 fake 仓储聚成一个 app.Repos。
//
// 注意：本包 import app（为了满足接口），因此 **app 包的测试必须用
// `package app_test`**，否则会形成 app → apptest → app 的循环依赖。
//
// 命名说明：`Articles()` 等方法满足 app.Repos 接口，返回接口类型；
// 测试需要调 fake 特有方法（Calls / FailNext）时用 `FakeArticles()`。
type Repos struct {
	articleRepo    *ArticleRepo
	categoryRepo   *CategoryRepo
	tagRepo        *TagRepo
	favoriteRepo   *FavoriteRepo
	topRepo        *TopRepo
	hotTopRepo     *HotTopRepo
	historyRepo    *ViewHistoryRepo
	reviewRepo     *ReviewRepo
	authorStats    *AuthorStats
	outbox         *Outbox
	counters       *Counters
	comments       *Comments
	users          *Users
	diggs          *Diggs
	collectionRepo *CollectionRepo
	projectRepo    *ProjectRepo
	outlineRepo    *OutlineRepo
	riskRepo       *RiskRepo
	groupRepo      *FakeGroups
}

// NewRepos 构造一套全部为空的 fake 仓储。
//
// 合集 fake 需要文章 fake 的引用：合集详情的读模型要按文章**当前**的公开可见性
// 过滤（失效行读者侧不渲染），这件事在内存里也得真的发生，否则用例层只能
// 断言"过滤函数被调了"，而断言不了"读者看不到"。
func NewRepos() *Repos {
	articles := NewArticleRepo()
	reviews := NewReviewRepo()
	articles.hasPendingTask = func(id domain.ArticleID) bool {
		tasks, _ := reviews.ListPendingByArticle(context.Background(), id)
		return len(tasks) > 0
	}
	outlines := NewOutlineRepo()
	users := NewUsers()
	return &Repos{
		articleRepo:    articles,
		categoryRepo:   NewCategoryRepo().WithArticles(articles),
		tagRepo:        NewTagRepo(),
		favoriteRepo:   NewFavoriteRepo(),
		topRepo:        NewTopRepo(),
		hotTopRepo:     NewHotTopRepo(),
		historyRepo:    NewViewHistoryRepo(),
		reviewRepo:     reviews,
		riskRepo:       NewRiskRepo(),
		authorStats:    NewAuthorStats(),
		outbox:         NewOutbox(),
		counters:       NewCounters(),
		comments:       NewComments(),
		users:          users,
		diggs:          NewDiggs(),
		collectionRepo: NewCollectionRepo(articles, outlines, users),
		projectRepo:    NewProjectRepo(articles, outlines, users),
		outlineRepo:    outlines,
		groupRepo:      NewFakeGroups(),
	}
}

// Counters 返回计数端口。
func (r *Repos) Counters() app.CounterPort { return r.counters }

// Comments 返回评论端口。
func (r *Repos) Comments() app.CommentPort { return r.comments }

// Users 返回用户端口。
func (r *Repos) Users() app.UserPort { return r.users }

// Diggs 返回点赞端口。
func (r *Repos) Diggs() app.DiggPort { return r.diggs }

// Collections 返回合集仓储。
func (r *Repos) Collections() collection.Repository { return r.collectionRepo }

// Projects 返回项目仓储（与合集并列的独立内容实体）。
func (r *Repos) Projects() project.Repository { return r.projectRepo }

// Outlines 返回当前归属的目录树 fake。
//
// 它不是 app.Repos 的方法：只有经 namedRepos 拿到的树仓储视图才有 Outlines()，
// 类型上保证测试和生产一样不会绕过归属直接读树。
func (r *Repos) Outlines() outline.Repository { return r.outlineRepo }

// NamedOutlineFor 返回具名树表仓储在有状态假仓储里的等价物。
//
// 假仓储不按表拆数据：它只有一个内存节点集合，用例层的规则与事务回滚语义
// 与表名无关，因此两种 kind 都指向同一份有状态 fake。生产实现按表名分派，
// 真 MySQL 契约用例（HTTP 端到端）负责钉住那一份行为。
func (r *Repos) NamedOutlineFor(_ context.Context, _ outline.OwnerKind) outline.Repository {
	return r.outlineRepo
}

// FakeGroups 返回分组 fake（ADR-0019）。
func (r *Repos) FakeGroups() *FakeGroups { return r.groupRepo }

// FakeCounters 返回计数 fake。
func (r *Repos) FakeCounters() *Counters { return r.counters }

// FakeComments 返回评论 fake。
func (r *Repos) FakeComments() *Comments { return r.comments }

// FakeUsers 返回用户 fake。
func (r *Repos) FakeUsers() *Users { return r.users }

// FakeDiggs 返回点赞 fake。
func (r *Repos) FakeDiggs() *Diggs { return r.diggs }

// ── app.Repos 接口实现 ──

// Articles 返回文章仓储。
func (r *Repos) Articles() domain.Repository { return r.articleRepo }

// Categories 返回分类仓储。
func (r *Repos) Categories() taxonomy.CategoryRepository { return r.categoryRepo }

// Tags 返回标签仓储。
func (r *Repos) Tags() taxonomy.TagRepository { return r.tagRepo }

// Favorites 返回收藏仓储。
func (r *Repos) Favorites() favorite.Repository { return r.favoriteRepo }

// Tops 返回置顶仓储。
func (r *Repos) Tops() top.Repository { return r.topRepo }

// HotTops 返回热门置顶仓储。
func (r *Repos) HotTops() hottop.Repository { return r.hotTopRepo }

// ViewHistory 返回浏览历史仓储。
func (r *Repos) ViewHistory() viewhistory.Repository { return r.historyRepo }

// Reviews 返回审核任务仓储。
func (r *Repos) Reviews() review.Repository { return r.reviewRepo }

// Risks 返回合规判定记录仓储（票 312 / ADR-0024）。
func (r *Repos) Risks() risk.Repository { return r.riskRepo }

// FakeRisks 返回风险记录 fake 本身（测试断言其内部状态时用）。
func (r *Repos) FakeRisks() *RiskRepo { return r.riskRepo }

// AuthorStats 返回作者统计端口。
func (r *Repos) AuthorStats() app.AuthorStatsPort { return r.authorStats }

// Outbox 返回事件出口。
func (r *Repos) Outbox() app.OutboxPort { return r.outbox }

// ── 具体类型访问（测试断言用）──

// FakeArticles 返回文章仓储 fake。
func (r *Repos) FakeArticles() *ArticleRepo { return r.articleRepo }

// FakeCategories 返回分类仓储 fake。
func (r *Repos) FakeCategories() *CategoryRepo { return r.categoryRepo }

// FakeTags 返回标签仓储 fake。
func (r *Repos) FakeTags() *TagRepo { return r.tagRepo }

// FakeFavorites 返回收藏仓储 fake。
func (r *Repos) FakeFavorites() *FavoriteRepo { return r.favoriteRepo }

// FakeTops 返回置顶仓储 fake。
func (r *Repos) FakeTops() *TopRepo { return r.topRepo }

// FakeHotTops 返回热门置顶仓储 fake。
func (r *Repos) FakeHotTops() *HotTopRepo { return r.hotTopRepo }

// FakeCollections 返回合集仓储 fake。
func (r *Repos) FakeCollections() *CollectionRepo { return r.collectionRepo }

// FakeProjects 返回项目仓储 fake。
func (r *Repos) FakeProjects() *ProjectRepo { return r.projectRepo }

// FakeOutlines 返回目录树仓储 fake。
func (r *Repos) FakeOutlines() *OutlineRepo { return r.outlineRepo }

// FakeHistory 返回浏览历史仓储 fake。
func (r *Repos) FakeHistory() *ViewHistoryRepo { return r.historyRepo }

// FakeReviews 返回审核任务仓储 fake。
func (r *Repos) FakeReviews() *ReviewRepo { return r.reviewRepo }

// FakeAuthorStats 返回作者统计 fake。
func (r *Repos) FakeAuthorStats() *AuthorStats { return r.authorStats }

// FakeOutbox 返回 outbox fake。
func (r *Repos) FakeOutbox() *Outbox { return r.outbox }

// snapshotAll 为事务回滚保存全部**有状态**依赖。
//
// 用 map 而不是切片：以后加端口不必同步改下标，少一类"加了三处漏了一处"的错。
// 只读端口（Users）不参与：它没有状态可回滚。
func (r *Repos) snapshotAll() map[string]any {
	return map[string]any{
		"articles":    r.articleRepo.Snapshot(),
		"categories":  r.categoryRepo.Snapshot(),
		"tags":        r.tagRepo.Snapshot(),
		"favorites":   r.favoriteRepo.Snapshot(),
		"tops":        r.topRepo.Snapshot(),
		"hottops":     r.hotTopRepo.Snapshot(),
		"history":     r.historyRepo.Snapshot(),
		"reviews":     r.reviewRepo.Snapshot(),
		"stats":       r.authorStats.Snapshot(),
		"outbox":      r.outbox.Snapshot(),
		"counters":    r.counters.Snapshot(),
		"comments":    r.comments.Snapshot(),
		"diggs":       r.diggs.Snapshot(),
		"collections": r.collectionRepo.Snapshot(),
		"projects":    r.projectRepo.Snapshot(),
		"outlines":    r.outlineRepo.Snapshot(),
	}
}

// restoreAll 用快照覆盖全部有状态依赖。
func (r *Repos) restoreAll(snaps map[string]any) {
	r.articleRepo.RestoreState(snaps["articles"])
	r.categoryRepo.RestoreState(snaps["categories"])
	r.tagRepo.RestoreState(snaps["tags"])
	r.favoriteRepo.RestoreState(snaps["favorites"])
	r.topRepo.RestoreState(snaps["tops"])
	r.hotTopRepo.RestoreState(snaps["hottops"])
	r.historyRepo.RestoreState(snaps["history"])
	r.reviewRepo.RestoreState(snaps["reviews"])
	r.authorStats.RestoreState(snaps["stats"])
	r.outbox.RestoreState(snaps["outbox"])
	r.counters.RestoreState(snaps["counters"])
	r.comments.RestoreState(snaps["comments"])
	r.diggs.RestoreState(snaps["diggs"])
	r.collectionRepo.RestoreState(snaps["collections"])
	r.projectRepo.RestoreState(snaps["projects"])
	r.outlineRepo.RestoreState(snaps["outlines"])
}

// Tx 是 app.TxManager 的实现。
//
// 关键能力：fn 返回错误时，把全部仓储恢复到调用前的快照——
// 这样才能测"事务回滚后仓储无副作用"，而这正是 gomock 做不到的事。
type Tx struct {
	repos *Repos

	mu        sync.Mutex
	calls     int
	reads     int
	commits   int
	rollbacks int
	active    int
	failNext  error
}

// NewTx 构造事务替身。
func NewTx(repos *Repos) *Tx { return &Tx{repos: repos} }

// WithinTx 执行 fn；出错则回滚全部 fake 仓储。
func (t *Tx) WithinTx(ctx context.Context, fn func(ctx context.Context, r app.Repos) error) error {
	// active 记录"此刻是否有一个事务正在执行"。发布质量闸门的用例测试用它
	// 断言评分调用没有发生在事务内（票 306 / ADR-0023）。
	t.mu.Lock()
	t.calls++
	t.active++
	injected := t.failNext
	t.failNext = nil
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.active--
		t.mu.Unlock()
	}()

	if injected != nil {
		return injected
	}

	snaps := t.repos.snapshotAll()
	err := fn(ctx, t.repos)
	if err != nil {
		t.repos.restoreAll(snaps)
		t.mu.Lock()
		t.rollbacks++
		t.mu.Unlock()
		return err
	}

	t.mu.Lock()
	t.commits++
	t.mu.Unlock()
	return nil
}

// ReadOnly 在无事务快照下执行纯读用例，不计入 WithinTx 的 Calls/Commits。
func (t *Tx) ReadOnly(ctx context.Context, fn func(ctx context.Context, r app.Repos) error) error {
	t.mu.Lock()
	t.reads++
	injected := t.failNext
	t.failNext = nil
	t.mu.Unlock()

	if injected != nil {
		return injected
	}
	return fn(ctx, t.repos)
}

// Reads 返回无事务只读调用次数。
func (t *Tx) Reads() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.reads
}

// Active 返回当前是否有一个 WithinTx 正在执行（>0 表示在事务内）。
//
// 用例测试用它证明"评分调用发生在数据库事务之外"：评测 fake 被调用时
// Active() 必须是 0（票 306）—— 评分进事务会把连接池钉死 5–30 秒。
func (t *Tx) Active() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.active
}

// FailNext 让下一次 WithinTx 直接失败（模拟"事务都没开起来"）。
func (t *Tx) FailNext(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failNext = err
}

// Calls 返回事务开启次数。
func (t *Tx) Calls() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.calls
}

// Commits 返回成功提交次数。
func (t *Tx) Commits() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.commits
}

// Rollbacks 返回回滚次数。
func (t *Tx) Rollbacks() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rollbacks
}

// AuthorStats 是 app.AuthorStatsPort 的可观测 fake。
type AuthorStats struct {
	mu      sync.Mutex
	deltas  map[domain.UserID][2]int
	visited map[domain.UserID]int64
	fault   fault
	count   counter
}

// NewAuthorStats 构造空的作者统计 fake。
func NewAuthorStats() *AuthorStats {
	return &AuthorStats{deltas: make(map[domain.UserID][2]int), visited: make(map[domain.UserID]int64)}
}

// SeedVisited 预置某作者的累计阅读总数（ArticleVisitedTotal 的返回值）。
func (s *AuthorStats) SeedVisited(authorID domain.UserID, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.visited[authorID] = total
}

// ArticleVisitedTotal 返回预置的累计阅读数；未预置按 0。
func (s *AuthorStats) ArticleVisitedTotal(_ context.Context, authorID domain.UserID) (int64, error) {
	s.count.inc("ArticleVisitedTotal")
	if err := s.fault.take("ArticleVisitedTotal"); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.visited[authorID], nil
}

// FailNext 注入一次性故障。
func (s *AuthorStats) FailNext(method string, err error) { s.fault.FailNext(method, err) }

// Calls 返回调用次数。
func (s *AuthorStats) Calls(method string) int { return s.count.Calls(method) }

// ApplyArticleDelta 记录增量。
func (s *AuthorStats) ApplyArticleDelta(_ context.Context, authorID domain.UserID, articleDelta, viewDelta int) error {
	s.count.inc("ApplyArticleDelta")
	if err := s.fault.take("ApplyArticleDelta"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.deltas[authorID]
	s.deltas[authorID] = [2]int{cur[0] + articleDelta, cur[1] + viewDelta}
	return nil
}

// Delta 返回某作者的累计增量（文章数, 浏览量）。
func (s *AuthorStats) Delta(authorID domain.UserID) (articleDelta, viewDelta int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.deltas[authorID]
	return d[0], d[1]
}

// Outbox 是 app.OutboxPort 的内存实现。
type Outbox struct {
	mu     sync.Mutex
	events []app.Event
	fault  fault
	count  counter
}

// NewOutbox 构造空 outbox。
func NewOutbox() *Outbox { return &Outbox{} }

// FailNext 注入一次性故障。
func (o *Outbox) FailNext(method string, err error) { o.fault.FailNext(method, err) }

// Emit 记录一条事件。
func (o *Outbox) Emit(_ context.Context, e app.Event) error {
	o.count.inc("Emit")
	if err := o.fault.take("Emit"); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, e)
	return nil
}

// Events 返回已记录事件。
func (o *Outbox) Events() []app.Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]app.Event(nil), o.events...)
}

// Names 返回已记录事件名，便于断言"发布了哪几种事件"。
func (o *Outbox) Names() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]string, 0, len(o.events))
	for _, e := range o.events {
		out = append(out, e.Name)
	}
	return out
}

// Calls 返回 Emit 调用次数。
func (o *Outbox) Calls() int { return o.count.Calls("Emit") }

// Clock 是 app.Clock 的可控实现。
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

// NewClock 从给定时刻开始。
func NewClock(at time.Time) *Clock { return &Clock{now: at} }

// Now 返回当前时间。
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance 前进 d。
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// Set 设定时间。
func (c *Clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// IDGen 是 app.IDGen 的固定序列实现，保证 golden 可复现。
type IDGen struct {
	mu      sync.Mutex
	article uint64
	review  uint64
	folder  uint64
}

// NewIDGen 从 start 开始递增。
func NewIDGen(start uint64) *IDGen {
	return &IDGen{article: start, review: start, folder: start}
}

// NextArticleID 返回下一个文章 ID。
func (g *IDGen) NextArticleID() domain.ArticleID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.article++
	return ctype.NewID(g.article)
}

// NextReviewTaskID 返回下一个审核任务 ID。
func (g *IDGen) NextReviewTaskID() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.review++
	return g.review
}

// NextCollectionID 返回下一个合集 ID。
//
// 与文章 ID 用同一个计数器：测试里"这一批 ID"只关心唯一且可复现，
// 不关心跨类型的间距（生产用雪花，天然不撞）。
func (g *IDGen) NextCollectionID() collection.ID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.article++
	return ctype.NewID(g.article)
}

// NextFolderID 返回下一个收藏夹 ID。
func (g *IDGen) NextFolderID() favorite.ID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.folder++
	return ctype.NewID(g.folder)
}

// NextProjectID 返回下一个项目 ID。
//
// 与 NextCollectionID 同一做法：测试里只关心唯一且可复现，
// 不关心跨类型间距（生产用雪花，天然不撞）。
func (g *IDGen) NextProjectID() project.ID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.article++
	return ctype.NewID(g.article)
}

// NextGroupID 返回下一个分组 ID（ADR-0019）。
func (g *IDGen) NextGroupID() grouping.ID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.article++
	return grouping.ID(ctype.NewID(g.article))
}

// NextGroupItemID 返回下一个条目归属行 ID。
func (g *IDGen) NextGroupItemID() ctype.ID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.article++
	return ctype.NewID(g.article)
}

// NextOutlineNodeID 返回下一个目录树节点 ID。
//
// 与文章 / 合集 / 项目共用计数器：测试只关心唯一且可复现。
func (g *IDGen) NextOutlineNodeID() outline.ID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.article++
	return ctype.NewID(g.article)
}
