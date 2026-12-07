package app_test

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/platform/contentfilter"
	siteapp "myblogx/internal/site/app"
)

// TestContentFilterHookOrder_DeterministicOutOfOrderRebuild reproduces INV-CFG-005:
// Writer A commits v1, Writer B commits v2 before A's post-commit hook finishes
// installing into the live AC engine. Even when A finishes after B commits v2,
// the live engine must converge to the latest committed snapshot (v2), never stale v1.
func TestContentFilterHookOrder_DeterministicOutOfOrderRebuild(t *testing.T) {
	env := newEnv()
	var liveWord atomic.Value

	aEntered := make(chan struct{})
	releaseA := make(chan struct{})
	var firstCall atomic.Bool

	env.Service.SetContentFilterChangedHook(func(cf conf.ContentFilter) {
		if firstCall.CompareAndSwap(false, true) {
			close(aEntered)
			<-releaseA
		}
		word := ""
		if len(cf.Words) > 0 {
			word = cf.Words[0].Word
		}
		liveWord.Store(word)
	})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := env.Service.UpdateContentFilter(conf.ContentFilter{
			Words: []conf.ContentFilterWord{{Word: "旧敏感词", Tier: "block", Category: string(contentfilter.CategoryFraud)}},
		}); err != nil {
			t.Errorf("writer A failed: %v", err)
		}
	}()

	// Wait until Writer A has committed v1 and entered its post-commit hook.
	select {
	case <-aEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for writer A to enter hook")
	}

	// Writer B commits v2 while Writer A is mid-hook.
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := env.Service.UpdateContentFilter(conf.ContentFilter{
			Words: []conf.ContentFilterWord{{Word: "新敏感词", Tier: "block", Category: string(contentfilter.CategoryFraud)}},
		}); err != nil {
			t.Errorf("writer B failed: %v", err)
		}
	}()

	// Wait until Runtime cache already contains B's commit (v2) before releasing A.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap := env.Runtime.Snapshot().ContentFilter
		if len(snap.Words) == 1 && snap.Words[0].Word == "新敏感词" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(releaseA)
	wg.Wait()

	committed := env.Runtime.Snapshot().ContentFilter
	if len(committed.Words) == 0 {
		t.Fatal("expected committed word")
	}
	wantWord := committed.Words[0].Word
	gotWord, _ := liveWord.Load().(string)
	if gotWord != wantWord {
		t.Fatalf("INV-CFG-005 violated: live filter holds stale %q while committed snapshot has %q", gotWord, wantWord)
	}
}

// TestContentFilterHookOrder_ConcurrentUpdatesConvergeToCommittedSnapshot runs concurrent
// UpdateContentFilter, PatchContentFilter, and UpdateArticleReview calls under -race
// and asserts the live contentfilter.Engine always matches the final committed snapshot.
func TestContentFilterHookOrder_ConcurrentUpdatesConvergeToCommittedSnapshot(t *testing.T) {
	env := newEnv()
	engine, err := contentfilter.NewEngine(nil, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	var liveAutoBlock atomic.Value

	env.Service.SetContentFilterChangedHook(func(cf conf.ContentFilter) {
		words := make([]contentfilter.Word, 0, len(cf.Words))
		for _, w := range cf.Words {
			words = append(words, contentfilter.Word{
				Word:     w.Word,
				Tier:     contentfilter.Tier(w.Tier),
				Category: contentfilter.Category(w.Category),
			})
		}
		if err := engine.Rebuild(words, cf.Whitelist); err != nil {
			t.Errorf("engine.Rebuild: %v", err)
		}
		liveAutoBlock.Store(cf.AutoDispose.BlockAction)
	})

	const workers = 12
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			word := fmt.Sprintf("并发词%02d", idx)
			switch idx % 3 {
			case 0:
				if err := env.Service.UpdateContentFilter(conf.ContentFilter{
					Words: []conf.ContentFilterWord{{Word: word, Tier: "block", Category: string(contentfilter.CategoryFraud)}},
					AutoDispose: conf.ContentFilterAutoDispose{
						BlockAction:   siteapp.ContentFilterActionDraft,
						WatchAction:   siteapp.ContentFilterActionRelease,
						CommentAction: siteapp.ContentFilterActionRelease,
					},
				}); err != nil {
					t.Errorf("UpdateContentFilter %d: %v", idx, err)
				}
			case 1:
				words := []conf.ContentFilterWord{{Word: word, Tier: "block", Category: string(contentfilter.CategoryFraud)}}
				if err := env.Service.PatchContentFilter(siteapp.ContentFilterPatch{Words: &words}); err != nil {
					t.Errorf("PatchContentFilter %d: %v", idx, err)
				}
			default:
				reject := siteapp.ContentFilterActionReject
				dispose := siteapp.AutoDisposePatch{BlockAction: &reject}
				if err := env.Service.UpdateArticleReview(nil, &dispose); err != nil {
					t.Errorf("UpdateArticleReview %d: %v", idx, err)
				}
			}
		}(i)
	}
	wg.Wait()

	final := env.Runtime.Snapshot().ContentFilter
	if gotBlock, _ := liveAutoBlock.Load().(string); gotBlock != final.AutoDispose.BlockAction {
		t.Fatalf("live auto_dispose.block_action=%q != committed %q", gotBlock, final.AutoDispose.BlockAction)
	}
	for _, w := range final.Words {
		if res := engine.Filter(w.Word); len(res.Hits) == 0 {
			t.Fatalf("live engine missed committed word %q (final words=%+v)", w.Word, final.Words)
		}
	}
}
