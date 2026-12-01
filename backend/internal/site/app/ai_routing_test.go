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
