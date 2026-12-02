package app

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"myblogx/conf"
	"myblogx/internal/apperr"
	"myblogx/internal/platform/config"
)

var profileKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// defaultAIProfile 返回内置 default 档位的兜底值。
func defaultAIProfile(baseTemp float64) conf.AIProfile {
	temp := baseTemp
	if temp <= 0 || temp > 2 {
		temp = 0.7
	}
	return conf.AIProfile{
		Label:       "默认主力",
		Temperature: temp,
	}
}

// normalizeAdminAI 保证管理端读取的 AI 配置总带内置 default 档位、非空路由 map 与合法并发上限。
func normalizeAdminAI(ai conf.AI) conf.AI {
	if ai.Profiles == nil {
		ai.Profiles = map[string]conf.AIProfile{}
	}
	if _, ok := ai.Profiles[conf.AIProfileDefaultKey]; !ok {
		ai.Profiles[conf.AIProfileDefaultKey] = defaultAIProfile(ai.Temperature)
	}
	if ai.SceneRoutes == nil {
		ai.SceneRoutes = map[string]string{}
	}
	ai.MaxConcurrentRuns = config.NormalizeAIMaxConcurrentRuns(ai.MaxConcurrentRuns)
	ai.Agent = config.NormalizeAIAgentConfig(ai.Agent)
	ai.QuickPrompts = config.NormalizeAIQuickPrompts(ai.QuickPrompts)
	return ai
}

// normalizeAndValidateAI 校验并归一化 AI 配置段（每日额度、并发上限、快捷问句、模型档位、场景路由与智能体配置）。
func normalizeAndValidateAI(current, incoming conf.AI, providerExists func(string) bool) (conf.AI, error) {
	if err := validateAIDailyLimits(incoming.DailyLimits); err != nil {
		return conf.AI{}, err
	}
	maxRuns, err := normalizeAIMaxConcurrentRuns(current.MaxConcurrentRuns, incoming.MaxConcurrentRuns)
	if err != nil {
		return conf.AI{}, err
	}

	quickPrompts, err := normalizeAIQuickPrompts(current.QuickPrompts, incoming.QuickPrompts)
	if err != nil {
		return conf.AI{}, err
	}

	profiles, err := normalizeAIProfiles(current, incoming, providerExists)
	if err != nil {
		return conf.AI{}, err
	}

	routes, err := normalizeAISceneRoutes(current.Profiles, profiles, incoming.SceneRoutes)
	if err != nil {
		return conf.AI{}, err
	}

	agentCfg, err := normalizeAIAgent(current.Agent, incoming.Agent)
	if err != nil {
		return conf.AI{}, err
	}

	out := incoming
	out.MaxConcurrentRuns = maxRuns
	out.QuickPrompts = quickPrompts
	out.Profiles = profiles
	out.SceneRoutes = routes
	out.Agent = agentCfg
	return out, nil
}

func normalizeAIQuickPrompts(current, incoming []string) ([]string, error) {
	if incoming == nil {
		return config.NormalizeAIQuickPrompts(current), nil
	}
	cleaned := make([]string, 0, len(incoming))
	for _, raw := range incoming {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if utf8.RuneCountInString(item) > config.MaxAIQuickPromptLen {
			return nil, apperr.NewWithMessage(
				apperr.CodeSiteAIAgentInvalid,
				fmt.Sprintf("单条快捷问句不能超过 %d 字", config.MaxAIQuickPromptLen),
			)
		}
		cleaned = append(cleaned, item)
	}
	if len(cleaned) > config.MaxAIQuickPrompts {
		return nil, apperr.NewWithMessage(
			apperr.CodeSiteAIAgentInvalid,
			fmt.Sprintf("快捷问句最多配置 %d 条，收到 %d 条", config.MaxAIQuickPrompts, len(cleaned)),
		)
	}
	return cleaned, nil
}

func isZeroAIAgent(cfg conf.AIAgentConfig) bool {
	return !cfg.ExploreEnabled &&
		!cfg.CompanionEnabled &&
		!cfg.FAQEnabled &&
		!cfg.ClientActionsEnabled &&
		cfg.EnabledTools == nil &&
		cfg.EnabledClientActions == nil &&
		cfg.MaxToolSteps == 0 &&
		cfg.SiteFAQ == "" &&
		strings.TrimSpace(cfg.DOMAgentScope) == "" &&
		cfg.DOMAllowedActions == nil &&
		cfg.DOMMaxConcurrentRuns == 0 &&
		cfg.DOMAdminMaxSteps == 0 &&
		cfg.DOMUserMaxSteps == 0 &&
		cfg.DOMDailyUserLimit == 0
}

