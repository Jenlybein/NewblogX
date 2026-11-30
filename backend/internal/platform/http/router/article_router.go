package router

import (
	articlehttp "myblogx/internal/article/adapter/http"
	mw "myblogx/internal/platform/http/middleware"

	"github.com/gin-gonic/gin"
)

// ArticleRouter 注册 article 模块路由。
//
// 处理器由装配层经 router.Handlers 显式传入；未传入直接 panic 早暴露。
func ArticleRouter(r *gin.RouterGroup, runtimeMw mw.Runtime, app *articlehttp.Handler) {
	if app == nil {
		panic("router: article 处理器未注入（应经 router.Handlers.Article 显式传入）")
	}
	app.Register(r, runtimeMw.AuthMiddleware, runtimeMw.OptionalAuthMiddleware)
}
