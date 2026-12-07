package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"myblogx/conf"
	aipkg "myblogx/internal/ai"
	"myblogx/internal/ai/apptest"
	"myblogx/internal/ai/domain"
	"myblogx/internal/apperr"
)

func newPromptStub(t *testing.T, writeResp func(http.ResponseWriter)) (*httptest.Server, func() string) {
	t.Helper()
	var mu sync.Mutex
	var captured string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal(body, &req) == nil {
			for _, m := range req.Messages {
				if m.Role == "system" {
					mu.Lock()
					captured = m.Content
					mu.Unlock()
				}
			}
		}
		writeResp(w)
	}))
	t.Cleanup(server.Close)
	return server, func() string {
		mu.Lock()
		defer mu.Unlock()
		return captured
	}
}

func sseStub(t *testing.T) (*httptest.Server, func() string) {
	t.Helper()
	return newPromptStub(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "data: %s\n\n", `{"id":"chunk","object":"chat.completion.chunk","created":1,"model":"test-model","choices":[{"index":0,"delta":{"content":"好"},"finish_reason":null}]}`)
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
}

func newPolicyEnvURL(t *testing.T, baseURL string) *apptest.Env {
	t.Helper()
	return apptest.NewEnv(conf.AI{
		Enable: true,
		Active: &conf.AIProvider{
			Vendor: "openai", Model: "test-model",
			Fields: map[string]string{"api_key": "test-key", "base_url": baseURL},
		},
	})
}

func drainAnswer(t *testing.T, env *apptest.Env, question string) error {
	t.Helper()
	content, errs, err := env.Service.StreamAnswer(context.Background(), question, nil)
	if err != nil {
		return err
	}
	for range content {
	}
	var got error
	for streamErr := range errs {
		if streamErr != nil {
			got = streamErr
		}
	}
	return got
}

func TestSearchAnswerTakesVoiceFromConfiguredSkill(t *testing.T) {
	server, prompt := sseStub(t)
	env := newPolicyEnvURL(t, server.URL)
	env.AI.SceneSkills = map[string][]string{aipkg.SceneSearchAnswer: {"jelly-voice"}}
	env.Skills.ByName["jelly-voice"] = domain.SceneSkill{Name: "jelly-voice", Body: "自称「捏捏」，称呼读者用「你」。禁用「作为一个 AI」。", Version: "hash-v1"}

	if err := drainAnswer(t, env, "怎么投稿"); err != nil {
		t.Fatalf("搜索回答失败: %v", err)
	}
	if got := prompt(); !strings.Contains(got, "自称「捏捏」") {
		t.Fatalf("system prompt 缺少 skill 正文: %q", got)
	}
	if len(env.Skills.Calls) != 1 || env.Skills.Calls[0] != "jelly-voice" {
		t.Fatalf("skill 调用异常: %v", env.Skills.Calls)
	}

	env.Skills.ByName["jelly-voice"] = domain.SceneSkill{Name: "jelly-voice", Body: "自称「小助手」，称呼读者用「您」。", Version: "hash-v2"}
	if err := drainAnswer(t, env, "怎么投稿"); err != nil {
		t.Fatalf("改文后搜索回答失败: %v", err)
	}
	if got := prompt(); !strings.Contains(got, "自称「小助手」") {
		t.Fatalf("改文后 system prompt 缺少新口径: %q", got)
	}
}

func TestSearchAnswerPromptVersionComesFromSkillHash(t *testing.T) {
	server, _ := sseStub(t)
	env := newPolicyEnvURL(t, server.URL)
	env.AI.SceneSkills = map[string][]string{aipkg.SceneSearchAnswer: {"jelly-voice"}}
	env.Skills.ByName["jelly-voice"] = domain.SceneSkill{Name: "jelly-voice", Body: "口径正文", Version: "abc123abc123"}

	var reported *aipkg.CallResult
	aipkg.SetCallReporter(func(_ context.Context, res aipkg.CallResult) { reported = &res })
	t.Cleanup(func() { aipkg.SetCallReporter(nil) })

	if err := drainAnswer(t, env, "怎么投稿"); err != nil {
		t.Fatalf("搜索回答失败: %v", err)
	}
	if reported == nil || reported.Meta.Scene != aipkg.SceneSearchAnswer || reported.Meta.PromptVersion != "abc123abc123" {
		t.Fatalf("上报结果异常: %+v", reported)
	}
}

func TestSearchAnswerIsTheOnlySceneReadingPolicy(t *testing.T) {
	server, prompt := sseStub(t)
	env := newPolicyEnvURL(t, server.URL)
	env.AI.SceneSkills = map[string][]string{aipkg.SceneSearchRewrite: {"jelly-voice"}}
	env.Skills.ByName["jelly-voice"] = domain.SceneSkill{Name: "jelly-voice", Body: "只该给改写场景用的口径", Version: "hash-rewrite"}

	if err := drainAnswer(t, env, "怎么投稿"); err != nil {
		t.Fatalf("搜索回答失败: %v", err)
	}
	if len(env.Skills.Calls) != 0 || strings.Contains(prompt(), "只该给改写场景用的口径") {
		t.Fatalf("不应读取其他场景 skill: calls=%v prompt=%q", env.Skills.Calls, prompt())
	}
}

func TestSearchAnswerFailsWhenConfiguredSkillIsMissing(t *testing.T) {
	server, _ := sseStub(t)
	env := newPolicyEnvURL(t, server.URL)
	env.AI.SceneSkills = map[string][]string{aipkg.SceneSearchAnswer: {"no-such-skill"}}
	if err := drainAnswer(t, env, "怎么投稿"); !apperr.IsCode(err, apperr.CodeAIPolicySkillMissing) {
		t.Fatalf("期望 ai.policy_skill_missing，得到 %v", err)
	}
}
