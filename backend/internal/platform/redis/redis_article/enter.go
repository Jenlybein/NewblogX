package redis_article

import (
	"context"
	"fmt"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/redis"
	"time"
)

type ArticleCacheType string

// BatchCounters 汇总文章在 Redis 中的实时计数增量。
// 这些值会叠加到数据库或 ES 中的基础值上，用于列表实时展示。
type BatchCounters struct {
	ViewMap    map[ctype.ID]int
	DiggMap    map[ctype.ID]int
	FavorMap   map[ctype.ID]int
	CommentMap map[ctype.ID]int
}

// 文章缓存的Key
const (
	ArticleCacheView     ArticleCacheType = "article_view"
	ArticleCacheDigg     ArticleCacheType = "article_digg"
	ArticleCacheFavorite ArticleCacheType = "article_favorite"
	ArticleCacheComment  ArticleCacheType = "article_comment"
)

// 设置缓存
func set(deps redis_service.Options, t ArticleCacheType, articleID ctype.ID, increase int) error {
	if deps.Client == nil {
		return nil
	}
	return deps.Client.HIncrBy(context.Background(), string(t), articleID.String(), int64(increase)).Err()
}

func get(deps redis_service.Options, t ArticleCacheType, articleID ctype.ID) int {
	if deps.Client == nil {
		return 0
	}
	num, _ := deps.Client.HGet(context.Background(), string(t), articleID.String()).Int()
	return num
}

// 浏览量缓存
func SetCacheView(deps redis_service.Options, articleID ctype.ID, increase int) error {
	return set(deps, ArticleCacheView, articleID, increase)
}
func GetCacheView(deps redis_service.Options, articleID ctype.ID) int {
	return get(deps, ArticleCacheView, articleID)
}

// 点赞缓存
func SetCacheDigg(deps redis_service.Options, articleID ctype.ID, increase int) error {
	return set(deps, ArticleCacheDigg, articleID, increase)
}
func GetCacheDigg(deps redis_service.Options, articleID ctype.ID) int {
	return get(deps, ArticleCacheDigg, articleID)
}

// 收藏缓存
func SetCacheFavorite(deps redis_service.Options, articleID ctype.ID, increase int) error {
	return set(deps, ArticleCacheFavorite, articleID, increase)
}
func GetCacheFavorite(deps redis_service.Options, articleID ctype.ID) int {
	return get(deps, ArticleCacheFavorite, articleID)
}

// 评论缓存
func SetCacheComment(deps redis_service.Options, articleID ctype.ID, increase int) error {
	return set(deps, ArticleCacheComment, articleID, increase)
}
func GetCacheComment(deps redis_service.Options, articleID ctype.ID) int {
	return get(deps, ArticleCacheComment, articleID)
}

// GetBatchCounters 通过一次 Redis Pipeline 批量读取文章的四类计数增量，
// 减少搜索列表阶段的 Redis 往返次数。
func GetBatchCounters(deps redis_service.Options, articleIDs []ctype.ID) BatchCounters {
	counters := BatchCounters{
		ViewMap:    make(map[ctype.ID]int),
		DiggMap:    make(map[ctype.ID]int),
		FavorMap:   make(map[ctype.ID]int),
		CommentMap: make(map[ctype.ID]int),
	}
	if deps.Client == nil || len(articleIDs) == 0 {
		return counters
	}

	ctx := context.Background()
	fields := redis_service.BuildBatchFields(articleIDs)
	pipe := deps.Client.Pipeline()
	defer pipe.Close()

	viewCmd := pipe.HMGet(ctx, string(ArticleCacheView), fields...)
	diggCmd := pipe.HMGet(ctx, string(ArticleCacheDigg), fields...)
	favorCmd := pipe.HMGet(ctx, string(ArticleCacheFavorite), fields...)
	commentCmd := pipe.HMGet(ctx, string(ArticleCacheComment), fields...)

	if _, err := pipe.Exec(ctx); err != nil {
		return counters
	}

	if values, err := viewCmd.Result(); err == nil {
		counters.ViewMap = redis_service.DecodeBatchValues(articleIDs, values)
	}
	if values, err := diggCmd.Result(); err == nil {
		counters.DiggMap = redis_service.DecodeBatchValues(articleIDs, values)
	}
	if values, err := favorCmd.Result(); err == nil {
		counters.FavorMap = redis_service.DecodeBatchValues(articleIDs, values)
	}
	if values, err := commentCmd.Result(); err == nil {
		counters.CommentMap = redis_service.DecodeBatchValues(articleIDs, values)
	}

	return counters
}

func ClearAllCacheArticle(deps redis_service.Options) error {
	if deps.Client == nil {
		return nil
	}
	return deps.Client.Del(
		context.Background(),
		string(ArticleCacheView),
		string(ArticleCacheDigg),
		string(ArticleCacheFavorite),
		string(ArticleCacheComment),
	).Err()
}

func setHistoryCache(deps redis_service.Options, key string, articleID int, label string) {
	if deps.Client == nil {
		return
	}
	now := time.Now()
	nextDay := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	ctx := context.Background()
	pipe := deps.Client.Pipeline()
	defer pipe.Close()
	hsetCmd := pipe.HSet(ctx, key, fmt.Sprintf("%d", articleID), "")
	expCmd := pipe.ExpireAt(ctx, key, nextDay)
	if _, err := pipe.Exec(ctx); err != nil {
		if deps.Logger != nil {
			if hsetCmd.Err() != nil {
				deps.Logger.Errorf("写入%s阅读历史缓存失败: 错误=%v", label, hsetCmd.Err())
			} else if expCmd.Err() != nil {
				deps.Logger.Errorf("设置%s阅读历史缓存过期时间失败: 错误=%v", label, expCmd.Err())
			}
		}
	}
}

func hasHistoryCache(deps redis_service.Options, key string, articleID int) bool {
	if deps.Client == nil {
		return false
	}
	_, err := deps.Client.HGet(context.Background(), key, fmt.Sprintf("%d", articleID)).Result()
	return err == nil
}

// 设置用户阅读历史
func SetUserArticleHistoryCache(deps redis_service.Options, articleID, userID int) {
	setHistoryCache(deps, fmt.Sprintf("user_history_%d", userID), articleID, "用户")
}

func GetUserArticleHistoryCache(deps redis_service.Options, articleID, userID int) bool {
	return hasHistoryCache(deps, fmt.Sprintf("user_history_%d", userID), articleID)
}

// 访客阅读记录
func SetGuestArticleHistoryCache(deps redis_service.Options, articleID int, hash string) {
	setHistoryCache(deps, fmt.Sprintf("guest_history_%s", hash), articleID, "访客")
}

func GetGuestArticleHistoryCache(deps redis_service.Options, articleID int, hash string) bool {
	return hasHistoryCache(deps, fmt.Sprintf("guest_history_%s", hash), articleID)
}
