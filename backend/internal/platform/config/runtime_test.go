package config

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"myblogx/conf"
	siteconf "myblogx/conf/site"
	"myblogx/internal/platform/idgen"
	"myblogx/internal/platform/secretbox"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func quietLogger() *logrus.Logger {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	return logger
}

func testSealer(t *testing.T) *secretbox.Box {
	t.Helper()
	box, err := secretbox.New([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("构造测试主密钥失败: %v", err)
	}
	return box
}

func newTestService(t *testing.T, defaults conf.RuntimeDefaults) (*RuntimeConfigService, *gorm.DB) {
	t.Helper()
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	if err := idgen.Init(1); err != nil {
		t.Fatalf("初始化 idgen 失败: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开 sqlite 失败: %v", err)
	}
	if err := db.AutoMigrate(&runtimeConfigRow{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	svc := NewRuntimeConfigService(defaults, quietLogger(), db)
	svc.SetSealer(testSealer(t))
	return svc, db
}

func mustInitRuntime(t *testing.T, svc *RuntimeConfigService) {
	t.Helper()
	if err := svc.InitRuntimeConfig(); err != nil {
		t.Fatalf("InitRuntimeConfig 失败: %v", err)
	}
}

func readPayload(t *testing.T, db *gorm.DB, name string) string {
	t.Helper()
	var row runtimeConfigRow
	if err := db.Where("name = ?", name).Take(&row).Error; err != nil {
		t.Fatalf("读取段 %s 失败: %v", name, err)
	}
	return row.Payload
}

func readDefaultSettingsYAML(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../../config/site_default_settings.yaml")
	if err != nil {
		t.Fatalf("读取默认值文件失败: %v", err)
	}
	return raw
}

func TestDecodeSection_MergeAndFallback(t *testing.T) {
	got, err := decodeSection(SectionLog, conf.Logrus{Level: "info"}, map[string]string{SectionLog: `{"level":"debug"}`})
	if err != nil || got.Level != "debug" {
		t.Fatalf("载荷 level 应生效: err=%v got=%+v", err, got)
	}
	got2, err := decodeSection(SectionLog, conf.Logrus{Level: "info"}, map[string]string{SectionLog: `{"some_removed_field":true}`})
	if err != nil || got2.Level != "info" {
		t.Fatalf("缺字段应回退默认: err=%v got=%+v", err, got2)
	}
	st, err := decodeSection(SectionStorage, conf.QiNiu{Whitelist: []string{"jpg", "png"}}, map[string]string{})
	if err != nil || len(st.Whitelist) != 2 || st.Whitelist[0] != "jpg" {
		t.Fatalf("段缺失应整段用默认: err=%v got=%+v", err, st)
	}
	site, err := decodeSection(SectionSite, conf.Site{Login: siteconf.Login{UsernamePwdLogin: true, LoginFailWindowMinute: 15}}, map[string]string{
		SectionSite: `{"login":{"username_pwd_login":false}}`,
	})
	if err != nil || site.Login.UsernamePwdLogin || site.Login.LoginFailWindowMinute != 15 {
		t.Fatalf("嵌套结构逐字段合并异常: err=%v got=%+v", err, site.Login)
	}
	mail := decodeOrDefault(SectionMail, conf.Mail{Region: "ap-guangzhou", TimeoutSec: 10}, map[string]string{SectionMail: `{"region": 不是字符串`}, quietLogger())
	if mail.Region != "ap-guangzhou" || mail.TimeoutSec != 10 {
		t.Fatalf("坏 JSON 应降级默认值: %+v", mail)
	}
}

func TestInitRuntimeConfig_SeedPreserveAndErrors(t *testing.T) {
	t.Run("seed_missing_11_sections", func(t *testing.T) {
		svc, db := newTestService(t, conf.RuntimeDefaults{
			Site:  conf.Site{Project: siteconf.Project{Title: "默认标题"}},
			Mail:  conf.Mail{Region: "ap-guangzhou"},
			Log:   conf.Logrus{Level: "info"},
			OAuth: conf.QQ{AppID: "默认appid"},
		})
		mustInitRuntime(t, svc)
		var count int64
		if err := db.Model(&runtimeConfigRow{}).Count(&count).Error; err != nil || count != 11 {
			t.Fatalf("应补齐 11 段，实际 count=%d err=%v", count, err)
		}
		if payload := readPayload(t, db, SectionMail); !strings.Contains(payload, "ap-guangzhou") {
			t.Fatalf("mail 默认值未写入: %s", payload)
		}
	})

	t.Run("preserve_existing_section", func(t *testing.T) {
		svc, db := newTestService(t, conf.RuntimeDefaults{Mail: conf.Mail{Region: "ap-guangzhou", FromAddress: "默认@example.com"}})
		if err := db.Create(&runtimeConfigRow{Name: SectionMail, Payload: `{"region":"ap-hongkong","from_address":"改过@example.com"}`}).Error; err != nil {
			t.Fatalf("预置失败: %v", err)
		}
		mustInitRuntime(t, svc)
		if got := svc.GetRuntimeMail(); got.Region != "ap-hongkong" || got.FromAddress != "改过@example.com" {
			t.Fatalf("已有段不应被覆盖: %+v", got)
		}
		var count int64
		if err := db.Model(&runtimeConfigRow{}).Where("name = ?", SectionMail).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("mail 段应只有 1 行: count=%d err=%v", count, err)
		}
	})

	t.Run("error_on_missing_table_or_nil_db", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open("file:noruntimecfg?mode=memory&cache=shared"), &gorm.Config{TranslateError: true})
		if err != nil {
			t.Fatalf("打开 sqlite 失败: %v", err)
		}
		if err := NewRuntimeConfigService(conf.RuntimeDefaults{}, quietLogger(), db).InitRuntimeConfig(); err == nil {
			t.Fatal("表不存在应返回错误")
		}
		nilSvc := NewRuntimeConfigService(conf.RuntimeDefaults{}, quietLogger(), nil)
		if err := nilSvc.InitRuntimeConfig(); err == nil {
			t.Fatal("db 为 nil 时 Init 应报错")
		}
		if err := nilSvc.UpdateMail(conf.Mail{}); err == nil {
			t.Fatal("db 为 nil 时 Update 应报错")
		}
	})
}

