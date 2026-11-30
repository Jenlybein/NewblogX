package apperr

// 评论与管理端评论处置。
const (
	CodeCommentNotFound       Code = "comment.not_found"
	CodeCommentClosed         Code = "comment.closed"
	CodeCommentForbidden      Code = "comment.forbidden"
	CodeCommentReplyInvalid   Code = "comment.reply_invalid"
	CodeCommentDiggChanged    Code = "comment.digg_changed"
	CodeCommentDiggDuplicated Code = "comment.digg_duplicated"
	CodeCommentContentEmpty   Code = "comment.content_empty"
	CodeCommentContentBlocked Code = "comment.content_blocked"

	CodeCommentAdminStatusInvalid  Code = "comment.admin_status_invalid"
	CodeCommentAdminBatchInvalid   Code = "comment.admin_batch_invalid"
	CodeCommentAdminUserInvalid    Code = "comment.admin_user_invalid"
	CodeCommentAdminDaysInvalid    Code = "comment.admin_days_invalid"
	CodeCommentAdminReasonRequired Code = "comment.admin_reason_required"
	CodeCommentAdminReasonTooLong  Code = "comment.admin_reason_too_long"
	CodeCommentAdminUnavailable    Code = "comment.admin_unavailable"
)

func init() {
	registerAll([]entry{
		{CodeCommentNotFound, ProtocolService, "评论不存在"},
		{CodeCommentClosed, ProtocolService, "该文章已关闭评论"},
		{CodeCommentForbidden, ProtocolService, "无权限删除该评论"},
		{CodeCommentReplyInvalid, ProtocolService, "回复的评论不存在"},
		{CodeCommentDiggChanged, ProtocolService, "点赞状态已变化，请刷新后重试"},
		{CodeCommentDiggDuplicated, ProtocolService, "请勿重复点赞"},
		{CodeCommentContentEmpty, ProtocolService, "评论内容不能为空"},
		{CodeCommentContentBlocked, ProtocolValidation, "评论里包含不允许发布的内容，本次未发布，请修改后重试"},

		{CodeCommentAdminStatusInvalid, ProtocolValidation, "状态筛选只能是 all / published / deleted"},
		{CodeCommentAdminBatchInvalid, ProtocolValidation, "批量删除一次只能选 1–100 条评论"},
		{CodeCommentAdminUserInvalid, ProtocolValidation, "请指定要处理的用户"},
		{CodeCommentAdminDaysInvalid, ProtocolValidation, "禁言时长只能选 1 天 / 7 天 / 30 天 / 永久"},
		{CodeCommentAdminReasonRequired, ProtocolValidation, "请填写处置理由"},
		{CodeCommentAdminReasonTooLong, ProtocolValidation, "处置理由不能超过 200 字"},
		{CodeCommentAdminUnavailable, ProtocolService, "账号处置能力未就绪，请稍后重试或联系运维"},
	})
}
