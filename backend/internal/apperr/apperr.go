// Package apperr 是应用错误码。
//
// 为什么需要它：改造前全项目有 125 处 `errors.New("中文文案")`，前端只能匹配
// 中文字符串来决定分支，改一个字就断。archcheck R8 一直在拦这件事，这里提供
// 统一错误码与单一事实目录。
//
// 设计约束：
//   - 只依赖标准库，因此 domain 层可以放心使用（不引入 gorm/gin）。
//   - 每个错误码在对应的领域文件（codes_*.go）里一次声明：Code、ProtocolKind、
//     中文文案三者紧邻登记在唯一目录 catalog 里，不再分拆到三张表。
//   - Error() 返回给人看的文案；判断分支一律用 CodeOf / IsCode，不要比字符串。
package apperr

import "errors"

// Code 是稳定的错误码。
//
// 命名用"领域.语义"：前端与日志都按它分支，一旦发布不可随意改。
type Code string

// ProtocolKind 是错误码在 HTTP 协议里的类别。
//
// 数值协议码（1001 / 1002 / 1003）只由共享响应层定义；这里只回答
// 「这个错误码属于哪一类」。判定只看错误值本身，不看它是从哪个分支返回的，
// 因此同一个领域错误不可能再落到两种协议码上。
type ProtocolKind uint8

const (
	// ProtocolValidation 是参数 / 业务规则失败：调用方可以自己修正输入。
	ProtocolValidation ProtocolKind = iota + 1
	// ProtocolAuth 是登录态不可用：调用方应刷新令牌或重新登录。
	ProtocolAuth
	// ProtocolService 是服务异常，也是未知错误的兜底类别。
	ProtocolService
)

type spec struct {
	protocol ProtocolKind
	message  string
}

type entry struct {
	code     Code
	protocol ProtocolKind
	message  string
}

// catalog 是错误码 → {协议类别, 中文文案} 的唯一事实目录。
//
// 各领域文件（codes_*.go）在 init 中通过 registerAll 注册；重复注册直接 panic，
// 防止两处定义静默覆盖。未登记的码由 ProtocolOf 兜底为 ProtocolService、
// Message 兜底为码本身，且单测保证所有声明常量都显式登记在案。
var catalog = map[Code]spec{}

func registerAll(entries []entry) {
	for _, e := range entries {
		if _, dup := catalog[e.code]; dup {
			panic("apperr: duplicate code registration: " + string(e.code))
		}
		catalog[e.code] = spec{
			protocol: e.protocol,
			message:  e.message,
		}
	}
}

// Lookup 查询错误码在唯一目录里的显式登记信息。
func Lookup(code Code) (ProtocolKind, string, bool) {
	s, ok := catalog[code]
	if !ok {
		return 0, "", false
	}
	return s.protocol, s.message, true
}

// RegisteredCount 返回目录中已登记的错误码总数（供不变量测试校验无孤儿项）。
func RegisteredCount() int {
	return len(catalog)
}

// Error 是带错误码的应用错误。
type Error struct {
	code  Code
	cause error
	// userMessage 是"可以原样回给调用方"的具体文案（例如"图片宽度需在 80–400 之间，
	// 收到 5000"）。空串表示没有，响应层退回错误码的通用文案。
	//
	// 它必须由调用方**显式**给出，不用 cause.Error()：那些错误的 Error() 里可能有
	// 连接串、SQL、内部路径，一旦自动透出就是一次信息泄露。
	userMessage string
}

// New 用错误码创建一个错误。
func New(code Code) *Error { return &Error{code: code} }

// Wrap 在保留原因的同时附加错误码。
func Wrap(code Code, cause error) *Error { return &Error{code: code, cause: cause} }

// NewWithMessage 创建一个带"受控具体文案"的错误。
//
// 用于调用方能自行修正的失败（协议类别必须是 ProtocolValidation）：后台要把
// "哪个字段越什么界"显示给运营，只说"参数不合法"会让他反复试同一组数字。
// 保证只对 Validation 生效的是响应层（见 res.Fail），建错了类别也漏不出去。
func NewWithMessage(code Code, message string) *Error {
	return &Error{code: code, userMessage: message}
}

// UserMessage 返回受控的具体文案；没有时返回空串。
//
// 响应层据此覆盖通用文案（见 res.Fail）。
func (e *Error) UserMessage() string {
	if e == nil {
		return ""
	}
	return e.userMessage
}

// Code 返回错误码。
func (e *Error) Code() Code { return e.code }

// Error 返回面向用户的文案；未配置文案时返回码本身，便于发现漏配。
func (e *Error) Error() string {
	if s, ok := catalog[e.code]; ok && s.message != "" {
		return s.message
	}
	return string(e.code)
}

// Unwrap 支持 errors.Is / errors.As 穿透到原因。
func (e *Error) Unwrap() error { return e.cause }

// Is 让 errors.Is(err, apperr.New(code)) 也能成立——
// 否则调用点必须持有同一个实例，跨包比较容易写错。
func (e *Error) Is(target error) bool {
	var other *Error
	if errors.As(target, &other) {
		return other.code == e.code
	}
	return false
}

// CodeOf 从错误链里取错误码。
func CodeOf(err error) (Code, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e.code, true
	}
	return "", false
}

// IsCode 判断错误链里是否是某个错误码。
func IsCode(err error, code Code) bool {
	got, ok := CodeOf(err)
	return ok && got == code
}

// Message 返回错误码对应的文案（供 adapter 兜底使用）。
func Message(code Code) string {
	if s, ok := catalog[code]; ok && s.message != "" {
		return s.message
	}
	return string(code)
}

// ProtocolOf 从错误值取协议类别。
//
// 没有错误码或未登记的错误按服务异常处理：它仍然是一次失败（不吞），
// 但共享响应层会换成通用文案，绝不带出内部报错原文。
func ProtocolOf(err error) ProtocolKind {
	code, ok := CodeOf(err)
	if !ok {
		return ProtocolService
	}
	if s, ok := catalog[code]; ok && s.protocol != 0 {
		return s.protocol
	}
	return ProtocolService
}