func TestUpdateSections_PersistIsolateUpsertAndSoftDelete(t *testing.T) {
	t.Run("update_mail_persists_and_reloads", func(t *testing.T) {
		svc, db := newTestService(t, conf.RuntimeDefaults{Mail: conf.Mail{Region: "ap-guangzhou", FromAddress: "旧@example.com"}})
		mustInitRuntime(t, svc)
		if err := svc.UpdateMail(conf.Mail{
			SecretID: "id-123", SecretKey: "key-456", Region: "ap-hongkong",
			FromAddress: "新@example.com", TemplateID: 9527, TimeoutSec: 15,
		}); err != nil {
			t.Fatalf("更新失败: %v", err)
		}
		if got := svc.GetRuntimeMail(); got.SecretID != "id-123" || got.Region != "ap-hongkong" || got.TemplateID != 9527 {
			t.Fatalf("缓存未刷新: %+v", got)
		}
		if payload := readPayload(t, db, SectionMail); !strings.Contains(payload, "id-123") || !strings.Contains(payload, "ap-hongkong") {
			t.Fatalf("库里未写入新值: %s", payload)
		}
		svc2 := NewRuntimeConfigService(conf.RuntimeDefaults{}, quietLogger(), db)
		mustInitRuntime(t, svc2)
		if reloaded := svc2.GetRuntimeMail(); reloaded.TemplateID != 9527 {
			t.Fatalf("重启加载值丢失: %+v", reloaded)
		}
	})

	t.Run("sections_isolated", func(t *testing.T) {
		svc, _ := newTestService(t, conf.RuntimeDefaults{})
		mustInitRuntime(t, svc)
		if err := svc.UpdateStorage(conf.QiNiu{Enable: true, Bucket: "b1"}); err != nil {
			t.Fatalf("UpdateStorage: %v", err)
		}
		if err := svc.UpdateOAuth(conf.QQ{AppID: "app1"}); err != nil {
			t.Fatalf("UpdateOAuth: %v", err)
		}
		if err := svc.UpdateLog(conf.Logrus{Level: "warn"}); err != nil {
			t.Fatalf("UpdateLog: %v", err)
		}
		if !svc.GetRuntimeStorage().Enable || svc.GetRuntimeStorage().Bucket != "b1" ||
			svc.GetRuntimeOAuth().AppID != "app1" || svc.GetRuntimeLog().Level != "warn" {
			t.Fatalf("段更新未生效")
		}
	})

	t.Run("update_revives_soft_deleted_section", func(t *testing.T) {
		svc, db := newTestService(t, conf.RuntimeDefaults{Site: conf.Site{}})
		mustInitRuntime(t, svc)
		if err := db.Where("name = ?", SectionSite).Delete(&runtimeConfigRow{}).Error; err != nil {
			t.Fatalf("软删除失败: %v", err)
		}
		if err := svc.UpdateSite(conf.Site{Project: siteconf.Project{Title: "恢复后"}}); err != nil {
			t.Fatalf("软删除后保存应恢复行: %v", err)
		}
		var row runtimeConfigRow
		if err := db.Unscoped().Where("name = ?", SectionSite).Take(&row).Error; err != nil || row.DeletedAt.Valid || !strings.Contains(row.Payload, "恢复后") {
			t.Fatalf("软删除恢复异常: err=%v row=%+v", err, row)
		}
		if got := svc.GetRuntimeSite().Project.Title; got != "恢复后" {
			t.Fatalf("缓存未更新: %q", got)
		}
	})

	t.Run("init_revives_soft_deleted_section_with_defaults", func(t *testing.T) {
		svc, db := newTestService(t, conf.RuntimeDefaults{Mail: conf.Mail{Region: "ap-guangzhou"}})
		if err := db.Create(&runtimeConfigRow{Name: SectionMail, Payload: `{"region":"ap-hongkong"}`}).Error; err != nil {
			t.Fatalf("预置失败: %v", err)
		}
		if err := db.Where("name = ?", SectionMail).Delete(&runtimeConfigRow{}).Error; err != nil {
			t.Fatalf("软删除失败: %v", err)
		}
		mustInitRuntime(t, svc)
		if got := svc.GetRuntimeMail().Region; got != "ap-guangzhou" {
			t.Fatalf("软删除的段应回到默认值: %q", got)
		}
		var count int64
		if err := db.Unscoped().Model(&runtimeConfigRow{}).Where("name = ?", SectionMail).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("应恢复原行而非新建: count=%d err=%v", count, err)
		}
	})
}

