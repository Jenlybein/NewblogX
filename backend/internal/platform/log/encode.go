package log

import (
	"strconv"
	"time"
)

// encodeEvent 把事件序列化为一行 JSON（不含换行）。
//
// 只用已知字段拼装，不做反射、不做 map 遍历、不分配闭包或时间格式化字符串，
// 开销与字段数线性相关且零堆分配。只在写协程调用。
func encodeEvent(dst []byte, ev *Event, timeFormat string) []byte {
	// 必有字段：首字段固定为 ts，省去分支判断与闭包分配。
	dst = append(dst, `{"ts":"`...)
	dst = ev.TS.AppendFormat(dst, timeFormat)
	dst = append(dst, `","level":`...)
	dst = quote(dst, ev.Level.String())
	dst = append(dst, `,"kind":`...)
	dst = quote(dst, ev.Kind.String())
	dst = append(dst, `,"event_id":`...)
	dst = appendUint(dst, ev.EventID)

	dst = appendOptStr(dst, "service", ev.Service)
	dst = appendOptStr(dst, "env", ev.Env)
	dst = appendOptStr(dst, "instance_id", ev.InstanceID)

	// 可选标量
	dst = appendOptStr(dst, "request_id", ev.RequestID)
	dst = appendOptStr(dst, "trace_id", ev.TraceID)
	dst = appendOptStr(dst, "span_id", ev.SpanID)
	dst = appendOptStr(dst, "parent_span_id", ev.ParentSpanID)
	dst = appendOptStr(dst, "event", ev.EventName)
	dst = appendOptStr(dst, "error_code", ev.ErrorCode)
	dst = appendOptStr(dst, "error_msg", ev.ErrorMsg)
	dst = appendOptStr(dst, "ip", ev.IP)
	if ev.UserID != 0 {
		dst = append(dst, `,"user_id":`...)
		dst = appendUint(dst, ev.UserID)
	}
	dst = appendOptStr(dst, "message", ev.Message)

	// 结构化字段
	for i := range ev.Fields {
		f := &ev.Fields[i]
		dst = append(dst, ',')
		dst = quote(dst, f.Key)
		dst = append(dst, ':')

		switch f.val.kind {
		case kindString:
			dst = quote(dst, f.val.s)
		case kindInt:
			dst = strconv.AppendInt(dst, f.val.i, 10)
		case kindUint:
			dst = strconv.AppendUint(dst, f.val.u, 10)
		case kindFloat:
			dst = strconv.AppendFloat(dst, f.val.f, 'f', -1, 64)
		case kindBool:
			if f.val.b {
				dst = append(dst, "true"...)
			} else {
				dst = append(dst, "false"...)
			}
		case kindDuration:
			// 编码为毫秒数，便于聚合；字段名自带语义
			dst = strconv.AppendInt(dst, f.val.d.Milliseconds(), 10)
		case kindTime:
			dst = append(dst, '"')
			dst = f.val.t.AppendFormat(dst, time.RFC3339Nano)
			dst = append(dst, '"')
		case kindStrings:
			dst = append(dst, '[')
			for j, s := range f.val.ss {
				if j > 0 {
					dst = append(dst, ',')
				}
				dst = quote(dst, s)
			}
			dst = append(dst, ']')
		default:
			dst = append(dst, "null"...)
		}
	}

	return append(dst, '}')
}

func appendOptStr(dst []byte, key, val string) []byte {
	if val == "" {
		return dst
	}
	dst = append(dst, ',')
	dst = quote(dst, key)
	dst = append(dst, ':')
	return quote(dst, val)
}
