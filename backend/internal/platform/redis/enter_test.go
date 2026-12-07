package redis_service_test

import (
	"context"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/redis"
	"myblogx/test/testutil"
	"testing"
	"time"
)

func TestLockArticleSync(t *testing.T) {
	_ = testutil.SetupMiniRedis(t)
	ctx := context.Background()
	key := "lock:article:sync"
	deps := redis_service.Options{Client: testutil.Redis(), Logger: testutil.Logger()}

	unlock, err := redis_service.LockArticleSync(deps, ctx, key, 5*time.Second)
	if err != nil {
		t.Fatalf("首次加锁失败: %v", err)
	}
	if unlock == nil {
		t.Fatal("首次加锁应成功并返回解锁函数")
	}

	unlock2, err := redis_service.LockArticleSync(deps, ctx, key, 5*time.Second)
	if err != nil {
		t.Fatalf("重复加锁不应报错: %v", err)
	}
	if unlock2 != nil {
		t.Fatal("锁已被占用时应返回 nil 解锁函数")
	}

	unlock()

	unlock3, err := redis_service.LockArticleSync(deps, ctx, key, 5*time.Second)
	if err != nil {
		t.Fatalf("释放后再次加锁失败: %v", err)
	}
	if unlock3 == nil {
		t.Fatal("释放后应可重新加锁")
	}
}

func TestReserveDailyQuotaAndRelease(t *testing.T) {
	if _, _, err := redis_service.ReserveDailyQuota(redis_service.Options{}, "q:nil", 1, "测试额度"); err == nil {
		t.Fatal("未初始化客户端应报错")
	}
	var nilRes *redis_service.QuotaReservation
	if err := nilRes.Release(redis_service.Options{}); err != nil {
		t.Fatalf("nil Release 不应报错: %v", err)
	}

	_ = testutil.SetupMiniRedis(t)
	deps := redis_service.Options{Client: testutil.Redis()}
	res, ok, err := redis_service.ReserveDailyQuota(deps, "q:daily:1", 1, "测试额度")
	if err != nil || !ok || res == nil {
		t.Fatalf("首次预占应成功: res=%v ok=%v err=%v", res, ok, err)
	}
	if _, ok2, err2 := redis_service.ReserveDailyQuota(deps, "q:daily:1", 1, "测试额度"); err2 != nil || ok2 {
		t.Fatalf("超限应拒绝: ok=%v err=%v", ok2, err2)
	}
	if err := res.Release(deps); err != nil {
		t.Fatalf("首次释放失败: %v", err)
	}
	if err := res.Release(deps); err != nil {
		t.Fatalf("重复释放应幂等: %v", err)
	}
	if _, ok3, err3 := redis_service.ReserveDailyQuota(deps, "q:daily:1", 1, "测试额度"); err3 != nil || !ok3 {
		t.Fatalf("释放后应可再次预占: ok=%v err=%v", ok3, err3)
	}
}

func TestBuildAndDecodeBatchValues(t *testing.T) {
	ids := []ctype.ID{ctype.NewID(1), ctype.NewID(2), ctype.NewID(3), ctype.NewID(4), ctype.NewID(5), ctype.NewID(6), ctype.NewID(7)}
	fields := redis_service.BuildBatchFields(ids[:2])
	if len(fields) != 2 || fields[0] != "1" || fields[1] != "2" {
		t.Fatalf("BuildBatchFields 异常: %v", fields)
	}
	got := redis_service.DecodeBatchValues(ids, []any{"12", []byte("34"), int64(56), int(78), uint32(90), "bad", nil, "extra"})
	want := map[ctype.ID]int{
		ctype.NewID(1): 12, ctype.NewID(2): 34, ctype.NewID(3): 56, ctype.NewID(4): 78, ctype.NewID(5): 90,
	}
	if len(got) != len(want) {
		t.Fatalf("DecodeBatchValues 结果条数异常: got=%v want=%v", got, want)
	}
	for id, w := range want {
		if got[id] != w {
			t.Fatalf("id=%s got=%d want=%d", id, got[id], w)
		}
	}
}
