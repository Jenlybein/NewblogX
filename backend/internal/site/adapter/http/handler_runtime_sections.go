package http

import (
	"myblogx/conf"

	"github.com/gin-gonic/gin"

	"myblogx/internal/apperr"
	"myblogx/internal/platform/contentfilter"
	"myblogx/internal/platform/http/middleware"
	"myblogx/internal/platform/http/res"
	siteapp "myblogx/internal/site/app"

	// 供 swag 注解里的 kernel.Envelope 解析用（代码里不直接引用）。
	_ "myblogx/internal/kernel"
)

// 运行时配置段的具名 HTTP 出入口（#283 / ADR-0020；content_filter 见 ADR-0032，captcha 见 ADR-0033）。
//
// 参数化 /site/{name} 与 /site/admin/{name} 已整体退场：十一段各有自己的
// GET /site/admin/<name> 与 PUT /site/<name>，注解直接引用该段的具名形状。
// 于是契约（开放接口契约）能派生出十一套字段级类型，两端不再手写视图模型。

// updateNamedSection 把请求体绑定到具名形状后交给该段的更新用例。
func updateNamedSection[T any](c *gin.Context, update func(T) error) error {
	var body T
	if err := c.ShouldBindJSON(&body); err != nil {
		return err
	}
	return update(body)
}

// emitRuntimeConfigAudit 记录运行时配置更新的统一审计事件。
func emitRuntimeConfigAudit(c *gin.Context, section, message string) {
	if message == "" {
		message = "更新运行时配置成功: " + section
	}
	middleware.EmitActionAuditFromGin(c, middleware.GinAuditInput{
		ActionName: "runtime_config_update",
		TargetType: "runtime_config",
		TargetID:   section,
		Success:    true,
		Message:    message,
	})
}

// toAutoDisposePatch 把 HTTP 层局部补丁 DTO 转为用例层补丁。
func toAutoDisposePatch(in *ArticleReviewAutoDisposePatch) *siteapp.AutoDisposePatch {
	if in == nil {
		return nil
	}
	return &siteapp.AutoDisposePatch{
		BlockAction:   in.BlockAction,
		WatchAction:   in.WatchAction,
		CommentAction: in.CommentAction,
	}
}

// AdminSiteSection 返回 site 段管理端配置。
// @Summary 获取 site 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionSiteResponse]
// @Router /site/admin/site [get]
func (h *Handler) AdminSiteSection(c *gin.Context) {
	res.OkWithData(SiteSectionSiteResponse(h.svc.AdminSite()), c)
}

