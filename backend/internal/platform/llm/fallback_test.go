package llm

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"myblogx/internal/apperr"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	openaiSDK "github.com/meguminnnnnnnnn/go-openai"
)

// scriptedStreamModel 支持先吐若干分片后再返回流错误，用来测"首帧前降级 vs 首帧后不降级"。
type scriptedStreamModel struct {
	chunks       []string
	failAfter    bool
	streamErr    error
	recvErr      error
	usage        *schema.TokenUsage
	streamCalled int
}

func (m *scriptedStreamModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	return nil, errors.New("not implemented")
}

func (m *scriptedStreamModel) Stream(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	m.streamCalled++
	if m.streamErr != nil {
		return nil, m.streamErr
	}
	sr, sw := schema.Pipe[*schema.Message](len(m.chunks) + 2)
	for _, c := range m.chunks {
		sw.Send(&schema.Message{Role: schema.Assistant, Content: c}, nil)
	}
	if m.failAfter && m.recvErr != nil {
		sw.Send(nil, m.recvErr)
	} else if m.usage != nil {
		sw.Send(&schema.Message{Role: schema.Assistant, ResponseMeta: &schema.ResponseMeta{Usage: m.usage}}, nil)
	}
	sw.Close()
	return sr, nil
}

func TestFactory_CacheKeyIncludesEffort(t *testing.T) {
	f := NewFactory()
	builtEfforts := []string{}
	f.buildFn = func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
		builtEfforts = append(builtEfforts, spec.Effort)
		return &fakeChatModel{reply: "ok"}, nil
	}

	base := validSpec()
	base.Effort = "low"
	if _, err := f.ChatModel(context.Background(), base); err != nil {
		t.Fatalf("构造 low 失败: %v", err)
	}
	if _, err := f.ChatModel(context.Background(), base); err != nil {
		t.Fatalf("缓存命中 low 失败: %v", err)
	}
	high := base
	high.Effort = "high"
	if _, err := f.ChatModel(context.Background(), high); err != nil {
		t.Fatalf("构造 high 失败: %v", err)
	}

	if len(builtEfforts) != 2 || builtEfforts[0] != "low" || builtEfforts[1] != "high" {
		t.Fatalf("期望按 Effort 区分缓存并构造 2 次，得到 %+v", builtEfforts)
	}
}

func TestChatDetailedWithFallback_FallsBackOnNon4xxAndLogsFinalProvider(t *testing.T) {
	primaryModel := &fakeChatModel{
		genErr: &openaiSDK.APIError{HTTPStatusCode: http.StatusInternalServerError, Message: "primary down"},
	}
	fallbackModel := &fakeChatModel{
		reply: "来自备用模型",
		delay: time.Millisecond,
		usage: &schema.TokenUsage{PromptTokens: 10, CompletionTokens: 6, TotalTokens: 16},
	}

	f := NewFactory()
	f.buildFn = func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
		if spec.Model == "primary-model" {
			return primaryModel, nil
		}
		return fallbackModel, nil
	}

	primarySpec := ProviderSpec{
		Vendor:  VendorOpenAI,
		Model:   "primary-model",
		APIKey:  "k1",
		BaseURL: "https://primary.example/v1",
		Timeout: 2 * time.Second,
	}
	fallbackSpec := ProviderSpec{
		Vendor:  VendorDeepSeek,
		Model:   "fallback-model",
		APIKey:  "k2",
		BaseURL: "https://fallback.example/v1",
		Timeout: 2 * time.Second,
	}

	got, usage, err := ChatDetailedWithFallback(
		context.Background(),
		f,
		primarySpec,
		&fallbackSpec,
		[]Message{{Role: "user", Content: "hi"}},
	)
	if err != nil {
		t.Fatalf("降级后应成功，得到 %v", err)
	}
	if got != "来自备用模型" {
		t.Fatalf("content = %q，期望 来自备用模型", got)
	}
	if primaryModel.genCalls != 3 {
		t.Fatalf("主模型应先耗尽重试（3 次），实际 %d 次", primaryModel.genCalls)
	}
	if fallbackModel.genCalls != 1 {
		t.Fatalf("备用模型应被调用 1 次，实际 %d 次", fallbackModel.genCalls)
	}
	if usage.Vendor != VendorDeepSeek || usage.Model != "fallback-model" {
		t.Fatalf("日志用量应记录最终执行的备用模型，得到 %+v", usage)
	}
	if usage.Attempts != 4 {
		t.Fatalf("Attempts 应累加主+备总次数（4），得到 %d", usage.Attempts)
	}
	if !usage.Available || usage.TotalTokens != 16 {
		t.Fatalf("应保留备用模型 token 用量，得到 %+v", usage)
	}
}

