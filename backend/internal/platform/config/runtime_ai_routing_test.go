package config

import (
	"os"
	"testing"

	"myblogx/conf"

	"gopkg.in/yaml.v3"
)

func TestDefaultSettingsYaml_AIRoutingDefaults(t *testing.T) {
	raw, err := os.ReadFile("../../../config/site_default_settings.yaml")
	if err != nil {
		t.Fatalf("读取默认值文件失败: %v", err)
	}
	var file struct {
		AI conf.AI `yaml:"ai"`
	}
	if err := yaml.Unmarshal(raw, &file); err != nil {
		t.Fatalf("解析默认值文件失败: %v", err)
	}

	def, ok := file.AI.Profiles[conf.AIProfileDefaultKey]
	if !ok {
		t.Fatalf("默认配置缺少内置 %q 档位: %+v", conf.AIProfileDefaultKey, file.AI.Profiles)
	}
	if len(file.AI.Profiles) != 1 {
		t.Fatalf("默认值文件只应包含内置 default 档位（否则删自定义档位后重启会复活），实际 %d 个: %+v",
			len(file.AI.Profiles), file.AI.Profiles)
	}
	if def.Label == "" {
		t.Fatal("default 档位应有默认展示名称")
	}
	if def.ProviderID != "" {
		t.Fatalf("default 档位默认 provider_id 应为空（兼容老数据），得到 %q", def.ProviderID)
	}
	if file.AI.SceneRoutes == nil || len(file.AI.SceneRoutes) != 0 {
		t.Fatalf("默认 scene_routes 应为空 map，得到 %#v", file.AI.SceneRoutes)
	}
	if file.AI.MaxConcurrentRuns != DefaultAIMaxConcurrentRuns {
		t.Fatalf("默认 max_concurrent_runs = %d，期望 %d", file.AI.MaxConcurrentRuns, DefaultAIMaxConcurrentRuns)
	}
}

func TestDecodeSectionAI_LegacyPayloadMergesRoutingDefaults(t *testing.T) {
	defaults := conf.AI{
		Enable:            false,
		MaxConcurrentRuns: DefaultAIMaxConcurrentRuns,
		Profiles: map[string]conf.AIProfile{
			conf.AIProfileDefaultKey: {Label: "默认主力", Temperature: 0.7},
		},
		SceneRoutes: map[string]string{},
	}
	// 模拟老库里的 ai 段 JSON：没有 profiles / scene_routes / max_concurrent_runs。
	legacy := `{"enable":true,"nickname":"旧助手","timeout_sec":45}`
	got, err := decodeSection(SectionAI, defaults, map[string]string{string(SectionAI): legacy})
	if err != nil {
		t.Fatalf("decodeSection 失败: %v", err)
	}
	if !got.Enable || got.Nickname != "旧助手" || got.TimeoutSec != 45 {
		t.Fatalf("老字段未保留: %+v", got)
	}
	if _, ok := got.Profiles[conf.AIProfileDefaultKey]; !ok {
		t.Fatalf("老配置合并后缺少 default 档位: %+v", got.Profiles)
	}
	if got.MaxConcurrentRuns != DefaultAIMaxConcurrentRuns {
		t.Fatalf("老配置合并后 max_concurrent_runs = %d，期望 %d", got.MaxConcurrentRuns, DefaultAIMaxConcurrentRuns)
	}
}

func TestRuntimeConfigClone_DeepCopiesAIRoutingMaps(t *testing.T) {
	orig := RuntimeConfig{
		AI: conf.AI{
			Profiles: map[string]conf.AIProfile{
				"default": {Label: "默认", ProviderID: "1001", Temperature: 0.7},
				"fast":    {Label: "高速", ProviderID: "1002", Temperature: 0.3, Effort: conf.AIEffortOff},
			},
			SceneRoutes: map[string]string{
				"overwrite": "fast",
			},
		},
	}
	cp := orig.clone()
	cp.AI.Profiles["default"] = conf.AIProfile{Label: "被篡改", ProviderID: "9999"}
	cp.AI.Profiles["injected"] = conf.AIProfile{Label: "注入"}
	cp.AI.SceneRoutes["overwrite"] = "default"
	cp.AI.SceneRoutes["scoring"] = "fast"

	if orig.AI.Profiles["default"].ProviderID != "1001" {
		t.Fatalf("clone 未深拷贝 Profiles: orig=%+v", orig.AI.Profiles)
	}
	if _, leaked := orig.AI.Profiles["injected"]; leaked {
		t.Fatalf("clone 写入泄漏到原 Profiles: %+v", orig.AI.Profiles)
	}
	if orig.AI.SceneRoutes["overwrite"] != "fast" || orig.AI.SceneRoutes["scoring"] != "" {
		t.Fatalf("clone 未深拷贝 SceneRoutes: orig=%+v", orig.AI.SceneRoutes)
	}
}

func TestNormalizeAIMaxConcurrentRuns(t *testing.T) {
	if got := NormalizeAIMaxConcurrentRuns(0); got != DefaultAIMaxConcurrentRuns {
		t.Fatalf("0 应回落默认 %d，得到 %d", DefaultAIMaxConcurrentRuns, got)
	}
	if got := NormalizeAIMaxConcurrentRuns(-5); got != DefaultAIMaxConcurrentRuns {
		t.Fatalf("-5 应回落默认 %d，得到 %d", DefaultAIMaxConcurrentRuns, got)
	}
	if got := NormalizeAIMaxConcurrentRuns(MaxAIMaxConcurrentRuns + 1); got != DefaultAIMaxConcurrentRuns {
		t.Fatalf("越界值应回落默认 %d，得到 %d", DefaultAIMaxConcurrentRuns, got)
	}
	if got := NormalizeAIMaxConcurrentRuns(32); got != 32 {
		t.Fatalf("合法值 32 应原样返回，得到 %d", got)
	}
}
