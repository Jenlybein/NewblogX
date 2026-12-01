package redis

import (
	"context"
	"encoding/json"
	"time"

	"myblogx/internal/ai/agent"
	"myblogx/internal/kernel/ctype"
	redis_service "myblogx/internal/platform/redis"
	"myblogx/internal/platform/redis/redis_ai_run"
)

// RunStore 把平台层的 Redis Stream / Hash / 锁原语适配成 agent.RunStore。
type RunStore struct {
	deps redis_service.Options
}

var _ agent.RunStore = (*RunStore)(nil)

// NewRunStore 构造基于 Redis 的运行态存储适配器。
func NewRunStore(deps redis_service.Options) *RunStore {
	return &RunStore{deps: deps}
}

func (s *RunStore) AcquireUserLock(ctx context.Context, userID ctype.ID, runID ctype.ID, ttl time.Duration) (bool, error) {
	return redis_ai_run.AcquireUserLock(s.deps, ctx, userID, runID, ttl)
}

func (s *RunStore) ReleaseUserLock(ctx context.Context, userID ctype.ID, runID ctype.ID) error {
	return redis_ai_run.ReleaseUserLock(s.deps, ctx, userID, runID)
}

func (s *RunStore) CreateRun(ctx context.Context, meta agent.RunMeta, ttl time.Duration) error {
	return redis_ai_run.CreateRunMeta(s.deps, ctx, redis_ai_run.Meta{
		RunID:     meta.RunID,
		UserID:    meta.UserID,
		Scope:     meta.Scope,
		Status:    string(meta.Status),
		CreatedAt: meta.CreatedAt,
	}, ttl)
}

func (s *RunStore) GetRunMeta(ctx context.Context, runID ctype.ID) (*agent.RunMeta, error) {
	meta, err := redis_ai_run.GetRunMeta(s.deps, ctx, runID)
	if err != nil || meta == nil {
		return nil, err
	}
	return &agent.RunMeta{
		RunID:     meta.RunID,
		UserID:    meta.UserID,
		Scope:     meta.Scope,
		Status:    agent.RunStatus(meta.Status),
		CreatedAt: meta.CreatedAt,
	}, nil
}

func (s *RunStore) UpdateRunStatus(ctx context.Context, runID ctype.ID, status agent.RunStatus, ttl time.Duration) error {
	return redis_ai_run.UpdateRunStatus(s.deps, ctx, runID, string(status), ttl)
}

func (s *RunStore) AppendEvent(
	ctx context.Context,
	runID ctype.ID,
	eventType agent.EventType,
	data json.RawMessage,
	ttl time.Duration,
	maxLen int64,
) (agent.Event, error) {
	ev, err := redis_ai_run.AppendEvent(s.deps, ctx, runID, string(eventType), data, ttl, maxLen)
	if err != nil {
		return agent.Event{}, err
	}
	return agent.Event{
		Cursor: ev.Cursor,
		Type:   agent.EventType(ev.Type),
		Data:   ev.Data,
	}, nil
}

func (s *RunStore) ReadEventsAfter(ctx context.Context, runID ctype.ID, afterCursor string) ([]agent.Event, error) {
	list, err := redis_ai_run.ReadEventsAfter(s.deps, ctx, runID, afterCursor)
	if err != nil {
		return nil, err
	}
	out := make([]agent.Event, 0, len(list))
	for _, item := range list {
		out = append(out, agent.Event{
			Cursor: item.Cursor,
			Type:   agent.EventType(item.Type),
			Data:   item.Data,
		})
	}
	return out, nil
}
