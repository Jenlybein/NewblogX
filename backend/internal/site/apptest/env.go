// Package apptest 提供站点模块的内存替身。
package apptest

import (
	"context"
	"sort"
	"sync"
	"time"

	"myblogx/conf"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/config"
	"myblogx/internal/site/app"
	"myblogx/internal/site/domain"
)

// Banners 是轮播图的内存实现。
//
// 封面图在上传前已定形（ADR-0013），轮播只有自己这一行数据：替身不再模拟
// 取景行的清理（取景表已在 #205 物理下线）。
type Banners struct {
	mu   sync.Mutex
	rows []domain.Banner
	next uint64
}

var _ domain.BannerRepository = (*Banners)(nil)

// NewBanners 构造空仓库。
func NewBanners() *Banners {
	return &Banners{next: 1}
}

// List 实现 domain.BannerRepository。
func (b *Banners) List(_ context.Context, q domain.BannerQuery) ([]domain.Banner, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	q = q.Normalize()
	var hit []domain.Banner
	for _, row := range b.rows {
		if q.Show != nil && row.Show != *q.Show {
			continue
		}
		hit = append(hit, row)
	}
	sort.SliceStable(hit, func(i, j int) bool { return hit[i].CreatedAt.After(hit[j].CreatedAt) })
	offset := q.Offset()
	if offset >= len(hit) {
		return nil, false, nil
	}
	hit = hit[offset:]
	hasMore := len(hit) > q.Limit
	if hasMore {
		hit = hit[:q.Limit]
	}
	return hit, hasMore, nil
}

// Find 实现 domain.BannerRepository。
func (b *Banners) Find(_ context.Context, id uint64) (domain.Banner, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, row := range b.rows {
		if row.ID.Uint64() == id {
			return row, nil
		}
	}
	return domain.Banner{}, apperr.New(apperr.CodeBannerNotFound)
}

// Create 实现 domain.BannerRepository。
func (b *Banners) Create(_ context.Context, banner *domain.Banner) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if banner.ID.IsZero() {
		banner.ID = ctype.NewID(b.next)
		b.next++
	}
	now := time.Now()
	banner.CreatedAt = now
	banner.UpdatedAt = now
	stored := *banner
	b.rows = append(b.rows, stored)
	return nil
}

// Update 实现 domain.BannerRepository。
func (b *Banners) Update(_ context.Context, id uint64, title, cover, href string, show bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.rows {
		if b.rows[i].ID.Uint64() == id {
			b.rows[i].Title = title
			b.rows[i].Cover = cover
			b.rows[i].Href = href
			b.rows[i].Show = show
			b.rows[i].UpdatedAt = time.Now()
			return nil
		}
	}
	return apperr.New(apperr.CodeBannerNotFound)
}

// Delete 实现 domain.BannerRepository。
func (b *Banners) Delete(_ context.Context, ids []uint64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	want := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	kept := make([]domain.Banner, 0, len(b.rows))
	count := 0
	for _, row := range b.rows {
		if _, ok := want[row.ID.Uint64()]; ok {
			count++
			continue
		}
		kept = append(kept, row)
	}
	b.rows = kept
	return count, nil
}

// All 返回全部轮播图（测试断言用）。
func (b *Banners) All() []domain.Banner {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]domain.Banner(nil), b.rows...)
}

// Images 是图片换算的内存实现。
type Images struct {
	mu       sync.Mutex
	urlByID  map[uint64]string
	idByURL  map[string]uint64
	unusable map[uint64]struct{}
}

var _ domain.ImageResolver = (*Images)(nil)

// NewImages 构造空换算表。
func NewImages() *Images {
	return &Images{
		urlByID:  make(map[uint64]string),
		idByURL:  make(map[string]uint64),
		unusable: make(map[uint64]struct{}),
	}
}

// Put 登记一张可用图片。
func (i *Images) Put(id uint64, url string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.urlByID[id] = url
	i.idByURL[url] = id
}

// MarkUnusable 把图片标成不可用（已删除/审核不通过）。
func (i *Images) MarkUnusable(id uint64) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.unusable[id] = struct{}{}
	delete(i.urlByID, id)
}

// URLByID 实现 domain.ImageResolver。
func (i *Images) URLByID(_ context.Context, id uint64) (string, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	url, ok := i.urlByID[id]
	if !ok {
		return "", apperr.New(apperr.CodeImageUnavailable)
	}
	return url, nil
}

// IDsByURLs 实现 domain.ImageResolver。
func (i *Images) IDsByURLs(_ context.Context, urls []string) (map[string]uint64, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	out := make(map[string]uint64, len(urls))
	for _, url := range urls {
		if id, ok := i.idByURL[url]; ok {
			out[url] = id
		}
	}
	return out, nil
}

