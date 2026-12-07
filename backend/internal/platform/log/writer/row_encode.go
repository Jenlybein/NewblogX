package writer

import (
	"strconv"

	platformlog "myblogx/internal/platform/log"
)

func appendJSONFieldStr(dst []byte, key, val string) []byte {
	dst = append(dst, ',')
	dst = append(dst, '"')
	dst = append(dst, key...)
	dst = append(dst, `":`...)
	return platformlog.AppendJSONString(dst, val)
}

func appendJSONOptStr(dst []byte, key, val string) []byte {
	if val == "" {
		return dst
	}
	return appendJSONFieldStr(dst, key, val)
}

func appendJSONFieldUint64(dst []byte, key string, val uint64) []byte {
	dst = append(dst, ',')
	dst = append(dst, '"')
	dst = append(dst, key...)
	dst = append(dst, `":`...)
	return strconv.AppendUint(dst, val, 10)
}

func appendJSONOptUint64(dst []byte, key string, val uint64) []byte {
	if val == 0 {
		return dst
	}
	return appendJSONFieldUint64(dst, key, val)
}

func appendJSONOptInt(dst []byte, key string, val int) []byte {
	if val == 0 {
		return dst
	}
	dst = append(dst, ',')
	dst = append(dst, '"')
	dst = append(dst, key...)
	dst = append(dst, `":`...)
	return strconv.AppendInt(dst, int64(val), 10)
}

func (b *baseEvent) appendFields(dst []byte, includeIP bool) []byte {
	dst = append(dst, `{"event_id":`...)
	dst = strconv.AppendUint(dst, b.EventID, 10)
	dst = appendJSONFieldStr(dst, "ts", b.TS)
	dst = appendJSONFieldStr(dst, "log_kind", b.LogKind)
	dst = appendJSONFieldStr(dst, "service", b.Service)
	dst = appendJSONFieldStr(dst, "env", b.Env)
	dst = appendJSONFieldStr(dst, "host", b.Host)
	dst = appendJSONFieldStr(dst, "instance_id", b.InstanceID)
	dst = appendJSONFieldStr(dst, "level", b.Level)
	dst = appendJSONFieldStr(dst, "message", b.Message)
	dst = appendJSONOptStr(dst, "request_id", b.RequestID)
	dst = appendJSONOptStr(dst, "trace_id", b.TraceID)
	dst = appendJSONOptStr(dst, "span_id", b.SpanID)
	dst = appendJSONOptStr(dst, "parent_span_id", b.ParentSpanID)
	dst = appendJSONOptStr(dst, "event_name", b.EventName)
	dst = appendJSONOptStr(dst, "error_code", b.ErrorCode)
	dst = appendJSONOptStr(dst, "error_message", b.ErrorMessage)
	dst = appendJSONOptUint64(dst, "user_id", b.UserID)
	if includeIP {
		dst = appendJSONOptStr(dst, "ip", b.IP)
	}
	dst = appendJSONOptStr(dst, "extra_json", b.ExtraJSON)
	return dst
}

func (b *baseEvent) estimateSize() int64 {
	return 192 + int64(
		len(b.TS)+len(b.LogKind)+len(b.Service)+len(b.Env)+len(b.Host)+
			len(b.InstanceID)+len(b.Level)+len(b.Message)+len(b.RequestID)+
			len(b.TraceID)+len(b.SpanID)+len(b.ParentSpanID)+len(b.EventName)+
			len(b.ErrorCode)+len(b.ErrorMessage)+len(b.IP)+len(b.ExtraJSON),
	)
}

// AppendJSON 将 ActionAuditEvent 直接编码为 JSON 行（不含换行符），零反射。
func (e *ActionAuditEvent) AppendJSON(dst []byte) []byte {
	dst = e.baseEvent.appendFields(dst, true)
	dst = appendJSONOptStr(dst, "method", e.Method)
	dst = appendJSONOptStr(dst, "path", e.Path)
	dst = appendJSONOptInt(dst, "status_code", e.StatusCode)
	dst = appendJSONFieldStr(dst, "action_name", e.ActionName)
	dst = appendJSONOptStr(dst, "target_type", e.TargetType)
	dst = appendJSONOptStr(dst, "target_id", e.TargetID)
	dst = appendJSONFieldUint64(dst, "success", uint64(e.Success))
	dst = appendJSONOptStr(dst, "request_body", e.RequestBody)
	dst = appendJSONOptStr(dst, "response_body", e.ResponseBody)
	return append(dst, '}')
}

