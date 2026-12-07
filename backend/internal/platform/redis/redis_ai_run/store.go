// Package redis_ai_run 提供智能体运行态的 Redis 存储原语（5 分钟断点续传 + 单用户并发锁）。
//
// 三个键全部带明确命名空间与过期时间，绝不常驻内存：
//   - blogx:ai:user_run:<uid>       单用户并发锁（SET NX EX 130s，Lua compare-and-delete 释放）
//   - blogx:ai:run:<id>:meta        运行态归属与状态（Hash，EX 300s）
//   - blogx:ai:run:<id>:events      有序事件流（Stream，XADD MAXLEN ~ 500 + EX 300s，断线补拉仅用非阻塞 XRANGE）
//
// 严格禁止任何阻塞读（XREAD BLOCK）：在线 SSE 推送由进程内 RunHub 完成，这里只做毫秒级短命令。
package redis_ai_run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-redis/redis/v8"

	"myblogx/internal/kernel/ctype"
	redis_service "myblogx/internal/platform/redis"
)

var releaseUserLockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

// Meta 是存储在 Redis Hash 中的运行态元数据。
type Meta struct {
	RunID     ctype.ID
	UserID    ctype.ID
	Scope     string
	Status    string
	CreatedAt int64
}

// StreamEvent 是存储在 Redis Stream 中的单条有序事件。
type StreamEvent struct {
	Cursor string
	Type   string
	Data   json.RawMessage
}

func userLockKey(userID ctype.ID) string {
	return "blogx:ai:user_run:" + userID.String()
}

func runMetaKey(runID ctype.ID) string {
	return "blogx:ai:run:" + runID.String() + ":meta"
}

func runEventsKey(runID ctype.ID) string {
	return "blogx:ai:run:" + runID.String() + ":events"
}

// AcquireUserLock 尝试获取单用户并发锁（SET NX EX）。
func AcquireUserLock(deps redis_service.Options, ctx context.Context, userID, runID ctype.ID, ttl time.Duration) (bool, error) {
	if deps.Client == nil {
		return false, errors.New("redis client not initialized")
	}
	return deps.Client.SetNX(ctx, userLockKey(userID), runID.String(), ttl).Result()
}

// ReleaseUserLock 使用 Lua 原子比对 runID 后释放单用户并发锁，避免误删新任务的锁。
func ReleaseUserLock(deps redis_service.Options, ctx context.Context, userID, runID ctype.ID) error {
	if deps.Client == nil {
		return nil
	}
	_, err := releaseUserLockScript.Run(ctx, deps.Client, []string{userLockKey(userID)}, runID.String()).Result()
	return err
}

// CreateRunMeta 写入运行态 Hash 元数据并设置 TTL。
func CreateRunMeta(deps redis_service.Options, ctx context.Context, meta Meta, ttl time.Duration) error {
	if deps.Client == nil {
		return errors.New("redis client not initialized")
	}
	key := runMetaKey(meta.RunID)
	pipe := deps.Client.TxPipeline()
	pipe.HSet(ctx, key,
		"run_id", meta.RunID.String(),
		"user_id", meta.UserID.String(),
		"scope", meta.Scope,
		"status", meta.Status,
		"created_at", strconv.FormatInt(meta.CreatedAt, 10),
	)
	pipe.Expire(ctx, key, ttl)
	_, err := pipe.Exec(ctx)
	return err
}

// GetRunMeta 读取运行态元数据；不存在或已过期返回 (nil, nil)。
func GetRunMeta(deps redis_service.Options, ctx context.Context, runID ctype.ID) (*Meta, error) {
	if deps.Client == nil {
		return nil, errors.New("redis client not initialized")
	}
	values, err := deps.Client.HGetAll(ctx, runMetaKey(runID)).Result()
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return nil, nil
	}
	createdAt, _ := strconv.ParseInt(values["created_at"], 10, 64)
	rid := ctype.ID(values["run_id"])
	if rid.IsZero() {
		rid = runID
	}
	return &Meta{
		RunID:     rid,
		UserID:    ctype.ID(values["user_id"]),
		Scope:     values["scope"],
		Status:    values["status"],
		CreatedAt: createdAt,
	}, nil
}

