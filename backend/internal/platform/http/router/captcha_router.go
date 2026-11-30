package router

import (
	"myblogx/internal/platform/captcha"

	"github.com/gin-gonic/gin"
)

// CaptchaRouter 注册验证码路由。
func CaptchaRouter(r *gin.RouterGroup, app *captcha.Handler) {
	if app == nil {
		panic("router: 验证码处理器未注入（应经 router.Handlers.Captcha 显式传入）")
	}
	r.GET("/imagecaptcha", app.Image)
}
