package apperr

// 站点配置、轮播图、右栏、运行时配置、内容过滤与违规申诉。
const (
	CodeSiteConfigMissing Code = "site.config_missing"
	CodeSiteInfoNotFound  Code = "site.info_not_found"
	CodeBannerNotFound    Code = "banner.not_found"

	CodeSidebarCardKindInvalid   Code = "sidebar.card_kind_invalid"
	CodeSidebarCardLimitExceeded Code = "sidebar.card_limit_exceeded"

	CodeRuntimeConfigDBMissing         Code = "runtimeconfig.db_missing"
	CodeRuntimeConfigPathMissing       Code = "runtimeconfig.path_missing"
	CodeRuntimeConfigDecodeFailed      Code = "runtimeconfig.decode_failed"
	CodeRuntimeConfigSecretUnavailable Code = "runtimeconfig.secret_unavailable"
	CodeRuntimeConfigTableMissing      Code = "runtimeconfig.table_missing"

	CodeSiteAIDailyLimitInvalid    Code = "site.ai_daily_limit_invalid"
	CodeSiteAIProfileInvalid       Code = "site.ai_profile_invalid"
	CodeSiteAIRouteInvalid         Code = "site.ai_route_invalid"
	CodeSiteAIMaxConcurrentInvalid Code = "site.ai_max_concurrent_invalid"
	CodeSiteAIAgentInvalid         Code = "site.ai_agent_invalid"
	CodeSiteContentFilterInvalid   Code = "site.content_filter_invalid"
	CodeSiteCaptchaInvalid       Code = "site.captcha_invalid"
	CodeSiteArticleInvalid       Code = "site.article_invalid"
	CodeSiteStorageInvalid       Code = "site.storage_invalid"

	CodeModerationEventNotFound Code = "moderation.event_not_found"
	CodeModerationAppealInvalid Code = "moderation.appeal_invalid"

	CodeFilterSurfaceInvalid     Code = "filter.surface_invalid"
	CodeFilterStatusInvalid      Code = "filter.status_invalid"
	CodeFilterHitNotFound        Code = "filter.hit_not_found"
	CodeFilterActionInvalid      Code = "filter.action_invalid"
	CodeFilterNoteTooLong        Code = "filter.note_too_long"
	CodeFilterBatchEmpty         Code = "filter.batch_empty"
	CodeFilterSurfaceNoContent   Code = "filter.surface_no_content"
	CodeFilterDisposeUnavailable Code = "filter.dispose_unavailable"

	CodeSetupAlreadyDone Code = "setup.already_done"
)

func init() {
	registerAll([]entry{
		{CodeSiteConfigMissing, ProtocolService, "运行时配置服务未初始化"},
		{CodeSiteInfoNotFound, ProtocolService, "站点信息不存在"},
		{CodeBannerNotFound, ProtocolService, "轮播图不存在"},

		{CodeSidebarCardKindInvalid, ProtocolService, "右栏卡片类型不存在"},
		{CodeSidebarCardLimitExceeded, ProtocolService, "右栏卡片数量超出上限"},

		{CodeRuntimeConfigDBMissing, ProtocolService, "数据库未初始化"},
		{CodeRuntimeConfigPathMissing, ProtocolService, "运行时站点默认配置路径未设置"},
		{CodeRuntimeConfigDecodeFailed, ProtocolService, "运行时配置解析失败"},
		{CodeRuntimeConfigSecretUnavailable, ProtocolService, "未配置主密钥（BLOGX_CONFIG_SECRET_KEY），无法加密保存密钥；请先在环境变量里设置 32 字节密钥"},
		{CodeRuntimeConfigTableMissing, ProtocolService, "运行时配置表不存在，请先执行数据库初始化命令：/app/server -db"},

		// AI 每日额度的保存期校验（ADR-0028）：管理员填错配置范围，归 1001 便于当场修正。
		{CodeSiteAIDailyLimitInvalid, ProtocolValidation, "AI 每日上限必须是 0–9999 之间的整数（0 表示不限）"},
		{CodeSiteAIProfileInvalid, ProtocolValidation, "AI 模型档位配置不合法"},
		{CodeSiteAIRouteInvalid, ProtocolValidation, "AI 场景路由指向了不存在的模型档位"},
		{CodeSiteAIMaxConcurrentInvalid, ProtocolValidation, "AI 最大并发运行上限必须是 1–200 之间的整数"},
		{CodeSiteAIAgentInvalid, ProtocolValidation, "AI 智能体配置不合法：最大步数须为 1–5、工具须在只读白名单内且站点 FAQ 不得超长"},
		{CodeSiteContentFilterInvalid, ProtocolValidation, "内容过滤词表不合法：词条不能为空，档位只有 block / watch，类目只有七类"},
		{CodeSiteCaptchaInvalid, ProtocolValidation, "图形验证码配置不合法：类型、尺寸、有效期、字符集或颜色超出允许范围"},
		{CodeSiteArticleInvalid, ProtocolValidation, "文章配置不合法：一篇文章的标签上限必须是 1–20 之间的整数"},
		{CodeSiteStorageInvalid, ProtocolValidation, "对象存储配置不合法：样式名、分隔符、签名有效期或审核开关超出允许范围"},

		{CodeModerationEventNotFound, ProtocolValidation, "违规事件不存在"},
		{CodeModerationAppealInvalid, ProtocolValidation, "申诉不合法：只能对 7 天内的违规事件申诉，且必须填写理由"},

		{CodeFilterSurfaceInvalid, ProtocolValidation, "文本面不存在（可选：article / comment / nickname / username / abstract / chat / collection）"},
		{CodeFilterStatusInvalid, ProtocolValidation, "命中记录状态不存在（可选：pending / ignored / deleted / account）"},
		{CodeFilterHitNotFound, ProtocolValidation, "关键词风险记录不存在（可能已被清理）"},
		{CodeFilterActionInvalid, ProtocolValidation, "处置动作不存在（可选：delete / ignore）"},
		{CodeFilterNoteTooLong, ProtocolValidation, "处置备注最多 200 字"},
		{CodeFilterBatchEmpty, ProtocolValidation, "批量处置至少需要选择一条记录"},
		{CodeFilterSurfaceNoContent, ProtocolValidation, "该文本面没有可删除的内容（私信命中只能忽略）"},
		{CodeFilterDisposeUnavailable, ProtocolService, "处置能力未装配，请检查服务启动装配"},

		{CodeSetupAlreadyDone, ProtocolService, "站点已初始化完成，该入口已关闭"},
	})
}
