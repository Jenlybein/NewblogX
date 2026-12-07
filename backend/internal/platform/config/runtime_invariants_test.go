package config

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	"myblogx/conf"
)

func TestSnapshot_DeepClonesAIQuickPromptsAndActive(t *testing.T) {
	svc, _ := newTestService(t, conf.RuntimeDefaults{
		AI: conf.AI{
			QuickPrompts: []string{"总结这篇文章", "列出核心要点"},
			Active: &conf.AIProvider{
				ID:     "101",
				Name:   "default-openai",
				Vendor: "openai",
				Model:  "gpt-4o-mini",
				Fields: map[string]string{"api_key": "secret-1", "base_url": "https://api.example.com"},
			},
		},
	})

	// 1) 未初始化（回退 defaults）路径：修改快照不得污染 defaults。
	snapDefault := svc.Snapshot()
	snapDefault.AI.QuickPrompts[0] = "tampered-default"
	snapDefault.AI.Active.Model = "tampered-model"
	snapDefault.AI.Active.Fields["api_key"] = "tampered-key"

	recheckDefault := svc.Snapshot()
	if recheckDefault.AI.QuickPrompts[0] != "总结这篇文章" {
		t.Fatalf("defaults.AI.QuickPrompts 被快照修改污染: %v", recheckDefault.AI.QuickPrompts)
	}
	if recheckDefault.AI.Active == nil || recheckDefault.AI.Active.Model != "gpt-4o-mini" {
		t.Fatalf("defaults.AI.Active.Model 被快照修改污染: %+v", recheckDefault.AI.Active)
	}
	if recheckDefault.AI.Active.Fields["api_key"] != "secret-1" {
		t.Fatalf("defaults.AI.Active.Fields 被快照修改污染: %+v", recheckDefault.AI.Active.Fields)
	}

	// 2) 初始化并写入缓存路径：修改调用方入参与 Snapshot 返回值均不得污染 live cache。
	if err := svc.InitRuntimeConfig(); err != nil {
		t.Fatalf("InitRuntimeConfig 失败: %v", err)
	}
	callerPrompts := []string{"问句A", "问句B"}
	callerActive := &conf.AIProvider{
		ID:     "202",
		Model:  "claude-sonnet",
		Fields: map[string]string{"api_key": "secret-2"},
	}
	if err := svc.Mutate([]SectionName{SectionAI}, func(cfg *RuntimeConfig) error {
		cfg.AI.QuickPrompts = callerPrompts
		cfg.AI.Active = callerActive
		return nil
	}); err != nil {
		t.Fatalf("Mutate AI 失败: %v", err)
	}

	callerPrompts[0] = "mutated-by-caller"
	callerActive.Model = "mutated-by-caller"
	callerActive.Fields["api_key"] = "mutated-by-caller"

	snap1 := svc.Snapshot()
	if snap1.AI.QuickPrompts[0] != "问句A" {
		t.Fatalf("缓存 AI.QuickPrompts 被调用方切片别名污染: %v", snap1.AI.QuickPrompts)
	}
	if snap1.AI.Active == nil || snap1.AI.Active.Model != "claude-sonnet" || snap1.AI.Active.Fields["api_key"] != "secret-2" {
		t.Fatalf("缓存 AI.Active 被调用方指针别名污染: %+v", snap1.AI.Active)
	}

	snap1.AI.QuickPrompts[1] = "mutated-from-snapshot"
	snap1.AI.Active.Model = "mutated-from-snapshot"
	snap1.AI.Active.Fields["api_key"] = "mutated-from-snapshot"

	snap2 := svc.Snapshot()
	if snap2.AI.QuickPrompts[1] != "问句B" {
		t.Fatalf("缓存 AI.QuickPrompts 被 Snapshot 副本污染: %v", snap2.AI.QuickPrompts)
	}
	if snap2.AI.Active.Model != "claude-sonnet" || snap2.AI.Active.Fields["api_key"] != "secret-2" {
		t.Fatalf("缓存 AI.Active 被 Snapshot 副本污染: %+v", snap2.AI.Active)
	}
}

