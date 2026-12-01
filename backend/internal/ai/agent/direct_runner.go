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

// DirectRunner 是智能体基础执行器：支持全站直答（agent_chat）与阅读页伴读（article_companion），
// 严格通过 PromptBuilder 保持 KV Cache 字节级稳定前缀并调用 T1 三层模型路由流式作答。
type DirectRunner struct {
	sceneSkills   domain.SceneSkillReader
	articleReader PublicArticleReader
	promptBuilder *PromptBuilder
}

var _ Runner = (*DirectRunner)(nil)

// NewDirectRunner 构造执行器；sceneSkills 为 nil 时仅使用内置默认系统提示。
func NewDirectRunner(sceneSkills domain.SceneSkillReader) *DirectRunner {
	return &DirectRunner{
		sceneSkills:   sceneSkills,
		promptBuilder: NewPromptBuilder(),
	}
}

// WithArticleReader 注入公开文章伴读加载器（经 singleflight + 短缓存包装）。
func (r *DirectRunner) WithArticleReader(reader PublicArticleReader) *DirectRunner {
	r.articleReader = reader
	return r
}

// Run 装配稳定系统前缀 + 公开文章资料区（伴读态） + 整对滑窗历史 + 本轮提问，调用 ai.ChatStream 流式输出。
func (r *DirectRunner) Run(ctx context.Context, aiConf conf.AI, req RunRequest, emit Emitter) error {
	var referenceBlock string
	scene := req.ResolveScene()

	if req.IsArticleCompanion() {
		if r.articleReader == nil {
			return apperr.New(apperr.CodeAIArticleUnavailable)
		}
		article, err := r.articleReader.ReadPublicArticle(ctx, *req.PageContext.ArticleID)
		if err != nil {
			return err
		}
		referenceBlock = FormatArticleContextBlock(article, DefaultMaxArticleContentRunes)
	}

	systemPrompt, version := r.resolveSystemPrompt(aiConf, scene)
	patch := ai.CallMeta{Scene: scene}
	if version != "" {
		patch.PromptVersion = version
	}
	ctx = ai.WithCallMeta(ctx, patch)

	builder := r.promptBuilder
	if builder == nil {
		builder = NewPromptBuilder()
	}
	built := builder.Build(PromptInput{
		SystemPrompt:       systemPrompt,
		ReferenceBlock:     referenceBlock,
		Messages:           req.Messages,
		SelectedText:       req.PageContext.SelectedText,
		IntentHint:         req.IntentHint,
		HistoryMaxRunes:    aiConf.MaxInputChars,
		MaxHistoryMessages: maxHistoryMessages,
	})

	contentChan, errChan := ai.ChatStream(ctx, aiConf, built.Messages)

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

func (r *DirectRunner) resolveSystemPrompt(aiConf conf.AI, scene string) (string, string) {
	if r.sceneSkills != nil {
		skillScenes := []string{scene}
		if scene == ai.SceneArticleCompanion {
			skillScenes = append(skillScenes, ai.SceneAgentChat)
		}
		for _, sc := range skillScenes {
			if names := aiConf.SceneSkills[sc]; len(names) > 0 {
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
					prompt := strings.Join(bodies, "\n\n")
					if scene == ai.SceneArticleCompanion && !strings.Contains(prompt, "<article_context>") {
						prompt = prompt + "\n\n" + articleAntiInjectionRule
					}
					return prompt, strings.Join(versions, "+")
				}
			}
		}
	}

	if scene == ai.SceneArticleCompanion {
		return DefaultArticleCompanionSystemPrompt(aiConf.Nickname, aiConf.Abstract), ""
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
