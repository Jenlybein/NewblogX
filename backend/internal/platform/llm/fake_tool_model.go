package llm

import (
	"context"
	"sync"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// FakeToolModelFunc 是 FakeToolCallingChatModel 的生成回调。
// boundTools 是本次派生实例绑定的工具定义快照（只读副本，验证未绑定冗余工具时很有用）。
type FakeToolModelFunc func(ctx context.Context, input []*schema.Message, boundTools []*schema.ToolInfo) (*schema.Message, error)

// FakeToolStreamFunc 是 FakeToolCallingChatModel 的流式回调（可选；为空时自动把 Generate 结果分块流出）。
type FakeToolStreamFunc func(ctx context.Context, input []*schema.Message, boundTools []*schema.ToolInfo) (*schema.StreamReader[*schema.Message], error)

// FakeToolCallingChatModel 是并发安全、非原地修改的 model.ToolCallingChatModel 假实现，
// 供 eino Graph 与工具编排单测使用。
type FakeToolCallingChatModel struct {
	mu       sync.Mutex
	generate FakeToolModelFunc
	stream   FakeToolStreamFunc
	tools    []*schema.ToolInfo
}

var _ model.ToolCallingChatModel = (*FakeToolCallingChatModel)(nil)

// NewFakeToolCallingChatModel 构造支持工具绑定的假模型。
func NewFakeToolCallingChatModel(gen FakeToolModelFunc) *FakeToolCallingChatModel {
	return &FakeToolCallingChatModel{generate: gen}
}

// WithStreamFunc 可选定制流式分块输出行为。
func (f *FakeToolCallingChatModel) WithStreamFunc(fn FakeToolStreamFunc) *FakeToolCallingChatModel {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stream = fn
	return f
}

// WithTools 返回绑定新工具列表的派生副本，绝不修改原实例。
func (f *FakeToolCallingChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	f.mu.Lock()
	gen := f.generate
	stream := f.stream
	f.mu.Unlock()

	copied := make([]*schema.ToolInfo, len(tools))
	copy(copied, tools)
	return &FakeToolCallingChatModel{
		generate: gen,
		stream:   stream,
		tools:    copied,
	}, nil
}

// Generate 触发假生成回调。
func (f *FakeToolCallingChatModel) Generate(ctx context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	f.mu.Lock()
	gen := f.generate
	bound := append([]*schema.ToolInfo(nil), f.tools...)
	f.mu.Unlock()

	if gen == nil {
		return &schema.Message{Role: schema.Assistant, Content: ""}, nil
	}
	return gen(ctx, input, bound)
}

// Stream 触发假流式回调；未自定义时直接把 Generate 返回拆为单帧流输出。
func (f *FakeToolCallingChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	f.mu.Lock()
	streamFn := f.stream
	bound := append([]*schema.ToolInfo(nil), f.tools...)
	f.mu.Unlock()

	if streamFn != nil {
		return streamFn(ctx, input, bound)
	}
	msg, err := f.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	if msg == nil {
		return schema.StreamReaderFromArray([]*schema.Message{}), nil
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}
