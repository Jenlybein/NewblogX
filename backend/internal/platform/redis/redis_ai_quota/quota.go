// Package redis_ai_quota 维护「AI 每日额度」的当日计数（ADR-0028）。
package redis_ai_quota

import (
	"time"

	"myblogx/internal/kernel/ctype"
	redis_service "myblogx/internal/platform/redis"
)

// Reservation 表示一次已占用的当日额度。
type Reservation = redis_service.QuotaReservation

// ReserveAIDailyQuota 尝试为 (scene, userID) 预占一次当日额度；limit <= 0 时不限。
func ReserveAIDailyQuota(deps redis_service.Options, scene string, userID ctype.ID, now time.Time, limit int) (*Reservation, bool, error) {
	if limit <= 0 {
		return nil, true, nil
	}
	return redis_service.ReserveDailyQuota(deps, dailyKey(scene, userID, now), limit, "AI 额度")
}

// dailyKey 按 场景 + 自然日（本地时区）+ 用户 分桶。
func dailyKey(scene string, userID ctype.ID, now time.Time) string {
	return "ai:daily:" + scene + ":" + now.Format("20060102") + ":" + userID.String()
}
