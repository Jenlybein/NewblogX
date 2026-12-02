package app_test

import (
	"testing"

	"myblogx/conf"
	"myblogx/internal/apperr"
	sitecfg "myblogx/internal/platform/config"
)

func TestAdminAI_NormalizesDefaultProfileAndRoutes(t *testing.T) {
	env := newEnv()
	got := env.Service.AdminAI()
	if _, ok := got.Profiles[conf.AIProfileDefaultKey]; !ok {
		t.Fatalf("AdminAI 应补齐内置 default 档位: %+v", got.Profiles)
	}
	if got.SceneRoutes == nil {
		t.Fatal("AdminAI 返回的 SceneRoutes 不应为 nil")
	}
	if got.MaxConcurrentRuns != sitecfg.DefaultAIMaxConcurrentRuns {
		t.Fatalf("MaxConcurrentRuns = %d，期望默认 %d", got.MaxConcurrentRuns, sitecfg.DefaultAIMaxConcurrentRuns)
	}
}

func TestUpdateAI_ProfilesAndSceneRoutesRoundTrip(t *testing.T) {
	env := newEnv()
	env.Service.SetAIProviderChecker(func(id string) bool {
		return id == "1001" || id == "1002" || id == "1003"
	})

	in := conf.AI{
		Enable:            true,
		AssistantEnabled:  true,
		MaxConcurrentRuns: 30,
		Profiles: map[string]conf.AIProfile{
			"default": {
				Label:              "默认主力",
				ProviderID:         "1001",
				FallbackProviderID: "1002",
				Temperature:        0.7,
				Effort:             conf.AIEffortMedium,
			},
			"fast": {
				Label:       "轻量高速",
				ProviderID:  "1003",
				Temperature: 0.3,
				Effort:      conf.AIEffortOff,
			},
		},
		SceneRoutes: map[string]string{
			"overwrite":      "fast",
			"search_rewrite": "fast",
			"scoring":        "default",
		},
	}

	if err := env.Service.UpdateAI(in); err != nil {
		t.Fatalf("保存合法三层路由配置失败: %v", err)
	}

	got := env.Service.AdminAI()
	if got.MaxConcurrentRuns != 30 {
		t.Fatalf("MaxConcurrentRuns = %d，期望 30", got.MaxConcurrentRuns)
	}
	if got.Profiles["default"].ProviderID != "1001" || got.Profiles["default"].FallbackProviderID != "1002" {
		t.Fatalf("default 档位未持久化: %+v", got.Profiles["default"])
	}
	if got.Profiles["fast"].ProviderID != "1003" || got.Profiles["fast"].Effort != conf.AIEffortOff {
		t.Fatalf("fast 档位未持久化: %+v", got.Profiles["fast"])
	}
	if got.SceneRoutes["overwrite"] != "fast" || got.SceneRoutes["search_rewrite"] != "fast" {
		t.Fatalf("scene_routes 未持久化: %+v", got.SceneRoutes)
	}
}

func TestUpdateAI_RejectsDeletingDefaultProfile(t *testing.T) {
	env := newEnv()
	// 传非空 map 但去掉 default → 必须拒绝
	err := env.Service.UpdateAI(conf.AI{
		Profiles: map[string]conf.AIProfile{
			"fast": {Label: "高速", ProviderID: "1001", Temperature: 0.3},
		},
	})
	if !apperr.IsCode(err, apperr.CodeSiteAIProfileInvalid) {
		t.Fatalf("删除 default 档位应报 CodeSiteAIProfileInvalid，得到 %v", err)
	}

	// 传空 map（{}）→ 同样试图清空 default，必须拒绝
	err = env.Service.UpdateAI(conf.AI{
		Profiles: map[string]conf.AIProfile{},
	})
	if !apperr.IsCode(err, apperr.CodeSiteAIProfileInvalid) {
		t.Fatalf("清空 profiles 应报 CodeSiteAIProfileInvalid，得到 %v", err)
	}
}

