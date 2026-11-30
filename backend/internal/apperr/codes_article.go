package apperr

// 文章主体。
const (
	CodeArticleNotFound                  Code = "article.not_found"
	CodeArticleForbidden                 Code = "article.forbidden"
	CodeArticleInvalidState              Code = "article.invalid_state"
	CodeArticleAlreadyPublic             Code = "article.already_published"
	CodeArticleTitleRequired             Code = "article.title_required"
	CodeArticleContentRequired           Code = "article.content_required"
	CodeArticleVersionConflict           Code = "article.version_conflict"
	CodeArticlePublishDisabled           Code = "article.publish_disabled_by_site"
	CodeArticleDraftDisabled             Code = "article.draft_disabled_by_site"
	CodeArticleReviewReasonRequired      Code = "article.review_reason_required"
	CodeArticleReviewReasonInvalid       Code = "article.review_reason_invalid"
	CodeArticleReviewReasonTooLong       Code = "article.review_reason_too_long"
	CodeArticleSubmitQuotaExceeded       Code = "article.submit_quota_exceeded"
	CodeArticleQualityRejected           Code = "article.quality_rejected"
	CodeArticleScoreUnavailable          Code = "article.score_unavailable"
	CodeArticleQualityGateRequiresAI     Code = "article.quality_gate_requires_ai"
	CodeArticleRiskRejected              Code = "article.risk_rejected"
	CodeArticleForceDemoteReasonRequired Code = "article.force_demote_reason_required"
	CodeArticleQualityNotApproved        Code = "article.quality_not_approved"
	CodeArticleTagLimitExceeded          Code = "article.tag_limit_exceeded"
	CodeArticleScoreDisabled             Code = "article.score_disabled"
	CodeArticleContentBlocked            Code = "article.content_blocked"
)

// 分类与标签。
const (
	CodeTaxonomyTitleRequired Code = "taxonomy.title_required"
	CodeTaxonomyTitleExists   Code = "taxonomy.title_exists"
	CodeCategoryNotFound      Code = "taxonomy.category_not_found"
	CodeTagNotFound           Code = "taxonomy.tag_not_found"
	CodeTagDisabled           Code = "taxonomy.tag_disabled"
	CodeTagInUse              Code = "taxonomy.tag_in_use"
	CodeTagOrderMismatch      Code = "taxonomy.tag_order_mismatch"
)

// 收藏。
const (
	CodeFavoriteTitleRequired Code = "favorite.title_required"
	CodeFavoriteFolderMissing Code = "favorite.folder_not_found"
	CodeFavoriteFolderExists  Code = "favorite.folder_exists"
	CodeFavoriteFolderDenied  Code = "favorite.folder_forbidden"
	CodeFavoriteExists        Code = "favorite.exists"
	CodeFavoriteNotFound      Code = "favorite.not_found"
	CodeFavoriteSelf          Code = "favorite.self"
)

// 置顶与热门置顶。
const (
	CodeTopLimitExceeded    Code = "top.limit_exceeded"
	CodeHotTopLimitExceeded Code = "hot_top.limit_exceeded"
	CodeHotTopNotPinnable   Code = "hot_top.not_pinnable"
	CodeHotTopOrderMismatch Code = "hot_top.order_mismatch"
)

// 合集、项目与分组（ADR-0019）。
const (
	CodeCollectionTitleRequired Code = "collection.title_required"
	CodeCollectionTitleTooLong  Code = "collection.title_too_long"
	CodeCollectionNotFound      Code = "collection.not_found"

	CodeProjectTitleRequired Code = "project.title_required"
	CodeProjectTitleTooLong  Code = "project.title_too_long"
	CodeProjectNotFound      Code = "project.not_found"
	CodeProjectOrderMismatch Code = "project.order_mismatch"

	CodeGroupTitleRequired Code = "group.title_required"
	CodeGroupTitleTooLong  Code = "group.title_too_long"
	CodeGroupNotFound      Code = "group.not_found"
	CodeGroupOrderMismatch Code = "group.order_mismatch"
	CodeGroupWiring        Code = "group.wiring"
)

// 目录树（合集 / 项目共用）。
const (
	CodeOutlineTitleRequired        Code = "outline.title_required"
	CodeOutlineTitleTooLong         Code = "outline.title_too_long"
	CodeOutlineArticleDuplicated    Code = "outline.article_duplicated"
	CodeOutlineArticleNotIncludable Code = "outline.article_not_includable"
	CodeOutlineStructureInvalid     Code = "outline.structure_invalid"
	CodeOutlineNodeMissing          Code = "outline.node_missing"
)

// 审核任务。
const (
	CodeReviewTaskNotFound Code = "review.task_not_found"
	CodeReviewTaskHandled  Code = "review.task_handled"
	CodeReviewTaskDenied   Code = "review.task_forbidden"
)