func TestMutate_UnlistedSectionEditsDoNotLeakIntoCache(t *testing.T) {
	svc, db := newTestService(t, conf.RuntimeDefaults{})
	if err := svc.InitRuntimeConfig(); err != nil {
		t.Fatalf("InitRuntimeConfig 失败: %v", err)
	}
	if err := svc.UpdateMail(conf.Mail{Region: "ap-guangzhou", SecretKey: "real-secret"}); err != nil {
		t.Fatalf("预置 mail 失败: %v", err)
	}

	// 只声明写 SectionSite，回调意外改动了未声明的 SectionMail。
	if err := svc.Mutate([]SectionName{SectionSite}, func(cfg *RuntimeConfig) error {
		cfg.Site.SiteInfo.Beian = "粤ICP备100号"
		cfg.Mail.Region = "ap-hongkong"
		cfg.Mail.SecretKey = "unpersisted-secret"
		return nil
	}); err != nil {
		t.Fatalf("Mutate site 失败: %v", err)
	}

	got := svc.Snapshot()
	if got.Site.SiteInfo.Beian != "粤ICP备100号" {
		t.Fatalf("已声明段 site 应生效，实际 %q", got.Site.SiteInfo.Beian)
	}
	if got.Mail.Region != "ap-guangzhou" || got.Mail.SecretKey != "real-secret" {
		t.Fatalf("未声明段 mail 不得泄漏进内存缓存，实际 region=%q secret=%q", got.Mail.Region, got.Mail.SecretKey)
	}

	// 验证与库内重新加载结果一致。
	reloaded := NewRuntimeConfigService(conf.RuntimeDefaults{}, quietLogger(), db)
	reloaded.SetSealer(testSealer(t))
	if err := reloaded.InitRuntimeConfig(); err != nil {
		t.Fatalf("重载失败: %v", err)
	}
	if r := reloaded.Snapshot(); r.Mail.Region != "ap-guangzhou" || r.Mail.SecretKey != "real-secret" {
		t.Fatalf("库内 mail 被意外改写: region=%q secret=%q", r.Mail.Region, r.Mail.SecretKey)
	}
}

func TestMutate_RejectsUnresolvedSensitivePlaceholder(t *testing.T) {
	svc, db := newTestService(t, conf.RuntimeDefaults{})
	if err := svc.InitRuntimeConfig(); err != nil {
		t.Fatalf("InitRuntimeConfig 失败: %v", err)
	}
	if err := svc.UpdateMail(conf.Mail{Region: "ap-guangzhou", SecretKey: "real-secret"}); err != nil {
		t.Fatalf("预置 mail 失败: %v", err)
	}

	// 直接写入未回滚的占位符 "******" 必须失败，且不污染缓存与数据库。
	err := svc.Mutate([]SectionName{SectionSite, SectionMail}, func(cfg *RuntimeConfig) error {
		cfg.Site.SiteInfo.Beian = "should-rollback"
		cfg.Mail.SecretKey = SensitivePlaceholder
		return nil
	})
	if err == nil {
		t.Fatal("未回滚的 SensitivePlaceholder 不得通过 Mutate 落库")
	}

	got := svc.Snapshot()
	if got.Site.SiteInfo.Beian != "" || got.Mail.SecretKey != "real-secret" {
		t.Fatalf("拒绝占位符后缓存必须保持原状: beian=%q secret=%q", got.Site.SiteInfo.Beian, got.Mail.SecretKey)
	}
	if payload := readPayload(t, db, SectionSite); strings.Contains(payload, "should-rollback") {
		t.Fatalf("同事务 site 不应落库: %s", payload)
	}

	// 经过 ResolveSectionSecrets 回滚后："******" 保留旧密钥、"" 真清除、其他字符串覆盖。
	if err := svc.Mutate([]SectionName{SectionMail}, func(cfg *RuntimeConfig) error {
		next := *cfg
		next.Mail = conf.Mail{Region: "ap-hongkong", SecretKey: SensitivePlaceholder}
		ResolveSectionSecrets(SectionMail, &next, cfg)
		cfg.Mail = next.Mail
		return nil
	}); err != nil {
		t.Fatalf("占位符回滚保存失败: %v", err)
	}
	if got := svc.GetRuntimeMail(); got.Region != "ap-hongkong" || got.SecretKey != "real-secret" {
		t.Fatalf("占位符回滚应保留 real-secret，实际 %+v", got)
	}

	if err := svc.Mutate([]SectionName{SectionMail}, func(cfg *RuntimeConfig) error {
		next := *cfg
		next.Mail = conf.Mail{Region: "ap-hongkong", SecretKey: ""}
		ResolveSectionSecrets(SectionMail, &next, cfg)
		cfg.Mail = next.Mail
		return nil
	}); err != nil {
		t.Fatalf("空串清除密钥失败: %v", err)
	}
	if got := svc.GetRuntimeMail().SecretKey; got != "" {
		t.Fatalf("空串应真清除密钥，实际 %q", got)
	}
}