func TestChatDetailedWithFallback_DoesNotFallbackOn4xxOrCancel(t *testing.T) {
	t.Run("4xx 不降级", func(t *testing.T) {
		primaryModel := &fakeChatModel{
			genErr: &openaiSDK.APIError{HTTPStatusCode: http.StatusUnauthorized, Message: "bad key"},
		}
		fallbackModel := &fakeChatModel{reply: "不应执行"}

		f := NewFactory()
		f.buildFn = func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
			if spec.Model == "primary-model" {
				return primaryModel, nil
			}
			return fallbackModel, nil
		}

		primarySpec := validSpec()
		primarySpec.Model = "primary-model"
		fallbackSpec := validSpec()
		fallbackSpec.Model = "fallback-model"

		_, usage, err := ChatDetailedWithFallback(
			context.Background(), f, primarySpec, &fallbackSpec, []Message{{Role: "user", Content: "hi"}},
		)
		if !apperr.IsCode(err, apperr.CodeAIStatusError) {
			t.Fatalf("err = %v, want CodeAIStatusError", err)
		}
		if fallbackModel.genCalls != 0 {
			t.Fatalf("4xx 绝不应降级到备用模型，实际调用 %d 次", fallbackModel.genCalls)
		}
		if usage.Model != "primary-model" {
			t.Fatalf("未降级时应记录主模型，得到 %+v", usage)
		}
	})

	t.Run("ctx 取消不降级", func(t *testing.T) {
		primaryModel := &fakeChatModel{genErr: context.Canceled}
		fallbackModel := &fakeChatModel{reply: "不应执行"}

		f := NewFactory()
		f.buildFn = func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
			if spec.Model == "primary-model" {
				return primaryModel, nil
			}
			return fallbackModel, nil
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		primarySpec := validSpec()
		primarySpec.Model = "primary-model"
		fallbackSpec := validSpec()
		fallbackSpec.Model = "fallback-model"

		_, _, err := ChatDetailedWithFallback(
			ctx, f, primarySpec, &fallbackSpec, []Message{{Role: "user", Content: "hi"}},
		)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if fallbackModel.genCalls != 0 {
			t.Fatalf("取消后绝不应降级，实际调用 %d 次", fallbackModel.genCalls)
		}
	})
}