// UpdateSiteSection 覆盖 site 段运行时配置。
// @Summary 更新 site 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionSiteRequest true "site 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/site [put]
func (h *Handler) UpdateSiteSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionSiteRequest) error {
		return h.svc.UpdateSite(conf.Site(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "site", "")
}

// UpdateArticleReviewSection 是「文章审核设置」两个子页的聚合写入口（ADR-0037）。
//
// 一次请求最多写两段：site.article（审核规则页）与 content_filter.auto_dispose
// （关键词命中处理页）。两段在单次事务内完成校验、归一化与落库，任何一段不合法
// 或落库失败都不会留下半套配置；auto_dispose 按字段级补丁合并，缺省字段保留现值。
//
// 两段都不传时报 1001：一次"什么都没改"的保存不该变成一次写库，也不该回
// "保存成功"让前端以为真的存了。
// @Summary 保存文章审核设置（审核规则 / 关键词命中处理）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body ArticleReviewSaveRequest true "两段任一或都传"
// @Success 200 {object} kernel.Envelope[SiteSectionSiteResponse]
// @Router /site/article-review [put]
func (h *Handler) UpdateArticleReviewSection(c *gin.Context) {
	// 路由上挂了 mw.BindJson[...]：它已经 ShouldBindJSON 过一遍并把结果放进了
	// 上下文。这里**必须**用 GetBindJson 取，不能再绑一次 —— 第二次读同一个
	// Body 只会拿到 EOF，把每一次保存都变成 1001。
	body := middleware.GetBindJson[ArticleReviewSaveRequest](c)

	if body.Article == nil && body.ContentFilter == nil {
		res.Fail(apperr.NewWithMessage(apperr.CodeSiteArticleInvalid,
			"请求体里 article 与 content_filter 至少要有一段"), c)
		return
	}
	if body.ContentFilter != nil && body.ContentFilter.AutoDispose == nil {
		// content_filter 这一段只开 auto_dispose 一个键：传了空对象就是"什么都没改"，
		// 与两段都不传同义 —— 一样按 1001 拒绝，而不是静默成功。
		res.Fail(apperr.NewWithMessage(apperr.CodeSiteContentFilterInvalid,
			"content_filter 里只有 auto_dispose 可写，且不能为空"), c)
		return
	}

	var autoDispose *siteapp.AutoDisposePatch
	if body.ContentFilter != nil {
		autoDispose = toAutoDisposePatch(body.ContentFilter.AutoDispose)
	}

	if err := h.svc.UpdateArticleReview(body.Article, autoDispose); err != nil {
		res.Fail(err, c)
		return
	}
	// 响应与 PUT /site/site 同一个形状（完整 site 快照）：保存之后前端不必再发
	// 一个 GET 去对齐表单，也避免"保存成功但页面还是旧值"。
	res.OkWithData(SiteSectionSiteResponse(h.svc.AdminSite()), c)
	// 审计的 TargetID 必须是**段名**（configuration.md）：这个端点落在 site 段上，
	// 顺手改的 content_filter 段写进 Message，仍是一条事件。
	message := "更新运行时配置成功: site"
	if autoDispose != nil {
		message = "更新运行时配置成功: site + content_filter.auto_dispose"
	}
	emitRuntimeConfigAudit(c, "site", message)
}

// AdminAiSection 返回 ai 段管理端配置。
// @Summary 获取 ai 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionAiResponse]
// @Router /site/admin/ai [get]
func (h *Handler) AdminAiSection(c *gin.Context) {
	res.OkWithData(SiteSectionAiResponse(h.svc.AdminAI()), c)
}

// UpdateAiSection 覆盖 ai 段运行时配置。
// @Summary 更新 ai 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionAiRequest true "ai 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/ai [put]
func (h *Handler) UpdateAiSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionAiRequest) error {
		return h.svc.UpdateAI(conf.AI(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "ai", "")
}

// AdminMailSection 返回 mail 段管理端配置。
// @Summary 获取 mail 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionMailResponse]
// @Router /site/admin/mail [get]
func (h *Handler) AdminMailSection(c *gin.Context) {
	res.OkWithData(SiteSectionMailResponse(h.svc.AdminMail()), c)
}

// UpdateMailSection 覆盖 mail 段运行时配置。
// @Summary 更新 mail 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionMailRequest true "mail 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/mail [put]
func (h *Handler) UpdateMailSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionMailRequest) error {
		return h.svc.UpdateMail(conf.Mail(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "mail", "")
}

// AdminStorageSection 返回 storage 段管理端配置。
// @Summary 获取 storage 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionStorageResponse]
// @Router /site/admin/storage [get]
func (h *Handler) AdminStorageSection(c *gin.Context) {
	res.OkWithData(SiteSectionStorageResponse(h.svc.AdminStorage()), c)
}

// UpdateStorageSection 覆盖 storage 段运行时配置。
// @Summary 更新 storage 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionStorageRequest true "storage 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/storage [put]
func (h *Handler) UpdateStorageSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionStorageRequest) error {
		return h.svc.UpdateStorage(conf.QiNiu(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "storage", "")
}

// AdminOauthSection 返回 oauth 段管理端配置。
// @Summary 获取 oauth 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionOauthResponse]
// @Router /site/admin/oauth [get]
func (h *Handler) AdminOauthSection(c *gin.Context) {
	res.OkWithData(SiteSectionOauthResponse(h.svc.AdminOAuth()), c)
}

// UpdateOauthSection 覆盖 oauth 段运行时配置。
// @Summary 更新 oauth 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionOauthRequest true "oauth 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/oauth [put]
func (h *Handler) UpdateOauthSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionOauthRequest) error {
		return h.svc.UpdateOAuth(conf.QQ(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "oauth", "")
}

// AdminSmsSection 返回 sms 段管理端配置。
// @Summary 获取 sms 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionSmsResponse]
// @Router /site/admin/sms [get]
func (h *Handler) AdminSmsSection(c *gin.Context) {
	res.OkWithData(SiteSectionSmsResponse(h.svc.AdminSMS()), c)
}

// UpdateSmsSection 覆盖 sms 段运行时配置。
// @Summary 更新 sms 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionSmsRequest true "sms 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/sms [put]
func (h *Handler) UpdateSmsSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionSmsRequest) error {
		return h.svc.UpdateSMS(conf.SMS(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "sms", "")
}

// AdminLogSection 返回 log 段管理端配置。
// @Summary 获取 log 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionLogResponse]
// @Router /site/admin/log [get]
func (h *Handler) AdminLogSection(c *gin.Context) {
	res.OkWithData(SiteSectionLogResponse(h.svc.AdminLog()), c)
}

// UpdateLogSection 覆盖 log 段运行时配置。
// @Summary 更新 log 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionLogRequest true "log 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/log [put]
func (h *Handler) UpdateLogSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionLogRequest) error {
		return h.svc.UpdateLog(conf.Logrus(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "log", "")
}

// AdminDecoSection 返回 deco 段管理端配置。
// @Summary 获取 deco 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionDecoResponse]
// @Router /site/admin/deco [get]
func (h *Handler) AdminDecoSection(c *gin.Context) {
	res.OkWithData(SiteSectionDecoResponse(h.svc.AdminDeco()), c)
}

// UpdateDecoSection 覆盖 deco 段运行时配置。
// @Summary 更新 deco 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionDecoRequest true "deco 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/deco [put]
func (h *Handler) UpdateDecoSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionDecoRequest) error {
		return h.svc.UpdateDeco(conf.Deco(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "deco", "")
}

// AdminImageGcSection 返回 image_gc 段管理端配置。
// @Summary 获取 image_gc 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionImageGcResponse]
// @Router /site/admin/image_gc [get]
func (h *Handler) AdminImageGcSection(c *gin.Context) {
	res.OkWithData(SiteSectionImageGcResponse(h.svc.AdminImageGC()), c)
}

// UpdateImageGcSection 覆盖 image_gc 段运行时配置。
// @Summary 更新 image_gc 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionImageGcRequest true "image_gc 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/image_gc [put]
func (h *Handler) UpdateImageGcSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionImageGcRequest) error {
		return h.svc.UpdateImageGC(conf.ImageGC(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "image_gc", "")
}

// PublicSiteSection 返回公开站点配置，并累计一次站点访问量。
// @Summary 获取公开站点配置
// @Tags site
// @Produce json
// @Success 200 {object} kernel.Envelope[SiteSectionSiteResponse]
// @Router /site/site [get]
func (h *Handler) PublicSiteSection(c *gin.Context) {
	if h.onPublicSiteView != nil {
		// 访问口径（票 349）：把 IP 与 UA 一起交给计数器 —— 它按
		// "同一 IP + 同一 UA 在每个东八区自然日只算一次"去重，并过滤爬虫。
		// 之前这里只传"发生了一次"，所以每一次配置读取都算一次访问。
		h.onPublicSiteView(c.ClientIP(), c.Request.UserAgent())
	}
	res.OkWithData(SiteSectionSiteResponse(h.svc.PublicSite()), c)
}

// PublicDecoSection 返回读者站要的装饰配置（无敏感字段，与管理读同形）。
// @Summary 获取公开装饰配置
// @Tags site
// @Produce json
// @Success 200 {object} kernel.Envelope[SiteSectionDecoResponse]
// @Router /site/deco [get]
func (h *Handler) PublicDecoSection(c *gin.Context) {
	res.OkWithData(SiteSectionDecoResponse(h.svc.PublicDeco()), c)
}

// AdminContentFilterSection 返回 content_filter 段管理端配置。
//
// 只有管理端出入口：词表一旦能被匿名读到，绕过过滤的成本就降到零
// （ADR-0032 决策 3）。所以这里**没有** PublicContentFilterSection。
// @Summary 获取 content_filter 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionContentFilterResponse]
// @Router /site/admin/content_filter [get]
func (h *Handler) AdminContentFilterSection(c *gin.Context) {
	section := h.svc.AdminContentFilter()
	res.OkWithData(contentFilterSectionResponse(section), c)
}

// contentFilterSectionResponse 把词表段包成响应，并算上必需类目的覆盖情况。
//
// 判据只有一处：contentfilter.RequiredCategories。启动日志的 Warn、`-filter-coverage`
// 命令、这个接口都读它，所以后台红条不会与线上告警说不一样的话。
func contentFilterSectionResponse(section conf.ContentFilter) SiteSectionContentFilterResponse {
	words := make([]contentfilter.Word, 0, len(section.Words))
	for _, entry := range section.Words {
		words = append(words, contentfilter.Word{
			Word:     entry.Word,
			Tier:     contentfilter.Tier(entry.Tier),
			Category: contentfilter.Category(entry.Category),
		})
	}

	required := make([]string, 0, len(contentfilter.RequiredCategories))
	for _, category := range contentfilter.RequiredCategories {
		required = append(required, string(category))
	}
	missing := make([]string, 0, len(contentfilter.RequiredCategories))
	for _, category := range contentfilter.MissingRequiredCategories(words) {
		missing = append(missing, string(category))
	}

	counts := contentfilter.CountWhitelist(section.Whitelist, section.WhitelistPhrases)

	return SiteSectionContentFilterResponse{
		ContentFilter:             section,
		RequiredCategories:        required,
		MissingRequiredCategories: missing,
		WhitelistStats: WhitelistStatsResponse{
			Total:      counts.Total,
			Words:      counts.Words,
			Phrases:    counts.Phrases,
			Duplicates: counts.Duplicates,
		},
	}
}

// AdminCaptchaSection 返回 captcha 段管理端配置。
//
// 与 content_filter 同理只有管理端出入口：图片尺寸/字符集/有效期与闸门属于
// 运营参数，读者站只读公开聚合端点 GET /site/login_capabilities。
// @Summary 获取 captcha 段运行时配置（管理员）
// @Tags site
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[SiteSectionCaptchaResponse]
// @Router /site/admin/captcha [get]
func (h *Handler) AdminCaptchaSection(c *gin.Context) {
	res.OkWithData(SiteSectionCaptchaResponse(h.svc.AdminCaptcha()), c)
}

// UpdateCaptchaSection 覆盖 captcha 段运行时配置。
//
// 保存即生效：生成请求每次都按配置现值构建驱动、按现值写 TTL，没有"重建"这一步。
// @Summary 更新 captcha 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionCaptchaRequest true "captcha 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/captcha [put]
func (h *Handler) UpdateCaptchaSection(c *gin.Context) {
	if err := updateNamedSection(c, func(v SiteSectionCaptchaRequest) error {
		return h.svc.UpdateCaptcha(conf.Captcha(v))
	}); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "captcha", "")
}

