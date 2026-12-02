package conf

// AI 是站点级 AI 设置。
//
// 模型列表已经独立成 ai_provider_models 表（见 internal/ai）：这里有供应商、
// 密钥、接口地址这些"多条并存"的东西都搬走了，只剩"站点怎么用 AI"——总闸、
// 展示信息、输入限制与每日额度。
//
// 历史字段 secret / base_url / chat_model / reason_model 已删除：
// 前三个是单模型时代的产物，reason_model 从来没有被任何代码读过。
// 单值的 daily_quota 也已删除：它从上线起就没有被任何调用点读取过，
// 现在换成按场景分设的 DailyLimits（见下方类型注释）。
type AI struct {
	// Enable 是「AI 总闸」：**服务端能不能调模型**。
	//
	// 它管的是能力本身 —— 评分、合规判定、摘要、搜索向量、图片审核全部经过
	// llm 层的前置检查（internal/ai/llm.go 的 Ready），关掉之后这些能力一律不可用。
	//
	// 2026-11-28 语义澄清：它**不再**表示"右下角要不要显示 AI 助手"。那个是
	// AssistantEnabled。两个开关各管一层：一个是能力、一个是入口，互不改值。
	//
	// UI 位置同时从「站点配置 → AI 助手」迁到「站点配置 → 站点」：它管的是全站能力，
	// 放在某个功能的设置页里会让人以为只影响那个功能。
	Enable bool `yaml:"enable" json:"enable"`

	// AssistantEnabled 是「右下角 AI 助手浮窗」开关（默认 true）。
	//
	// 只管读者站右下角那个浮窗要不要出现；关掉它不影响任何后端 AI 能力
	// （评分、合规判定照旧跑）。读者站通过 GET /api/site/ai_info 读它。
	AssistantEnabled bool `yaml:"assistant_enabled" json:"assistant_enabled"`

	MaxInputChars int     `yaml:"max_input_chars" json:"max_input_chars"`
	Temperature   float64 `yaml:"temperature" json:"temperature"`
	TimeoutSec    int     `yaml:"timeout_sec" json:"timeout_sec"`
	Nickname      string   `yaml:"nickname" json:"nickname"`
	Avatar        string   `yaml:"avatar" json:"avatar"`
	Abstract      string   `yaml:"abstract" json:"abstract"`
	// QuickPrompts 是读者站 AI 助手全局空态下的可配置快捷问句（最多 6 条，每条不超过 60 字；留空时前端回落默认问句）。
	QuickPrompts []string `yaml:"quick_prompts" json:"quick_prompts"`

	// DailyLimits 是七个 AI 场景各自的「每人每自然日」调用上限。
	//
	// 为什么不再是一个站点级数字：一次 30 秒的投稿评分和一次两行的选区改写
	// 成本差两个数量级，共用一个预算只会让运营在对成本无感的地方先撞墙。
	// 0 表示不限；负数与超过 9999 的值在保存时被拒绝，读取侧另有一道归一化防线。
	DailyLimits DailyLimits `yaml:"daily_limits" json:"daily_limits"`

	// SceneSkills 是「哪个 AI 场景用哪份运行时策略 skill」的产品接线（#310）。
	//
	// 它属于运行期配置而不是 skill 文件：skill 要保持可移植（任何人拿走都能直接用），
	// 场景绑定要能临时摘掉某份 skill 而不发版（grill §5.3 / ADR-0021）。
	// key 是 AI 调用场景（internal/ai 的 Scene* 常量），value 是 skills/<name> 的名称列表；
	// 一个场景可以拼多份 skill，正文按顺序拼接。
	SceneSkills map[string][]string `yaml:"scene_skills" json:"scene_skills"`

	// MaxConcurrentRuns 是全站同时运行中的 AI 智能体任务上限（供并发闸门使用，默认 20）。
	MaxConcurrentRuns int `yaml:"max_concurrent_runs" json:"max_concurrent_runs"`

	// Profiles 是三层模型路由的中间层「模型档位」（#535）。
	// 内置不可删除的 "default" 档位；管理员可按需新增 fast / strong 等自定义档位。
	Profiles map[string]AIProfile `yaml:"profiles" json:"profiles"`

	// SceneRoutes 是「业务场景 → 模型档位」路由表（#535）。
	// 未配置或指向不存在档位的场景自动回落到 "default"。
	SceneRoutes map[string]string `yaml:"scene_routes" json:"scene_routes"`

	// Agent 是全站智能体的能力开关、只读工具白名单、最大工具步数与站点客服 FAQ（#538）。
	// 直接落进 runtime_config_models 的 ai 段 JSON，零 DDL、热更新立即可用。
	Agent AIAgentConfig `yaml:"agent" json:"agent"`

	// Active 是当前启用的模型配置（兼容单模型时代与 default 档位未显式绑定时的兜底）。
	//
	// 由装配层每次现填（读 ProviderService 的内存快照），**不落库、不接受
	// 请求体**：yaml/json 都是 "-"，所以后台 PUT 上来的 body 里带不了它，
	// 整段写库时也不会把密钥写进 runtime_config。
	Active *AIProvider `yaml:"-" json:"-"`

	// Providers 是可用模型配置池的内存快照（id -> *AIProvider），供三层路由按 provider_id 查表。
	// 与 Active 一样由装配层现填，不落库、不接受请求体。
	Providers map[string]*AIProvider `yaml:"-" json:"-"`
}

