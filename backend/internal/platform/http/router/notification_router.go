package router

import (
	notificationhttp "myblogx/internal/notification/adapter/http"
	mw "myblogx/internal/platform/http/middleware"

	"github.com/gin-gonic/gin"
)

// GlobalNotifRouter 注册全局公告路由。
func GlobalNotifRouter(r *gin.RouterGroup, runtimeMw mw.Runtime, app *notificationhttp.Handler) {
	if app == nil {
		panic("router: 通知处理器未注入（应经 router.Handlers.Notification 显式传入）")
	}

	group := r.Group("global_notif")
	authGroup := group.Group("", runtimeMw.AuthMiddleware)
	adminGroup := authGroup.Group("", mw.AdminMiddleware)

	authGroup.GET("", mw.BindQuery[notificationhttp.GlobalListRequest], app.GlobalList)
	authGroup.POST("read", mw.BindJson[notificationhttp.IDListRequest], app.GlobalRead)
	authGroup.DELETE("user", mw.BindJson[notificationhttp.IDListRequest], app.GlobalUserRemove)

	adminGroup.POST("", mw.CaptureLog(mw.ReqBody), mw.BindJson[notificationhttp.GlobalCreateRequest], app.GlobalCreate)
	adminGroup.DELETE("", mw.CaptureLog(mw.ReqBody), mw.BindJson[notificationhttp.IDListRequest], app.GlobalAdminRemove)
}

// SitemsgRouter 注册站内信路由。
func SitemsgRouter(r *gin.RouterGroup, runtimeMw mw.Runtime, app *notificationhttp.Handler) {
	if app == nil {
		panic("router: 通知处理器未注入（应经 router.Handlers.Notification 显式传入）")
	}

	group := r.Group("sitemsg")
	authGroup := group.Group("", runtimeMw.AuthMiddleware)

	authGroup.GET("", mw.BindQuery[notificationhttp.MessageListRequest], app.Messages)
	authGroup.POST("", mw.BindJson[notificationhttp.MessageSelectRequest], app.MessageRead)
	authGroup.DELETE("", mw.BindJson[notificationhttp.MessageSelectRequest], app.MessageRemove)

	authGroup.GET("conf", app.Conf)
	authGroup.PUT("conf", mw.BindJson[notificationhttp.ConfRequest], app.ConfUpdate)

	authGroup.GET("user", app.Unread)
}