func TestUpdateAI_ValidatesProfileFieldsAndProviderExistence(t *testing.T) {
	env := newEnv()
	env.Service.SetAIProviderChecker(func(id string) bool {
		return id == "1001" || id == "1002"
	})

	cases := []struct {
		name string
		ai   conf.AI
		code apperr.Code
	}{
		{
			name: "非法档位键名",
			ai: conf.AI{
				Profiles: map[string]conf.AIProfile{
					"default":  {Label: "默认", ProviderID: "1001"},
					"Bad Key!": {Label: "非法", ProviderID: "1002"},
				},
			},
			code: apperr.CodeSiteAIProfileInvalid,
		},
		{
			name: "自定义档位缺少主模型",
			ai: conf.AI{
				Profiles: map[string]conf.AIProfile{
					"default": {Label: "默认"},
					"fast":    {Label: "高速", ProviderID: ""},
				},
			},
			code: apperr.CodeSiteAIProfileInvalid,
		},
		{
			name: "温度越界",
			ai: conf.AI{
				Profiles: map[string]conf.AIProfile{
					"default": {Label: "默认", ProviderID: "1001", Temperature: 2.5},
				},
			},
			code: apperr.CodeSiteAIProfileInvalid,
		},
		{
			name: "非法思考深度",
			ai: conf.AI{
				Profiles: map[string]conf.AIProfile{
					"default": {Label: "默认", ProviderID: "1001", Effort: "ultra"},
				},
			},
			code: apperr.CodeSiteAIProfileInvalid,
		},
		{
			name: "主备模型相同",
			ai: conf.AI{
				Profiles: map[string]conf.AIProfile{
					"default": {Label: "默认", ProviderID: "1001", FallbackProviderID: "1001"},
				},
			},
			code: apperr.CodeSiteAIProfileInvalid,
		},
		{
			name: "主模型不存在",
			ai: conf.AI{
				Profiles: map[string]conf.AIProfile{
					"default": {Label: "默认", ProviderID: "9999"},
				},
			},
			code: apperr.CodeSiteAIProfileInvalid,
		},
		{
			name: "备用模型不存在",
			ai: conf.AI{
				Profiles: map[string]conf.AIProfile{
					"default": {Label: "默认", ProviderID: "1001", FallbackProviderID: "9999"},
				},
			},
			code: apperr.CodeSiteAIProfileInvalid,
		},
		{
			name: "并发上限越界",
			ai: conf.AI{
				MaxConcurrentRuns: sitecfg.MaxAIMaxConcurrentRuns + 1,
				Profiles: map[string]conf.AIProfile{
					"default": {Label: "默认", ProviderID: "1001"},
				},
			},
			code: apperr.CodeSiteAIMaxConcurrentInvalid,
		},
		{
			name: "未知场景路由指向不存在档位",
			ai: conf.AI{
				Profiles: map[string]conf.AIProfile{
					"default": {Label: "默认", ProviderID: "1001"},
				},
				SceneRoutes: map[string]string{
					"overwrite": "never_existed",
				},
			},
			code: apperr.CodeSiteAIRouteInvalid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := env.Service.UpdateAI(tc.ai)
			if !apperr.IsCode(err, tc.code) {
				t.Fatalf("期望错误码 %s，得到 %v", tc.code, err)
			}
		})
	}
}