// AIProfileDefaultKey 是内置不可删除的默认模型档位键。
const AIProfileDefaultKey = "default"

// AIProfileFastKey 是轻量高速档位的约定键（agent_router 默认优先走它）。
const AIProfileFastKey = "fast"

// 全站智能体内置只读工具名称常量（#538）：全局单一事实源，
// 供配置校验、eino Graph 工具白名单与管理后台共用。
const (
	AIAgentToolSearchArticles       = "search_articles"
	AIAgentToolGetArticleOutline    = "get_article_outline"
	AIAgentToolSearchAuthors        = "search_authors"
	AIAgentToolGetAuthorArticles    = "get_author_articles"
	AIAgentToolListCollections      = "list_collections"
	AIAgentToolGetCollectionOutline = "get_collection_outline"
	AIAgentToolListTags             = "list_tags"
	AIAgentToolGetHotArticles       = "get_hot_articles"
)

// AllAIAgentTools 返回全部合法内置只读工具名称（固定顺序副本）。
func AllAIAgentTools() []string {
	return []string{
		AIAgentToolSearchArticles,
		AIAgentToolGetArticleOutline,
		AIAgentToolSearchAuthors,
		AIAgentToolGetAuthorArticles,
		AIAgentToolListCollections,
		AIAgentToolGetCollectionOutline,
		AIAgentToolListTags,
		AIAgentToolGetHotArticles,
	}
}

// IsKnownAIAgentTool 判断工具名是否属于内置只读工具白名单。
func IsKnownAIAgentTool(name string) bool {
	switch name {
	case AIAgentToolSearchArticles,
		AIAgentToolGetArticleOutline,
		AIAgentToolSearchAuthors,
		AIAgentToolGetAuthorArticles,
		AIAgentToolListCollections,
		AIAgentToolGetCollectionOutline,
		AIAgentToolListTags,
		AIAgentToolGetHotArticles:
		return true
	default:
		return false
	}
}

// 全站智能体内置前端动作白名单常量（按字母序排列，单一事实源）。
const (
	AIAgentActionBookmarkArticle        = "bookmark_article"
	AIAgentActionCreateDraftWithOutline = "create_draft_with_outline"
	AIAgentActionFollowAuthor           = "follow_author"
	AIAgentActionLikeArticle            = "like_article"
	AIAgentActionNavigatePage           = "navigate_page"
	AIAgentActionOpenModal              = "open_modal"
	AIAgentActionScrollToHeading        = "scroll_to_heading"
	AIAgentActionSetTheme               = "set_theme"
)

