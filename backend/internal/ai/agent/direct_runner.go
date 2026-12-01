package agent

import (
	"context"
	"strings"

	"myblogx/conf"
	"myblogx/internal/ai"
	"myblogx/internal/ai/domain"
	"myblogx/internal/apperr"
)

const (
	defaultDirectSystemPrompt = "你是站内 AI 助手，请用简洁、准确、友好的中文回答用户问题，支持 Markdown 排版。"
	maxHistoryMessages        = 20
	defaultMaxInputChars      = 12000
)

// DirectRunner 是 T2 Tracer Bullet 的直答执行器：直接走 T1 的三层模型路由（agent_chat 场景）流式作答。
// T3/T4 会在此 Runner 接口之上叠加伴读上下文装配与 eino Graph 工具编排。
type DirectRunner struct {
	sceneSkills domain.SceneSkillReader
}

var _ Runner = (*DirectRunner)(nil)

// NewDirectRunner 构造直答执行器；sceneSkills 为 nil 时仅使用内置默认系统提示。
func NewDirectRunner(sceneSkills domain.SceneSkillReader) *DirectRunner {
	return &DirectRunner{sceneSkills: sceneSkills}
}

// Run 装配稳定系统前缀 + 裁剪后的对话历史，调用 ai.ChatStream 流式输出到 Emitter。
func (r *DirectRunner) Run(ctx context.Context, aiConf conf.AI, req RunRequest, emit Emitter) error {
	systemPrompt, version := r.resolveSystemPrompt(aiConf)
	if version != "" {
		ctx = ai.WithCallMeta(ctx, ai.CallMeta{PromptVersion: version})
	}

	llmMessages := buildDirectMessages(systemPrompt, req.Messages, aiConf.MaxInputChars)
	contentChan, errChan := ai.ChatStream(ctx, aiConf, llmMessages)

	var gotAny bool
	for contentChan != nil || errChan != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case chunk, ok := <-contentChan:
			if !ok {
				contentChan = nil
				continue
			}
			if chunk == "" {
				continue
			}
			gotAny = true
			if err := emit.EmitDelta(ctx, chunk); err != nil {
				return err
			}
		case streamErr, ok := <-errChan:
			if !ok {
				errChan = nil
				continue
			}
			if streamErr != nil {
				return streamErr
			}
		}
	}

	if !gotAny {
		return apperr.New(apperr.CodeAIEmptyResponse)
	}
	return nil
}

func (r *DirectRunner) resolveSystemPrompt(aiConf conf.AI) (string, string) {
	if r.sceneSkills != nil {
		if names := aiConf.SceneSkills[ai.SceneAgentChat]; len(names) > 0 {
			bodies := make([]string, 0, len(names))
			versions := make([]string, 0, len(names))
			for _, raw := range names {
				name := strings.TrimSpace(raw)
				if name == "" {
					continue
				}
				skill, err := r.sceneSkills.ReadSceneSkill(name)
				if err != nil {
					continue
				}
				if body := strings.TrimSpace(skill.Body); body != "" {
					bodies = append(bodies, body)
				}
				if v := strings.TrimSpace(skill.Version); v != "" {
					versions = append(versions, v)
				}
			}
			if len(bodies) > 0 {
				return strings.Join(bodies, "\n\n"), strings.Join(versions, "+")
			}
		}
	}

	var parts []string
	parts = append(parts, defaultDirectSystemPrompt)
	if nick := strings.TrimSpace(aiConf.Nickname); nick != "" {
		parts = append(parts, "你的名字是："+nick+"。")
	}
	if abs := strings.TrimSpace(aiConf.Abstract); abs != "" {
		parts = append(parts, "站点简介："+abs)
	}
	return strings.Join(parts, "\n"), ""
}

func buildDirectMessages(systemPrompt string, history []Message, maxInputChars int) []ai.Message {
	budget := maxInputChars
	if budget <= 0 || budget > defaultMaxInputChars {
		budget = defaultMaxInputChars
	}

	// 只保留最近 maxHistoryMessages 条，按预算从尾部向前截断（保证最新一轮提问一定保留）。
	trimmed := history
	if len(trimmed) > maxHistoryMessages {
		trimmed = trimmed[len(trimmed)-maxHistoryMessages:]
	}

	kept := make([]ai.Message, 0, len(trimmed))
	used := 0
	for i := len(trimmed) - 1; i >= 0; i-- {
		msg := trimmed[i]
		runes := []rune(msg.Content)
		if used+len(runes) > budget {
			if len(kept) == 0 {
				// 至少保留最新提问的前 budget 字符。
				kept = append(kept, ai.Message{
					Role:    msg.Role,
					Content: string(runes[:budget]),
				})
			}
			break
		}
		used += len(runes)
		kept = append(kept, ai.Message{Role: msg.Role, Content: msg.Content})
	}

	// 翻转回正序，并在头部放字节级稳定的 system prompt。
	out := make([]ai.Message, 0, len(kept)+1)
	out = append(out, ai.Message{Role: "system", Content: systemPrompt})
	for i := len(kept) - 1; i >= 0; i-- {
		out = append(out, kept[i])
	}
	return out
}
