package redis_service

import (
	"context"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/go-redis/redis/v8"

	"myblogx/internal/kernel/ctype"
)

// DailyQuotaTTL 是按自然日分桶计数键的存活时间（多留 2 小时给时区与排查余量）。
const DailyQuotaTTL = 26 * time.Hour

var (
	dailyQuotaReserveScript = redis.NewScript(`
local dailyKey = KEYS[1]
local limit = tonumber(ARGV[1])
local ttl = tonumber(ARGV[2])

local used = tonumber(redis.call("GET", dailyKey) or "0")
if used >= limit then
	return 0
end
redis.call("INCR", dailyKey)
redis.call("PEXPIRE", dailyKey, ttl)
return 1
`)
	dailyQuotaReleaseScript = redis.NewScript(`
local dailyKey = KEYS[1]
local used = tonumber(redis.call("GET", dailyKey) or "0")
if used > 0 then
	redis.call("DECR", dailyKey)
end
return 1
`)
)

// QuotaReservation 表示一次已占用的当日额度；Release 幂等归还。
type QuotaReservation struct {
	key      string
	released atomic.Bool
}

// Release 归还本次预占（重复调用幂等、不重复扣减）。
func (r *QuotaReservation) Release(deps Options) error {
	if r == nil || deps.Client == nil {
		return nil
	}
	if r.released.Swap(true) {
		return nil
	}
	_, err := dailyQuotaReleaseScript.Run(context.Background(), deps.Client, []string{r.key}).Result()
	return err
}

// ReserveDailyQuota 原子完成"读计数 → 判额度 → 自增 + 设 TTL"。
func ReserveDailyQuota(deps Options, key string, limit int, label string) (*QuotaReservation, bool, error) {
	if deps.Client == nil {
		return nil, false, fmt.Errorf("redis 未初始化")
	}
	result, err := dailyQuotaReserveScript.Run(context.Background(), deps.Client,
		[]string{key}, limit, DailyQuotaTTL.Milliseconds(),
	).Result()
	if err != nil {
		return nil, false, err
	}
	allowed, ok := result.(int64)
	if !ok {
		return nil, false, fmt.Errorf("%s返回结果异常: %v", label, result)
	}
	if allowed == 0 {
		return nil, false, nil
	}
	return &QuotaReservation{key: key}, true, nil
}

// BuildBatchFields 把 ID 切片转成 Redis Hash field 切片。
func BuildBatchFields(ids []ctype.ID) []string {
	fields := make([]string, len(ids))
	for i, id := range ids {
		fields[i] = id.String()
	}
	return fields
}

// DecodeBatchValues 解码 HMGet 返回的整数计数切片。
func DecodeBatchValues(ids []ctype.ID, values []any) map[ctype.ID]int {
	result := make(map[ctype.ID]int, len(ids))
	for i, raw := range values {
		if raw == nil || i >= len(ids) {
			continue
		}
		var (
			num int
			err error
		)
		switch v := raw.(type) {
		case string:
			num, err = strconv.Atoi(v)
		case []byte:
			num, err = strconv.Atoi(string(v))
		case int64:
			num = int(v)
		case int:
			num = v
		default:
			num, err = strconv.Atoi(fmt.Sprint(v))
		}
		if err != nil {
			continue
		}
		result[ids[i]] = num
	}
	return result
}
