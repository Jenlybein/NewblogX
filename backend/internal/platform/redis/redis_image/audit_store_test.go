package redis_image_test

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/go-redis/redis/v8"

	redis_service "myblogx/internal/platform/redis"
	"myblogx/internal/platform/redis/redis_image"
)

func newTestRedisOpts(t *testing.T) redis_service.Options {
	t.Helper()
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("启动 miniredis 失败: %v", err)
	}
	t.Cleanup(srv.Close)
	client := goredis.NewClient(&goredis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return redis_service.Options{Client: client}
}

// TestStoreAuditStatus_StrictestWins 对应 INV-MEDIA-004：
// 早到回调暂存键 image:audit:<objectKey> 必须按 block > review > pass 取最严，
// 迟到的较宽松结论绝不得覆盖已暂存的更严结论。
func TestStoreAuditStatus_StrictestWins(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		writes []string
		want   string
	}{
		{name: "block后到pass保持block", writes: []string{"block", "pass"}, want: "block"},
		{name: "block后到review保持block", writes: []string{"block", "review"}, want: "block"},
		{name: "review后到pass保持review", writes: []string{"review", "pass"}, want: "review"},
		{name: "pass后到review升级review", writes: []string{"pass", "review"}, want: "review"},
		{name: "pass后到block升级block", writes: []string{"pass", "block"}, want: "block"},
		{name: "review后到block升级block", writes: []string{"review", "block"}, want: "block"},
		{name: "混合乱序取最严", writes: []string{"pass", "block", "review", "pass"}, want: "block"},
		{name: "未知状态不覆盖已有结论", writes: []string{"review", "unknown"}, want: "review"},
	}

	opts := newTestRedisOpts(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := "myblogx/images/20261207/" + tc.name
			for _, st := range tc.writes {
				if err := redis_image.StoreAuditStatus(opts, key, st, time.Minute); err != nil {
					t.Fatalf("暂存状态 %q 失败: %v", st, err)
				}
			}
			got, err := redis_image.ConsumeAuditStatus(opts, key)
			if err != nil {
				t.Fatalf("消费暂存状态失败: %v", err)
			}
			if got != tc.want {
				t.Fatalf("writes=%v: got=%q want=%q", tc.writes, got, tc.want)
			}
			if _, err := redis_image.ConsumeAuditStatus(opts, key); err != goredis.Nil {
				t.Fatalf("GETDEL 消费后再次读取应为 redis.Nil，实际 err=%v", err)
			}
		})
	}
}
