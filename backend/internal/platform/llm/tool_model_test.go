package llm

import (
	"context"
	"io"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func TestFactory_ToolCallingChatModelCachesAndDerivesNonMutating(t *testing.T) {
	buildCount := 0
	base := NewFakeToolCallingChatModel(FakeToolModelFunc(
		func(_ context.Context, _ []*schema.Message, bound []*schema.ToolInfo) (*schema.Message, error) {
			if len(bound) == 0 {
				return &schema.Message{Role: schema.Assistant, Content: "no-tools"}, nil
			}
			return &schema.Message{Role: schema.Assistant, Content: "tool:" + bound[0].Name}, nil
		},
	))

	factory := NewTestFactory(func(_ context.Context, _ ProviderSpec) (model.BaseChatModel, error) {
		buildCount++
		return base, nil
	})

	spec := validSpec()
	cm1, err := factory.ToolCallingChatModel(context.Background(), spec)
	if err != nil {
		t.Fatalf("第一次获取 ToolCallingChatModel 失败: %v", err)
	}
	cm2, err := factory.ToolCallingChatModel(context.Background(), spec)
	if err != nil {
		t.Fatalf("第二次获取 ToolCallingChatModel 失败: %v", err)
	}
	if buildCount != 1 {
		t.Fatalf("Factory 应复用缓存，buildCount = %d, want 1", buildCount)
	}
	if cm1 != cm2 {
		t.Fatal("同指纹应返回同一缓存实例")
	}

	derived, err := cm1.WithTools([]*schema.ToolInfo{{Name: "search_articles"}})
	if err != nil {
		t.Fatalf("WithTools 失败: %v", err)
	}

	// 验证 WithTools 不污染原实例
	plainResp, err := cm1.Generate(context.Background(), []*schema.Message{schema.UserMessage("hi")})
	if err != nil {
		t.Fatalf("原实例 Generate 失败: %v", err)
	}
	if plainResp.Content != "no-tools" {
		t.Fatalf("原实例不应被绑定工具污染，得到 %q", plainResp.Content)
	}

	toolResp, err := derived.Generate(context.Background(), []*schema.Message{schema.UserMessage("hi")})
	if err != nil {
		t.Fatalf("派生实例 Generate 失败: %v", err)
	}
	if toolResp.Content != "tool:search_articles" {
		t.Fatalf("派生实例应携带绑定工具，得到 %q", toolResp.Content)
	}

	// 验证 Stream 默认可按块流出
	sr, err := derived.Stream(context.Background(), []*schema.Message{schema.UserMessage("hi")})
	if err != nil {
		t.Fatalf("派生实例 Stream 失败: %v", err)
	}
	defer sr.Close()
	var combined string
	for {
		chunk, recvErr := sr.Recv()
		if recvErr == io.EOF {
			break
		}
		if recvErr != nil {
			t.Fatalf("Stream Recv 失败: %v", recvErr)
		}
		combined += chunk.Content
	}
	if combined != "tool:search_articles" {
		t.Fatalf("Stream 内容 = %q, want tool:search_articles", combined)
	}
}
