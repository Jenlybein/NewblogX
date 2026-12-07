package readmodel

import (
	"context"

	"myblogx/internal/kernel/ctype"
	redis_service "myblogx/internal/platform/redis"
)

type CommentBatchCounters struct {
	ReplyMap map[ctype.ID]int
	DiggMap  map[ctype.ID]int
}

type CommentCounterReader struct {
	Cache redis_service.Options
}

func NewCommentCounterReader(cacheOptions redis_service.Options) CommentCounterReader {
	return CommentCounterReader{
		Cache: cacheOptions,
	}
}

func (r CommentCounterReader) Batch(commentIDs []ctype.ID) CommentBatchCounters {
	counters := CommentBatchCounters{
		ReplyMap: make(map[ctype.ID]int),
		DiggMap:  make(map[ctype.ID]int),
	}
	if r.Cache.Client == nil || len(commentIDs) == 0 {
		return counters
	}

	ctx := context.Background()
	fields := redis_service.BuildBatchFields(commentIDs)
	pipe := r.Cache.Client.Pipeline()
	defer pipe.Close()

	replyCmd := pipe.HMGet(ctx, "comment_reply", fields...)
	diggCmd := pipe.HMGet(ctx, "comment_digg", fields...)

	if _, err := pipe.Exec(ctx); err != nil {
		return counters
	}

	if values, err := replyCmd.Result(); err == nil {
		counters.ReplyMap = redis_service.DecodeBatchValues(commentIDs, values)
	}
	if values, err := diggCmd.Result(); err == nil {
		counters.DiggMap = redis_service.DecodeBatchValues(commentIDs, values)
	}
	return counters
}