func TestUpdateAI_DeletingCustomProfileFallsBackSceneRoutesToDefault(t *testing.T) {
	env := newEnv()
	env.Service.SetAIProviderChecker(func(id string) bool {
		return id == "1001" || id == "1002"
	})

	// 先写入 default + fast，并将 overwrite / search_rewrite 绑定到 fast。
	initial := conf.AI{
		Enable: true,
		Profiles: map[string]conf.AIProfile{
			"default": {Label: "默认", ProviderID: "1001", Temperature: 0.7},
			"fast":    {Label: "高速", ProviderID: "1002", Temperature: 0.3, Effort: conf.AIEffortOff},
		},
		SceneRoutes: map[string]string{
			"overwrite":      "fast",
			"search_rewrite": "fast",
		},
	}
	if err := env.Service.UpdateAI(initial); err != nil {
		t.Fatalf("初始化配置失败: %v", err)
	}

	// 删除 fast 档位，即使请求体里 scene_routes 还残留 fast，也必须安全清理回落到 default。
	deleted := conf.AI{
		Enable: true,
		Profiles: map[string]conf.AIProfile{
			"default": {Label: "默认", ProviderID: "1001", Temperature: 0.7},
		},
		SceneRoutes: map[string]string{
			"overwrite":      "fast",
			"search_rewrite": "fast",
		},
	}
	if err := env.Service.UpdateAI(deleted); err != nil {
		t.Fatalf("删除自定义档位应成功并自动回落路由，得到 %v", err)
	}

	got := env.Service.AdminAI()
	if _, exists := got.Profiles["fast"]; exists {
		t.Fatalf("fast 档位应已删除: %+v", got.Profiles)
	}
	for _, scene := range []string{"overwrite", "search_rewrite"} {
		if target := got.SceneRoutes[scene]; target != "" && target != conf.AIProfileDefaultKey {
			t.Fatalf("场景 %s 应已回落 default，实际仍指向 %q", scene, target)
		}
	}
}

func TestUpdateAI_AgentConfigRoundTripAndValidation(t *testing.T) {
	env := newEnv()

	got := env.Service.AdminAI()
	if got.Agent.MaxToolSteps != sitecfg.DefaultAIAgentMaxToolSteps {
		t.Fatalf("AdminAI 默认 MaxToolSteps = %d，期望 %d", got.Agent.MaxToolSteps, sitecfg.DefaultAIAgentMaxToolSteps)
	}
	if got.Agent.EnabledTools == nil {
		t.Fatal("AdminAI 返回的 Agent.EnabledTools 不应为 nil")
	}

	valid := conf.AI{
		Enable:           true,
		AssistantEnabled: true,
		Agent: conf.AIAgentConfig{
			ExploreEnabled:       true,
			CompanionEnabled:     false,
			FAQEnabled:           true,
			ClientActionsEnabled: false,
			EnabledTools: []string{
				conf.AIAgentToolSearchArticles,
				conf.AIAgentToolListTags,
				conf.AIAgentToolSearchArticles, // 重复项应自动去重
			},
			MaxToolSteps: 4,
			SiteFAQ:      "投稿请在写作工作台提交，系统审核通过后即可公开展示。",
		},
	}
	if err := env.Service.UpdateAI(valid); err != nil {
		t.Fatalf("保存合法 ai.agent 配置失败: %v", err)
	}
	got = env.Service.AdminAI()
	if !got.Agent.ExploreEnabled || got.Agent.CompanionEnabled || !got.Agent.FAQEnabled || got.Agent.ClientActionsEnabled {
		t.Fatalf("能力开关未持久化: %+v", got.Agent)
	}
	if got.Agent.MaxToolSteps != 4 {
		t.Fatalf("MaxToolSteps = %d，期望 4", got.Agent.MaxToolSteps)
	}
	if len(got.Agent.EnabledTools) != 2 || got.Agent.EnabledTools[0] != conf.AIAgentToolSearchArticles || got.Agent.EnabledTools[1] != conf.AIAgentToolListTags {
		t.Fatalf("EnabledTools 未去重或未持久化: %+v", got.Agent.EnabledTools)
	}
	if got.Agent.SiteFAQ != valid.Agent.SiteFAQ {
		t.Fatalf("SiteFAQ = %q，期望 %q", got.Agent.SiteFAQ, valid.Agent.SiteFAQ)
	}

	// 允许管理员显式关闭全部开关并清空全部工具（非 nil 空切片）
	allOff := conf.AI{
		Enable: true,
		Agent: conf.AIAgentConfig{
			ExploreEnabled:       false,
			CompanionEnabled:     false,
			FAQEnabled:           false,
			ClientActionsEnabled: false,
			EnabledTools:         []string{},
			MaxToolSteps:         1,
			SiteFAQ:              "",
		},
	}
	if err := env.Service.UpdateAI(allOff); err != nil {
		t.Fatalf("全关且清空工具应合法，得到 %v", err)
	}
	got = env.Service.AdminAI()
	if got.Agent.ExploreEnabled || got.Agent.FAQEnabled || len(got.Agent.EnabledTools) != 0 || got.Agent.MaxToolSteps != 1 {
		t.Fatalf("全关状态未正确落库: %+v", got.Agent)
	}

	// 非法配置必须被 CodeSiteAIAgentInvalid 拒绝
	tooLongFAQ := make([]rune, sitecfg.MaxAIAgentSiteFAQLen+1)
	for i := range tooLongFAQ {
		tooLongFAQ[i] = '答'
	}
	badCases := []struct {
		name  string
		agent conf.AIAgentConfig
	}{
		{
			name: "最大步数超过硬上限 5",
			agent: conf.AIAgentConfig{
				EnabledTools: []string{conf.AIAgentToolSearchArticles},
				MaxToolSteps: 6,
			},
		},
		{
			name: "最大步数为负数",
			agent: conf.AIAgentConfig{
				EnabledTools: []string{conf.AIAgentToolSearchArticles},
				MaxToolSteps: -1,
			},
		},
		{
			name: "显式提交 agent 但最大步数为 0",
			agent: conf.AIAgentConfig{
				EnabledTools: []string{},
				MaxToolSteps: 0,
			},
		},
		{
			name: "未知工具名",
			agent: conf.AIAgentConfig{
				EnabledTools: []string{"delete_everything"},
				MaxToolSteps: 3,
			},
		},
		{
			name: "FAQ 超出最大长度",
			agent: conf.AIAgentConfig{
				EnabledTools: []string{},
				MaxToolSteps: 3,
				SiteFAQ:      string(tooLongFAQ),
			},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			err := env.Service.UpdateAI(conf.AI{Enable: true, Agent: tc.agent})
			if !apperr.IsCode(err, apperr.CodeSiteAIAgentInvalid) {
				t.Fatalf("期望 CodeSiteAIAgentInvalid，得到 %v", err)
			}
		})
	}
}

