package apperr

// 用户资料与管理。
const (
	CodeUserNotFound           Code = "user.not_found"
	CodeUserForbidden          Code = "user.forbidden"
	CodeUserUsernameTaken      Code = "user.username_taken"
	CodeUserUsernameCooldown   Code = "user.username_cooldown"
	CodeUserUsernameInvalid    Code = "user.username_invalid"
	CodeUserNicknameRequired   Code = "user.nickname_required"
	CodeUserNicknameTooLong    Code = "user.nickname_too_long"
	CodeUserAbstractTooLong    Code = "user.abstract_too_long"
	CodeUserStatusInvalid      Code = "user.status_invalid"
	CodeUserStatusSelfLocked   Code = "user.status_self_locked"
	CodeUserEmailTaken         Code = "user.email_taken"
	CodeUserEmailNotBound      Code = "user.email_not_bound"
	CodeUserEmailRegistered    Code = "user.email_registered"
	CodeUserEmailUnregistered  Code = "user.email_unregistered"
	CodeUserMailTooFrequent    Code = "user.mail_too_frequent"
	CodeUserPhoneTaken         Code = "user.phone_taken"
	CodeUserPhoneInvalid       Code = "user.phone_invalid"
	CodeUserSmsTooFrequent     Code = "user.sms_too_frequent"
	CodeUserSmsSendFailed      Code = "user.sms_send_failed"
	CodeUserSmsNotConfigured   Code = "user.sms_not_configured"
	CodeUserSmsVerifyFailed    Code = "user.sms_verify_failed"
	CodeUserInvalidCredential  Code = "user.invalid_credential"
	CodeUserAccountDisabled    Code = "user.account_disabled"
	CodeUserAccountBanned      Code = "user.account_banned"
	CodeUserMuted              Code = "user.muted"
	CodeUserMuteDaysInvalid    Code = "user.mute_days_invalid"
	CodeUserPasswordRequired   Code = "user.password_required"
	CodeUserPasswordAlreadySet Code = "user.password_already_set"
	CodeUserPasswordTooShort   Code = "user.password_too_short"
	CodeUserOldPasswordWrong   Code = "user.old_password_wrong"
	CodeUserPasswordSame       Code = "user.password_same"
	CodeUserSessionExpired     Code = "user.session_expired"
	CodeUserTokenInvalid       Code = "user.token_invalid"
	CodeUserCaptchaInvalid     Code = "user.captcha_invalid"
	CodeUserMailSendFailed     Code = "user.mail_send_failed"
	CodeUserOAuthFailed        Code = "user.oauth_failed"
	CodeUserRegisterDisabled   Code = "user.register_disabled"
	// CodeProfileNameBlocked 表示昵称/用户名命中内容过滤，改名被拒绝（不是"已打星"）。
	CodeProfileNameBlocked Code = "user.name_blocked"
)

// 认证与会话。
const (
	CodeAuthRequired        Code = "auth.required"
	CodeAuthTooFrequent     Code = "auth.too_frequent"
	CodeAuthRefreshInvalid  Code = "auth.refresh_invalid"
	CodeAuthLoginDisabled   Code = "auth.login_disabled"
	CodeAuthAdminRequired   Code = "auth.admin_required"
	CodeAuthTokenExpired    Code = "auth.token_expired"
	CodeAuthSendTooFrequent Code = "auth.send_too_frequent"
	CodeAuthRefreshMissing  Code = "auth.refresh_missing"
)

// 用户名校验。
const (
	CodeUsernameEmpty           Code = "username.empty"
	CodeUsernameLength          Code = "username.length"
	CodeUsernameCharset         Code = "username.charset"
	CodeUsernameUnderscoreCount Code = "username.underscore_count"
	CodeUsernameUnderscoreEdge  Code = "username.underscore_edge"
	CodeUsernameSensitive       Code = "username.sensitive"
)