// Runtime 是运行时配置的内存实现（仅 2 个方法，与 app.RuntimeConfig 对齐）。
type Runtime struct {
	mu  sync.Mutex
	cfg config.RuntimeConfig
}

var _ app.RuntimeConfig = (*Runtime)(nil)

// NewRuntime 构造初始配置。
//
// 装饰段给"上线即可见"的默认值，与 site_default_settings.yaml 一致：
// 替身若用零值，任何依赖默认开着的用例都会悄悄变成反面。
func NewRuntime(site conf.Site, ai conf.AI) *Runtime {
	return &Runtime{
		cfg: config.RuntimeConfig{
			Site: site,
			AI:   ai,
			Deco: conf.Deco{Charm: conf.Charm{Enable: true, LogoSize: conf.CharmLogoSizeDefault}},
		},
	}
}

// Snapshot 实现 domain.RuntimeConfig。
func (r *Runtime) Snapshot() config.RuntimeConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneRuntimeConfig(r.cfg)
}

// Mutate 实现 domain.RuntimeConfig：加锁读-改-写，fn 返回错误时不改内存状态。
func (r *Runtime) Mutate(_ []config.SectionName, fn func(*config.RuntimeConfig) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	draft := cloneRuntimeConfig(r.cfg)
	if err := fn(&draft); err != nil {
		return err
	}
	r.cfg = cloneRuntimeConfig(draft)
	return nil
}

// Set 在测试初始化阶段直接修改内存替身状态。
func (r *Runtime) Set(fn func(*config.RuntimeConfig)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(&r.cfg)
}

func cloneRuntimeConfig(c config.RuntimeConfig) config.RuntimeConfig {
	out := c
	if c.AI.SceneSkills != nil {
		out.AI.SceneSkills = make(map[string][]string, len(c.AI.SceneSkills))
		for k, v := range c.AI.SceneSkills {
			if v != nil {
				out.AI.SceneSkills[k] = append([]string(nil), v...)
			}
		}
	}
	if c.AI.Profiles != nil {
		out.AI.Profiles = make(map[string]conf.AIProfile, len(c.AI.Profiles))
		for k, v := range c.AI.Profiles {
			out.AI.Profiles[k] = v
		}
	}
	if c.AI.SceneRoutes != nil {
		out.AI.SceneRoutes = make(map[string]string, len(c.AI.SceneRoutes))
		for k, v := range c.AI.SceneRoutes {
			out.AI.SceneRoutes[k] = v
		}
	}
	if c.Storage.Whitelist != nil {
		out.Storage.Whitelist = append([]string(nil), c.Storage.Whitelist...)
	}
	if c.ContentFilter.Words != nil {
		out.ContentFilter.Words = append([]conf.ContentFilterWord(nil), c.ContentFilter.Words...)
	}
	if c.ContentFilter.Whitelist != nil {
		out.ContentFilter.Whitelist = append([]string(nil), c.ContentFilter.Whitelist...)
	}
	if c.ContentFilter.WhitelistPhrases != nil {
		out.ContentFilter.WhitelistPhrases = append([]string(nil), c.ContentFilter.WhitelistPhrases...)
	}
	return out
}

// Env 打包一组替身。
type Env struct {
	Banners *Banners
	Images  *Images
	Runtime *Runtime
	Service *app.Service
}

// NewEnv 用给定配置构造一整套替身。
func NewEnv(site conf.Site, ai conf.AI, version, qqURL string) *Env {
	banners := NewBanners()
	images := NewImages()
	runtime := NewRuntime(site, ai)
	return &Env{
		Banners: banners,
		Images:  images,
		Runtime: runtime,
		Service: app.New(banners, images, runtime, version, func() string { return qqURL }, nil, nil),
	}
}

// NewEnvWithAIReady 与 NewEnv 相同，但注入 aiReady 判定。
//
// 用途：验证「AI 不可用时拒绝开质量闸门」这类**保存前校验**（ADR-0023 / ADR-0037）。
// newEnv 传的是 nil（不校验），所以在那些用例里必须显式装一套。
func NewEnvWithAIReady(aiReady func() bool) *Env {
	banners := NewBanners()
	images := NewImages()
	runtime := NewRuntime(conf.Site{}, conf.AI{})
	return &Env{
		Banners: banners,
		Images:  images,
		Runtime: runtime,
		Service: app.New(banners, images, runtime, "test", func() string { return "" }, nil, aiReady),
	}
}

// NewDefaultService 用空配置组装服务（路由表测试用）。
func NewDefaultService() *app.Service {
	return NewEnv(conf.Site{}, conf.AI{}, "test", "").Service
}
