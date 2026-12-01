package apperr

// AI 能力。
const (
	CodeAIDisabled           Code = "ai.disabled"
	CodeAIConfigMissing      Code = "ai.config_missing"
	CodeAIUserRequired       Code = "ai.user_required"
	CodeAIContentRequired    Code = "ai.content_required"
	CodeAIContentEmpty       Code = "ai.content_empty"
	CodeAIContentTooShort    Code = "ai.content_too_short"
	CodeAINotSearchIntent    Code = "ai.not_search_intent"
	CodeAIKeywordRequired    Code = "ai.keyword_required"
	CodeAIPermissionDenied   Code = "ai.permission_denied"
	CodeAIArticleMissing     Code = "ai.article_missing"
	CodeAIRequestFailed      Code = "ai.request_failed"
	CodeAIScoreMissing       Code = "ai.score_missing"
	CodeAIScoreSaveFailed    Code = "ai.score_save_failed"
	CodeAIJSONInvalid        Code = "ai.json_invalid"
	CodeAITitleRequired      Code = "ai.title_required"
	CodeAISelectionEmpty     Code = "ai.selection_empty"
	CodeAIModeUnsupported    Code = "ai.mode_unsupported"
	CodeAIStyleRequired      Code = "ai.style_required"
	CodeAIEmptyResponse      Code = "ai.empty_response"
	CodeAIResultEmpty        Code = "ai.result_empty"
	CodeAIQuestionRequired   Code = "ai.question_required"
	CodeAIServiceOff         Code = "ai.service_off"
	CodeAISecretMissing      Code = "ai.secret_missing"
	CodeAIBaseURLMissing     Code = "ai.base_url_missing"
	CodeAIMessageEmpty       Code = "ai.message_empty"
	CodeAIEncodeFailed       Code = "ai.encode_failed"
	CodeAIRequestBuild       Code = "ai.request_build"
	CodeAISendFailed         Code = "ai.send_failed"
	CodeAIStatusError        Code = "ai.status_error"
	CodeAIChoicesEmpty       Code = "ai.choices_empty"
	CodeAIReplyEmpty         Code = "ai.reply_empty"
	CodeAIProviderMissing    Code = "ai.provider_missing"
	CodeAIProviderInUse      Code = "ai.provider_in_use"
	CodeAIVendorUnsupported  Code = "ai.vendor_unsupported"
	CodeAIProviderInvalid    Code = "ai.provider_invalid"
	CodeAIPolicySkillMissing Code = "ai.policy_skill_missing"
	CodeAIDailyLimitExceeded Code = "ai.daily_limit_exceeded"
	CodeAIQuotaUnavailable   Code = "ai.quota_unavailable"
	CodeAIAgentDisabled      Code = "ai.agent_disabled"
	CodeAIRunBusy            Code = "ai.run_busy"
	CodeAIRunCapacityFull    Code = "ai.run_capacity_full"
	CodeAIRunNotFound        Code = "ai.run_not_found"
	CodeAIRunForbidden       Code = "ai.run_forbidden"
	CodeAIRunInvalidInput     Code = "ai.run_invalid_input"
	CodeAIArticleUnavailable  Code = "ai.article_unavailable"
	CodeAITimeout             Code = "ai.timeout"
	CodeAIDOMForbidden        Code = "ai.dom_forbidden"
	CodeAIDOMSnapshotInvalid  Code = "ai.dom_snapshot_invalid"
	CodeAIDOMForbiddenRoute   Code = "ai.dom_forbidden_route"
	CodeAIDOMToolCallNotFound Code = "ai.dom_tool_call_not_found"
)