func init() {
	registerAll([]entry{
		// 用户资料与管理
		{CodeUserNotFound, ProtocolService, "用户不存在"},
		{CodeUserForbidden, ProtocolService, "无权操作该用户"},
		{CodeUserUsernameTaken, ProtocolService, "用户名已被使用"},
		{CodeUserUsernameCooldown, ProtocolService, "用户名每 30 天内只能更新 1 次"},
		{CodeUserUsernameInvalid, ProtocolService, "用户名格式不符合要求"},
		{CodeUserNicknameRequired, ProtocolService, "昵称不能为空"},
		{CodeUserNicknameTooLong, ProtocolService, "昵称长度超出限制"},
		{CodeUserAbstractTooLong, ProtocolService, "个人简介长度超出限制"},
		{CodeUserStatusInvalid, ProtocolService, "账号状态不合法"},
		{CodeUserStatusSelfLocked, ProtocolService, "不能修改自己的账号状态"},
		{CodeUserEmailTaken, ProtocolService, "邮箱已被使用"},
		{CodeUserEmailNotBound, ProtocolService, "账号尚未绑定邮箱"},
		{CodeUserEmailRegistered, ProtocolService, "该邮箱已注册，请直接登录或找回密码"},
		{CodeUserEmailUnregistered, ProtocolService, "该邮箱还没有注册，请先注册"},
		{CodeUserMailTooFrequent, ProtocolService, "验证码发送太频繁，请稍后再试"},
		{CodeUserPhoneTaken, ProtocolService, "该手机号已被其他账号绑定"},
		{CodeUserPhoneInvalid, ProtocolService, "手机号格式不正确"},
		{CodeUserSmsTooFrequent, ProtocolService, "验证码发送太频繁，请稍后再试"},
		{CodeUserSmsSendFailed, ProtocolService, "短信发送失败，请稍后重试"},
		{CodeUserSmsNotConfigured, ProtocolService, "短信服务未配置，请先在后台「站点 → 短信」填写阿里云凭证"},
		{CodeUserSmsVerifyFailed, ProtocolService, "短信验证码校验失败，请稍后重试"},
		{CodeUserInvalidCredential, ProtocolService, "账号或密码错误"},
		{CodeUserAccountDisabled, ProtocolService, "账号已被禁用"},
		{CodeUserAccountBanned, ProtocolService, "账号已被封禁"},
		{CodeUserMuted, ProtocolValidation, "账号已被禁言，暂时不能发布内容"},
		{CodeUserMuteDaysInvalid, ProtocolValidation, "禁言天数必须是 1–365 天"},
		{CodeUserPasswordRequired, ProtocolService, "请先设置密码"},
		{CodeUserPasswordAlreadySet, ProtocolService, "账号已有密码，请使用修改密码"},
		{CodeUserPasswordTooShort, ProtocolService, "密码长度不足"},
		{CodeUserOldPasswordWrong, ProtocolService, "旧密码错误"},
		{CodeUserPasswordSame, ProtocolService, "新密码不能与旧密码相同"},
		{CodeUserSessionExpired, ProtocolAuth, "登录状态已过期，请重新登录"},
		{CodeUserTokenInvalid, ProtocolAuth, "登录凭证无效"},
		{CodeUserCaptchaInvalid, ProtocolService, "验证码错误或已过期"},
		{CodeUserMailSendFailed, ProtocolService, "邮件发送失败，请稍后重试"},
		{CodeUserOAuthFailed, ProtocolService, "第三方登录失败"},
		{CodeUserRegisterDisabled, ProtocolService, "当前站点未开放注册"},
		{CodeProfileNameBlocked, ProtocolValidation, "名称里包含不允许的内容，请换一个"},

		// 认证与会话
		{CodeAuthRequired, ProtocolAuth, "请先登录"},
		{CodeAuthTooFrequent, ProtocolService, "登录失败次数过多，请稍后再试"},
		{CodeAuthRefreshInvalid, ProtocolAuth, "刷新令牌无效或已过期，请重新登录"},
		{CodeAuthLoginDisabled, ProtocolService, "站点未启用该登录方式"},
		{CodeAuthAdminRequired, ProtocolService, "该账号没有后台权限"},
		{CodeAuthTokenExpired, ProtocolAuth, "登录已失效，请重新登录"},
		{CodeAuthSendTooFrequent, ProtocolService, "请求过于频繁，请稍后再试"},
		{CodeAuthRefreshMissing, ProtocolService, "刷新令牌不存在，请重新登录"},

		// 用户名校验
		{CodeUsernameEmpty, ProtocolService, "用户名不能为空"},
		{CodeUsernameLength, ProtocolService, "用户名长度必须在6-20个字符之间"},
		{CodeUsernameCharset, ProtocolService, "用户名仅支持字母、数字、下划线"},
		{CodeUsernameUnderscoreCount, ProtocolService, "用户名中下划线数量最多只能有2个"},
		{CodeUsernameUnderscoreEdge, ProtocolService, "用户名不能以下划线开头或结尾"},
		{CodeUsernameSensitive, ProtocolService, "用户名包含敏感词汇"},
	})
}
