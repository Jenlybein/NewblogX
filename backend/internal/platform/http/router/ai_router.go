package router

import (
	aihttp "myblogx/internal/ai/adapter/http"
	mw "myblogx/internal/platform/http/middleware"

	"github.com/gin-gonic/gin"
)

// AIRouter 注册 AI 路由。
func AIRouter(r *gin.RouterGroup, runtimeMw mw.Runtime, app *aihttp.Handler) {
	if app == nil {
		panic("router: AI 处理器未注入（应经 router.Handlers.AI 显式传入）")
	}

	group := r.Group("ai")
	authGroup := group.Group("", runtimeMw.AuthMiddleware)
	adminGroup := authGroup.Group("", mw.AdminMiddleware)

	group.POST("scoring/article", runtimeMw.OptionalAuthMiddleware, mw.BindJson[aihttp.ScoringRequest], app.Scoring)
	authGroup.POST("metainfo", mw.BindJson[aihttp.BaseRequest], app.MetaInfo)
	authGroup.POST("overwrite", mw.BindJson[aihttp.OverwriteRequest], app.Overwrite)
	authGroup.POST("diagnose", mw.BindJson[aihttp.DiagnoseRequest], app.Diagnose)
	authGroup.POST("search/list", mw.BindJson[aihttp.BaseRequest], app.SearchList)
	authGroup.POST("search/llm", mw.BindJson[aihttp.BaseRequest], app.SearchLLM)

	// 全站智能体运行态（能力查询 / 创建 / 断点续传 SSE / 主动取消 / DOM 工具回执）。
	authGroup.GET("agent/capabilities", app.AgentCapabilities)
	authGroup.POST("agent/runs", mw.BindJson[aihttp.AgentRunCreateRequest], app.AgentRunCreate)
	authGroup.GET("agent/runs/:id/stream", mw.BindUri[aihttp.AgentRunIDRequest], app.AgentRunStream)
	authGroup.POST("agent/runs/:id/cancel", mw.BindUri[aihttp.AgentRunIDRequest], app.AgentRunCancel)
	authGroup.POST("agent/runs/:id/tool-result", mw.BindUri[aihttp.AgentRunIDRequest], mw.BindJson[aihttp.AgentRunToolResultRequest], app.AgentRunToolResult)

	// 模型配置列表（管理员）：静态路径必须先于 :id 注册，否则会被通配吃掉。
	adminGroup.GET("providers/vendors", app.ProviderVendors)
	adminGroup.GET("providers", app.ProviderList)
	adminGroup.POST("providers", mw.CaptureLog(mw.ReqBody), app.ProviderCreate)
	adminGroup.PUT("providers/:id", mw.CaptureLog(mw.ReqBody), mw.BindUri[aihttp.ProviderIDRequest], app.ProviderUpdate)
	adminGroup.POST("providers/:id/enable", mw.CaptureLog(mw.ReqBody), mw.BindUri[aihttp.ProviderIDRequest], app.ProviderEnable)
	adminGroup.DELETE("providers/:id", mw.CaptureLog(mw.ReqBody), mw.BindUri[aihttp.ProviderIDRequest], app.ProviderRemove)
}