func init() {
	registerAll([]entry{
		{CodeAIDisabled, ProtocolService, "AI 功能未启用"},
		{CodeAIConfigMissing, ProtocolService, "运行时配置服务未初始化"},
		{CodeAIUserRequired, ProtocolService, "用户 ID 不能为空"},
		{CodeAIContentRequired, ProtocolService, "内容不能为空"},
		{CodeAIContentEmpty, ProtocolService, "文章正文提取结果为空"},
		{CodeAIContentTooShort, ProtocolService, "文章内容过短，建议补充完整后再评分"},
		{CodeAINotSearchIntent, ProtocolService, "当前输入不是文章搜索意图"},
		{CodeAIKeywordRequired, ProtocolService, "搜索关键词不能为空"},
		{CodeAIPermissionDenied, ProtocolService, "权限错误"},
		{CodeAIArticleMissing, ProtocolService, "文章不存在"},
		{CodeAIRequestFailed, ProtocolService, "AI 请求失败"},
		{CodeAIScoreMissing, ProtocolService, "读取文章评分失败"},
		{CodeAIScoreSaveFailed, ProtocolService, "保存文章评分失败"},
		{CodeAIJSONInvalid, ProtocolService, "AI 返回内容不是有效 JSON"},
		{CodeAITitleRequired, ProtocolService, "文章标题不能为空"},
		{CodeAISelectionEmpty, ProtocolService, "选中内容不能为空"},
		{CodeAIModeUnsupported, ProtocolService, "改写模式不支持"},
		{CodeAIStyleRequired, ProtocolService, "风格转换模式下 target_style 不能为空"},
		{CodeAIEmptyResponse, ProtocolService, "AI 返回内容为空"},
		{CodeAIResultEmpty, ProtocolService, "文章搜索结果分析为空"},
		{CodeAIQuestionRequired, ProtocolService, "用户问题不能为空"},
		{CodeAIServiceOff, ProtocolService, "AI服务未开启"},
		{CodeAISecretMissing, ProtocolService, "AI SecretKey 未配置"},
		{CodeAIBaseURLMissing, ProtocolService, "AI BaseURL 未配置"},
		{CodeAIMessageEmpty, ProtocolService, "消息列表不能为空"},
		{CodeAIEncodeFailed, ProtocolService, "请求体序列化失败"},
		{CodeAIRequestBuild, ProtocolService, "创建请求失败"},
		{CodeAISendFailed, ProtocolService, "发送请求失败"},
		{CodeAIStatusError, ProtocolService, "请求失败，响应状态码异常"},
		{CodeAIChoicesEmpty, ProtocolService, "AI响应无有效Choices数据"},
		{CodeAIReplyEmpty, ProtocolService, "AI回复内容为空"},
		{CodeAIProviderMissing, ProtocolService, "还没有启用的模型配置"},
		{CodeAIProviderInUse, ProtocolValidation, "该模型配置正在被模型档位引用，请先解绑后再删除"},
		{CodeAIVendorUnsupported, ProtocolService, "不支持的模型供应商"},
		{CodeAIProviderInvalid, ProtocolService, "模型配置不完整"},
		{CodeAIPolicySkillMissing, ProtocolService, "AI 场景配置引用的运行时策略文本缺失"},
		{CodeAIDailyLimitExceeded, ProtocolService, "今天的 AI 使用次数已用完，明天恢复"},
		{CodeAIQuotaUnavailable, ProtocolService, "AI 次数校验服务暂不可用，请稍后再试"},
		{CodeAIAgentDisabled, ProtocolValidation, "AI 助手浮窗已关闭"},
		{CodeAIRunBusy, ProtocolValidation, "您已有一个回答正在生成中，请稍候或先停止当前回答"},
		{CodeAIRunCapacityFull, ProtocolService, "当前使用人数较多，请稍后再试"},
		{CodeAIRunNotFound, ProtocolValidation, "该次对话运行记录不存在或已过期"},
		{CodeAIRunForbidden, ProtocolValidation, "无权访问该对话运行记录"},
		{CodeAIRunInvalidInput, ProtocolValidation, "对话消息不能为空"},
		{CodeAIArticleUnavailable, ProtocolValidation, "当前文章未公开发布或不可见，暂不支持伴读"},
		{CodeAITimeout, ProtocolService, "AI 生成超时，请稍后再试"},
		{CodeAIDOMForbidden, ProtocolValidation, "当前角色或站点配置未开启页面操作能力"},
		{CodeAIDOMSnapshotInvalid, ProtocolValidation, "页面快照格式非法或超出大小上限"},
		{CodeAIDOMForbiddenRoute, ProtocolValidation, "当前页面属于安全隔离禁区，禁止页面操作"},
		{CodeAIDOMToolCallNotFound, ProtocolValidation, "该页面操作回执已过期或不存在"},
	})
}