// EstimateSize 保守估算编码后与队列常驻字节开销。
func (e *ActionAuditEvent) EstimateSize() int64 {
	return e.baseEvent.estimateSize() + 96 + int64(
		len(e.Method)+len(e.Path)+len(e.ActionName)+len(e.TargetType)+
			len(e.TargetID)+len(e.RequestBody)+len(e.ResponseBody),
	)
}

// AppendJSON 将 LoginEvent 直接编码为 JSON 行（不含换行符），零反射。
func (e *LoginEvent) AppendJSON(dst []byte) []byte {
	dst = e.baseEvent.appendFields(dst, true)
	dst = appendJSONOptStr(dst, "username", e.Username)
	dst = appendJSONOptStr(dst, "login_type", e.LoginType)
	dst = appendJSONFieldUint64(dst, "success", uint64(e.Success))
	dst = appendJSONOptStr(dst, "reason", e.Reason)
	dst = appendJSONOptStr(dst, "addr", e.Addr)
	dst = appendJSONOptStr(dst, "ua", e.UA)
	return append(dst, '}')
}

// EstimateSize 保守估算编码后与队列常驻字节开销。
func (e *LoginEvent) EstimateSize() int64 {
	return e.baseEvent.estimateSize() + 80 + int64(
		len(e.Username)+len(e.LoginType)+len(e.Reason)+len(e.Addr)+len(e.UA),
	)
}

// AppendJSON 将 CdcEvent / ReplayEvent 直接编码为 JSON 行（不含换行符），零反射。
func (e *CdcEvent) AppendJSON(dst []byte) []byte {
	dst = e.baseEvent.appendFields(dst, true)
	dst = appendJSONOptStr(dst, "cdc_job_id", e.CdcJobID)
	dst = appendJSONOptStr(dst, "stream", e.Stream)
	dst = appendJSONOptStr(dst, "source_table", e.SourceTable)
	dst = appendJSONOptStr(dst, "action", e.Action)
	dst = appendJSONOptStr(dst, "target_key", e.TargetKey)
	dst = appendJSONOptInt(dst, "retry_count", e.RetryCount)
	dst = appendJSONOptStr(dst, "result", e.Result)
	return append(dst, '}')
}

// EstimateSize 保守估算编码后与队列常驻字节开销。
func (e *CdcEvent) EstimateSize() int64 {
	return e.baseEvent.estimateSize() + 80 + int64(
		len(e.CdcJobID)+len(e.Stream)+len(e.SourceTable)+len(e.Action)+len(e.TargetKey)+len(e.Result),
	)
}

// AppendJSON 将 AICallEvent 直接编码为 JSON 行（不含换行符），刻意省略 ip 键，零反射。
func (e *AICallEvent) AppendJSON(dst []byte) []byte {
	dst = e.baseEvent.appendFields(dst, false)
	dst = appendJSONFieldStr(dst, "scene", e.Scene)
	dst = appendJSONFieldStr(dst, "vendor", e.Vendor)
	dst = appendJSONFieldStr(dst, "model", e.Model)
	dst = appendJSONFieldUint64(dst, "stream", uint64(e.Stream))
	dst = appendJSONFieldUint64(dst, "success", uint64(e.Success))
	dst = appendJSONFieldUint64(dst, "attempts", uint64(e.Attempts))
	dst = appendJSONFieldUint64(dst, "prompt_tokens", uint64(e.PromptTokens))
	dst = appendJSONFieldUint64(dst, "completion_tokens", uint64(e.CompletionTokens))
	dst = appendJSONFieldUint64(dst, "total_tokens", uint64(e.TotalTokens))
	dst = appendJSONFieldUint64(dst, "cached_tokens", uint64(e.CachedTokens))
	dst = appendJSONFieldUint64(dst, "reasoning_tokens", uint64(e.ReasoningTokens))
	dst = appendJSONFieldUint64(dst, "usage_available", uint64(e.UsageAvailable))
	dst = appendJSONFieldUint64(dst, "latency_ms", uint64(e.LatencyMS))
	return append(dst, '}')
}

// EstimateSize 保守估算编码后与队列常驻字节开销。
func (e *AICallEvent) EstimateSize() int64 {
	return e.baseEvent.estimateSize() + 192 + int64(len(e.Scene)+len(e.Vendor)+len(e.Model))
}

