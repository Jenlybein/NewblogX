package llm

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/schema"
	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

// TestChatDetailedUsageAccountingProperty verifies BUG-059:
// across arbitrary non-negative token counts (including total=0 fallback to
// prompt+completion, cached/reasoning detail fields, empty replies, and missing
// usage), ChatDetailed never drops provider token usage metadata.
func TestChatDetailedUsageAccountingProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		hasUsage := rapid.Bool().Draw(rt, "hasUsage")
		prompt := rapid.IntRange(0, 200000).Draw(rt, "prompt")
		completion := rapid.IntRange(0, 64000).Draw(rt, "completion")
		explicitTotal := rapid.Bool().Draw(rt, "explicitTotal")
		total := 0
		if explicitTotal {
			total = prompt + completion + rapid.IntRange(0, 1000).Draw(rt, "extra")
		}
		cached := rapid.IntRange(0, prompt).Draw(rt, "cached")
		reasoning := rapid.IntRange(0, completion).Draw(rt, "reasoning")
		emptyReply := rapid.Bool().Draw(rt, "emptyReply")

		reply := "assistant answer"
		if emptyReply {
			reply = ""
		}
		var tu *schema.TokenUsage
		if hasUsage {
			tu = &schema.TokenUsage{
				PromptTokens:            prompt,
				CompletionTokens:        completion,
				TotalTokens:             total,
				PromptTokenDetails:      schema.PromptTokenDetails{CachedTokens: cached},
				CompletionTokensDetails: schema.CompletionTokensDetails{ReasoningTokens: reasoning},
			}
		}

		fake := &fakeChatModel{reply: reply, usage: tu}
		gotText, usage, err := ChatDetailed(
			context.Background(),
			newFakeFactory(fake),
			validSpec(),
			[]Message{{Role: "user", Content: "hi"}},
		)
		if emptyReply {
			if err == nil {
				rt.Fatal("empty reply must return error")
			}
		} else {
			if err != nil {
				rt.Fatalf("unexpected error: %v", err)
			}
			if gotText != reply {
				rt.Fatalf("reply mismatch: got=%q want=%q", gotText, reply)
			}
		}

		wantAvailable := hasUsage && (prompt > 0 || completion > 0 || total > 0 || cached > 0 || reasoning > 0)
		if !hasUsage {
			if usage.Available {
				rt.Fatalf("missing usage must report Available=false, got %+v", usage)
			}
			return
		}
		if wantAvailable && !usage.Available {
			rt.Fatalf("non-zero usage must report Available=true, got %+v", usage)
		}
		if usage.PromptTokens != prompt || usage.CompletionTokens != completion {
			rt.Fatalf("token counts mismatch: got=%+v want prompt=%d completion=%d", usage, prompt, completion)
		}
		if usage.TotalTokens != total {
			rt.Fatalf("raw TotalTokens=%d want=%d", usage.TotalTokens, total)
		}
		wantTotal := total
		if wantTotal == 0 {
			wantTotal = prompt + completion
		}
		if usage.Total() != wantTotal {
			rt.Fatalf("usage.Total()=%d want=%d (explicit=%v)", usage.Total(), wantTotal, explicitTotal)
		}
		if usage.CachedTokens != cached || usage.ReasoningTokens != reasoning {
			rt.Fatalf("detail tokens mismatch: got cached=%d reasoning=%d want %d/%d",
				usage.CachedTokens, usage.ReasoningTokens, cached, reasoning)
		}
	})
}

// TestChatStreamDetailedUsageTrailingChunkProperty verifies BUG-059 for streaming:
// token usage carried on a trailing stream chunk (even with empty delta text) is
// preserved and reported to the completion usage result.
func TestChatStreamDetailedUsageTrailingChunkProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		prompt := rapid.IntRange(1, 50000).Draw(rt, "prompt")
		completion := rapid.IntRange(1, 16000).Draw(rt, "completion")
		parts := rapid.SliceOfN(rapid.SampledFrom([]string{"你", "好", " world", "!"}), 1, 6).Draw(rt, "parts")

		fake := &fakeChatModel{
			chunks: parts,
			usage: &schema.TokenUsage{
				PromptTokens:     prompt,
				CompletionTokens: completion,
				TotalTokens:      prompt + completion,
			},
		}
		var done *CallUsage
		contentCh, errCh := ChatStreamDetailed(
			context.Background(),
			newFakeFactory(fake),
			validSpec(),
			[]Message{{Role: "user", Content: "stream"}},
			func(u CallUsage, _ error) {
				cp := u
				done = &cp
			},
		)
		var streamed string
		for delta := range contentCh {
			streamed += delta
		}
		for err := range errCh {
			rt.Fatalf("ChatStreamDetailed failed: %v", err)
		}
		wantText := ""
		for _, p := range parts {
			wantText += p
		}
		if streamed != wantText {
			rt.Fatalf("streamed=%q want=%q", streamed, wantText)
		}
		if done == nil || !done.Available || done.PromptTokens != prompt || done.CompletionTokens != completion || done.TotalTokens != prompt+completion {
			rt.Fatalf("stream usage lost: %+v (want %d/%d/%d)", done, prompt, completion, prompt+completion)
		}
	})
}
