package app

import (
	"context"
	redis_service "myblogx/internal/platform/redis"
	"myblogx/internal/platform/redis/redis_site"

	"myblogx/conf"
	articleapp "myblogx/internal/article/app"
	articledomain "myblogx/internal/article/domain"
	"myblogx/internal/kernel/ctype"
	mediamysql "myblogx/internal/media/adapter/mysql"
	sitecfg "myblogx/internal/platform/config"
	sitehttp "myblogx/internal/site/adapter/http"
	sitemysql "myblogx/internal/site/adapter/mysql"
	siteapp "myblogx/internal/site/app"
	sitedomain "myblogx/internal/site/domain"

	"gorm.io/gorm"
)

// WireSite 装配站点模块并返回路由处理器。
func WireSite(infra *Infra) *sitehttp.Handler {
	if infra == nil {
		return nil
	}
	var runtimePort siteapp.RuntimeConfig
	if infra.RuntimeSite != nil {
		runtimePort = infra.RuntimeSite
	}
	svc := siteapp.New(
		sitemysql.NewBanner(infra.DB),
		&siteImageResolver{db: infra.DB},
		runtimePort,
		infra.Version,
		func() string {
			if infra.RuntimeSite == nil {
				return ""
			}
			return infra.RuntimeSite.GetRuntimeOAuth().Url()
		},
		infra.Logger,
		// AI 可用性现读闭包（票 306 / ADR-0023）：开「发布质量闸门」时校验它。
		// 判定口径与 AI 模块的 specFromConfig 一致：总闸开着且至少有一条启用的
		// 模型配置，才算"真的能调"。
		aiReadyFunc(infra),
	)
	// 右栏卡片：配置表 + 三种内置卡的数据源。
	// 热门文章 / 评论 / 标签是站点模块自己的只读投影；推荐合集卡读的篇数与
	// 封面回退依赖目录树遍历，改由 article 模块的读模型经端口注入（#223）。
	sidebar := siteapp.NewSidebar(
		sitemysql.NewSidebar(infra.DB),
		sitemysql.NewSidebarData(infra.DB, &sidebarCollectionReader{
			svc:       newArticleService(infra),
			effective: infra.Effective,
		}),
		infra.Logger,
	)
	// 站点访问量：每次读取公开配置记一次（口径与迁移前一致）。
	redisOpts := redis_service.Options{Client: infra.Redis, Logger: infra.Logger}
	// 词表保存即生效的另一半（ADR-0032 / 票 396）：保存成功后按新词表原子重建
	// 过滤引擎。回调里不返回 error —— 保存已经落库，重建失败只意味着"旧词表继续
	// 生效"，那是引擎 Rebuild 的既定语义，不该把一次成功的保存变成失败。
	svc.SetContentFilterChangedHook(func(contentFilter conf.ContentFilter) {
		rebuildContentFilter(infra, contentFilter)
	})
	svc.SetAIProviderChecker(aiProviderExistsFunc(infra))
	return sitehttp.NewHandler(svc, func(ip, userAgent string) {
		redis_site.SetFlow(redisOpts, ip, userAgent)
	}, sitehttp.WithSidebar(sidebar), sitehttp.WithDisplay(ImageDisplay()))
}

// siteImageResolver 把 media 模块的图片查询适配成站点模块的端口。
type siteImageResolver struct {
	db *gorm.DB
}

// URLByID 由图片 ID 取访问地址。
func (r *siteImageResolver) URLByID(_ context.Context, id uint64) (string, error) {
	return mediamysql.ResolveURLByID(r.db, id)
}

// IDsByURLs 批量由 URL 反查图片 ID。
func (r *siteImageResolver) IDsByURLs(_ context.Context, urls []string) (map[string]uint64, error) {
	out := make(map[string]uint64, len(urls))
	for _, url := range urls {
		id, ok, err := mediamysql.FindIDByURL(r.db, url)
		if err != nil {
			return nil, err
		}
		if ok {
			out[url] = id
		}
	}
	return out, nil
}

// sidebarCollectionReader 把 article 模块的合集卡片读模型适配成站点右栏端口。
//
// 右栏是读者端公开读面，所以「显示非管理员发布文章」开关与合集列表卡片同源：
// 每请求从站点运行时配置现读（ADR-0015 决策 4 的 Provider 闭包口径）。
type sidebarCollectionReader struct {
	svc       *articleapp.Service
	effective *sitecfg.EffectiveConfig
}

// RecommendedCollections 取展示中的合集卡片（篇数与封面回退由 article 读模型算好）。
func (r *sidebarCollectionReader) RecommendedCollections(
	ctx context.Context, limit int,
) ([]sitedomain.SidebarCollection, error) {
	onlyAdminAuthors := r.effective.OnlyAdminAuthors()
	cards, _, err := r.svc.ListCollectionCards(ctx, onlyAdminAuthors, articledomain.Page{Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]sitedomain.SidebarCollection, 0, len(cards))
	for _, card := range cards {
		out = append(out, sitedomain.SidebarCollection{
			ID:           ctype.ID(card.ID),
			Title:        card.Title,
			Description:  card.Description,
			Cover:        card.Cover,
			ArticleCount: card.ArticleCount,
		})
	}
	return out, nil
}

// aiReadyFunc 返回「AI 现在能不能真的被调用」的现读判定。
//
// 它只服务于保存前校验（开「发布质量闸门」要求 AI 可用，票 306 / ADR-0023）。
// 做成闭包而不是启动时快照：总闸与模型配置都能在后台热改，判定必须跟着走。
// aiService 在装配顺序上可能晚于站点模块，因此取不到时按"不可用"处理——
// 这条只是拦住"开闸门"，不会让任何既有功能失效。
func aiReadyFunc(infra *Infra) func() bool {
	return func() bool {
		if infra == nil || aiService == nil {
			return false
		}
		return aiService.Ready()
	}
}

// aiProviderExistsFunc 返回「模型配置池中是否存在该 ID」的现读校验闭包（#535）。
func aiProviderExistsFunc(infra *Infra) func(string) bool {
	return func(id string) bool {
		if infra == nil || aiProviders == nil {
			return false
		}
		return aiProviders.ByID(id) != nil
	}
}