// AllAIAgentClientActions 返回全部合法前端动作白名单名称（已按字母序排列）。
func AllAIAgentClientActions() []string {
	return []string{
		AIAgentActionBookmarkArticle,
		AIAgentActionCreateDraftWithOutline,
		AIAgentActionFollowAuthor,
		AIAgentActionLikeArticle,
		AIAgentActionNavigatePage,
		AIAgentActionOpenModal,
		AIAgentActionScrollToHeading,
		AIAgentActionSetTheme,
	}
}

// IsKnownAIAgentClientAction 判断动作名是否属于内置前端动作白名单。
func IsKnownAIAgentClientAction(name string) bool {
	switch name {
	case AIAgentActionBookmarkArticle,
		AIAgentActionCreateDraftWithOutline,
		AIAgentActionFollowAuthor,
		AIAgentActionLikeArticle,
		AIAgentActionNavigatePage,
		AIAgentActionOpenModal,
		AIAgentActionScrollToHeading,
		AIAgentActionSetTheme:
		return true
	default:
		return false
	}
}

// 全站智能体页面 DOM 操控权限范围枚举（#550，严禁匿名游客）。
const (
	DOMAgentScopeDisabled           = "disabled"
	DOMAgentScopeAdminOnly          = "admin_only"
	DOMAgentScopeAuthenticatedUsers = "authenticated_users"
)

// IsValidDOMAgentScope 判断 DOM 操控权限范围取值是否合法。
func IsValidDOMAgentScope(scope string) bool {
	switch scope {
	case DOMAgentScopeDisabled, DOMAgentScopeAdminOnly, DOMAgentScopeAuthenticatedUsers:
		return true
	default:
		return false
	}
}

// PageAgent 页面操作可配置能力项（按字母序排列，零 DDL 落 runtime_config.ai.agent.dom_allowed_actions）。
// 绝对红线（修改个人资料/账号安全、退出登录/下线设备、批量取关/批量删除、/admin、/api、密码/验证码框）
// 恒定硬编码拒绝，不暴露为可放开选项。
const (
	DOMActionArticleWrite   = "article_write"   // 写作与文章管理（默认开；发布/保存/删除走确认槽）
	DOMActionCommentPost    = "comment_post"    // 发表/回复评论（默认关；站点希望读者亲自评论）
	DOMActionDirectMessage  = "direct_message"  // 发送私信（默认关）
	DOMActionFolderManage   = "folder_manage"   // 收藏夹与分类管理（默认开；增删改走确认槽）
	DOMActionLikeFavorite   = "like_favorite"   // 点赞与收藏（默认开；简单互动直接执行）
	DOMActionRelationSingle = "relation_single" // 单个关注/取关（默认开；走确认槽，严禁批量）
)

// AllDOMAgentActions 返回全部内置可配置的 PageAgent 页面操作能力项（按字母序排列）。
func AllDOMAgentActions() []string {
	return []string{
		DOMActionArticleWrite,
		DOMActionCommentPost,
		DOMActionDirectMessage,
		DOMActionFolderManage,
		DOMActionLikeFavorite,
		DOMActionRelationSingle,
	}
}

// DefaultDOMAgentActions 返回默认开启的 PageAgent 页面操作能力项（评论与私信默认关闭）。
func DefaultDOMAgentActions() []string {
	return []string{
		DOMActionArticleWrite,
		DOMActionFolderManage,
		DOMActionLikeFavorite,
		DOMActionRelationSingle,
	}
}

// IsKnownDOMAgentAction 判断能力项名是否属于内置可配置的 PageAgent 能力白名单。
func IsKnownDOMAgentAction(name string) bool {
	switch name {
	case DOMActionArticleWrite,
		DOMActionCommentPost,
		DOMActionDirectMessage,
		DOMActionFolderManage,
		DOMActionLikeFavorite,
		DOMActionRelationSingle:
		return true
	default:
		return false
	}
}

