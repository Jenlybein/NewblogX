// 响应封装

package res

import (
	"encoding/json"
	"errors"
	"io"
	"strings"

	"myblogx/internal/apperr"
	"myblogx/utils/validate"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
)

type Code int

const (
	SuccessCode     Code = 0
	FailValidCode   Code = 1001
	FailServiceCode Code = 1002
	// FailAuthCode 是"登录态不可用"的专属码。
	//
	// 为什么需要一个独立的码：鉴权失败此前也塌缩成 1001，与"参数错误"
	// 无法区分，前端只能靠错误消息里的中文关键词判断（"登录""令牌"…），
	// 而文案一改就断。有了专属码，前端可以只认码、不认文案。
	FailAuthCode Code = 1003
)

type Response struct {
	Code Code   `json:"code"`
	Data any    `json:"data"`
	Msg  string `json:"msg"`
}

func (c Code) String() string {
	switch c {
	case SuccessCode:
		return "成功"
	case FailValidCode:
		return "校验失败"
	case FailServiceCode:
		return "服务异常"
	case FailAuthCode:
		return "登录态不可用"
	}
	return ""
}

func (r Response) Json(c *gin.Context) {
	c.JSON(200, r)
}

func OkWithData(data any, c *gin.Context) {
	Response{
		Code: SuccessCode,
		Data: data,
		Msg:  "成功",
	}.Json(c)
}

func OkWithMsg(msg string, c *gin.Context) {
	Response{
		Code: SuccessCode,
		Data: map[string]any{},
		Msg:  msg,
	}.Json(c)
}

func OkWithList(list any, count int, c *gin.Context) {
	Response{
		Code: SuccessCode,
		Data: map[string]any{
			"list":  list,
			"count": count,
		},
		Msg: "成功",
	}.Json(c)
}

func OkWithHasMoreList(list any, hasMore bool, c *gin.Context) {
	Response{
		Code: SuccessCode,
		Data: map[string]any{
			"list":     list,
			"has_more": hasMore,
		},
		Msg: "成功",
	}.Json(c)
}

// OkWithCursorList 返回带复合游标的消息列表 data 载荷。
//
// data 由调用方构造成具名 DTO（私信模块是 domain.MessageListData），
// 这样 swag 注解能直接引用类型，运行时 JSON 形状也只有一处定义。
// "没有更多"时调用方必须把 next_cursor 留成零值：后端不替它猜，
// 免得把"能继续翻页"的语义藏进响应封装里。
func OkWithCursorList(data any, c *gin.Context) {
	OkWithData(data, c)
}

func FailWithMsg(msg string, c *gin.Context) {
	Response{
		Code: FailValidCode,
		Data: map[string]any{},
		Msg:  msg,
	}.Json(c)
}

// FailWithAuthMsg 返回"登录态不可用"。
//
// 用专属码 {@link FailAuthCode} 而不是 1001：前端据此判断要不要刷新令牌，
// 不需要再匹配错误消息里的中文关键词。
func FailWithAuthMsg(msg string, c *gin.Context) {
	Response{
		Code: FailAuthCode,
		Data: map[string]any{},
		Msg:  msg,
	}.Json(c)
}

func FailWithData(data any, msg string, c *gin.Context) {
	Response{
		Code: FailServiceCode,
		Data: data,
		Msg:  msg,
	}.Json(c)
}

// FailWithError 把错误翻成"服务异常"（1002）响应。
func FailWithError(err error, c *gin.Context) {
	data, msg := validate.ValidateError(err)
	FailWithData(data, msg, c)
}

