package writer

import (
	"strings"

	platformlog "myblogx/internal/platform/log"
)

type CdcEvent struct {
	baseEvent
	CdcJobID    string `json:"cdc_job_id,omitempty"`
	Stream      string `json:"stream,omitempty"`
	SourceTable string `json:"source_table,omitempty"`
	Action      string `json:"action,omitempty"`
	TargetKey   string `json:"target_key,omitempty"`
	RetryCount  int    `json:"retry_count,omitempty"`
	Result      string `json:"result,omitempty"`
}

type CdcEventInput struct {
	Level        string
	Message      string
	RequestID    string
	TraceID      string
	SpanID       string
	ParentSpanID string
	EventName    string
	ErrorCode    string
	ErrorMessage string
	ErrorType    string
	ErrorStack   string
	CauseChain   []string
	CdcJobID     string
	Stream       string
	SourceTable  string
	Action       string
	TargetKey    string
	RetryCount   int
	Result       string
	Extra        map[string]string
}

type ReplayEvent = CdcEvent
type ReplayEventInput = CdcEventInput

func EmitCDCEvent(deps Options, input CdcEventInput) {
	emitPipelineEvent(deps, "cdc_event", platformlog.KindCDC, defaultCDCEventName(input.Result), input)
}

func EmitReplayEvent(deps Options, input ReplayEventInput) {
	emitPipelineEvent(deps, "replay_event", platformlog.KindReplay, defaultReplayEventName(input.Result), input)
}

func emitPipelineEvent(deps Options, eventType string, kind platformlog.Kind, defaultName string, input CdcEventInput) {
	level := strings.TrimSpace(strings.ToLower(input.Level))
	if level == "" {
		level = "info"
	}
	base := newBaseEvent(deps, eventType, level, input.Message)
	base.RequestID = input.RequestID
	base.TraceID = defaultIfEmptyString(input.TraceID, input.RequestID)
	if base.RequestID == "" && base.TraceID != "" {
		base.RequestID = base.TraceID
	}
	base.SpanID = input.SpanID
	base.ParentSpanID = input.ParentSpanID
	base.EventName = defaultIfEmptyString(input.EventName, defaultName)
	base.ErrorCode = input.ErrorCode
	base.ErrorMessage = input.ErrorMessage

	var extraArr [4]extraKV
	extraOverrides := extraArr[:0]
	if input.ErrorType != "" {
		extraOverrides = append(extraOverrides, extraKV{key: "error.type", strVal: input.ErrorType})
	}
	if stack := strings.TrimSpace(input.ErrorStack); stack != "" && shouldCaptureStack(deps.LogConfig, level) {
		clipped, truncated := truncateByBytes(stack, stackMaxBytes(deps.LogConfig))
		extraOverrides = append(extraOverrides, extraKV{key: "error.stack", strVal: clipped})
		if truncated {
			extraOverrides = append(extraOverrides, extraKV{key: "error_stack_truncated", isBool: true, boolVal: true})
		}
	}
	if len(input.CauseChain) > 0 {
		depth := causeChainDepth(deps.LogConfig)
		chain := input.CauseChain
		if len(chain) > depth {
			chain = chain[:depth]
		}
		extraOverrides = append(extraOverrides, extraKV{key: "error.cause_chain", strVal: strings.Join(chain, "->")})
	}
	if len(input.Extra) > 0 || len(extraOverrides) > 0 {
		base.ExtraJSON = encodeStringExtraJSON(input.Extra, extraOverrides...)
	}

	emitEncodedRow(deps, kind, parseLevel(base.Level), &CdcEvent{
		baseEvent:   base,
		CdcJobID:    input.CdcJobID,
		Stream:      input.Stream,
		SourceTable: input.SourceTable,
		Action:      input.Action,
		TargetKey:   input.TargetKey,
		RetryCount:  input.RetryCount,
		Result:      input.Result,
	})
}

func defaultCDCEventName(result string) string {
	switch strings.ToLower(strings.TrimSpace(result)) {
	case "retry":
		return "river_projection_retry"
	case "dlq":
		return "river_projection_dlq"
	case "failed":
		return "river_projection_failed"
	default:
		return "river_projection_success"
	}
}

func defaultReplayEventName(result string) string {
	switch strings.ToLower(strings.TrimSpace(result)) {
	case "failed":
		return "replay_failed"
	case "started":
		return "replay_started"
	default:
		return "replay_success"
	}
}
