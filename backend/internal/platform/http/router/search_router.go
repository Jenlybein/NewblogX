package router

import (
	mw "myblogx/internal/platform/http/middleware"
	searchhttp "myblogx/internal/search/adapter/http"

	"github.com/gin-gonic/gin"
)

// SearchRouter 注册搜索路由。
func SearchRouter(r *gin.RouterGroup, runtimeMw mw.Runtime, app *searchhttp.Handler) {
	if app == nil {
		panic("router: 搜索处理器未注入（应经 router.Handlers.Search 显式传入）")
	}
	_ = runtimeMw
	group := r.Group("search")
	group.GET("articles", app.ArticleSearch)
}
