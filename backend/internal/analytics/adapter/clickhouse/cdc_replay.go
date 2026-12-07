package clickhouse

import (
	"context"
	"fmt"
	"strings"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/page"
)

const pipelineEventColumns = "event_id, toString(ts), service, env, host, instance_id, level, message, request_id, trace_id, event_name, error_code, error_message, cdc_job_id, stream, source_table, action, target_key, retry_count, result, extra_json"

// CdcEventRecord 对应 CDC 执行日志列表与详情接口返回的单条记录。
type CdcEventRecord struct {
	EventID      ctype.ID `json:"event_id"`
	TS           string   `json:"ts"`
	Service      string   `json:"service"`
	Env          string   `json:"env"`
	Host         string   `json:"host"`
	InstanceID   string   `json:"instance_id"`
	Level        string   `json:"level"`
	Message      string   `json:"message"`
	RequestID    string   `json:"request_id"`
	TraceID      string   `json:"trace_id"`
	EventName    string   `json:"event_name"`
	ErrorCode    string   `json:"error_code"`
	ErrorMessage string   `json:"error_message"`
	CdcJobID     string   `json:"cdc_job_id"`
	Stream       string   `json:"stream"`
	SourceTable  string   `json:"source_table"`
	Action       string   `json:"action"`
	TargetKey    string   `json:"target_key"`
	RetryCount   uint8    `json:"retry_count"`
	Result       string   `json:"result"`
	ExtraJSON    string   `json:"extra_json"`
}

// ReplayEventRecord 对应回放日志列表与详情接口返回的单条记录（保持独立具名 struct 以与 OpenAPI 契约 schema 名一致）。
type ReplayEventRecord struct {
	EventID      ctype.ID `json:"event_id"`
	TS           string   `json:"ts"`
	Service      string   `json:"service"`
	Env          string   `json:"env"`
	Host         string   `json:"host"`
	InstanceID   string   `json:"instance_id"`
	Level        string   `json:"level"`
	Message      string   `json:"message"`
	RequestID    string   `json:"request_id"`
	TraceID      string   `json:"trace_id"`
	EventName    string   `json:"event_name"`
	ErrorCode    string   `json:"error_code"`
	ErrorMessage string   `json:"error_message"`
	CdcJobID     string   `json:"cdc_job_id"`
	Stream       string   `json:"stream"`
	SourceTable  string   `json:"source_table"`
	Action       string   `json:"action"`
	TargetKey    string   `json:"target_key"`
	RetryCount   uint8    `json:"retry_count"`
	Result       string   `json:"result"`
	ExtraJSON    string   `json:"extra_json"`
}

// CdcEventQuery 定义 CDC 执行日志查询条件。
type CdcEventQuery struct {
	page.PageInfo
	LogTimeRange
	Key             string
	Service         string
	Level           string
	Stream          string
	SourceTable     string
	Action          string
	TargetKey       string
	Result          string
	RetryCount      *int
	RequestID       string
	RequestIDPrefix bool
	TraceID         string
	TraceIDPrefix   bool
	CdcJobID        string
	CdcJobIDPrefix  bool
	ErrorCode       string
	ErrorMessage    string
	EventName       string
	Module          string
}

// ReplayEventQuery 定义回放日志查询条件。
type ReplayEventQuery = CdcEventQuery

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPipelineEvent(s rowScanner) (CdcEventRecord, error) {
	var item CdcEventRecord
	err := s.Scan(
		&item.EventID, &item.TS, &item.Service, &item.Env, &item.Host, &item.InstanceID,
		&item.Level, &item.Message, &item.RequestID, &item.TraceID, &item.EventName,
		&item.ErrorCode, &item.ErrorMessage, &item.CdcJobID, &item.Stream, &item.SourceTable,
		&item.Action, &item.TargetKey, &item.RetryCount, &item.Result, &item.ExtraJSON,
	)
	return item, err
}