// UpdateRunStatus 更新运行态状态并刷新 5 分钟 TTL。
func UpdateRunStatus(deps redis_service.Options, ctx context.Context, runID ctype.ID, status string, ttl time.Duration) error {
	if deps.Client == nil {
		return errors.New("redis client not initialized")
	}
	key := runMetaKey(runID)
	pipe := deps.Client.TxPipeline()
	pipe.HSet(ctx, key, "status", status)
	pipe.Expire(ctx, key, ttl)
	_, err := pipe.Exec(ctx)
	return err
}

// AppendEvent 追加一条事件到 Redis Stream，应用 MAXLEN 裁剪并刷新 5 分钟 TTL。
func AppendEvent(
	deps redis_service.Options,
	ctx context.Context,
	runID ctype.ID,
	eventType string,
	data json.RawMessage,
	ttl time.Duration,
	maxLen int64,
) (StreamEvent, error) {
	if deps.Client == nil {
		return StreamEvent{}, errors.New("redis client not initialized")
	}
	key := runEventsKey(runID)
	args := &redis.XAddArgs{
		Stream: key,
		ID:     "*",
		Values: map[string]any{
			"type": eventType,
			"data": string(data),
		},
	}
	if maxLen > 0 {
		args.MaxLenApprox = maxLen
	}
	pipe := deps.Client.TxPipeline()
	xaddCmd := pipe.XAdd(ctx, args)
	pipe.Expire(ctx, key, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return StreamEvent{}, err
	}
	id, err := xaddCmd.Result()
	if err != nil {
		return StreamEvent{}, err
	}
	return StreamEvent{
		Cursor: id,
		Type:   eventType,
		Data:   append(json.RawMessage(nil), data...),
	}, nil
}

// ReadEventsAfter 使用非阻塞 XRANGE 读取严格晚于 afterCursor 的全部事件（绝不用 XREAD BLOCK）。
func ReadEventsAfter(deps redis_service.Options, ctx context.Context, runID ctype.ID, afterCursor string) ([]StreamEvent, error) {
	if deps.Client == nil {
		return nil, errors.New("redis client not initialized")
	}
	key := runEventsKey(runID)
	after := strings.TrimSpace(afterCursor)
	start := "-"
	if after != "" && after != "0" && after != "0-0" {
		// 使用开区间 "(<cursor>"（Redis 6.2+）；若运行在不支持开区间的内存模拟里，
		// 下面退回闭区间并在客户端过滤掉 equal cursor，保证双端行为一致。
		start = "(" + after
	}

	msgs, err := deps.Client.XRange(ctx, key, start, "+").Result()
	if err != nil && strings.HasPrefix(start, "(") {
		// 兼容旧实现/miniredis：退回闭区间 XRANGE <after> + 并显式跳过等于 after 的首条。
		msgs, err = deps.Client.XRange(ctx, key, after, "+").Result()
	}
	if err != nil {
		return nil, err
	}

	out := make([]StreamEvent, 0, len(msgs))
	for _, msg := range msgs {
		if after != "" && msg.ID == after {
			continue
		}
		evType, _ := msg.Values["type"].(string)
		rawData, _ := msg.Values["data"].(string)
		if evType == "" {
			continue
		}
		var data json.RawMessage
		if rawData != "" {
			data = json.RawMessage(rawData)
		}
		out = append(out, StreamEvent{
			Cursor: msg.ID,
			Type:   evType,
			Data:   data,
		})
	}
	return out, nil
}

// KeyNames 返回该运行态对应的 Redis 键名（供集成测试验证 TTL 与过期清理）。
func KeyNames(userID, runID ctype.ID) (lockKey, metaKey, eventsKey string) {
	return fmt.Sprintf("blogx:ai:user_run:%s", userID.String()),
		fmt.Sprintf("blogx:ai:run:%s:meta", runID.String()),
		fmt.Sprintf("blogx:ai:run:%s:events", runID.String())
}