func TestChatStreamDetailedWithFallback(t *testing.T) {
	t.Run("首帧前非 4xx 故障自动降级并上报备用模型", func(t *testing.T) {
		primary := &scriptedStreamModel{
			streamErr: &openaiSDK.APIError{HTTPStatusCode: http.StatusServiceUnavailable, Message: "overloaded"},
		}
		fallback := &scriptedStreamModel{
			chunks: []string{"备", "用"},
			usage:  &schema.TokenUsage{PromptTokens: 8, CompletionTokens: 4, TotalTokens: 12},
		}

		f := NewFactory()
		f.buildFn = func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
			if spec.Model == "primary-stream" {
				return primary, nil
			}
			return fallback, nil
		}

		primarySpec := validSpec()
		primarySpec.Model = "primary-stream"
		fallbackSpec := validSpec()
		fallbackSpec.Vendor = VendorQwen
		fallbackSpec.Model = "fallback-stream"

		var doneUsage CallUsage
		var doneErr error
		content, errs := ChatStreamDetailedWithFallback(
			context.Background(),
			f,
			primarySpec,
			&fallbackSpec,
			[]Message{{Role: "user", Content: "hi"}},
			func(u CallUsage, err error) { doneUsage = u; doneErr = err },
		)

		var sb strings.Builder
		for c := range content {
			sb.WriteString(c)
		}
		for err := range errs {
			t.Fatalf("降级后流式不应报错: %v", err)
		}
		if sb.String() != "备用" {
			t.Fatalf("got %q, want 备用", sb.String())
		}
		if doneErr != nil {
			t.Fatalf("onDone err = %v, want nil", doneErr)
		}
		if doneUsage.Vendor != VendorQwen || doneUsage.Model != "fallback-stream" {
			t.Fatalf("应上报最终执行的备用模型，得到 %+v", doneUsage)
		}
		if !doneUsage.Available || doneUsage.TotalTokens != 12 {
			t.Fatalf("应上报备用模型 token 用量，得到 %+v", doneUsage)
		}
	})

	t.Run("已吐出首帧后中断不再降级", func(t *testing.T) {
		primary := &scriptedStreamModel{
			chunks:    []string{"半截"},
			failAfter: true,
			recvErr:   errors.New("connection reset by peer"),
		}
		fallback := &scriptedStreamModel{chunks: []string{"不应出现"}}

		f := NewFactory()
		f.buildFn = func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
			if spec.Model == "primary-stream" {
				return primary, nil
			}
			return fallback, nil
		}

		primarySpec := validSpec()
		primarySpec.Model = "primary-stream"
		fallbackSpec := validSpec()
		fallbackSpec.Model = "fallback-stream"

		var doneUsage CallUsage
		content, errs := ChatStreamDetailedWithFallback(
			context.Background(),
			f,
			primarySpec,
			&fallbackSpec,
			[]Message{{Role: "user", Content: "hi"}},
			func(u CallUsage, _ error) { doneUsage = u },
		)

		var sb strings.Builder
		for c := range content {
			sb.WriteString(c)
		}
		var streamErr error
		for err := range errs {
			streamErr = err
		}
		if sb.String() != "半截" {
			t.Fatalf("应保留主模型已吐出的内容，得到 %q", sb.String())
		}
		if streamErr == nil {
			t.Fatal("中途断流应返回错误")
		}
		if fallback.streamCalled != 0 {
			t.Fatalf("吐出首帧后绝不应降级，备用模型被调用 %d 次", fallback.streamCalled)
		}
		if doneUsage.Model != "primary-stream" {
			t.Fatalf("未降级时应记录主模型，得到 %+v", doneUsage)
		}
	})

	t.Run("4xx 流式启动失败不降级", func(t *testing.T) {
		primary := &scriptedStreamModel{
			streamErr: &openaiSDK.APIError{HTTPStatusCode: http.StatusBadRequest, Message: "invalid"},
		}
		fallback := &scriptedStreamModel{chunks: []string{"不应出现"}}

		f := NewFactory()
		f.buildFn = func(_ context.Context, spec ProviderSpec) (model.BaseChatModel, error) {
			if spec.Model == "primary-stream" {
				return primary, nil
			}
			return fallback, nil
		}

		primarySpec := validSpec()
		primarySpec.Model = "primary-stream"
		fallbackSpec := validSpec()
		fallbackSpec.Model = "fallback-stream"

		content, errs := ChatStreamDetailedWithFallback(
			context.Background(),
			f,
			primarySpec,
			&fallbackSpec,
			[]Message{{Role: "user", Content: "hi"}},
			nil,
		)
		for range content {
		}
		var gotErr error
		for err := range errs {
			gotErr = err
		}
		if !apperr.IsCode(gotErr, apperr.CodeAIStatusError) {
			t.Fatalf("err = %v, want CodeAIStatusError", gotErr)
		}
		if fallback.streamCalled != 0 {
			t.Fatalf("4xx 绝不应降级，备用模型被调用 %d 次", fallback.streamCalled)
		}
	})
}