func isZeroDOMAgentFields(cfg conf.AIAgentConfig) bool {
	return strings.TrimSpace(cfg.DOMAgentScope) == "" &&
		cfg.DOMAllowedActions == nil &&
		cfg.DOMMaxConcurrentRuns == 0 &&
		cfg.DOMAdminMaxSteps == 0 &&
		cfg.DOMUserMaxSteps == 0 &&
		cfg.DOMDailyUserLimit == 0
}

func normalizeAIAgent(current, incoming conf.AIAgentConfig) (conf.AIAgentConfig, error) {
	// 与 profiles/max_concurrent_runs 保持同一兼容口径：旧调用方/单测若完全省略 Agent 字段，沿用现值并归一化。
	if isZeroAIAgent(incoming) {
		return config.NormalizeAIAgentConfig(current), nil
	}

	if incoming.MaxToolSteps < config.MinAIAgentMaxToolSteps || incoming.MaxToolSteps > config.MaxAIAgentMaxToolSteps {
		return conf.AIAgentConfig{}, apperr.NewWithMessage(
			apperr.CodeSiteAIAgentInvalid,
			fmt.Sprintf("最大工具调用轮数必须在 %d–%d 之间，收到 %d",
				config.MinAIAgentMaxToolSteps, config.MaxAIAgentMaxToolSteps, incoming.MaxToolSteps),
		)
	}

	faq := strings.TrimSpace(incoming.SiteFAQ)
	if len([]rune(faq)) > config.MaxAIAgentSiteFAQLen {
		return conf.AIAgentConfig{}, apperr.NewWithMessage(
			apperr.CodeSiteAIAgentInvalid,
			fmt.Sprintf("站点客服 FAQ 文本不能超过 %d 字", config.MaxAIAgentSiteFAQLen),
		)
	}

	seen := make(map[string]struct{}, len(incoming.EnabledTools))
	tools := make([]string, 0, len(incoming.EnabledTools))
	for _, raw := range incoming.EnabledTools {
		name := strings.TrimSpace(raw)
		if !conf.IsKnownAIAgentTool(name) {
			return conf.AIAgentConfig{}, apperr.NewWithMessage(
				apperr.CodeSiteAIAgentInvalid,
				fmt.Sprintf("未知的智能体工具 %q，仅允许启用内置只读工具", raw),
			)
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		tools = append(tools, name)
	}

	curNorm := config.NormalizeAIAgentConfig(current)
	var actions []string
	if incoming.EnabledClientActions == nil {
		actions = curNorm.EnabledClientActions
	} else {
		seenActions := make(map[string]struct{}, len(incoming.EnabledClientActions))
		actions = make([]string, 0, len(incoming.EnabledClientActions))
		for _, raw := range incoming.EnabledClientActions {
			name := strings.TrimSpace(raw)
			if !conf.IsKnownAIAgentClientAction(name) {
				return conf.AIAgentConfig{}, apperr.NewWithMessage(
					apperr.CodeSiteAIAgentInvalid,
					fmt.Sprintf("未知的前端动作 %q，仅允许启用内置白名单动作", raw),
				)
			}
			if _, dup := seenActions[name]; dup {
				continue
			}
			seenActions[name] = struct{}{}
			actions = append(actions, name)
		}
	}

	domScope := curNorm.DOMAgentScope
	domAllowedActions := curNorm.DOMAllowedActions
	domMaxConc := curNorm.DOMMaxConcurrentRuns
	domAdminSteps := curNorm.DOMAdminMaxSteps
	domUserSteps := curNorm.DOMUserMaxSteps
	domDailyLimit := curNorm.DOMDailyUserLimit

	if !isZeroDOMAgentFields(incoming) {
		if incoming.DOMAllowedActions != nil {
			seenDOMActions := make(map[string]struct{}, len(incoming.DOMAllowedActions))
			cleanedDOMActions := make([]string, 0, len(incoming.DOMAllowedActions))
			for _, raw := range incoming.DOMAllowedActions {
				name := strings.TrimSpace(raw)
				if !conf.IsKnownDOMAgentAction(name) {
					return conf.AIAgentConfig{}, apperr.NewWithMessage(
						apperr.CodeSiteAIAgentInvalid,
						fmt.Sprintf("未知的页面操作能力项 %q，仅允许启用内置白名单能力", raw),
					)
				}
				if _, dup := seenDOMActions[name]; dup {
					continue
				}
				seenDOMActions[name] = struct{}{}
				cleanedDOMActions = append(cleanedDOMActions, name)
			}
			domAllowedActions = cleanedDOMActions
		}
		if rawScope := strings.ToLower(strings.TrimSpace(incoming.DOMAgentScope)); rawScope != "" {
			if !conf.IsValidDOMAgentScope(rawScope) {
				return conf.AIAgentConfig{}, apperr.NewWithMessage(
					apperr.CodeSiteAIAgentInvalid,
					fmt.Sprintf("非法的页面操作权限范围 %q（仅允许 disabled / admin_only / authenticated_users）", incoming.DOMAgentScope),
				)
			}
			domScope = rawScope
		}
		if incoming.DOMMaxConcurrentRuns != 0 {
			if incoming.DOMMaxConcurrentRuns < config.MinDOMMaxConcurrentRuns || incoming.DOMMaxConcurrentRuns > config.MaxDOMMaxConcurrentRuns {
				return conf.AIAgentConfig{}, apperr.NewWithMessage(
					apperr.CodeSiteAIAgentInvalid,
					fmt.Sprintf("页面操作独立并发上限必须在 %d–%d 之间，收到 %d",
						config.MinDOMMaxConcurrentRuns, config.MaxDOMMaxConcurrentRuns, incoming.DOMMaxConcurrentRuns),
				)
			}
			domMaxConc = incoming.DOMMaxConcurrentRuns
		}
		if incoming.DOMAdminMaxSteps != 0 {
			if incoming.DOMAdminMaxSteps < config.MinDOMAdminMaxSteps || incoming.DOMAdminMaxSteps > config.MaxDOMAdminMaxSteps {
				return conf.AIAgentConfig{}, apperr.NewWithMessage(
					apperr.CodeSiteAIAgentInvalid,
					fmt.Sprintf("站长页面操作最大步数必须在 %d–%d 之间，收到 %d",
						config.MinDOMAdminMaxSteps, config.MaxDOMAdminMaxSteps, incoming.DOMAdminMaxSteps),
				)
			}
			domAdminSteps = incoming.DOMAdminMaxSteps
		}
		if incoming.DOMUserMaxSteps != 0 {
			if incoming.DOMUserMaxSteps < config.MinDOMUserMaxSteps || incoming.DOMUserMaxSteps > config.MaxDOMUserMaxSteps {
				return conf.AIAgentConfig{}, apperr.NewWithMessage(
					apperr.CodeSiteAIAgentInvalid,
					fmt.Sprintf("普通用户页面操作最大步数必须在 %d–%d 之间，收到 %d",
						config.MinDOMUserMaxSteps, config.MaxDOMUserMaxSteps, incoming.DOMUserMaxSteps),
				)
			}
			domUserSteps = incoming.DOMUserMaxSteps
		}
		if incoming.DOMDailyUserLimit < 0 || incoming.DOMDailyUserLimit > config.MaxDOMDailyUserLimit {
			return conf.AIAgentConfig{}, apperr.NewWithMessage(
				apperr.CodeSiteAIAgentInvalid,
				fmt.Sprintf("普通用户每日页面操作次数上限必须在 0–%d 之间，收到 %d",
					config.MaxDOMDailyUserLimit, incoming.DOMDailyUserLimit),
			)
		}
		domDailyLimit = incoming.DOMDailyUserLimit
	}

	return conf.AIAgentConfig{
		ExploreEnabled:       incoming.ExploreEnabled,
		CompanionEnabled:     incoming.CompanionEnabled,
		FAQEnabled:           incoming.FAQEnabled,
		ClientActionsEnabled: incoming.ClientActionsEnabled,
		EnabledTools:         tools,
		EnabledClientActions: actions,
		MaxToolSteps:         incoming.MaxToolSteps,
		SiteFAQ:              faq,
		DOMAgentScope:        domScope,
		DOMAllowedActions:    domAllowedActions,
		DOMMaxConcurrentRuns: domMaxConc,
		DOMAdminMaxSteps:     domAdminSteps,
		DOMUserMaxSteps:      domUserSteps,
		DOMDailyUserLimit:    domDailyLimit,
	}, nil
}

func normalizeAIMaxConcurrentRuns(current, incoming int) (int, error) {
	if incoming == 0 {
		return config.NormalizeAIMaxConcurrentRuns(current), nil
	}
	if incoming < config.MinAIMaxConcurrentRuns || incoming > config.MaxAIMaxConcurrentRuns {
		return 0, apperr.NewWithMessage(
			apperr.CodeSiteAIMaxConcurrentInvalid,
			fmt.Sprintf("全站最大并发运行上限必须在 %d–%d 之间，收到 %d",
				config.MinAIMaxConcurrentRuns, config.MaxAIMaxConcurrentRuns, incoming),
		)
	}
	return incoming, nil
}

func normalizeAIProfiles(current, incoming conf.AI, providerExists func(string) bool) (map[string]conf.AIProfile, error) {
	// nil 表示调用方未提交 profiles 字段（如旧 Go 单测结构体字面量）：沿用现值并补齐 default。
	if incoming.Profiles == nil {
		out := make(map[string]conf.AIProfile, len(current.Profiles)+1)
		for k, v := range current.Profiles {
			out[k] = v
		}
		if _, ok := out[conf.AIProfileDefaultKey]; !ok {
			out[conf.AIProfileDefaultKey] = defaultAIProfile(incoming.Temperature)
		}
		return out, nil
	}

	// 显式传了 profiles（包括 {}），必须保留内置 default 档位。
	if _, hasDefault := incoming.Profiles[conf.AIProfileDefaultKey]; !hasDefault {
		return nil, apperr.NewWithMessage(apperr.CodeSiteAIProfileInvalid, "内置 default 档位不可删除")
	}

	out := make(map[string]conf.AIProfile, len(incoming.Profiles))
	for rawKey, rawProfile := range incoming.Profiles {
		key := strings.TrimSpace(rawKey)
		if !profileKeyPattern.MatchString(key) {
			return nil, apperr.NewWithMessage(
				apperr.CodeSiteAIProfileInvalid,
				fmt.Sprintf("档位标识 %q 不合法：只能使用小写字母、数字、下划线或连字符，长度 1–32", rawKey),
			)
		}

		p := conf.AIProfile{
			Label:              strings.TrimSpace(rawProfile.Label),
			ProviderID:         strings.TrimSpace(rawProfile.ProviderID),
			FallbackProviderID: strings.TrimSpace(rawProfile.FallbackProviderID),
			Temperature:        rawProfile.Temperature,
			Effort:             strings.ToLower(strings.TrimSpace(rawProfile.Effort)),
		}
		if p.Label == "" {
			if key == conf.AIProfileDefaultKey {
				p.Label = "默认主力"
			} else {
				p.Label = key
			}
		}

		if key != conf.AIProfileDefaultKey && p.ProviderID == "" {
			return nil, apperr.NewWithMessage(
				apperr.CodeSiteAIProfileInvalid,
				fmt.Sprintf("自定义档位 %q 必须绑定主模型配置", key),
			)
		}
		if p.Temperature < 0 || p.Temperature > 2 {
			return nil, apperr.NewWithMessage(
				apperr.CodeSiteAIProfileInvalid,
				fmt.Sprintf("档位 %q 的采样温度必须在 0–2 之间，收到 %.2f", key, p.Temperature),
			)
		}
		switch p.Effort {
		case conf.AIEffortAuto, conf.AIEffortOff, conf.AIEffortLow, conf.AIEffortMedium, conf.AIEffortHigh:
		default:
			return nil, apperr.NewWithMessage(
				apperr.CodeSiteAIProfileInvalid,
				fmt.Sprintf("档位 %q 的思考深度 %q 不合法（可选：默认 / off / low / medium / high）", key, p.Effort),
			)
		}
		if p.ProviderID != "" && p.FallbackProviderID == p.ProviderID {
			return nil, apperr.NewWithMessage(
				apperr.CodeSiteAIProfileInvalid,
				fmt.Sprintf("档位 %q 的主模型与备用模型不能是同一条配置", key),
			)
		}
		if providerExists != nil {
			if p.ProviderID != "" && !providerExists(p.ProviderID) {
				return nil, apperr.NewWithMessage(
					apperr.CodeSiteAIProfileInvalid,
					fmt.Sprintf("档位 %q 绑定的主模型配置（%s）不存在或已被删除", key, p.ProviderID),
				)
			}
			if p.FallbackProviderID != "" && !providerExists(p.FallbackProviderID) {
				return nil, apperr.NewWithMessage(
					apperr.CodeSiteAIProfileInvalid,
					fmt.Sprintf("档位 %q 绑定的备用模型配置（%s）不存在或已被删除", key, p.FallbackProviderID),
				)
			}
		}
		out[key] = p
	}
	return out, nil
}

func normalizeAISceneRoutes(
	prevProfiles map[string]conf.AIProfile,
	nextProfiles map[string]conf.AIProfile,
	incoming map[string]string,
) (map[string]string, error) {
	out := make(map[string]string, len(incoming))
	for rawScene, rawTarget := range incoming {
		scene := strings.TrimSpace(rawScene)
		if scene == "" {
			continue
		}
		target := strings.TrimSpace(rawTarget)
		if target == "" || target == conf.AIProfileDefaultKey {
			continue
		}
		if _, ok := nextProfiles[target]; ok {
			out[scene] = target
			continue
		}
		// 如果 target 曾是已有自定义档位、刚在本次提交中被删除，则安全清理回落至 default。
		if _, wasExisting := prevProfiles[target]; wasExisting {
			continue
		}
		return nil, apperr.NewWithMessage(
			apperr.CodeSiteAIRouteInvalid,
			fmt.Sprintf("场景 %q 指向了不存在的模型档位 %q", scene, target),
		)
	}
	return out, nil
}
