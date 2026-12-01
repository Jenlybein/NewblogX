package app

import (
	"context"
	"errors"
	"time"

	"myblogx/internal/analytics/adapter/clickhouse"
	analyticshttp "myblogx/internal/analytics/adapter/http"
	analyticsmysql "myblogx/internal/analytics/adapter/mysql"
	"myblogx/internal/analytics/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/cdc/dlq"
	"myblogx/internal/platform/cdc/imageref"
	"myblogx/internal/platform/cdc/outboxrelay"
	"myblogx/internal/platform/cdc/river"
	"myblogx/internal/platform/log/writer"
	redis_service "myblogx/internal/platform/redis"
	"myblogx/internal/platform/redis/redis_site"

	"gorm.io/gorm"
)

// analyticsLogOptions 组装日志查询所需配置。
//
// 抽成函数是因为 user 模块的"最后登录"也要用同一份配置。
func analyticsLogOptions(infra *Infra) clickhouse.Options {
	return clickhouse.Options{
		LogConfig:         infra.Config.Log,
		SystemConfig:      infra.Config.System,
		ClickHouseEnabled: infra.Config.ClickHouse.Enabled,
		Logger:            infra.Logger,
		ClickHouse:        infra.ClickHouse,
	}
}

// WireAnalytics 装配统计与日志查询模块并返回路由处理器。
func WireAnalytics(infra *Infra) *analyticshttp.Handler {
	if infra == nil {
		return nil
	}
	redisOptions := redis_service.NewOptions(infra.Redis, infra.Logger)
	return analyticshttp.NewHandler(
		analyticsLogOptions(infra),
		analyticsmysql.NewStats(infra.DB),
		&analyticsFlow{deps: redisOptions},
		&analyticsDeadLetters{db: infra.DB},
		&analyticsReplayer{svc: newDeadLetterReplayer(infra)},
	)
}

// newDeadLetterReplayer 组装"死信重投"的编排服务。
//
// 执行器按 stream 分工：
//   - es_projection：按死信里的行主键重算投影（重算到当前正确状态，幂等）
//   - outbox_relay：把发件箱行退回 pending，交给中继按自己的退避重投
//   - image_ref_river：只支持删除类（payload 里有 owner_id + ref_type），
//     新增/更新类的行数据经 JSON 往返后类型不可靠，执行器会返回 ErrUnsupported
//
// 这里曾经还有一个 `es_river` 执行器（把死信里的 ES bulk body 原样重发）。
// 它随着"通用规则路径"一起删掉了：那条路对本项目配置里的每张表都不可达，
// 详见 ADR-0008。历史记录里若有 es_river 的旧死信，页面上仍会显示流名，
// 但不再可重投 —— 那些记录只可能来自删除之前的环境。
//
// 回放日志通过 Emit 接到统一的日志管道（ClickHouse），这样管理端的
// 「回放日志」页第一次真正有数据，且同一条死信有完整时间线。
func newDeadLetterReplayer(infra *Infra) *dlq.Service {
	logOptions := writer.NewOptions(
		infra.Config.Log,
		infra.Config.System,
		infra.Config.ClickHouse.Enabled,
		infra.Logger,
		infra.ClickHouse,
	)
	return dlq.New(dlq.Options{
		DB:     infra.DB,
		Logger: infra.Logger,
		Emit: func(input writer.ReplayEventInput) {
			writer.EmitReplayEvent(logOptions, input)
		},
		Replayers: []dlq.Replayer{
			river.NewProjectionReplayer(infra.DB, infra.ESClient),
			outboxrelay.NewReplayer(infra.DB),
			imageref.NewReplayer(infra.DB),
		},
	})
}

// analyticsReplayer 把平台层的重投编排适配成统计模块的端口。
type analyticsReplayer struct {
	svc *dlq.Service
}

var _ domain.DeadLetterReplayer = (*analyticsReplayer)(nil)

// SupportedStreams 实现 domain.DeadLetterReplayer。
func (r *analyticsReplayer) SupportedStreams() []string {
	if r == nil || r.svc == nil {
		return nil
	}
	return r.svc.SupportedStreams()
}

// Replay 实现 domain.DeadLetterReplayer。
func (r *analyticsReplayer) Replay(ctx context.Context, ids []ctype.ID) ([]domain.DeadLetterReplayResult, error) {
	if r == nil || r.svc == nil {
		return nil, nil
	}
	results, err := r.svc.Replay(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]domain.DeadLetterReplayResult, 0, len(results))
	for _, item := range results {
		out = append(out, domain.DeadLetterReplayResult{
			ID:      item.ID,
			Stream:  item.Stream,
			Status:  item.Status,
			Result:  item.Result,
			Message: item.Message,
		})
	}
	return out, nil
}

