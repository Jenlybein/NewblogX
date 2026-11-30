package domain

import (
	"context"

	"myblogx/internal/platform/config"
)

// BannerRepository 是轮播图的持久化端口。
type BannerRepository interface {
	// List 按展示状态分页查询；hasMore 由多取一条判断。
	List(ctx context.Context, q BannerQuery) ([]Banner, bool, error)
	// Find 查一条轮播图。
	Find(ctx context.Context, id uint64) (Banner, error)
	// Create 新建轮播图。
	Create(ctx context.Context, b *Banner) error
	// Update 覆盖标题/封面/链接/展示状态。
	//
	// 标题走整体替换：传空串就是清空（后台要能把误填的标题改掉），
	// 调用方在不改标题时也必须把原值带上。
	//
	// 封面图在上传前就按 16:9 定形（ADR-0013），本接口只接收定形后的 URL，
	// 没有焦点/缩放一类的参数。
	Update(ctx context.Context, id uint64, title, cover, href string, show bool) error
	// Delete 批量删除，返回实际删除条数。
	Delete(ctx context.Context, ids []uint64) (int, error)
}

// ImageResolver 负责图片 ID 与 URL 的双向换算。
//
// 轮播图存的是 URL，但管理端编辑时要回填图片 ID；
// 图片表属于 media 模块，这里只声明需要的能力。
type ImageResolver interface {
	// URLByID 由图片 ID 取访问地址。
	URLByID(ctx context.Context, id uint64) (string, error)
	// IDsByURLs 批量由 URL 反查图片 ID。
	IDsByURLs(ctx context.Context, urls []string) (map[string]uint64, error)
}

// RuntimeConfig 是运行时站点配置的读写端口（窄接口，2 个方法）。
//
// 具体实现是 platform/config 的 *RuntimeConfigService（直接满足本接口，无需透传桥）。
// 十一个配置段都从这里走：站点模块是"配置"这件事的唯一写归属，其它模块只消费、不写。
type RuntimeConfig interface {
	// Snapshot 返回当前生效的完整运行时配置副本。
	Snapshot() config.RuntimeConfig
	// Mutate 在写锁保护下对指定配置段执行原子「读-改-写」（单事务写库 + 刷新缓存）。
	Mutate(sections []config.SectionName, fn func(*config.RuntimeConfig) error) error
}