func TestGetRuntimeConfig_CopyAndFallback(t *testing.T) {
	svc, _ := newTestService(t, conf.RuntimeDefaults{Mail: conf.Mail{SecretKey: "真实密钥"}})
	mustInitRuntime(t, svc)
	first := svc.GetRuntimeConfig()
	first.Mail.SecretKey = "被改掉了"
	if got := svc.GetRuntimeConfig().Mail.SecretKey; got != "真实密钥" {
		t.Fatalf("返回值应为副本，缓存被改坏: %q", got)
	}

	uninit := NewRuntimeConfigService(conf.RuntimeDefaults{
		Mail: conf.Mail{Region: "ap-guangzhou"},
		Deco: conf.Deco{Charm: conf.Charm{Enable: true, LogoSize: 60}},
	}, quietLogger(), nil)
	if uninit.GetRuntimeMail().Region != "ap-guangzhou" || !uninit.GetRuntimeDeco().Charm.Enable || uninit.GetRuntimeDeco().Charm.LogoSize != 60 {
		t.Fatalf("未初始化应回退默认值")
	}
}

func TestDefaultSettingsYaml_ContractAndAlignment(t *testing.T) {
	raw := readDefaultSettingsYAML(t)
	var top map[string]any
	if err := yaml.Unmarshal(raw, &top); err != nil {
		t.Fatalf("解析默认值文件失败: %v", err)
	}
	for _, name := range []string{
		SectionSite, SectionAI, SectionMail, SectionStorage,
		SectionOAuth, SectionSMS, SectionDeco, SectionImageGC, SectionContentFilter,
	} {
		if _, ok := top[name]; !ok {
			t.Errorf("site_default_settings.yaml 缺少 %q 段", name)
		}
	}

	var parsed struct {
		Storage conf.QiNiu     `yaml:"storage"`
		Upload  map[string]any `yaml:"upload"`
		Deco    conf.Deco      `yaml:"deco"`
	}
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("解析结构体失败: %v", err)
	}
	if len(parsed.Storage.Whitelist) == 0 || parsed.Upload != nil {
		t.Fatalf("storage.whitelist 非空且不应存在 upload 段: wl=%v upload=%v", parsed.Storage.Whitelist, parsed.Upload)
	}
	ch := parsed.Deco.Charm
	if !ch.Enable {
		t.Fatal("deco.charm.enable 默认值应为 true")
	}
	for _, tc := range []struct {
		name             string
		got, def, lo, hi float64
	}{
		{"logo_size", ch.LogoSize, conf.CharmLogoSizeDefault, conf.CharmLogoSizeMin, conf.CharmLogoSizeMax},
		{"rope_length", ch.RopeLength, conf.CharmRopeLengthDefault, conf.CharmRopeLengthMin, conf.CharmRopeLengthMax},
		{"segments", ch.Segments, conf.CharmSegmentsDefault, conf.CharmSegmentsMin, conf.CharmSegmentsMax},
		{"gravity", ch.Gravity, conf.CharmGravityDefault, conf.CharmGravityMin, conf.CharmGravityMax},
		{"damping", ch.Damping, conf.CharmDampingDefault, conf.CharmDampingMin, conf.CharmDampingMax},
		{"line_width", ch.LineWidth, conf.CharmLineWidthDefault, conf.CharmLineWidthMin, conf.CharmLineWidthMax},
		{"idle_sway_hz", ch.IdleSwayHz, conf.CharmIdleSwayHzDefault, conf.CharmIdleSwayHzMin, conf.CharmIdleSwayHzMax},
		{"idle_sway_amp", ch.IdleSwayAmp, conf.CharmIdleSwayAmpDefault, conf.CharmIdleSwayAmpMin, conf.CharmIdleSwayAmpMax},
	} {
		if tc.got != tc.def || tc.got < tc.lo || tc.got > tc.hi {
			t.Fatalf("%s 默认值 %v 应等于 %v 且在 [%v, %v]", tc.name, tc.got, tc.def, tc.lo, tc.hi)
		}
	}
}