func init() {
	registerAll([]entry{
		// 文章主体
		{CodeArticleNotFound, ProtocolService, "文章不存在"},
		{CodeArticleForbidden, ProtocolService, "无权操作该文章"},
		{CodeArticleInvalidState, ProtocolService, "当前状态不允许该操作"},
		{CodeArticleAlreadyPublic, ProtocolService, "文章已发布"},
		{CodeArticleTitleRequired, ProtocolService, "标题不能为空"},
		{CodeArticleContentRequired, ProtocolService, "正文不能为空"},
		{CodeArticleVersionConflict, ProtocolService, "文章已被他人修改，请刷新后重试"},
		{CodeArticlePublishDisabled, ProtocolService, "站点当前不允许发布文章（站点策略，不是账号问题），请联系管理员开启「允许非管理员发布文章」"},
		{CodeArticleDraftDisabled, ProtocolService, "站点当前不允许保存草稿（站点策略，不是账号问题），请联系管理员开启「允许非管理员创建草稿」"},
		{CodeArticleReviewReasonRequired, ProtocolService, "这条驳回原因必须补一句说明（作者会看到这句话）"},
		{CodeArticleReviewReasonInvalid, ProtocolService, "驳回必须从固定原因里选择一条"},
		{CodeArticleReviewReasonTooLong, ProtocolService, "驳回补充说明过长，请精简后再提交"},
		{CodeArticleSubmitQuotaExceeded, ProtocolService, "今天的投稿配额已用完，配额按自然日重置（明天 00:00 后可再次提交）"},
		{CodeArticleQualityRejected, ProtocolValidation, "文章质量未达到发布线，已保存为草稿"},
		{CodeArticleScoreUnavailable, ProtocolService, "质量评分暂时不可用（模型调用失败），本次提交未保存，请稍后重试"},
		{CodeArticleQualityGateRequiresAI, ProtocolValidation, "开启质量闸门需要先启用 AI 助手并配置至少一个可用模型，否则所有投稿都会被拒"},
		{CodeArticleRiskRejected, ProtocolValidation, "文章未通过内容检查，已被拒绝"},
		{CodeArticleForceDemoteReasonRequired, ProtocolValidation, "强制退回草稿必须填写原因（这句话会发给作者，也是处置记录）"},
		{CodeArticleQualityNotApproved, ProtocolService, "内部状态不一致：缺少质量放行结论，已阻止本次放行（请联系管理员）"},
		{CodeArticleTagLimitExceeded, ProtocolService, "标签数量超出上限，请取消一些再保存"},
		{CodeArticleScoreDisabled, ProtocolValidation, "站点已关闭文章质量评分，评分相关功能暂不可用"},
		{CodeArticleContentBlocked, ProtocolValidation, "内容包含不允许发布的词，本次未保存，请修改后重试"},

		// 分类与标签
		{CodeTaxonomyTitleRequired, ProtocolService, "名称不能为空"},
		{CodeTaxonomyTitleExists, ProtocolService, "名称重复"},
		{CodeCategoryNotFound, ProtocolService, "分类不存在"},
		{CodeTagNotFound, ProtocolService, "标签不存在"},
		{CodeTagDisabled, ProtocolService, "标签不存在或已停用"},
		{CodeTagInUse, ProtocolValidation, "该标签已有文章在用，请改用停用"},
		{CodeTagOrderMismatch, ProtocolService, "排序列表与当前标签不一致，请刷新后重试"},

		// 收藏
		{CodeFavoriteTitleRequired, ProtocolService, "收藏夹名称不能为空"},
		{CodeFavoriteFolderMissing, ProtocolService, "收藏夹不存在"},
		{CodeFavoriteFolderExists, ProtocolService, "收藏夹名称重复"},
		{CodeFavoriteFolderDenied, ProtocolService, "无权操作该收藏夹"},
		{CodeFavoriteExists, ProtocolService, "已收藏该文章"},
		{CodeFavoriteNotFound, ProtocolService, "尚未收藏该文章"},
		{CodeFavoriteSelf, ProtocolService, "不能收藏自己的文章"},

		// 置顶
		{CodeTopLimitExceeded, ProtocolService, "置顶数量已达上限"},
		{CodeHotTopLimitExceeded, ProtocolService, "热门置顶最多 12 条，请先取消一条再添加"},
		{CodeHotTopNotPinnable, ProtocolService, "只有已发布且可见的文章可以设为热门置顶"},
		{CodeHotTopOrderMismatch, ProtocolService, "排序列表与当前热门置顶不一致，请刷新后重试"},

		// 合集 / 项目 / 分组
		{CodeCollectionTitleRequired, ProtocolService, "合集标题不能为空"},
		{CodeCollectionTitleTooLong, ProtocolService, "合集标题不能超过 128 个字符"},
		{CodeCollectionNotFound, ProtocolService, "合集不存在"},

		{CodeProjectTitleRequired, ProtocolService, "项目标题不能为空"},
		{CodeProjectTitleTooLong, ProtocolService, "项目标题不能超过 128 个字符"},
		{CodeProjectNotFound, ProtocolService, "项目不存在"},
		{CodeProjectOrderMismatch, ProtocolService, "排序列表与当前项目内容不一致，请刷新后重试"},

		{CodeGroupTitleRequired, ProtocolValidation, "分组标题不能为空"},
		{CodeGroupTitleTooLong, ProtocolValidation, "分组标题不能超过 128 个字符"},
		{CodeGroupNotFound, ProtocolValidation, "分组不存在"},
		{CodeGroupOrderMismatch, ProtocolValidation, "分组顺序与当前内容不一致，请刷新后重试"},
		{CodeGroupWiring, ProtocolService, "分组功能未就绪（服务端装配缺失），请联系管理员"},

		// 目录树
		{CodeOutlineTitleRequired, ProtocolService, "文件夹标题不能为空"},
		{CodeOutlineTitleTooLong, ProtocolService, "文件夹标题不能超过 128 个字符"},
		{CodeOutlineArticleDuplicated, ProtocolService, "该文章已在目录树中"},
		{CodeOutlineArticleNotIncludable, ProtocolService, "只有已发布且可见的文章可以收录"},
		{CodeOutlineStructureInvalid, ProtocolService, "目录树结构不合法，请刷新后重试"},
		{CodeOutlineNodeMissing, ProtocolService, "目录树节点不存在，请刷新后重试"},

		// 审核任务
		{CodeReviewTaskNotFound, ProtocolService, "审核任务不存在"},
		{CodeReviewTaskHandled, ProtocolService, "审核任务已处理"},
		{CodeReviewTaskDenied, ProtocolService, "无权处理该审核任务"},
	})
}