func TestMutate_ConcurrentReadersSeeAtomicMultiSectionSnapshot(t *testing.T) {
	svc, _ := newTestService(t, conf.RuntimeDefaults{})
	if err := svc.InitRuntimeConfig(); err != nil {
		t.Fatalf("InitRuntimeConfig 失败: %v", err)
	}
	if err := svc.Mutate([]SectionName{SectionSite, SectionContentFilter}, func(cfg *RuntimeConfig) error {
		cfg.Site.SiteInfo.Beian = "pair-A"
		cfg.ContentFilter.RetainDays = 10
		return nil
	}); err != nil {
		t.Fatalf("初始化双段失败: %v", err)
	}

	stop := make(chan struct{})
	errCh := make(chan string, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					snap := svc.Snapshot()
					b := snap.Site.SiteInfo.Beian
					d := snap.ContentFilter.RetainDays
					if !((b == "pair-A" && d == 10) || (b == "pair-B" && d == 20)) {
						select {
						case errCh <- b:
						default:
						}
						return
					}
				}
			}
		}()
	}

	for i := range 30 {
		beian, days := "pair-B", 20
		if i%2 == 1 {
			beian, days = "pair-A", 10
		}
		if err := svc.Mutate([]SectionName{SectionSite, SectionContentFilter}, func(cfg *RuntimeConfig) error {
			cfg.Site.SiteInfo.Beian = beian
			cfg.ContentFilter.RetainDays = days
			return nil
		}); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("第 %d 次双段写入失败: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()

	select {
	case bad := <-errCh:
		t.Fatalf("并发读者观测到撕裂的多段快照: beian=%q", bad)
	default:
	}
}

func TestMergeMaps_AlgebraAndSceneSkillsResurrection(t *testing.T) {
	// 1) 幂等性：mergeMaps(x, x) == x
	sample := map[string]any{
		"s":   "hello",
		"n":   float64(42),
		"nil": nil,
		"arr": []any{"a", "b"},
		"obj": map[string]any{"k": "v", "nested": map[string]any{"flag": true}},
	}
	if got := mergeMaps(sample, sample); !reflect.DeepEqual(got, sample) {
		t.Fatalf("mergeMaps 应满足幂等性，实际 %#v", got)
	}

	// 2) 非同构类型变更下不满足结合律（反例：(map, scalar, map)）
	a := map[string]any{"k": map[string]any{"x": float64(1)}}
	b := map[string]any{"k": "scalar"}
	c := map[string]any{"k": map[string]any{"y": float64(2)}}
	lhs := mergeMaps(mergeMaps(a, b), c)
	rhs := mergeMaps(a, mergeMaps(b, c))
	if reflect.DeepEqual(lhs, rhs) {
		t.Fatalf("预期 (map, scalar, map) 打破结合律，实际 lhs=%#v rhs=%#v", lhs, rhs)
	}

	// 3) INV-PURE-002 最小反例：删除 ai.scene_skills 默认键在重启合并时复活，
	//    而显式写入空数组 [] 可靠覆盖默认值（数组整体替换契约）。
	defaults := conf.AI{
		SceneSkills: map[string][]string{
			"search_answer": {"jelly-voice"},
			"moderation":    {"moderation"},
		},
	}
	deletedKey, err := decodeSection(SectionAI, defaults, map[string]string{
		SectionAI: `{"scene_skills":{"moderation":["moderation"]}}`,
	})
	if err != nil {
		t.Fatalf("decodeSection 失败: %v", err)
	}
	if got := deletedKey.SceneSkills["search_answer"]; !reflect.DeepEqual(got, []string{"jelly-voice"}) {
		t.Fatalf("INV-PURE-002 契约现状：删键后重启应复活默认键，实际 %v", got)
	}

	clearedSlice, err := decodeSection(SectionAI, defaults, map[string]string{
		SectionAI: `{"scene_skills":{"search_answer":[],"moderation":["moderation"]}}`,
	})
	if err != nil {
		t.Fatalf("decodeSection 失败: %v", err)
	}
	if len(clearedSlice.SceneSkills["search_answer"]) != 0 {
		t.Fatalf("显式空数组应整体替换默认值，实际 %v", clearedSlice.SceneSkills["search_answer"])
	}
}