func TestLoadDefaults_PathsAndErrors(t *testing.T) {
	if _, err := LoadDefaults(""); err == nil {
		t.Fatal("路径为空应报错")
	}
	emptyDir := t.TempDir()
	missingPath := filepath.Join(emptyDir, "settings.yaml")
	_ = os.WriteFile(missingPath, []byte("system: {}\n"), 0o644)
	if _, err := LoadDefaults(missingPath); err == nil {
		t.Fatal("默认值文件缺失应报错")
	}

	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.yaml")
	_ = os.WriteFile(settingsPath, []byte("system:\n  port: 8080\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "site_default_settings.yaml"), []byte("mail:\n  region: ap-hongkong\n  from_address: noreply@example.com\n  template_id: 42\nstorage:\n  region: z2\n  size: 5\n"), 0o644)
	defaults, err := LoadDefaults(settingsPath)
	if err != nil || defaults.Mail.Region != "ap-hongkong" || defaults.Mail.TemplateID != 42 || defaults.Storage.Size != 5 {
		t.Fatalf("LoadDefaults 异常: err=%v defaults=%+v", err, defaults)
	}
}

func TestAllSections_都有jsonTag(t *testing.T) {
	cases := map[string]any{
		SectionSite: conf.Site{}, SectionAI: conf.AI{}, SectionMail: conf.Mail{},
		SectionStorage: conf.QiNiu{}, SectionOAuth: conf.QQ{}, SectionLog: conf.Logrus{},
		SectionDeco: conf.Deco{}, SectionImageGC: conf.ImageGC{}, SectionContentFilter: conf.ContentFilter{},
	}
	for name, value := range cases {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("段 %s 序列化失败: %v", name, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("段 %s 反序列化失败: %v", name, err)
		}
		for key := range m {
			if strings.ContainsAny(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
				t.Errorf("段 %s 的字段 %q 缺 json tag", name, key)
			}
		}
	}
}

func TestUpdateDeco_落库并立刻生效(t *testing.T) {
	svc, db := newTestService(t, conf.RuntimeDefaults{
		Deco: conf.Deco{Charm: conf.Charm{
			Enable: true, LogoSize: 48,
			RopeLength: conf.CharmRopeLengthDefault, Segments: conf.CharmSegmentsDefault,
			LineWidth: conf.CharmLineWidthDefault, Gravity: conf.CharmGravityDefault,
			Damping: conf.CharmDampingDefault, IdleSwayHz: conf.CharmIdleSwayHzDefault, IdleSwayAmp: conf.CharmIdleSwayAmpDefault,
		}},
	})
	mustInitRuntime(t, svc)

	seeded := readPayload(t, db, SectionDeco)
	for _, want := range []string{`"enable":true`, `"logo_size":48`, `"rope_length":120`, `"line_width":2.5`, `"idle_sway_hz":0.8`, `"idle_sway_amp":20`} {
		if !strings.Contains(seeded, want) {
			t.Fatalf("deco 补种缺少 %s: %s", want, seeded)
		}
	}
	updated := conf.Deco{Charm: conf.Charm{
		Enable: false, LogoSize: 72, RopeLength: 200, Segments: 12,
		LineWidth: 4.5, Gravity: 2000, Damping: 0.98, IdleSwayHz: 0, IdleSwayAmp: 0,
	}}
	if err := svc.UpdateDeco(updated); err != nil {
		t.Fatalf("UpdateDeco 失败: %v", err)
	}
	if got := svc.GetRuntimeDeco().Charm; got.Enable || got.LogoSize != 72 || got.RopeLength != 200 || got.LineWidth != 4.5 || got.IdleSwayHz != 0 || got.IdleSwayAmp != 0 {
		t.Fatalf("缓存未刷新: %+v", got)
	}
	payload := readPayload(t, db, SectionDeco)
	for _, want := range []string{`"enable":false`, `"logo_size":72`, `"rope_length":200`, `"line_width":4.5`, `"idle_sway_amp":0`} {
		if !strings.Contains(payload, want) {
			t.Fatalf("库里缺少 %s: %s", want, payload)
		}
	}
	svc2 := NewRuntimeConfigService(conf.RuntimeDefaults{}, quietLogger(), db)
	mustInitRuntime(t, svc2)
	if r := svc2.GetRuntimeDeco().Charm; r.Enable || r.LogoSize != 72 || r.RopeLength != 200 || r.LineWidth != 4.5 || r.IdleSwayHz != 0 || r.IdleSwayAmp != 0 {
		t.Fatalf("重启重载值不符: %+v", r)
	}
}