// AIAgentConfig 控制全站智能体的能力分支、只读工具白名单、前端动作白名单、最大工具轮数、站点客服 FAQ 与页面 DOM 操控风控参数。
type AIAgentConfig struct {
	ExploreEnabled       bool     `yaml:"explore_enabled" json:"explore_enabled"`
	CompanionEnabled     bool     `yaml:"companion_enabled" json:"companion_enabled"`
	FAQEnabled           bool     `yaml:"faq_enabled" json:"faq_enabled"`
	ClientActionsEnabled bool     `yaml:"client_actions_enabled" json:"client_actions_enabled"`
	EnabledTools         []string `yaml:"enabled_tools" json:"enabled_tools"`
	EnabledClientActions []string `yaml:"enabled_client_actions" json:"enabled_client_actions"`
	MaxToolSteps         int      `yaml:"max_tool_steps" json:"max_tool_steps"`
	SiteFAQ              string   `yaml:"site_faq" json:"site_faq"`

	// 页面 DOM 操控分级风控与独立资源配额（#550，零 DDL 落 runtime_config.ai JSON）。
	DOMAgentScope        string   `yaml:"dom_agent_scope" json:"dom_agent_scope" enums:"disabled,admin_only,authenticated_users"`
	DOMAllowedActions    []string `yaml:"dom_allowed_actions" json:"dom_allowed_actions"`
	DOMMaxConcurrentRuns int      `yaml:"dom_max_concurrent_runs" json:"dom_max_concurrent_runs"`
	DOMAdminMaxSteps     int      `yaml:"dom_admin_max_steps" json:"dom_admin_max_steps"`
	DOMUserMaxSteps      int      `yaml:"dom_user_max_steps" json:"dom_user_max_steps"`
	DOMDailyUserLimit    int      `yaml:"dom_daily_user_limit" json:"dom_daily_user_limit"`
}

// 模型思考深度（reasoning effort）的合法取值。
const (
	AIEffortAuto   = ""
	AIEffortOff    = "off"
	AIEffortLow    = "low"
	AIEffortMedium = "medium"
	AIEffortHigh   = "high"
)

// AIProfile 是一个逻辑模型档位（例如 default / fast / strong）。
//
// ProviderID 与 FallbackProviderID 使用字符串存放雪花 ID，与 AIProvider.ID 口径一致，
// 避免在最底层的 conf 包里引入 internal/kernel/ctype。
type AIProfile struct {
	Label              string  `yaml:"label" json:"label"`
	ProviderID         string  `yaml:"provider_id" json:"provider_id"`
	FallbackProviderID string  `yaml:"fallback_provider_id" json:"fallback_provider_id"`
	Temperature        float64 `yaml:"temperature" json:"temperature"`
	Effort             string  `yaml:"effort" json:"effort"`
}

// DailyLimits 是七个 AI 场景的每日调用上限（每人、每自然日）。
//
// 字段名与 internal/ai 的场景常量一一对应，但**场景名不在这里重复声明**：
// conf 是最底层包，import 不了 internal/ai；映射写在 internal/ai 的配额出口，
// 那里是场景常量的唯一定义处。
type DailyLimits struct {
	Scoring       int `yaml:"scoring" json:"scoring"`
	Metainfo      int `yaml:"metainfo" json:"metainfo"`
	Overwrite     int `yaml:"overwrite" json:"overwrite"`
	Diagnose      int `yaml:"diagnose" json:"diagnose"`
	SearchRewrite int `yaml:"search_rewrite" json:"search_rewrite"`
	SearchAnswer  int `yaml:"search_answer" json:"search_answer"`
	Moderation    int `yaml:"moderation" json:"moderation"`
	AgentChat     int `yaml:"agent_chat" json:"agent_chat"`
}

// AIProvider 是"当前用哪条模型配置"的投影。
//
// 它不住在这一层：真实数据在 ai_provider_models 表，装配层读出来填进
// AI.Active。这样做的好处是 6 个 AI 子包仍然只收 conf.AI 一个入参，
// 不必为新表各加一个参数。
type AIProvider struct {
	ID     string
	Name   string
	Vendor string
	Model  string
	Fields map[string]string
}
