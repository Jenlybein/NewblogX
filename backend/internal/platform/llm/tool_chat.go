package llm

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// ToolModelSource 抽象并发安全获取 ToolCallingChatModel 的窄端口（生产由 *Factory 实现）。
type ToolModelSource interface {
	ToolCallingChatModel(ctx context.Context, spec ProviderSpec) (model.ToolCallingChatModel, error)
}

var _ ToolModelSource = (*Factory)(nil)

// GenerateWithToolsAndFallback 通过平台层网关执行非流式工具模型调用：
//   - 对可重试错误（网络错误 / 429 / 5xx）按指数退避重试；
//   - 统一通过 wrapModelError 收口错误码（4xx 透出状态码，不泄露内部实现）；
//   - 仅在 isFallbackEligible(ctx, err) 为真（非 4xx 且未取消）时降级到备用模型。
func GenerateWithToolsAndFallback(
	ctx context.Context,
	models ToolModelSource,
	primary ProviderSpec,
	fallback *ProviderSpec,
	toolInfos []*schema.ToolInfo,
	messages []*schema.Message,
) (*schema.Message, CallUsage, error) {
	started := time.Now()
	resp, usage, err := generateWithToolsOnce(ctx, models, primary, toolInfos, messages)
	if err == nil || fallback == nil || !isFallbackEligible(ctx, err) {
		usage.Duration = time.Since(started)
		return resp, usage, err
	}

	fbResp, fbUsage, fbErr := generateWithToolsOnce(ctx, models, *fallback, toolInfos, messages)
	fbUsage.Attempts += usage.Attempts
	fbUsage.Duration = time.Since(started)
	return fbResp, fbUsage, fbErr
}

func generateWithToolsOnce(
	ctx context.Context,
	models ToolModelSource,
	spec ProviderSpec,
	toolInfos []*schema.ToolInfo,
	messages []*schema.Message,
) (*schema.Message, CallUsage, error) {
	usage := CallUsage{Model: spec.Model, Vendor: spec.vendor()}
	cm, err := bindToolModel(ctx, models, spec, toolInfos)
	if err != nil {
		return nil, usage, err
	}

	var lastErr error
	for attempt := 0; attempt <= defaultMaxRetries; attempt++ {
		usage.Attempts++
		resp, genErr := cm.Generate(ctx, messages)
		if genErr == nil {
			usage.MergeMessage(resp)
			return resp, usage, nil
		}
		lastErr = genErr

		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, usage, ctxErr
		}
		if !retryable(genErr) || attempt == defaultMaxRetries {
			return nil, usage, wrapModelError(genErr)
		}
		if waitErr := sleepBackoff(ctx, attempt); waitErr != nil {
			return nil, usage, waitErr
		}
	}
	return nil, usage, wrapModelError(lastErr)
}

// StreamWithToolsAndFallback 通过平台层网关执行支持工具调用的流式对话：
//   - 文本分片到达时立即回调 onDelta 实现真流式吐字；
//   - 同时通过 schema.ConcatMessages 拼装流式 ToolCalls 分片并返回完整 *schema.Message；
//   - 仅在尚未产出任何文本或工具分片前对可重试错误退避重试，并在 isFallbackEligible 为真时降级备用模型；
//   - 一旦已产出任意分片，不再重试或降级，避免拼出割裂回答。
func StreamWithToolsAndFallback(
	ctx context.Context,
	models ToolModelSource,
	primary ProviderSpec,
	fallback *ProviderSpec,
	toolInfos []*schema.ToolInfo,
	messages []*schema.Message,
	onDelta func(chunk string) error,
) (*schema.Message, CallUsage, error) {
	started := time.Now()
	resp, producedAny, usage, err := streamWithToolsOnce(ctx, models, primary, toolInfos, messages, onDelta)
	if err == nil || producedAny || fallback == nil || !isFallbackEligible(ctx, err) {
		usage.Duration = time.Since(started)
		return resp, usage, err
	}

	prevAttempts := usage.Attempts
	fbResp, _, fbUsage, fbErr := streamWithToolsOnce(ctx, models, *fallback, toolInfos, messages, onDelta)
	fbUsage.Attempts += prevAttempts
	fbUsage.Duration = time.Since(started)
	return fbResp, fbUsage, fbErr
}

func streamWithToolsOnce(
	ctx context.Context,
	models ToolModelSource,
	spec ProviderSpec,
	toolInfos []*schema.ToolInfo,
	messages []*schema.Message,
	onDelta func(chunk string) error,
) (*schema.Message, bool, CallUsage, error) {
	usage := CallUsage{Model: spec.Model, Vendor: spec.vendor()}
	cm, err := bindToolModel(ctx, models, spec, toolInfos)
	if err != nil {
		return nil, false, usage, err
	}

	var lastErr error
	for attempt := 0; attempt <= defaultMaxRetries; attempt++ {
		usage.Attempts++
		resp, producedAny, streamErr := consumeToolStreamAttempt(ctx, cm, messages, &usage, onDelta)
		if streamErr == nil {
			return resp, producedAny, usage, nil
		}
		lastErr = streamErr

		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, producedAny, usage, ctxErr
		}
		// 一旦已经向下游发射过分片，或错误不可重试（含下游 callback 错误与 4xx），立刻停止重试。
		if producedAny || !retryable(streamErr) || attempt == defaultMaxRetries {
			return nil, producedAny, usage, wrapModelError(streamErr)
		}
		if waitErr := sleepBackoff(ctx, attempt); waitErr != nil {
			return nil, false, usage, waitErr
		}
	}
	return nil, false, usage, wrapModelError(lastErr)
}

func consumeToolStreamAttempt(
	ctx context.Context,
	cm model.ToolCallingChatModel,
	messages []*schema.Message,
	usage *CallUsage,
	onDelta func(chunk string) error,
) (*schema.Message, bool, error) {
	sr, err := cm.Stream(ctx, messages)
	if err != nil {
		return nil, false, err
	}
	defer sr.Close()

	var chunks []*schema.Message
	var producedAny bool
	for {
		chunk, recvErr := sr.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			return nil, producedAny, recvErr
		}
		if chunk == nil {
			continue
		}
		usage.MergeMessage(chunk)

		normalized := *chunk
		if normalized.Role == "" {
			normalized.Role = schema.Assistant
		}
		chunks = append(chunks, &normalized)

		if len(normalized.ToolCalls) > 0 {
			producedAny = true
		}
		if normalized.Content != "" {
			producedAny = true
			if onDelta != nil {
				if emitErr := onDelta(normalized.Content); emitErr != nil {
					return nil, producedAny, emitErr
				}
			}
		}
	}

	if len(chunks) == 0 {
		return &schema.Message{Role: schema.Assistant}, false, nil
	}
	merged, err := schema.ConcatMessages(chunks)
	if err != nil {
		return nil, producedAny, err
	}
	return merged, producedAny, nil
}

func bindToolModel(
	ctx context.Context,
	models ToolModelSource,
	spec ProviderSpec,
	toolInfos []*schema.ToolInfo,
) (model.ToolCallingChatModel, error) {
	if models == nil {
		models = SharedFactory()
	}
	cm, err := models.ToolCallingChatModel(ctx, spec)
	if err != nil {
		return nil, err
	}
	if len(toolInfos) > 0 {
		cm, err = cm.WithTools(toolInfos)
		if err != nil {
			return nil, err
		}
	}
	return cm, nil
}