func listPipelineEvents(opts Options, table string, query CdcEventQuery) ([]CdcEventRecord, int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	whereSQL, args, err := buildPipelineWhere(query)
	if err != nil {
		return nil, 0, err
	}
	limit, offset := normalizeLogPage(opts, query.PageInfo)
	count, err := queryCount(opts, ctx, fmt.Sprintf("SELECT count() FROM %s %s", table, whereSQL), args...)
	if err != nil {
		return nil, 0, err
	}

	sqlText := fmt.Sprintf("\nSELECT %s\nFROM %s %s\nORDER BY ts DESC, event_id DESC\nLIMIT ? OFFSET ?", pipelineEventColumns, table, whereSQL)
	rows, err := opts.ClickHouse.QueryContext(ctx, sqlText, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	list := make([]CdcEventRecord, 0)
	for rows.Next() {
		item, err := scanPipelineEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, item)
	}
	return list, count, rows.Err()
}

func getPipelineEvent(opts Options, table string, eventID uint64) (*CdcEventRecord, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	row := queryRowExists(opts, ctx, fmt.Sprintf("\nSELECT %s\nFROM %s WHERE event_id = ? LIMIT 1", pipelineEventColumns, table), eventID)
	item, err := scanPipelineEvent(row)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ListCdcEvents 按条件分页查询 CDC 执行日志列表。
func ListCdcEvents(opts Options, query CdcEventQuery) ([]CdcEventRecord, int64, error) {
	return listPipelineEvents(opts, CdcEventLogTableName, query)
}

// GetCdcEvent 按 event_id 查询单条 CDC 执行日志详情。
func GetCdcEvent(opts Options, eventID uint64) (*CdcEventRecord, error) {
	return getPipelineEvent(opts, CdcEventLogTableName, eventID)
}

// ListReplayEvents 按条件分页查询回放日志列表。
func ListReplayEvents(opts Options, query ReplayEventQuery) ([]ReplayEventRecord, int64, error) {
	raw, count, err := listPipelineEvents(opts, ReplayEventLogTableName, query)
	if err != nil {
		return nil, 0, err
	}
	list := make([]ReplayEventRecord, len(raw))
	for i, item := range raw {
		list[i] = ReplayEventRecord(item)
	}
	return list, count, nil
}

// GetReplayEvent 按 event_id 查询单条回放日志详情。
func GetReplayEvent(opts Options, eventID uint64) (*ReplayEventRecord, error) {
	item, err := getPipelineEvent(opts, ReplayEventLogTableName, eventID)
	if err != nil {
		return nil, err
	}
	rec := ReplayEventRecord(*item)
	return &rec, nil
}

func buildPipelineWhere(query CdcEventQuery) (string, []any, error) {
	where := []string{"WHERE 1 = 1"}
	args := make([]any, 0)
	if err := ensureFuzzyTimeRange(query.LogTimeRange, query.Key, query.TargetKey, query.ErrorMessage, query.EventName, query.Module); err != nil {
		return "", nil, err
	}
	if err := appendTimeRange(&where, &args, query.LogTimeRange); err != nil {
		return "", nil, err
	}
	appendEqual(&where, &args, "service", query.Service)
	appendEqual(&where, &args, "level", query.Level)
	appendEqual(&where, &args, "stream", query.Stream)
	appendEqual(&where, &args, "source_table", query.SourceTable)
	appendEqual(&where, &args, "action", query.Action)
	appendLike(&where, &args, "target_key", query.TargetKey)
	appendEqual(&where, &args, "result", query.Result)
	appendExactOrPrefix(&where, &args, "request_id", query.RequestID, query.RequestIDPrefix)
	appendExactOrPrefix(&where, &args, "trace_id", query.TraceID, query.TraceIDPrefix)
	appendExactOrPrefix(&where, &args, "cdc_job_id", query.CdcJobID, query.CdcJobIDPrefix)
	appendEqual(&where, &args, "error_code", query.ErrorCode)
	appendLike(&where, &args, "error_message", query.ErrorMessage)
	appendLike(&where, &args, "event_name", query.EventName)
	appendModuleLike(&where, &args, query.Module)
	if query.RetryCount != nil {
		where = append(where, "AND retry_count = ?")
		args = append(args, *query.RetryCount)
	}
	appendKeyword(&where, &args, query.Key, "message", "cdc_job_id", "source_table", "target_key", "error_code", "error_message", "request_id", "trace_id")
	return strings.Join(where, " "), args, nil
}
