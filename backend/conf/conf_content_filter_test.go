package conf

import "testing"

func TestEffectiveContentFilterAction(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw  string
		want string
	}{
		{"", ContentFilterActionRelease},
		{"   ", ContentFilterActionRelease},
		{ContentFilterActionLegacyMask, ContentFilterActionRelease},
		{" mask ", ContentFilterActionRelease},
		{ContentFilterActionRelease, ContentFilterActionRelease},
		{ContentFilterActionDraft, ContentFilterActionDraft},
		{ContentFilterActionReject, ContentFilterActionReject},
		{"unknown", ContentFilterActionRelease},
	}

	for _, tc := range cases {
		if got := EffectiveContentFilterAction(tc.raw); got != tc.want {
			t.Errorf("EffectiveContentFilterAction(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestContentFilterAutoDisposeEffective(t *testing.T) {
	t.Parallel()

	got := (ContentFilterAutoDispose{
		BlockAction:   ContentFilterActionLegacyMask,
		WatchAction:   ContentFilterActionReject,
		CommentAction: "",
	}).Effective()

	if got.BlockAction != ContentFilterActionRelease {
		t.Fatalf("BlockAction legacy mask should normalize to release, got %q", got.BlockAction)
	}
	if got.WatchAction != ContentFilterActionRelease {
		t.Fatalf("WatchAction reject should normalize to release, got %q", got.WatchAction)
	}
	if got.CommentAction != ContentFilterActionRelease {
		t.Fatalf("CommentAction empty should normalize to release, got %q", got.CommentAction)
	}

	got2 := (ContentFilterAutoDispose{
		BlockAction:   ContentFilterActionReject,
		WatchAction:   ContentFilterActionDraft,
		CommentAction: ContentFilterActionDraft,
	}).Effective()

	if got2.BlockAction != ContentFilterActionReject {
		t.Fatalf("BlockAction reject should stay reject, got %q", got2.BlockAction)
	}
	if got2.WatchAction != ContentFilterActionDraft {
		t.Fatalf("WatchAction draft should stay draft, got %q", got2.WatchAction)
	}
	if got2.CommentAction != ContentFilterActionReject {
		t.Fatalf("CommentAction draft should normalize to reject, got %q", got2.CommentAction)
	}
}
