package app

import (
	"strings"
	"testing"

	"myblogx/conf"
	"myblogx/internal/apperr"
)

func TestNormalizeAndValidateAI_QuickPromptsAndEnabledClientActions(t *testing.T) {
	current := conf.AI{
		Enable:            true,
		AssistantEnabled:  true,
		MaxConcurrentRuns: 20,
		QuickPrompts:      []string{"原问句"},
		Agent: conf.AIAgentConfig{
			ExploreEnabled:       true,
			CompanionEnabled:     true,
			FAQEnabled:           true,
			ClientActionsEnabled: true,
			EnabledTools:         conf.AllAIAgentTools(),
			EnabledClientActions: conf.AllAIAgentClientActions(),
			MaxToolSteps:         3,
		},
	}

	t.Run("valid quick_prompts and enabled_client_actions", func(t *testing.T) {
		incoming := current
		incoming.QuickPrompts = []string{"  问题 1  ", "", "问题 2"}
		incoming.Agent.EnabledClientActions = []string{
			conf.AIAgentActionNavigatePage,
			conf.AIAgentActionSetTheme,
			conf.AIAgentActionNavigatePage,
		}
		got, err := normalizeAndValidateAI(current, incoming, nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if len(got.QuickPrompts) != 2 || got.QuickPrompts[0] != "问题 1" || got.QuickPrompts[1] != "问题 2" {
			t.Fatalf("QuickPrompts=%v", got.QuickPrompts)
		}
		if len(got.Agent.EnabledClientActions) != 2 {
			t.Fatalf("EnabledClientActions=%v", got.Agent.EnabledClientActions)
		}
	})

	t.Run("reject more than 6 quick_prompts", func(t *testing.T) {
		incoming := current
		incoming.QuickPrompts = []string{"1", "2", "3", "4", "5", "6", "7"}
		_, err := normalizeAndValidateAI(current, incoming, nil)
		if !apperr.IsCode(err, apperr.CodeSiteAIAgentInvalid) {
			t.Fatalf("expected CodeSiteAIAgentInvalid, got %v", err)
		}
	})

	t.Run("reject quick_prompt over 60 runes", func(t *testing.T) {
		incoming := current
		incoming.QuickPrompts = []string{strings.Repeat("字", 61)}
		_, err := normalizeAndValidateAI(current, incoming, nil)
		if !apperr.IsCode(err, apperr.CodeSiteAIAgentInvalid) {
			t.Fatalf("expected CodeSiteAIAgentInvalid, got %v", err)
		}
	})

	t.Run("reject unknown client action", func(t *testing.T) {
		incoming := current
		incoming.Agent.EnabledClientActions = []string{"eval_js"}
		_, err := normalizeAndValidateAI(current, incoming, nil)
		if !apperr.IsCode(err, apperr.CodeSiteAIAgentInvalid) {
			t.Fatalf("expected CodeSiteAIAgentInvalid, got %v", err)
		}
	})

	t.Run("nil quick_prompts preserves current while empty slice clears", func(t *testing.T) {
		incomingNil := current
		incomingNil.QuickPrompts = nil
		gotNil, err := normalizeAndValidateAI(current, incomingNil, nil)
		if err != nil || len(gotNil.QuickPrompts) != 1 || gotNil.QuickPrompts[0] != "原问句" {
			t.Fatalf("nil QuickPrompts should preserve current, got=%v err=%v", gotNil.QuickPrompts, err)
		}

		incomingEmpty := current
		incomingEmpty.QuickPrompts = []string{}
		gotEmpty, err := normalizeAndValidateAI(current, incomingEmpty, nil)
		if err != nil || len(gotEmpty.QuickPrompts) != 0 {
			t.Fatalf("empty QuickPrompts should clear, got=%v err=%v", gotEmpty.QuickPrompts, err)
		}
	})
}