// contentFilterPatchRequest 是 PUT /site/content_filter 的字段级补丁解码结构：
// 指针为 nil 表示请求体未传该键（保留现值），未知键（如只读的 required_categories）
// 由标准 JSON 解码忽略。
type contentFilterPatchRequest struct {
	Words            *[]conf.ContentFilterWord      `json:"words"`
	Whitelist        *[]string                      `json:"whitelist"`
	WhitelistPhrases *[]string                      `json:"whitelist_phrases"`
	RetainDays       *int                           `json:"retain_days"`
	AutoDispose      *ArticleReviewAutoDisposePatch `json:"auto_dispose"`
}

// UpdateContentFilterSection 按字段级补丁更新 content_filter 段运行时配置。
//
// 保存即生效：写入后缓存立刻刷新，过滤引擎按新词表重建（重建由用例层负责，
// 请求路径不做构建）。缺省字段保留现值，与 PUT /site/article-review 共用同一套补丁语义。
// @Summary 更新 content_filter 段运行时配置（管理员）
// @Tags site
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body SiteSectionContentFilterRequest true "content_filter 段配置"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /site/content_filter [put]
func (h *Handler) UpdateContentFilterSection(c *gin.Context) {
	var body contentFilterPatchRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		res.Fail(apperr.NewWithMessage(apperr.CodeSiteContentFilterInvalid, err.Error()), c)
		return
	}
	patch := siteapp.ContentFilterPatch{
		Words:            body.Words,
		Whitelist:        body.Whitelist,
		WhitelistPhrases: body.WhitelistPhrases,
		RetainDays:       body.RetainDays,
		AutoDispose:      toAutoDisposePatch(body.AutoDispose),
	}
	if err := h.svc.PatchContentFilter(patch); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("配置更新成功", c)
	emitRuntimeConfigAudit(c, "content_filter", "")
}