func TestUpdateAI_DOMAgentConfigRoundTripAndValidation(t *testing.T) {
	env := newEnv()

	got := env.Service.AdminAI()
	if got.Agent.DOMAgentScope != sitecfg.DefaultDOMAgentScope {
		t.Fatalf("默认 DOMAgentScope = %q，期望 %q", got.Agent.DOMAgentScope, sitecfg.DefaultDOMAgentScope)
	}
	if got.Agent.DOMMaxConcurrentRuns != sitecfg.DefaultDOMMaxConcurrentRuns ||
		got.Agent.DOMAdminMaxSteps != sitecfg.DefaultDOMAdminMaxSteps ||
		got.Agent.DOMUserMaxSteps != sitecfg.DefaultDOMUserMaxSteps ||
		got.Agent.DOMDailyUserLimit != sitecfg.DefaultDOMDailyUserLimit {
		t.Fatalf("默认 DOM 参数异常: %+v", got.Agent)
	}

	// 合法更新：切换到 authenticated_users，并将普通用户每日额度设为 0（不限）。
	in := conf.AI{
		Enable:           true,
		AssistantEnabled: true,
		Agent: conf.AIAgentConfig{
			ExploreEnabled:       true,
			CompanionEnabled:     true,
			FAQEnabled:           true,
			ClientActionsEnabled: true,
			EnabledTools:         []string{conf.AIAgentToolSearchArticles},
			EnabledClientActions: []string{conf.AIAgentActionNavigatePage},
			MaxToolSteps:         3,
			DOMAgentScope:        conf.DOMAgentScopeAuthenticatedUsers,
			DOMMaxConcurrentRuns: 12,
			DOMAdminMaxSteps:     10,
			DOMUserMaxSteps:      5,
			DOMDailyUserLimit:    0,
		},
	}
	if err := env.Service.UpdateAI(in); err != nil {
		t.Fatalf("保存合法 DOM 配置失败: %v", err)
	}
	got = env.Service.AdminAI()
	if got.Agent.DOMAgentScope != conf.DOMAgentScopeAuthenticatedUsers ||
		got.Agent.DOMMaxConcurrentRuns != 12 ||
		got.Agent.DOMAdminMaxSteps != 10 ||
		got.Agent.DOMUserMaxSteps != 5 ||
		got.Agent.DOMDailyUserLimit != 0 {
		t.Fatalf("DOM 配置未正确持久化: %+v", got.Agent)
	}

	// 旧调用方仅改其它字段时（省略 dom_* 零值）应保留现值而非清空。
	legacy := conf.AI{
		Enable:           true,
		AssistantEnabled: true,
		Agent: conf.AIAgentConfig{
			ExploreEnabled: true,
			EnabledTools:   []string{conf.AIAgentToolSearchArticles},
			MaxToolSteps:   4,
		},
	}
	if err := env.Service.UpdateAI(legacy); err != nil {
		t.Fatalf("旧格式更新失败: %v", err)
	}
	got = env.Service.AdminAI()
	if got.Agent.DOMAgentScope != conf.DOMAgentScopeAuthenticatedUsers || got.Agent.DOMMaxConcurrentRuns != 12 {
		t.Fatalf("旧格式更新不应覆盖已有 DOM 配置: %+v", got.Agent)
	}

	// 越界与非法范围必须拒绝。
	badCases := []struct {
		name  string
		agent conf.AIAgentConfig
	}{
		{
			name: "非法范围 anonymous",
			agent: conf.AIAgentConfig{
				EnabledTools:  []string{},
				MaxToolSteps:  3,
				DOMAgentScope: "anonymous",
			},
		},
		{
			name: "DOM 并发超过 50",
			agent: conf.AIAgentConfig{
				EnabledTools:         []string{},
				MaxToolSteps:         3,
				DOMAgentScope:        conf.DOMAgentScopeAdminOnly,
				DOMMaxConcurrentRuns: 51,
			},
		},
		{
			name: "站长最大步数超过 12",
			agent: conf.AIAgentConfig{
				EnabledTools:     []string{},
				MaxToolSteps:     3,
				DOMAgentScope:    conf.DOMAgentScopeAdminOnly,
				DOMAdminMaxSteps: 13,
			},
		},
		{
			name: "普通用户最大步数超过 6",
			agent: conf.AIAgentConfig{
				EnabledTools:    []string{},
				MaxToolSteps:    3,
				DOMAgentScope:   conf.DOMAgentScopeAuthenticatedUsers,
				DOMUserMaxSteps: 7,
			},
		},
		{
			name: "普通用户每日上限为负",
			agent: conf.AIAgentConfig{
				EnabledTools:      []string{},
				MaxToolSteps:      3,
				DOMAgentScope:     conf.DOMAgentScopeAuthenticatedUsers,
				DOMDailyUserLimit: -1,
			},
		},
		{
			name: "未知页面操作能力项",
			agent: conf.AIAgentConfig{
				EnabledTools:      []string{},
				MaxToolSteps:      3,
				DOMAgentScope:     conf.DOMAgentScopeAdminOnly,
				DOMAllowedActions: []string{"edit_profile"},
			},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			err := env.Service.UpdateAI(conf.AI{Enable: true, Agent: tc.agent})
			if !apperr.IsCode(err, apperr.CodeSiteAIAgentInvalid) {
				t.Fatalf("期望 CodeSiteAIAgentInvalid，得到 %v", err)
			}
		})
	}
}
