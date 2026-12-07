// Package redis_article_quota 维护「投稿配额」的当日计数（票 304 / ADR-0022）。
package redis_article_quota

import (
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/config"
	redis_service "myblogx/internal/platform/redis"
)

// Reservation 表示一次已占用的当日投稿额度。
type Reservation = redis_service.QuotaReservation

// ReserveSubmitQuota 尝试为 userID 预占一次当日投稿额度；dailyMax <= 0 回落默认值。
func ReserveSubmitQuota(deps redis_service.Options, userID ctype.ID, now time.Time, dailyMax int) (*Reservation, bool, error) {
	if dailyMax <= 0 {
		dailyMax = config.DefaultArticleSubmitDailyMax
	}
	return redis_service.ReserveDailyQuota(deps, submitQuotaDailyKey(userID, now), dailyMax, "投稿配额")
}

// submitQuotaDailyKey 按自然日（本地时区）分桶。
func submitQuotaDailyKey(userID ctype.ID, now time.Time) string {
	return "article:submit:daily:" + now.Format("20060102") + ":" + userID.String()
}
