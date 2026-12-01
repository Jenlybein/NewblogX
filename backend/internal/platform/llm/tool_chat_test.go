package llm

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"myblogx/internal/apperr"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	openaiSDK "github.com/meguminnnnnnnnn/go-openai"
)

func TestGenerateWithToolsAndFallback_RetriesTransientAndFallsBackOn5xx(t *testing.T) {
	var primaryCalls atomic.Int32
	var fallbackCalls atomic.Int32

	factory := NewTestFactory(func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
		if spec.Model == "primary-model" {
			return NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
				primaryCalls.Add(1)
				return nil, &openaiSDK.APIError{HTTPStatusCode: http.StatusServiceUnavailable, Message: "upstream 503"}
			}), nil
		}
		return NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
			fallbackCalls.Add(1)
			return schema.AssistantMessage("fallback ok", nil), nil
		}), nil
	})

	primary := ProviderSpec{Vendor: VendorOpenAI, Model: "primary-model", APIKey: "k1"}
	fallback := ProviderSpec{Vendor: VendorOpenAI, Model: "fallback-model", APIKey: "k2"}
	resp, usage, err := GenerateWithToolsAndFallback(
		context.Background(),
		factory,
		primary,
		&fallback,
		nil,
		[]*schema.Message{schema.UserMessage("hi")},
	)
	if err != nil {
		t.Fatalf("expected fallback success, got err=%v", err)
	}
	if resp == nil || resp.Content != "fallback ok" {
		t.Fatalf("unexpected resp=%+v", resp)
	}
	if primaryCalls.Load() != int32(defaultMaxRetries+1) {
		t.Fatalf("primaryCalls=%d, want %d (initial + retries)", primaryCalls.Load(), defaultMaxRetries+1)
	}
	if fallbackCalls.Load() != 1 {
		t.Fatalf("fallbackCalls=%d, want 1", fallbackCalls.Load())
	}
	if usage.Model != "fallback-model" || usage.Attempts != defaultMaxRetries+2 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}

func TestGenerateWithToolsAndFallback_NeverFallsBackOn4xx(t *testing.T) {
	var primaryCalls atomic.Int32
	var fallbackCalls atomic.Int32

	factory := NewTestFactory(func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
		if spec.Model == "primary-model" {
			return NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
				primaryCalls.Add(1)
				return nil, &openaiSDK.APIError{HTTPStatusCode: http.StatusUnauthorized, Message: "invalid api key"}
			}), nil
		}
		return NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
			fallbackCalls.Add(1)
			return schema.AssistantMessage("should not run", nil), nil
		}), nil
	})

	primary := ProviderSpec{Vendor: VendorOpenAI, Model: "primary-model", APIKey: "bad-key"}
	fallback := ProviderSpec{Vendor: VendorOpenAI, Model: "fallback-model", APIKey: "k2"}
	_, _, err := GenerateWithToolsAndFallback(
		context.Background(),
		factory,
		primary,
		&fallback,
		nil,
		[]*schema.Message{schema.UserMessage("hi")},
	)
	if err == nil {
		t.Fatal("expected error on 401")
	}
	if !apperr.IsCode(err, apperr.CodeAIStatusError) {
		t.Fatalf("expected wrapped CodeAIStatusError, got %v", err)
	}
	if primaryCalls.Load() != 1 {
		t.Fatalf("401 must not retry, got primaryCalls=%d", primaryCalls.Load())
	}
	if fallbackCalls.Load() != 0 {
		t.Fatalf("401 must NEVER fallback, got fallbackCalls=%d", fallbackCalls.Load())
	}
}