// analyticsFlow 把 Redis 的访问量计数适配成统计端口。
type analyticsFlow struct {
	deps redis_service.Options
}

var _ domain.FlowCounter = (*analyticsFlow)(nil)

// Current 返回今天截至目前的总访问量。
func (f *analyticsFlow) Current() int {
	return redis_site.GetFlow(f.deps)
}

// Recent 返回最近 days 天的访问量。
func (f *analyticsFlow) Recent(days int) []domain.FlowPoint {
	list := redis_site.GetRecentFlow(f.deps, days)
	out := make([]domain.FlowPoint, 0, len(list))
	for _, item := range list {
		out = append(out, domain.FlowPoint{Date: item.Date, Count: item.Count})
	}
	return out
}

// analyticsDeadLetters 把平台死信查询适配成统计端口。
type analyticsDeadLetters struct {
	db *gorm.DB
}

var _ domain.DeadLetterReader = (*analyticsDeadLetters)(nil)

// Query 实现 domain.DeadLetterReader。
func (d *analyticsDeadLetters) Query(ctx context.Context, q domain.DeadLetterQuery) ([]domain.DeadLetter, error) {
	_ = ctx
	list, err := deadletter.Query(d.db, deadletter.QueryOption{
		Key:            q.Key,
		Stream:         q.Stream,
		Status:         q.Status,
		SourceTable:    q.SourceTable,
		Action:         q.Action,
		ErrorCode:      q.ErrorCode,
		StartAt:        q.StartAt,
		EndAt:          q.EndAt,
		CdcJobID:       q.CdcJobID,
		CdcJobIDPrefix: q.CdcJobIDPrefix,
		CdcJobIDs:      q.CdcJobIDs,
		Limit:          q.Limit,
		Offset:         q.Offset,
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.DeadLetter, 0, len(list))
	for _, item := range list {
		out = append(out, domain.DeadLetter{
			ID:          item.ID,
			Stream:      item.Stream,
			CdcJobID:    item.CdcJobID,
			SourceTable: item.SourceTable,
			Action:      item.Action,
			TargetKey:   item.TargetKey,
			RetryCount:  item.RetryCount,
			Status:      item.Status,
			ErrorCode:   item.ErrorCode,
			ErrorMsg:    item.ErrorMsg,
			CreatedAt:   item.CreatedAt,
			UpdatedAt:   item.UpdatedAt,
		})
	}
	return out, nil
}

// Count 实现 domain.DeadLetterReader。
func (d *analyticsDeadLetters) Count(ctx context.Context, q domain.DeadLetterQuery) (int64, error) {
	_ = ctx
	return deadletter.Count(d.db, deadletter.QueryOption{
		Key:            q.Key,
		Stream:         q.Stream,
		Status:         q.Status,
		SourceTable:    q.SourceTable,
		Action:         q.Action,
		ErrorCode:      q.ErrorCode,
		StartAt:        q.StartAt,
		EndAt:          q.EndAt,
		CdcJobID:       q.CdcJobID,
		CdcJobIDPrefix: q.CdcJobIDPrefix,
		CdcJobIDs:      q.CdcJobIDs,
	})
}

// Get 实现 domain.DeadLetterReader：按主键读取单条死信详情（含 payload_json）。
func (d *analyticsDeadLetters) Get(ctx context.Context, id ctype.ID) (*domain.DeadLetter, error) {
	_ = ctx
	item, err := deadletter.GetByID(d.db, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrDeadLetterNotFound
		}
		return nil, err
	}
	return &domain.DeadLetter{
		ID:          item.ID,
		Stream:      item.Stream,
		CdcJobID:    item.CdcJobID,
		SourceTable: item.SourceTable,
		Action:      item.Action,
		TargetKey:   item.TargetKey,
		PayloadJSON: item.PayloadJSON,
		RetryCount:  item.RetryCount,
		Status:      item.Status,
		ErrorCode:   item.ErrorCode,
		ErrorMsg:    item.ErrorMsg,
		CreatedAt:   item.CreatedAt,
		UpdatedAt:   item.UpdatedAt,
	}, nil
}

// Delete 实现 domain.DeadLetterReader：按主键物理删除死信。
func (d *analyticsDeadLetters) Delete(ctx context.Context, ids []ctype.ID) (int64, error) {
	_ = ctx
	if len(ids) == 0 {
		return 0, nil
	}
	raw := make([]string, 0, len(ids))
	for _, id := range ids {
		raw = append(raw, id.String())
	}
	return deadletter.DeleteByIDs(d.db, raw)
}

// 保证 time 包被使用（更新时间格式化在适配器内完成）。
var _ = time.Time{}
