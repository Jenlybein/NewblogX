package apperr

// 通用工具与基础设施。
const (
	CodeCommonInvalidOrder    Code = "common.invalid_order"
	CodeCommonInvalidArgument Code = "common.invalid_argument"
	CodeCommonBindMissing     Code = "common.bind_missing"
	CodeCommonServiceFailed   Code = "common.service_failed"
	CodeCommonDBRequired      Code = "common.db_required"
	CodeCdcRuleNotExist       Code = "cdc.rule_not_exist"
	CodeDeadLetterUnavailable Code = "dead_letter.unavailable"
	CodeDeadLetterNotFound    Code = "dead_letter.not_found"

	CodeJWTTokenEmpty      Code = "jwt.token_empty"
	CodeJWTSignAlgoInvalid Code = "jwt.sign_algo_invalid"
	CodeJWTParseFailed     Code = "jwt.parse_failed"
	CodeJWTTokenInvalid    Code = "jwt.token_invalid"
	CodeJWTConfigMissing   Code = "jwt.config_missing"
	CodeJWTConfigType      Code = "jwt.config_type"

	CodeMapsPointerRequired Code = "maps.pointer_required"
	CodeMapsStructRequired  Code = "maps.struct_required"
)

func init() {
	registerAll([]entry{
		{CodeCommonInvalidOrder, ProtocolValidation, "排序字段错误"},
		{CodeCommonInvalidArgument, ProtocolValidation, "参数不合法"},
		{CodeCommonBindMissing, ProtocolValidation, "请求参数错误"},
		{CodeCommonServiceFailed, ProtocolService, "服务异常，请稍后重试"},
		{CodeCommonDBRequired, ProtocolService, "缺少查询数据库依赖"},
		{CodeCdcRuleNotExist, ProtocolService, "规则不存在"},
		{CodeDeadLetterUnavailable, ProtocolService, "死信查询未初始化"},
		{CodeDeadLetterNotFound, ProtocolValidation, "死信记录不存在"},

		{CodeJWTTokenEmpty, ProtocolService, "请登录：token 为空"},
		{CodeJWTSignAlgoInvalid, ProtocolService, "token 签名算法错误"},
		{CodeJWTParseFailed, ProtocolService, "token 解析错误"},
		{CodeJWTTokenInvalid, ProtocolService, "token 无效"},
		{CodeJWTConfigMissing, ProtocolService, "jwt 配置缺失"},
		{CodeJWTConfigType, ProtocolService, "jwt 配置类型错误"},

		{CodeMapsPointerRequired, ProtocolService, "src 和 dest 必须是指针类型"},
		{CodeMapsStructRequired, ProtocolService, "src 和 dest 指针必须指向结构体类型"},
	})
}
