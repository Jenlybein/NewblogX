package apperr

// 关注关系。
const (
	CodeFollowSelf           Code = "follow.self"
	CodeFollowTargetNotFound Code = "follow.target_not_found"
	CodeFollowDuplicate      Code = "follow.duplicate"
	CodeFollowNotFollowing   Code = "follow.not_following"
	CodeFollowFanNotFound    Code = "follow.fan_not_found"
	CodeFollowListPrivate    Code = "follow.list_private"
	CodeFollowConfigMissing  Code = "follow.config_missing"
)

// 私信。
const (
	CodeChatUserNotFound         Code = "chat.user_not_found"
	CodeChatContentEmpty         Code = "chat.content_empty"
	CodeChatTypeUnsupported      Code = "chat.type_unsupported"
	CodeChatImageNotOwned        Code = "chat.image_not_owned"
	CodeChatBlocked              Code = "chat.blocked"
	CodeChatStrangerOff          Code = "chat.stranger_disabled"
	CodeChatRecipientStrangerOff Code = "chat.recipient_stranger_disabled"
	CodeChatNoPermission         Code = "chat.no_permission"
	CodeChatSessionNotFound      Code = "chat.session_not_found"
	CodeChatEmptySelection       Code = "chat.empty_selection"
	CodeChatSendFailed           Code = "chat.send_failed"
	CodeChatTooFrequent          Code = "chat.too_frequent"
	CodeChatSessionTooFast       Code = "chat.session_too_fast"
	CodeChatDailyLimit           Code = "chat.daily_limit"
	CodeChatWeekStranger         Code = "chat.week_stranger_limit"
	CodeChatWeekLimit            Code = "chat.week_limit"
)

// 搜索。
const (
	CodeSearchTypeInvalid     Code = "search.type_invalid"
	CodeSearchSortInvalid     Code = "search.sort_invalid"
	CodeSearchPageModeInvalid Code = "search.page_mode_invalid"
	CodeSearchStatusRestrict  Code = "search.status_restricted"
	CodeSearchAuthorRequired  Code = "search.author_required"
	CodeSearchUnauthorized    Code = "search.unauthorized"
	CodeSearchForbidden       Code = "search.forbidden"
	CodeSearchResultInvalid   Code = "search.result_invalid"
	CodeSearchQueryInvalid    Code = "search.query_invalid"
)

func init() {
	registerAll([]entry{
		// 关注关系
		{CodeFollowSelf, ProtocolService, "不能关注自己"},
		{CodeFollowTargetNotFound, ProtocolService, "目标用户不存在"},
		{CodeFollowDuplicate, ProtocolService, "请勿重复关注"},
		{CodeFollowNotFollowing, ProtocolService, "尚未关注该用户"},
		{CodeFollowFanNotFound, ProtocolValidation, "该用户不是你的粉丝"},
		{CodeFollowListPrivate, ProtocolService, "关注关系未公开"},
		{CodeFollowConfigMissing, ProtocolService, "用户配置信息不存在"},

		// 私信
		{CodeChatUserNotFound, ProtocolService, "接收人不存在"},
		{CodeChatContentEmpty, ProtocolService, "消息内容不能为空"},
		{CodeChatTypeUnsupported, ProtocolService, "不支持的消息类型"},
		{CodeChatImageNotOwned, ProtocolService, "图片消息只能发送本站上传的图片，请通过「发送图片」选择文件"},
		{CodeChatBlocked, ProtocolService, "你们之间的私信已被屏蔽或拉黑，无法发送"},
		{CodeChatStrangerOff, ProtocolService, "站点当前不允许陌生人发私信（站点策略，不是网络问题），请联系管理员开启「允许陌生人发私信」"},
		{CodeChatRecipientStrangerOff, ProtocolService, "对方不接受陌生人私信（对方的个人设置），请先关注对方或等对方开启「允许陌生人私信」后再试"},
		{CodeChatNoPermission, ProtocolService, "权限不足"},
		{CodeChatSessionNotFound, ProtocolService, "会话不存在"},
		{CodeChatEmptySelection, ProtocolService, "请选择要操作的消息或会话"},
		{CodeChatSendFailed, ProtocolService, "消息发送失败"},
		{CodeChatTooFrequent, ProtocolService, "发送过于频繁，请 10 秒后再试"},
		{CodeChatSessionTooFast, ProtocolService, "当前会话发送过于频繁，请稍后再试"},
		{CodeChatDailyLimit, ProtocolService, "今天给这位用户发送的消息已达上限，请明天再试"},
		{CodeChatWeekStranger, ProtocolService, "本周只允许向陌生人发送 1 条消息"},
		{CodeChatWeekLimit, ProtocolService, "本周可发送消息次数已达上限，对方回复后才可以继续发送消息"},

		// 搜索
		{CodeSearchTypeInvalid, ProtocolService, "搜索类型错误"},
		{CodeSearchSortInvalid, ProtocolService, "搜索排序错误"},
		{CodeSearchPageModeInvalid, ProtocolService, "分页模式错误"},
		{CodeSearchStatusRestrict, ProtocolService, "当前搜索类型只能查询已发布文章"},
		{CodeSearchAuthorRequired, ProtocolService, "作者文章必须传 author_id"},
		{CodeSearchUnauthorized, ProtocolService, "请先登录"},
		{CodeSearchForbidden, ProtocolService, "权限错误"},
		{CodeSearchResultInvalid, ProtocolService, "搜索结果格式错误"},
		{CodeSearchQueryInvalid, ProtocolService, "搜索查询构建失败"},
	})
}
