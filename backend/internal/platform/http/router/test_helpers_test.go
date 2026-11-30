package router_test

import (
	"io"
	"os"
	"testing"

	aihttp "myblogx/internal/ai/adapter/http"
	analyticshttp "myblogx/internal/analytics/adapter/http"
	articlehttp "myblogx/internal/article/adapter/http"
	authhttp "myblogx/internal/auth/adapter/http"
	chathttp "myblogx/internal/chat/adapter/http"
	commenthttp "myblogx/internal/comment/adapter/http"
	filterhttp "myblogx/internal/filter/adapter/http"
	mediahttp "myblogx/internal/media/adapter/http"
	moderationhttp "myblogx/internal/moderation/adapter/http"
	notificationhttp "myblogx/internal/notification/adapter/http"
	"myblogx/internal/platform/captcha"
	"myblogx/internal/platform/http/router"
	searchhttp "myblogx/internal/search/adapter/http"
	sitehttp "myblogx/internal/site/adapter/http"
	socialhttp "myblogx/internal/social/adapter/http"
	userhttp "myblogx/internal/user/adapter/http"

	"github.com/gin-gonic/gin"
)

func TestMain(m *testing.M) {
	// 统一在并行测试启动前设置 gin 包级变量，避免 -race 在并行用例间报数据竞争。
	gin.SetMode(gin.TestMode)
	gin.DefaultErrorWriter = io.Discard
	os.Exit(m.Run())
}

// zeroHandlers 构造全量零值处理器：路由注册、契约对账与中间件探针只需停在路由/中间件层，
// 任何 handler 方法被真正调用都会 panic —— 在鉴权探针里这恰好证明中间件没拦住。
func zeroHandlers() router.Handlers {
	return router.Handlers{
		Site:         &sitehttp.Handler{},
		Analytics:    &analyticshttp.Handler{},
		Image:        &mediahttp.Handler{},
		Captcha:      &captcha.Handler{},
		Filter:       &filterhttp.Handler{},
		Moderation:   &moderationhttp.Handler{},
		Auth:         &authhttp.Handler{},
		User:         &userhttp.Handler{},
		Article:      &articlehttp.Handler{},
		Comment:      &commenthttp.Handler{},
		Chat:         &chathttp.Handler{},
		Notification: &notificationhttp.Handler{},
		Follow:       &socialhttp.Handler{},
		Search:       &searchhttp.Handler{},
		AI:           &aihttp.Handler{},
	}
}