func TestStreamWithToolsAndFallback_StreamsIncrementalDeltasAndConcatenatesToolCalls(t *testing.T) {
	idx := 0
	factory := NewTestFactory(func(_ context.Context, _ ProviderSpec) (model.BaseChatModel, error) {
		return NewFakeToolCallingChatModel(nil).WithStreamFunc(
			func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.StreamReader[*schema.Message], error) {
				return schema.StreamReaderFromArray([]*schema.Message{
					{Role: schema.Assistant, Content: "第一段"},
					{Role: "", Content: "第二段"},
					{
						Role: schema.Assistant,
						ToolCalls: []schema.ToolCall{
							{Index: &idx, ID: "tc_1", Type: "function", Function: schema.FunctionCall{Name: "set_theme", Arguments: `{"theme":`}},
						},
					},
					{
						Role: "",
						ToolCalls: []schema.ToolCall{
							{Index: &idx, Function: schema.FunctionCall{Arguments: `"dark"}`}},
						},
					},
				}), nil
			},
		), nil
	})

	var streamed []string
	resp, usage, err := StreamWithToolsAndFallback(
		context.Background(),
		factory,
		ProviderSpec{Vendor: VendorOpenAI, Model: "gpt-4o-mini", APIKey: "k"},
		nil,
		nil,
		[]*schema.Message{schema.UserMessage("切暗色")},
		func(chunk string) error {
			streamed = append(streamed, chunk)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(streamed) != 2 || streamed[0] != "第一段" || streamed[1] != "第二段" {
		t.Fatalf("expected incremental deltas, got %v", streamed)
	}
	if resp == nil || resp.Content != "第一段第二段" {
		t.Fatalf("unexpected merged content: %+v", resp)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Function.Name != "set_theme" || resp.ToolCalls[0].Function.Arguments != `{"theme":"dark"}` {
		t.Fatalf("unexpected merged tool calls: %+v", resp.ToolCalls)
	}
	if usage.Attempts != 1 {
		t.Fatalf("usage.Attempts=%d, want 1", usage.Attempts)
	}
}

func TestStreamWithToolsAndFallback_NoFallbackOn400AndNoFallbackAfterFirstChunk(t *testing.T) {
	t.Run("400_never_falls_back", func(t *testing.T) {
		var fbCalls atomic.Int32
		factory := NewTestFactory(func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
			if spec.Model == "p" {
				return NewFakeToolCallingChatModel(nil).WithStreamFunc(
					func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.StreamReader[*schema.Message], error) {
						return nil, &openaiSDK.APIError{HTTPStatusCode: http.StatusBadRequest, Message: "bad request"}
					},
				), nil
			}
			return NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
				fbCalls.Add(1)
				return schema.AssistantMessage("fb", nil), nil
			}), nil
		})
		fb := ProviderSpec{Vendor: VendorOpenAI, Model: "f", APIKey: "k"}
		_, _, err := StreamWithToolsAndFallback(context.Background(), factory, ProviderSpec{Vendor: VendorOpenAI, Model: "p", APIKey: "k"}, &fb, nil, []*schema.Message{schema.UserMessage("x")}, nil)
		if err == nil || fbCalls.Load() != 0 {
			t.Fatalf("400 must fail without fallback: err=%v fbCalls=%d", err, fbCalls.Load())
		}
	})

	t.Run("mid_stream_error_never_falls_back", func(t *testing.T) {
		var fbCalls atomic.Int32
		factory := NewTestFactory(func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
			if spec.Model == "p" {
				return NewFakeToolCallingChatModel(nil).WithStreamFunc(
					func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.StreamReader[*schema.Message], error) {
						sr, sw := schema.Pipe[*schema.Message](2)
						sw.Send(&schema.Message{Role: schema.Assistant, Content: "先吐一半"}, nil)
						sw.Send(nil, errors.New("connection reset by peer"))
						sw.Close()
						return sr, nil
					},
				), nil
			}
			return NewFakeToolCallingChatModel(func(_ context.Context, _ []*schema.Message, _ []*schema.ToolInfo) (*schema.Message, error) {
				fbCalls.Add(1)
				return schema.AssistantMessage("fb", nil), nil
			}), nil
		})
		fb := ProviderSpec{Vendor: VendorOpenAI, Model: "f", APIKey: "k"}
		var chunks []string
		_, _, err := StreamWithToolsAndFallback(context.Background(), factory, ProviderSpec{Vendor: VendorOpenAI, Model: "p", APIKey: "k"}, &fb, nil, []*schema.Message{schema.UserMessage("x")}, func(chunk string) error {
			chunks = append(chunks, chunk)
			return nil
		})
		if err == nil || fbCalls.Load() != 0 || len(chunks) != 1 {
			t.Fatalf("mid-stream error must not fallback: err=%v fbCalls=%d chunks=%v", err, fbCalls.Load(), chunks)
		}
	})
}
