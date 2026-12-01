package tools_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/internal/ai/agent/tools"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/safego"
)

func TestSingleflightCache_DetachesCallerCancelForCoalescedWaiters(t *testing.T) {
	cache := tools.NewSingleflightCache(time.Minute, 32)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	loader := func(ctx context.Context) (any, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return "shared-value", nil
		}
	}

	ctxA, cancelA := context.WithCancel(context.Background())
	errChA := make(chan error, 1)
	safego.Go(nil, func() {
		_, err := cache.Do(ctxA, "hot-key", loader)
		errChA <- err
	})

	<-started

	type resB struct {
		val any
		err error
	}
	resChB := make(chan resB, 1)
	safego.Go(nil, func() {
		v, err := cache.Do(context.Background(), "hot-key", loader)
		resChB <- resB{val: v, err: err}
	})

	// Allow caller B to coalesce, then cancel caller A.
	time.Sleep(20 * time.Millisecond)
	cancelA()

	if err := <-errChA; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller A should receive context.Canceled, got %v", err)
	}

	close(release)
	gotB := <-resChB
	if gotB.err != nil || gotB.val != "shared-value" {
		t.Fatalf("coalesced caller B must still succeed after A cancels, got val=%v err=%v", gotB.val, gotB.err)
	}
	if calls.Load() != 1 {
		t.Fatalf("loader calls=%d, want 1", calls.Load())
	}
}

func TestToolkit_SkipPublicArticleCacheDelegatesDirectly(t *testing.T) {
	var hits atomic.Int32
	id := ctype.NewID(12345)
	tk := tools.NewToolkit(tools.ReadPorts{
		SkipPublicArticleCache: true,
		GetPublicArticle: func(_ context.Context, gotID ctype.ID) (*tools.PublicArticle, error) {
			hits.Add(1)
			return &tools.PublicArticle{ID: gotID, Title: "共享缓存文章"}, nil
		},
	}, time.Minute)

	_, err := tk.GetPublicArticle(context.Background(), id)
	if err != nil {
		t.Fatalf("first read: %v", err)
	}
	_, err = tk.GetPublicArticle(context.Background(), id)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("when SkipPublicArticleCache=true, Toolkit must delegate directly without double-caching, got hits=%d", hits.Load())
	}
}
