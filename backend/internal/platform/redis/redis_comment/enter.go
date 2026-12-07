package redis_comment

import (
	"context"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/redis"
	"strconv"
)

const ReplyCountCacheKey = "comment_reply"
const DiggCountCacheKey = "comment_digg"

func SetCacheReply(deps redis_service.Options, commentID ctype.ID, increase int) error {
	return set(deps, ReplyCountCacheKey, commentID, increase)
}

func GetCacheReply(deps redis_service.Options, commentID ctype.ID) int {
	return get(deps, ReplyCountCacheKey, commentID)
}

func DelCacheReply(deps redis_service.Options, commentID ctype.ID) error {
	return del(deps, ReplyCountCacheKey, commentID)
}

func GetAllCacheReply(deps redis_service.Options) map[ctype.ID]int {
	return getAll(deps, ReplyCountCacheKey)
}

func ClearAllCacheReply(deps redis_service.Options) error {
	return clearAll(deps, ReplyCountCacheKey)
}

func SetCacheDigg(deps redis_service.Options, commentID ctype.ID, increase int) error {
	return set(deps, DiggCountCacheKey, commentID, increase)
}

func GetCacheDigg(deps redis_service.Options, commentID ctype.ID) int {
	return get(deps, DiggCountCacheKey, commentID)
}

func DelCacheDigg(deps redis_service.Options, commentID ctype.ID) error {
	return del(deps, DiggCountCacheKey, commentID)
}

func GetAllCacheDigg(deps redis_service.Options) map[ctype.ID]int {
	return getAll(deps, DiggCountCacheKey)
}

func ClearAllCacheDigg(deps redis_service.Options) error {
	return clearAll(deps, DiggCountCacheKey)
}

func set(deps redis_service.Options, key string, commentID ctype.ID, increase int) error {
	if deps.Client == nil {
		return nil
	}
	return deps.Client.HIncrBy(context.Background(), key, commentID.String(), int64(increase)).Err()
}

func get(deps redis_service.Options, key string, commentID ctype.ID) int {
	if deps.Client == nil {
		return 0
	}
	num, _ := deps.Client.HGet(context.Background(), key, commentID.String()).Int()
	return num
}

func del(deps redis_service.Options, key string, commentID ctype.ID) error {
	if deps.Client == nil {
		return nil
	}
	return deps.Client.HDel(context.Background(), key, commentID.String()).Err()
}

func clearAll(deps redis_service.Options, key string) error {
	if deps.Client == nil {
		return nil
	}
	return deps.Client.Del(context.Background(), key).Err()
}

func getAll(deps redis_service.Options, key string) map[ctype.ID]int {
	if deps.Client == nil {
		return nil
	}
	res, err := deps.Client.HGetAll(context.Background(), key).Result()
	if err != nil {
		return nil
	}
	numMap := make(map[ctype.ID]int, len(res))
	for k, v := range res {
		commentID, err := strconv.ParseUint(k, 10, 64)
		if err != nil {
			continue
		}
		num, err := strconv.Atoi(v)
		if err != nil {
			continue
		}
		numMap[ctype.NewID(commentID)] = num
	}
	return numMap
}
