// 路由模块入口

package router

import (
	"errors"
	"myblogx/internal/platform/captcha"
	"myblogx/internal/platform/health"
	"myblogx/internal/platform/safego"
	"net"
	"net/http"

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
	"myblogx/internal/platform/http/middleware"
	searchhttp "myblogx/internal/search/adapter/http"
	sitehttp "myblogx/internal/site/adapter/http"
	socialhttp "myblogx/internal/social/adapter/http"
	userhttp "myblogx/internal/user/adapter/http"

	"github.com/gin-gonic/gin"
)

// Handlers 是合成根显式交给路由树的全部模块处理器（ADR-0002 约束 6）。
//
// 所有模块处理器均由装配层构造后经这里显式传入，路由包不持有任何包级可变状态。
type Handlers struct {
	Site         *sitehttp.Handler
	Analytics    *analyticshttp.Handler
	Image        *mediahttp.Handler
	Captcha      *captcha.Handler
	Filter       *filterhttp.Handler
	Moderation   *moderationhttp.Handler
	Auth         *authhttp.Handler
	User         *userhttp.Handler
	Article      *articlehttp.Handler
	Comment      *commenthttp.Handler
	Chat         *chathttp.Handler
	Notification *notificationhttp.Handler
	Follow       *socialhttp.Handler
	Search       *searchhttp.Handler
	AI           *aihttp.Handler
}

// NewEngine 组装完整路由树，但不监听端口。
//
// 为什么要单独抽出来：`contract_routes_test.go` 要拿真实路由表和契约对账。
// 如果测试里另抄一份挂载顺序，将来在这里加了个 Router 而测试没跟上，
// 测试就会给出假绿（少挂的那部分没人对账）或假红（对着旧清单比）。
// 让生产与测试走同一个函数，是这类"清单必须与代码同步"的唯一可靠做法。
// registry 是后台组件的健康状态注册表，/health/ready 读它。
// 单独传而不是塞进 RuntimeOptions：那个结构体是 NewRuntime 的构造参数，
// 塞进去就成了"顺手抓一把依赖往下传"，正是 R2 要消灭的形状。
func NewEngine(opts middleware.RuntimeOptions, registry *health.Registry, handlers Handlers) *gin.Engine {
	r := gin.New()
	r.Use(gin.LoggerWithConfig(gin.LoggerConfig{
		SkipPaths: []string{"/health"},
	}))
	r.Use(gin.Recovery())
	r.Use(middleware.CorsMiddleware())
	mwRuntime := middleware.NewRuntime(opts)

	r.Static("/uploads", "./uploads")
	HealthRouter(r, registry)

	nr := r.Group("/api")
	nr.Use(mwRuntime.LogMiddleware)

	SiteRouter(nr, mwRuntime, handlers.Site)
	LogRouter(nr, mwRuntime, handlers.Analytics)
	ImageRouter(nr, mwRuntime, handlers.Image)
	BannerRouter(nr, mwRuntime, handlers.Site)
	CaptchaRouter(nr, handlers.Captcha)

	// 内容过滤（ADR-0032 / 票 396）：整段管理员专属，这一票只有只读列表。
	ContentFilterRouter(nr, mwRuntime, handlers.Filter)
	ModerationRouter(nr, mwRuntime, handlers.Moderation)

	// 初始化路由紧邻那几个"还没有账号"的公开接口，
	// 便于一眼看到"哪些接口是不需要登录的"。
	SetupRouter(nr, mwRuntime, handlers.User)
	UserRouter(nr, mwRuntime, handlers.Auth, handlers.User, handlers.Analytics)
	ArticleRouter(nr, mwRuntime, handlers.Article)
	CommentRouter(nr, mwRuntime, handlers.Comment)
	ChatRouter(nr, mwRuntime, handlers.Chat)
	SitemsgRouter(nr, mwRuntime, handlers.Notification)
	GlobalNotifRouter(nr, mwRuntime, handlers.Notification)
	FollowRouter(nr, mwRuntime, handlers.Follow)
	SearchRouter(nr, mwRuntime, handlers.Search)
	AIRouter(nr, mwRuntime, handlers.AI)
	DataRouter(nr, mwRuntime, handlers.Analytics)

	return r
}

// Run 组装路由并启动 HTTP 服务。
//
// 返回 *http.Server 供上层注册到 Lifecycle.OnStop，实现优雅停机：
// 收到退出信号后先 Shutdown（停止接收新请求并等待在途请求结束），
// 而不是过去直接 r.Run(...) 阻塞、进程被信号硬杀。
//
// 监听句柄在返回前同步创建，端口被占用等绑定错误会直接返回 error，
// 避免"后台 goroutine 启动失败、主流程却挂着等信号"的假活状态。
func Run(opts middleware.RuntimeOptions, registry *health.Registry, handlers Handlers) (*http.Server, error) {
	gin.SetMode(opts.System.GinMode)
	r := NewEngine(opts, registry, handlers)

	ln, err := net.Listen("tcp", opts.System.Addr())
	if err != nil {
		return nil, err
	}

	srv := &http.Server{
		Addr:    ln.Addr().String(),
		Handler: r,
	}
	safego.Go(func(recovered any, stack []byte) {
		if opts.Logger != nil {
			opts.Logger.Errorf("HTTP 服务 panic: %v\n%s", recovered, stack)
		}
	}, func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			if opts.Logger != nil {
				opts.Logger.Errorf("HTTP 服务异常退出: %v", err)
			}
		}
	})
	return srv, nil
}
