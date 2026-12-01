package ai

import (
	"strings"
	"time"

	"myblogx/conf"
	"myblogx/internal/apperr"
	"myblogx/internal/platform/llm"
)

// RouteSpec 是三层模型路由（Scene → Profile → Provider）解析出的最终执行计划。
type RouteSpec struct {
	Profile  string
	Primary  llm.ProviderSpec
	Fallback *llm.ProviderSpec
}

// ResolveRoute 按「业务场景 → 模型档位 → 模型配置池」三层解析主/备调用配置。
//
// 兼容规则：
//   - 未单独配置路由、或路由指向已不存在档位的场景，自动回落到 default；
//   - 当 default 档位尚未显式绑定 provider_id 时，平滑兼容旧的 enabled=1（aiConf.Active）；
//   - 当 default 档位已显式绑定了某个 provider_id，但模型池中找不到该 ID 时，明确报
//     CodeAIProviderMissing，绝不悄悄退回无关的 Active。
func ResolveRoute(aiConf conf.AI, scene string) (RouteSpec, error) {
	profileKey := resolveProfileKey(aiConf, scene)
	profile, hasProfile := aiConf.Profiles[profileKey]

	primaryProvider := resolvePrimaryProvider(aiConf, profileKey, profile, hasProfile)
	if primaryProvider == nil {
		return RouteSpec{}, apperr.New(apperr.CodeAIProviderMissing)
	}

	temp := aiConf.Temperature
	effort := ""
	if hasProfile {
		if profile.Temperature > 0 {
			temp = profile.Temperature
		}
		effort = strings.ToLower(strings.TrimSpace(profile.Effort))
	}

	primarySpec := specFromProvider(primaryProvider, temp, effort, aiConf.TimeoutSec)

	var fallbackSpec *llm.ProviderSpec
	if hasProfile {
		if fbID := strings.TrimSpace(profile.FallbackProviderID); fbID != "" {
			if fbProvider := lookupProvider(aiConf, fbID); fbProvider != nil && fbProvider.ID != primaryProvider.ID {
				spec := specFromProvider(fbProvider, temp, effort, aiConf.TimeoutSec)
				fallbackSpec = &spec
			}
		}
	}

	return RouteSpec{
		Profile:  profileKey,
		Primary:  primarySpec,
		Fallback: fallbackSpec,
	}, nil
}

// HasDefaultProvider 报告默认主力档位（default）是否能解析到有效的模型配置实例。
func HasDefaultProvider(aiConf conf.AI) bool {
	_, err := ResolveRoute(aiConf, "")
	return err == nil
}

// ResolvedModelName 返回某场景当前解析到的主模型名称（供评分/合规记录回溯）。
func ResolvedModelName(aiConf conf.AI, scene string) string {
	route, err := ResolveRoute(aiConf, scene)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(route.Primary.Model)
}

func resolveProfileKey(aiConf conf.AI, scene string) string {
	sceneKey := strings.TrimSpace(scene)
	if sceneKey != "" && len(aiConf.SceneRoutes) > 0 {
		if target := strings.TrimSpace(aiConf.SceneRoutes[sceneKey]); target != "" {
			if _, ok := aiConf.Profiles[target]; ok {
				return target
			}
		}
	}
	// 意图分流场景（agent_router）在未显式绑定路由时，优先复用管理员已配置的 fast 轻量档位，
	// 未配置或 fast 无有效模型时自动安全回落 default。
	if sceneKey == SceneAgentRouter {
		if fastProfile, ok := aiConf.Profiles[conf.AIProfileFastKey]; ok {
			if lookupProvider(aiConf, fastProfile.ProviderID) != nil {
				return conf.AIProfileFastKey
			}
		}
	}
	return conf.AIProfileDefaultKey
}

func resolvePrimaryProvider(aiConf conf.AI, profileKey string, profile conf.AIProfile, hasProfile bool) *conf.AIProvider {
	if hasProfile {
		if id := strings.TrimSpace(profile.ProviderID); id != "" {
			return lookupProvider(aiConf, id)
		}
		// 仅 default 档位未显式绑定时，兼容旧的 enabled=1（Active）。
		if profileKey == conf.AIProfileDefaultKey {
			return aiConf.Active
		}
		return nil
	}
	// 配置尚未初始化任何 profiles 时，按旧口径走 Active。
	return aiConf.Active
}

func lookupProvider(aiConf conf.AI, id string) *conf.AIProvider {
	key := strings.TrimSpace(id)
	if key == "" {
		return nil
	}
	if p := aiConf.Providers[key]; p != nil {
		return p
	}
	if aiConf.Active != nil && strings.TrimSpace(aiConf.Active.ID) == key {
		return aiConf.Active
	}
	return nil
}

func specFromProvider(provider *conf.AIProvider, temperature float64, effort string, timeoutSec int) llm.ProviderSpec {
	fields := provider.Fields
	return llm.ProviderSpec{
		Vendor:      provider.Vendor,
		Model:       provider.Model,
		APIKey:      fields["api_key"],
		BaseURL:     fields["base_url"],
		Region:      fields["region"],
		AccessKey:   fields["access_key"],
		SecretKey:   fields["secret_key"],
		MaxTokens:   atoiOrZero(fields["max_tokens"]),
		Temperature: temperature,
		Effort:      effort,
		Timeout:     time.Duration(timeoutSec) * time.Second,
	}
}