// FailWithValidError 把错误翻成"参数校验失败"（1001）响应。
//
// 与 FailWithError 的唯一区别是包体业务码：错误值仍必须由 apperr 产生（文案与
// 错误码只有一处来源），但参数类失败在协议里的码是 1001 而不是 1002
// （"服务异常"会让调用方以为后端坏了）。两个 helper 并存，才让"错误值统一
// 收口到 apperr"与"参数错误用 1001"同时成立。
func FailWithValidError(err error, c *gin.Context) {
	data, msg := validate.ValidateError(err)
	// 与 Fail 同一条通道：Validation 类失败允许错误值自带一句更具体的文案。
	// 典型例子是图形验证码段保存时的"图片宽度需在 80–400 之间，收到 5000" ——
	// 不给这句，后台只能看到"配置不合法"。
	if apperr.ProtocolOf(err) == apperr.ProtocolValidation {
		var carrier interface{ UserMessage() string }
		if errors.As(err, &carrier) {
			if extra := strings.TrimSpace(carrier.UserMessage()); extra != "" {
				msg = extra
			}
		}
	}
	Response{
		Code: FailValidCode,
		Data: data,
		Msg:  msg,
	}.Json(c)
}

// isBindError 判断错误是否为请求绑定 / 参数校验类错误（validator / JSON 解码 / 空请求体）。
//
// 仅对未带 apperr.Code 的错误调用：如果业务层主动用 apperr.Wrap 包装了 JSON 解析错
// （如 AI 上游返回非法 JSON），仍以 apperr.Code 的协议分类为准，不误判为客户端入参错。
func isBindError(err error) bool {
	if err == nil {
		return false
	}
	var validationErrs validator.ValidationErrors
	if errors.As(err, &validationErrs) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return true
	}
	var typeErr *json.UnmarshalTypeError
	return errors.As(err, &typeErr)
}

// Fail 是共享响应层对"错误值"的唯一出口。
//
// 分流规则只有三条：
//  1. 绑定 / 参数校验错误（validator.ValidationErrors、json.SyntaxError、
//     json.UnmarshalTypeError、io.EOF / io.ErrUnexpectedEOF）→ 1001（FailValidCode），
//     并携带字段级翻译详情。
//  2. apperr.Error → 按 apperr.ProtocolOf(err) 路由到 1001 / 1002 / 1003，
//     文案取自 apperr 目录；仅 ProtocolValidation 允许通过 UserMessage() 覆盖为受控具体文案。
//  3. 未知原始错误（无错误码且非绑定错）→ 1002（FailServiceCode），统一返回通用服务异常文案，
//     绝不把 err.Error() 里的连接串、SQL、内部路径透出到响应。
func Fail(err error, c *gin.Context) {
	if err == nil {
		err = apperr.New(apperr.CodeCommonServiceFailed)
	}
	code, hasCode := apperr.CodeOf(err)
	if !hasCode && isBindError(err) {
		data, msg := validate.ValidateError(err)
		Response{Code: FailValidCode, Data: data, Msg: msg}.Json(c)
		return
	}

	msg := apperr.Message(apperr.CodeCommonServiceFailed)
	protocol := apperr.ProtocolOf(err)
	if hasCode {
		msg = apperr.Message(code)
	}
	// 受控覆盖：调用方能自己修正的失败（ProtocolValidation）允许错误值自带一句
	// 更具体的文案。服务异常与登录态失败一律不覆盖：那些错误的 Error() 里可能有
	// 连接串、SQL、内部路径，绝不出响应。
	if protocol == apperr.ProtocolValidation {
		var carrier interface{ UserMessage() string }
		if errors.As(err, &carrier) {
			if extra := strings.TrimSpace(carrier.UserMessage()); extra != "" {
				msg = extra
			}
		}
	}
	data := map[string]any{}

	switch protocol {
	case apperr.ProtocolValidation:
		Response{Code: FailValidCode, Data: data, Msg: msg}.Json(c)
	case apperr.ProtocolAuth:
		Response{Code: FailAuthCode, Data: data, Msg: msg}.Json(c)
	default:
		Response{Code: FailServiceCode, Data: data, Msg: msg}.Json(c)
	}
}
