package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"myblogx/internal/ai"
	aiapp "myblogx/internal/ai/app"
	"myblogx/internal/ai/domain"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
)

func newScoringStub(t *testing.T) (string, func() string) {
	t.Helper()
	const content = `{"ai_total_score":78,"total_score":78,"score_level":"常规文章",` +
		`"article_type":"说明文","dimensions":[` +
		`{"name":"clarity","score":80,"reason":""},{"name":"structure","score":78,"reason":""},` +
		`{"name":"completeness","score":76,"reason":""},{"name":"readability","score":79,"reason":""},` +
		`{"name":"persuasiveness","score":72,"reason":""},{"name":"language","score":82,"reason":""}],` +
		`"main_issues":[],"overall_comment":"还行。"}`
	srv, prompt := newPromptStub(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"index": 0, "message": map[string]any{"role": "assistant", "content": content}}},
		})
	})
	return srv.URL, prompt
}

func gateInput() aiapp.GateScoreInput {
	body := strings.Join([]string{
		"最近整理接口层时发现几个反复出现的问题，记下来备查。",
		"第一个问题是返回值形状不一致：同一个模块里有的端点包了一层 envelope，有的直接返回数组。调用方每接一个端点都要先看清它长什么样。",
		"第二个问题是错误码的粒度：所有失败都返回同一个 code，前端只能靠 message 里的中文分支，一旦文案改了就全崩。",
		"第三个问题是分页参数：有的用 page/limit，有的用 offset/count。统一成前者之后，前端列表组件终于可以复用同一份翻页逻辑。",
		"最后留一条经验：接口的边界要在服务端收紧，前端的校验只是提示，不是保障。",
	}, "\n\n")
	return aiapp.GateScoreInput{ArticleID: ctype.NewID(9001), AuthorID: ctype.NewID(7), Title: "接口层的三个反复问题", Content: body}
}

// TestGateScoreInjectsScoringSkill 钉住"评分口径来自配置绑定的 skill 正文"。
func TestGateScoreInjectsScoringSkill(t *testing.T) {
	url, prompt := newScoringStub(t)
	env := newPolicyEnvURL(t, url)
	env.AI.SceneSkills = map[string][]string{ai.SceneScoring: {"scoring"}}
	env.Skills.ByName["scoring"] = domain.SceneSkill{Name: "scoring", Body: "两行祝福语一律不超过 30 分，完整性不超过 20。", Version: "score-v1"}

	result, err := env.Service.ScoreForGate(context.Background(), gateInput())
	if err != nil {
		t.Fatalf("评分失败: %v", err)
	}
	if result.TotalScore == 0 || len(result.Dimensions) != 6 {
		t.Fatalf("评分结果异常: total=%d dims=%d", result.TotalScore, len(result.Dimensions))
	}
	if got := prompt(); !strings.Contains(got, "两行祝福语一律不超过 30 分") {
		t.Fatalf("system prompt 缺少 skill 正文: %q", got)
	}
	if len(env.Skills.Calls) != 1 || env.Skills.Calls[0] != "scoring" {
		t.Fatalf("skill 调用异常: %v", env.Skills.Calls)
	}

	env.Skills.ByName["scoring"] = domain.SceneSkill{Name: "scoring", Body: "新的口径：完整度低于 55 分一律不合格。", Version: "score-v2"}
	if _, err := env.Service.ScoreForGate(context.Background(), gateInput()); err != nil {
		t.Fatalf("改文后评分失败: %v", err)
	}
	if got := prompt(); !strings.Contains(got, "完整度低于 55 分一律不合格") {
		t.Fatalf("改文后 prompt 缺少新口径: %q", got)
	}
}

func TestGateScoreWorksWithoutBoundSkill(t *testing.T) {
	url, prompt := newScoringStub(t)
	env := newPolicyEnvURL(t, url)
	env.AI.SceneSkills = map[string][]string{}

	if _, err := env.Service.ScoreForGate(context.Background(), gateInput()); err != nil {
		t.Fatalf("没绑定 skill 时评分应照常进行: %v", err)
	}
	if len(env.Skills.Calls) != 0 {
		t.Fatalf("没绑定不应读 skill: %v", env.Skills.Calls)
	}
	got := prompt()
	if strings.Contains(got, "本站在意的评分口径") || !strings.Contains(got, "completeness 不得高于 30") {
		t.Fatalf("未绑定 skill 的 prompt 不符合预期: %q", got)
	}
}

func TestGateScoreFailsWhenBoundSkillIsMissing(t *testing.T) {
	url, _ := newScoringStub(t)
	env := newPolicyEnvURL(t, url)
	env.AI.SceneSkills = map[string][]string{ai.SceneScoring: {"no-such-skill"}}
	if _, err := env.Service.ScoreForGate(context.Background(), gateInput()); !apperr.IsCode(err, apperr.CodeAIPolicySkillMissing) {
		t.Fatalf("期望 ai.policy_skill_missing，得到 %v", err)
	}
}