// AppendJSON 将 RuntimeLogEvent 直接编码为 JSON 行（不含换行符），零反射。
func (e *RuntimeLogEvent) AppendJSON(dst []byte) []byte {
	dst = append(dst, `{"event_id":`...)
	dst = strconv.AppendUint(dst, e.EventID, 10)
	dst = appendJSONFieldStr(dst, "ts", e.TS)
	dst = appendJSONFieldStr(dst, "level", e.Level)
	dst = appendJSONOptStr(dst, "trace_id", e.TraceID)
	dst = appendJSONOptStr(dst, "span_id", e.SpanID)
	dst = appendJSONOptStr(dst, "parent_span_id", e.ParentSpanID)
	dst = appendJSONOptStr(dst, "service", e.Service)
	dst = appendJSONOptStr(dst, "env", e.Env)
	dst = appendJSONOptStr(dst, "instance_id", e.InstanceID)
	dst = appendJSONOptStr(dst, "event_name", e.EventName)
	dst = appendJSONOptStr(dst, "error_code", e.ErrorCode)
	dst = appendJSONOptStr(dst, "error_message", e.ErrorMessage)
	dst = appendJSONOptStr(dst, "message", e.Message)
	dst = appendJSONOptStr(dst, "request_id", e.RequestID)
	dst = appendJSONOptStr(dst, "log_kind", e.LogKind)
	dst = appendJSONOptStr(dst, "host", e.Host)
	dst = appendJSONOptStr(dst, "file", e.File)
	dst = appendJSONOptStr(dst, "func", e.Func)
	dst = appendJSONOptUint64(dst, "user_id", e.UserID)
	dst = appendJSONOptStr(dst, "ip", e.IP)
	dst = appendJSONOptStr(dst, "method", e.Method)
	dst = appendJSONOptStr(dst, "path", e.Path)
	dst = appendJSONOptUint64(dst, "status_code", uint64(e.StatusCode))
	dst = appendJSONOptUint64(dst, "latency_ms", uint64(e.LatencyMS))
	dst = appendJSONOptStr(dst, "error_type", e.ErrorType)
	dst = appendJSONOptStr(dst, "error_stack", e.ErrorStack)
	dst = appendJSONOptStr(dst, "extra_json", e.ExtraJSON)
	return append(dst, '}')
}

// EstimateSize 保守估算编码后与队列常驻字节开销。
func (e *RuntimeLogEvent) EstimateSize() int64 {
	return 192 + int64(
		len(e.TS)+len(e.Level)+len(e.TraceID)+len(e.SpanID)+len(e.ParentSpanID)+
			len(e.Service)+len(e.Env)+len(e.InstanceID)+len(e.EventName)+
			len(e.ErrorCode)+len(e.ErrorMessage)+len(e.Message)+len(e.RequestID)+
			len(e.LogKind)+len(e.Host)+len(e.File)+len(e.Func)+len(e.IP)+
			len(e.Method)+len(e.Path)+len(e.ErrorType)+len(e.ErrorStack)+len(e.ExtraJSON),
	)
}

type extraKV struct {
	key     string
	strVal  string
	isBool  bool
	boolVal bool
}

// encodeStringExtraJSON 无反射地将 map[string]string 及可选追加字段编码为 JSON 对象串。
// 跳过与 overrides 同名的基础键，保证不产生重复 JSON 键。
func encodeStringExtraJSON(base map[string]string, overrides ...extraKV) string {
	if len(base) == 0 && len(overrides) == 0 {
		return ""
	}
	var stack [256]byte
	buf := append(stack[:0], '{')
	first := true

	for k, v := range base {
		overridden := false
		for i := range overrides {
			if overrides[i].key == k {
				overridden = true
				break
			}
		}
		if overridden {
			continue
		}
		if !first {
			buf = append(buf, ',')
		}
		first = false
		buf = platformlog.AppendJSONString(buf, k)
		buf = append(buf, ':')
		buf = platformlog.AppendJSONString(buf, v)
	}
	for i := range overrides {
		if !first {
			buf = append(buf, ',')
		}
		first = false
		buf = platformlog.AppendJSONString(buf, overrides[i].key)
		buf = append(buf, ':')
		if overrides[i].isBool {
			if overrides[i].boolVal {
				buf = append(buf, "true"...)
			} else {
				buf = append(buf, "false"...)
			}
		} else {
			buf = platformlog.AppendJSONString(buf, overrides[i].strVal)
		}
	}
	buf = append(buf, '}')
	return string(buf)
}
