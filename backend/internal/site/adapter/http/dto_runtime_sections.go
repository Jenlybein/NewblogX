package http

import (
	"myblogx/conf"
	siteconf "myblogx/conf/site"
)

// 运行时配置段的具名出入口（#283 / ADR-0020；第 11 段见 ADR-0032）。
//
// 每段一对具名形状：响应与请求体都直接以 conf 包的段结构为底层类型，
// 所以字段只有一份定义，契约（开放接口契约）里也不再出现
// `kernel.SiteConfigData = map[string]any` 这种随 name 变形的自由键值块。
// 两端前端各自从生成的 openapi.d.ts 派生类型，不再手写视图模型。
//
// 这里刻意不用 `type X = conf.Y`（真别名会被 swag 折回 conf 的名字），
// 而是定义新类型：契约里的 schema 名随段固定，且带 http adapter 包前缀。

type SiteSectionSiteResponse conf.Site
type SiteSectionSiteRequest conf.Site

type SiteSectionAiResponse conf.AI
type SiteSectionAiRequest conf.AI

type SiteSectionMailResponse conf.Mail
type SiteSectionMailRequest conf.Mail

type SiteSectionStorageResponse conf.QiNiu
type SiteSectionStorageRequest conf.QiNiu

type SiteSectionOauthResponse conf.QQ
type SiteSectionOauthRequest conf.QQ

type SiteSectionSmsResponse conf.SMS
type SiteSectionSmsRequest conf.SMS

type SiteSectionLogResponse conf.Logrus
type SiteSectionLogRequest conf.Logrus

type SiteSectionDecoResponse conf.Deco
type SiteSectionDecoRequest conf.Deco

type SiteSectionImageGcResponse conf.ImageGC
type SiteSectionImageGcRequest conf.ImageGC

// 第 11 段 content_filter（ADR-0032）：只有后台具名端点，没有公开读。
//
// 响应在词表之外多带两个字段：**必需类目**与**当前缺失的必需类目**。
//
// 为什么由后端下发而不是让后台自己数：这两个清单是过滤层的判据
// （contentfilter.RequiredCategories，启动与保存词表时打 Warn 用的也是它）。
// 前端自己再抄一份，就等于同一件事有了两个真相 —— 改一处忘另一处时，
// 红条会在一台机器上安静、在另一台上尖叫。
type SiteSectionContentFilterResponse struct {
	conf.ContentFilter
	// RequiredCategories 是"必须非空"的类目（当前是 politics 与 violence）。
	RequiredCategories []string `json:"required_categories"`
	// MissingRequiredCategories 是其中当前一条词都没有的（为空表示覆盖完整）。
	MissingRequiredCategories []string `json:"missing_required_categories"`
	// WhitelistStats 是白名单的三个口径（总数/词级/短语级/跨表重复）。
	//
	// 由后端算好下发，是因为"去重"是后端口径（`contentfilter.CountWhitelist`）：
	// 前端自己把两个数组长度相加，会出现"页面显示 50、体检显示 49"的偏差。
	WhitelistStats WhitelistStatsResponse `json:"whitelist_stats"`
}

// WhitelistStatsResponse 是白名单计数（去重后的口径）。
type WhitelistStatsResponse struct {
	Total      int `json:"total"`
	Words      int `json:"words"`
	Phrases    int `json:"phrases"`
	Duplicates int `json:"duplicates"`
}

type SiteSectionContentFilterRequest conf.ContentFilter

// 第 12 段 captcha（ADR-0033）：图形验证码的图形与时效参数，同样只有后台具名端点。
type SiteSectionCaptchaResponse conf.Captcha
type SiteSectionCaptchaRequest conf.Captcha

// ArticleReviewSaveRequest 是「文章审核设置」两个子页共用的聚合请求体（2026-11-28）。
//
// 两段都可选：审核规则子页只传 article，关键词命中处理子页只传 content_filter。
// 两段都不传由 handler 拒绝（1001）—— 一次「什么都没改」的保存不该变成一次写库。
//
// **article 是全量覆盖**：它是整段 site.article 的形状，前端 read-modify-write
// 之后传回来（与 PUT /site/site 同一条语义）。**content_filter 只认 auto_dispose**
// 且是字段级补丁：词表 / 白名单 / 保留期仍归 PUT /site/content_filter，
// 传这一段时不能顺手动它们。
type ArticleReviewSaveRequest struct {
	// Article 是 site.article **块**的完整形状（不是整段 site）；nil 表示这次不改审核规则。
	//
	// 类型钉成 article 块而不是 `SiteSectionSiteRequest`（= conf.Site）是刻意的：
	// 后者的零值会把 project / seo / about / login 等七个块一起清零 —— 那是一次
	// 「审核规则保存」不该发生的事。
	Article *siteconf.Article `json:"article"`
	// ContentFilter 只接受 auto_dispose；nil 表示这次不改命中处置。
	ContentFilter *ArticleReviewContentFilterPatch `json:"content_filter"`
}

// ArticleReviewAutoDisposePatch 是聚合端点里 auto_dispose 的字段级补丁：
// 任一字段缺省（nil）都保留现值，避免只改评论档时把文章拦截/观察档抹回默认。
type ArticleReviewAutoDisposePatch struct {
	BlockAction   *string `json:"block_action,omitempty" enums:"release,draft,reject"`
	CommentAction *string `json:"comment_action,omitempty" enums:"release,reject"`
	WatchAction   *string `json:"watch_action,omitempty" enums:"release,draft"`
}

// ArticleReviewContentFilterPatch 是聚合端点里 content_filter 段的白名单。
//
// 刻意**只**开 auto_dispose 一个键：词表动辄六万条、与命中处置是完全两件事，
// 让这个端点也能改词表等于把「一次保存只碰一段」这条约束打开一个缺口。
type ArticleReviewContentFilterPatch struct {
	AutoDispose *ArticleReviewAutoDisposePatch `json:"auto_dispose"`
}
