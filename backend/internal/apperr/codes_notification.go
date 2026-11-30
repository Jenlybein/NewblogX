package apperr

// 通知与站内信。
const (
	CodeMessageSelectionEmpty     Code = "message.selection_empty"
	CodeMessageNotFound           Code = "message.not_found"
	CodeMessageAlreadyRead        Code = "message.already_read"
	CodeMessageNothingRead        Code = "message.nothing_read"
	CodeMessageConfMissing        Code = "message.conf_missing"
	CodeMessageIDAndTypeEmpty     Code = "message.id_and_t_empty"
	CodeNotifForbidden            Code = "notif.forbidden"
	CodeNotifAdminRequired        Code = "notif.admin_required"
	CodeNotifInvalidArgument      Code = "notif.invalid_argument"
	CodeNotifReadSelectionEmpty   Code = "notif.read_selection_empty"
	CodeNotifDeleteSelectionEmpty Code = "notif.delete_selection_empty"
	CodeNotifDeleteNotFound       Code = "notif.delete_not_found"
	CodeNotifNotFound             Code = "notif.not_found"
	CodeNotifTitleDuplicated      Code = "notif.title_duplicated"
	CodeNotifExpireTooSoon        Code = "notif.expire_too_soon"
	CodeNotifCreateFailed         Code = "notif.create_failed"
	CodeNotifUserMissing          Code = "notif.user_missing"
)

func init() {
	registerAll([]entry{
		{CodeMessageSelectionEmpty, ProtocolValidation, "请选择要操作的消息或会话"},
		{CodeMessageNotFound, ProtocolValidation, "消息不存在"},
		{CodeMessageAlreadyRead, ProtocolValidation, "消息已被读取"},
		{CodeMessageNothingRead, ProtocolValidation, "没有可标记已读的消息"},
		{CodeMessageConfMissing, ProtocolValidation, "用户配置信息不存在"},
		{CodeMessageIDAndTypeEmpty, ProtocolValidation, "id 和 t 不能同时为空"},

		{CodeNotifForbidden, ProtocolValidation, "权限不足"},
		{CodeNotifAdminRequired, ProtocolValidation, "权限错误"},
		{CodeNotifInvalidArgument, ProtocolValidation, "参数错误"},
		{CodeNotifReadSelectionEmpty, ProtocolValidation, "请输入要读取的消息 id 列表"},
		{CodeNotifDeleteSelectionEmpty, ProtocolValidation, "请输入要删除的公告 id 列表"},
		{CodeNotifDeleteNotFound, ProtocolValidation, "未找到需要删除的公告"},
		{CodeNotifNotFound, ProtocolValidation, "消息不存在"},
		{CodeNotifTitleDuplicated, ProtocolValidation, "全局通知标题重复"},
		{CodeNotifExpireTooSoon, ProtocolValidation, "过期时间不能小于一天"},
		{CodeNotifCreateFailed, ProtocolService, "全局通知创建失败"},
		{CodeNotifUserMissing, ProtocolValidation, "用户不存在"},
	})
}
