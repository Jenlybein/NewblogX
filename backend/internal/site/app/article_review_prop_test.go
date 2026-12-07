package app_test

import (
	"testing"

	"pgregory.net/rapid"

	"myblogx/conf"
	siteapp "myblogx/internal/site/app"
	"myblogx/internal/testkit/proptest"
)

// TestUpdateArticleReviewPartialPatchPreservesFieldsProperty verifies BUG-093:
// patching any subset of AutoDisposePatch (BlockAction, WatchAction, CommentAction)
// preserves every omitted field verbatim, preserves the content-filter wordlist,
// upgrades legacy "mask" to "release", and rejects invalid actions (including
// watch_action="reject") atomically without altering existing config.
func TestUpdateArticleReviewPartialPatchPreservesFieldsProperty(t *testing.T) {
	validBlock := []string{"release", "draft", "reject"}
	validWatch := []string{"release", "draft"}
	validComment := []string{"release", "reject"}

	normAction := func(v string) string {
		if v == "" || v == "mask" {
			return "release"
		}
		return v
	}

	proptest.Check(t, func(rt *rapid.T) {
		env := newEnv()
		initBlock := rapid.SampledFrom(validBlock).Draw(rt, "initBlock")
		initWatch := rapid.SampledFrom(validWatch).Draw(rt, "initWatch")
		initComment := rapid.SampledFrom(validComment).Draw(rt, "initComment")

		if err := env.Service.UpdateContentFilter(conf.ContentFilter{
			Words: []conf.ContentFilterWord{{Word: "测试词", Tier: "block", Category: "drugs"}},
			AutoDispose: conf.ContentFilterAutoDispose{
				BlockAction:   initBlock,
				WatchAction:   initWatch,
				CommentAction: initComment,
			},
		}); err != nil {
			rt.Fatalf("seed content filter: %v", err)
		}

		// Patch a random subset (possibly only comment_action!).
		var patch siteapp.AutoDisposePatch
		wantBlock, wantWatch, wantComment := initBlock, initWatch, initComment
		if rapid.Bool().Draw(rt, "setBlock") {
			v := rapid.SampledFrom([]string{"release", "draft", "reject", "mask"}).Draw(rt, "nextBlock")
			patch.BlockAction = strPtr(v)
			wantBlock = normAction(v)
		}
		if rapid.Bool().Draw(rt, "setWatch") {
			v := rapid.SampledFrom([]string{"release", "draft", "mask"}).Draw(rt, "nextWatch")
			patch.WatchAction = strPtr(v)
			wantWatch = normAction(v)
		}
		if rapid.Bool().Draw(rt, "setComment") {
			v := rapid.SampledFrom([]string{"release", "reject", "mask"}).Draw(rt, "nextComment")
			patch.CommentAction = strPtr(v)
			wantComment = normAction(v)
		}

		if err := env.Service.UpdateArticleReview(nil, &patch); err != nil {
			rt.Fatalf("valid partial patch failed: %v", err)
		}
		got := env.Service.AdminContentFilter()
		if got.AutoDispose.BlockAction != wantBlock ||
			got.AutoDispose.WatchAction != wantWatch ||
			got.AutoDispose.CommentAction != wantComment {
			rt.Fatalf("BUG-093: partial patch wiped/altered fields: got=%+v want=(%s,%s,%s)",
				got.AutoDispose, wantBlock, wantWatch, wantComment)
		}
		if len(got.Words) != 1 || got.Words[0].Word != "测试词" {
			rt.Fatalf("partial patch altered wordlist: %+v", got.Words)
		}

		// Invalid action (e.g., watch_action="reject" or unknown value) must leave everything untouched.
		badWatch := rapid.SampledFrom([]string{"reject", "delete", "invalid"}).Draw(rt, "badWatch")
		if err := env.Service.UpdateArticleReview(nil, &siteapp.AutoDisposePatch{
			BlockAction: strPtr("reject"),
			WatchAction: strPtr(badWatch),
		}); err == nil {
			rt.Fatalf("invalid watch_action=%q must fail", badWatch)
		}
		after := env.Service.AdminContentFilter()
		if after.AutoDispose != got.AutoDispose {
			rt.Fatalf("failed patch leaked state: before=%+v after=%+v", got.AutoDispose, after.AutoDispose)
		}
	})
}
