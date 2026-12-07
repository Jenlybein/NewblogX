// Package config 维护站点的"运行时配置"：数据库里的一份分段 JSON，进程内缓存。
//
// 与 conf 包的分工：conf 是启动时从 settings.yaml 读到的基线配置，
// 本包是管理员在后台改过之后、覆盖在基线之上的那份（落 runtime_config_models 表）。
// 两者结构相同，读取一律走本包，保证"改完立刻生效"。
//
// 存储形态是"一段一行"：每段一个 name、一段完整 JSON。这样加一个配置段
// 不需要改表结构 —— 而项目的 -db 只执行 CREATE TABLE IF NOT EXISTS、不做
// ALTER，列化会让每次加字段都变成 DDL 变更。
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"myblogx/conf"
	siteconf "myblogx/conf/site"
	"myblogx/internal/apperr"
	"myblogx/internal/platform/secretbox"
	"myblogx/utils/envyaml"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// defaultSettingsFileName 是默认值文件名；与 settings.yaml 同目录。
const defaultSettingsFileName = "site_default_settings.yaml"

// RuntimeConfig 是一份完整的运行时配置。
type RuntimeConfig struct {
	Site          conf.Site
	AI            conf.AI
	Mail          conf.Mail
	Storage       conf.QiNiu
	OAuth         conf.QQ
	SMS           conf.SMS
	Log           conf.Logrus
	Deco          conf.Deco
	ImageGC       conf.ImageGC
	ContentFilter conf.ContentFilter
	// 第 11 段：图形验证码的图形与时效参数及入口闸门（conf.Captcha）。
	Captcha conf.Captcha
}

func cloneStrings(src []string) []string {
	if src == nil {
		return nil
	}
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}

func cloneAIProvider(src *conf.AIProvider) *conf.AIProvider {
	if src == nil {
		return nil
	}
	cp := *src
	if src.Fields != nil {
		cp.Fields = make(map[string]string, len(src.Fields))
		for fk, fv := range src.Fields {
			cp.Fields[fk] = fv
		}
	}
	return &cp
}

// clone 返回一份深拷贝副本，避免调用方修改切片、map 或指针字段时污染进程内缓存。
func (c RuntimeConfig) clone() RuntimeConfig {
	out := c
	out.AI.QuickPrompts = cloneStrings(c.AI.QuickPrompts)
	if c.AI.SceneSkills != nil {
		out.AI.SceneSkills = make(map[string][]string, len(c.AI.SceneSkills))
		for k, v := range c.AI.SceneSkills {
			out.AI.SceneSkills[k] = cloneStrings(v)
		}
	}
	if c.AI.Profiles != nil {
		out.AI.Profiles = make(map[string]conf.AIProfile, len(c.AI.Profiles))
		for k, v := range c.AI.Profiles {
			out.AI.Profiles[k] = v
		}
	}
	if c.AI.SceneRoutes != nil {
		out.AI.SceneRoutes = make(map[string]string, len(c.AI.SceneRoutes))
		for k, v := range c.AI.SceneRoutes {
			out.AI.SceneRoutes[k] = v
		}
	}
	out.AI.Agent.EnabledTools = cloneStrings(c.AI.Agent.EnabledTools)
	out.AI.Agent.EnabledClientActions = cloneStrings(c.AI.Agent.EnabledClientActions)
	out.AI.Agent.DOMAllowedActions = cloneStrings(c.AI.Agent.DOMAllowedActions)
	out.AI.Active = cloneAIProvider(c.AI.Active)
	if c.AI.Providers != nil {
		out.AI.Providers = make(map[string]*conf.AIProvider, len(c.AI.Providers))
		for k, v := range c.AI.Providers {
			if v == nil {
				continue
			}
			out.AI.Providers[k] = cloneAIProvider(v)
		}
	}
	out.Storage.Whitelist = cloneStrings(c.Storage.Whitelist)
	if c.ContentFilter.Words != nil {
		out.ContentFilter.Words = make([]conf.ContentFilterWord, len(c.ContentFilter.Words))
		copy(out.ContentFilter.Words, c.ContentFilter.Words)
	}
	out.ContentFilter.Whitelist = cloneStrings(c.ContentFilter.Whitelist)
	out.ContentFilter.WhitelistPhrases = cloneStrings(c.ContentFilter.WhitelistPhrases)
	return out
}

// RuntimeConfigService 负责运行时配置的加载、缓存与更新。
//
// 该服务通过构造器显式注入，避免 package 级全局状态。
type RuntimeConfigService struct {
	defaults conf.RuntimeDefaults
	logger   *logrus.Logger
	db       *gorm.DB

	// logApplier 在日志配置被改动后调用，用来把级别真正下发给 logger。
	//
	// 做成回调而不是直接调 core：平台包不能依赖 core（core 依赖本包，会成环）。
	// 也不能自己 SetLevel —— logger 实例是别人的，本包只是存配置。
	logApplier func(conf.Logrus)

	// sealer 负责把配置里的密钥加密落库；nil 表示没配主密钥（只读历史明文）。
	sealer *secretbox.Box

	// writeMu 串行化所有写事务（Mutate），保证「加锁读现值 → 校验/归一化 → 事务落库 → 换缓存」无竞态，
	// 同时不阻塞并发只读（Snapshot 仅持 mu.RLock）。
	writeMu sync.Mutex

	mu    sync.RWMutex
	cache *RuntimeConfig
}

// NewRuntimeConfigService 构造服务。
//
// defaults 是各段默认值：数据库里缺段、或缺字段时用它补齐。
func NewRuntimeConfigService(defaults conf.RuntimeDefaults, logger *logrus.Logger, db *gorm.DB) *RuntimeConfigService {
	return &RuntimeConfigService{
		defaults: defaults,
		logger:   logger,
		db:       db,
	}
}

// SetLogApplier 注册日志配置的下发回调。
//
// 装配层在构造后立刻调用；不注册时 UpdateLog 只落库 + 刷缓存，
// 日志级别要等重启才对新的日志语句生效。
func (s *RuntimeConfigService) SetLogApplier(fn func(conf.Logrus)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logApplier = fn
}

// LoadDefaults 从 site_default_settings.yaml 读业务配置默认值。
//
// 只读业务段（site / ai / mail / storage / oauth / deco）；日志默认值
// 属于进程级配置，来自 settings.yaml，由装配层填进 RuntimeDefaults.Log。
func LoadDefaults(configFile string) (conf.RuntimeDefaults, error) {
	var out conf.RuntimeDefaults
	if configFile == "" {
		return out, apperr.New(apperr.CodeRuntimeConfigPathMissing)
	}
	file := filepath.Join(filepath.Dir(configFile), defaultSettingsFileName)
	byteData, err := os.ReadFile(file)
	if err != nil {
		return out, err
	}
	if err := envyaml.Unmarshal(byteData, &out); err != nil {
		return out, apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, err)
	}
	return out, nil
}

// ── 读取 ──────────────────────────────────────────────────────

// Snapshot 返回当前生效的完整运行时配置副本（深拷贝切片与 map 字段）。
func (s *RuntimeConfigService) Snapshot() RuntimeConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshotLocked().clone()
}

// GetRuntimeConfig 返回当前生效的完整配置。
func (s *RuntimeConfigService) GetRuntimeConfig() RuntimeConfig {
	return s.Snapshot()
}

// GetRuntimeSite 返回站点配置。
func (s *RuntimeConfigService) GetRuntimeSite() conf.Site {
	return s.GetRuntimeConfig().Site
}

// GetRuntimeLogin 返回登录策略：密码登录开关与登录失败限流。
//
// 只剩这两件事（票 481）：通道开关与发码参数各自由 GetRuntimeMail /
// GetRuntimeSMS / GetRuntimeOAuth / GetRuntimeCaptcha 给出。
func (s *RuntimeConfigService) GetRuntimeLogin() siteconf.Login {
	return s.GetRuntimeSite().Login
}

// GetRuntimeArticle 返回文章相关开关。
func (s *RuntimeConfigService) GetRuntimeArticle() siteconf.Article {
	return s.GetRuntimeSite().Article
}

// GetRuntimeChat 返回私信的站点级策略（陌生人开关 + 发送限流参数）。
//
// 每次发送都现读，所以后台改完立即生效，不需要重启。
func (s *RuntimeConfigService) GetRuntimeChat() siteconf.Chat {
	return s.GetRuntimeSite().Chat
}

// GetRuntimeAI 返回 AI 配置。
func (s *RuntimeConfigService) GetRuntimeAI() conf.AI {
	return s.GetRuntimeConfig().AI
}

// GetRuntimeMail 返回邮件（腾讯云 SES）配置。
func (s *RuntimeConfigService) GetRuntimeMail() conf.Mail {
	return s.GetRuntimeConfig().Mail
}

// GetRuntimeStorage 返回对象存储配置。
func (s *RuntimeConfigService) GetRuntimeStorage() conf.QiNiu {
	return s.GetRuntimeConfig().Storage
}

// GetRuntimeOAuth 返回第三方登录配置。
func (s *RuntimeConfigService) GetRuntimeOAuth() conf.QQ {
	return s.GetRuntimeConfig().OAuth
}

// GetRuntimeSMS 返回短信通道配置。
//
// 每次现读：后台改完密钥/模板要立刻生效，不能要求重启。
func (s *RuntimeConfigService) GetRuntimeSMS() conf.SMS {
	return s.GetRuntimeConfig().SMS
}

// GetRuntimeLog 返回日志配置。
func (s *RuntimeConfigService) GetRuntimeLog() conf.Logrus {
	return s.GetRuntimeConfig().Log
}

// GetRuntimeDeco 返回装饰配置。
func (s *RuntimeConfigService) GetRuntimeDeco() conf.Deco {
	return s.GetRuntimeConfig().Deco
}

// GetRuntimeImageGC 返回孤儿图回收的运行配置。
//
// 用它的地方都必须"每次现读"（在扫描/任务里取，而不是启动时捕获）：
// 冷静期与单次上限是运维随时会调的参数，改完不该要求重启。
func (s *RuntimeConfigService) GetRuntimeImageGC() conf.ImageGC {
	return s.GetRuntimeConfig().ImageGC
}

// GetRuntimeContentFilter 返回全站词表段。
//
// 每次现读：后台保存词表后要立刻生效，不能要求重启（引擎重建由调用方在保存路径上做，
// 本包只负责把最新值交出去）。
func (s *RuntimeConfigService) GetRuntimeContentFilter() conf.ContentFilter {
	return s.GetRuntimeConfig().ContentFilter
}

// GetRuntimeCaptcha 返回图形验证码段。
//
// 每次现读：图片参数与有效期改了就该立刻生效，不能要求重启 —— 生成请求每次
// 都按现值构建驱动、按现值写 TTL。
func (s *RuntimeConfigService) GetRuntimeCaptcha() conf.Captcha {
	return s.GetRuntimeConfig().Captcha
}

// snapshotLocked 返回缓存的一份副本；缓存为空时回退到默认值。
//
// 返回副本而不是指针：调用方拼装响应时可能改字段（例如把密钥换成占位符），
// 直接给出缓存指针会让"读"变成"写"。
func (s *RuntimeConfigService) snapshotLocked() *RuntimeConfig {
	if s.cache != nil {
		cfg := *s.cache
		return &cfg
	}
	return &RuntimeConfig{
		Site:          s.defaults.Site,
		AI:            s.defaults.AI,
		Mail:          s.defaults.Mail,
		Storage:       s.defaults.Storage,
		OAuth:         s.defaults.OAuth,
		SMS:           s.defaults.SMS,
		Log:           s.defaults.Log,
		Deco:          s.defaults.Deco,
		ImageGC:       s.defaults.ImageGC,
		ContentFilter: s.defaults.ContentFilter,
		Captcha:       s.defaults.Captcha,
	}
}

// ── 加载 ──────────────────────────────────────────────────────

// InitRuntimeConfig 会在启动时把运行时配置从数据库加载到内存。
// 数据库里缺某个段时，会用该段的默认值补一行进去。
func (s *RuntimeConfigService) InitRuntimeConfig() error {
	if s.db == nil {
		return apperr.New(apperr.CodeRuntimeConfigDBMissing)
	}
	if !s.db.Migrator().HasTable(&runtimeConfigRow{}) {
		return apperr.New(apperr.CodeRuntimeConfigTableMissing)
	}

	var loaded *RuntimeConfig
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		payloads, err := loadPayloads(tx)
		if err != nil {
			return err
		}
		loaded = s.decodeAll(payloads)
		return s.seedMissing(tx, payloads)
	}); err != nil {
		return err
	}

	s.setCache(loaded)
	// 第 11 段 content_filter 的旧词合并（首启时把 site.article.moderation /
	// site.comment.moderation 并进新段）已随词表机审退场删除（票 401）：旧的两段
	// 配置结构不再存在，合并的来源与目标都没有了。
	return nil
}

// LoadRuntimeConfig 只读加载运行时配置：与 InitRuntimeConfig 读同一条路径，但**不写库**。
//
// 给只读命令用（`-filter-coverage` 这类体检）。区别只有一个，但很要紧：
// InitRuntimeConfig 会在库里缺某个段时 seedMissing 补一行默认值 —— 对启动来说这是
// 正确的（否则运行期没有该段），对一个号称"只读体检"的命令却是改数据。运维会在
// 事故复盘里问"体检动没动库"，答案必须是没动。
func (s *RuntimeConfigService) LoadRuntimeConfig() error {
	if s.db == nil {
		return apperr.New(apperr.CodeRuntimeConfigDBMissing)
	}
	if !s.db.Migrator().HasTable(&runtimeConfigRow{}) {
		return apperr.New(apperr.CodeRuntimeConfigTableMissing)
	}

	var loaded *RuntimeConfig
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		payloads, err := loadPayloads(tx)
		if err != nil {
			return err
		}
		loaded = s.decodeAll(payloads)
		return nil
	}); err != nil {
		return err
	}

	s.setCache(loaded)
	return nil
}

// loadPayloads 读出所有段，返回 name → payload。
//
// 只取未软删除的行：软删除在这里的语义是"这段配置作废、回到默认值"。
// 对应的行随后会被 seedMissing 恢复成默认值，不会一直挂在库里。
func loadPayloads(tx *gorm.DB) (map[string]string, error) {
	var rows []runtimeConfigRow
	if err := tx.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Name] = row.Payload
	}
	return out, nil
}

// decodeAll 把库里读到的各段合并默认值后解码成强类型。
//
// 单段解码失败不让整个进程起不来：记一条 warn 并按默认值处理那一段。
// 理由是"配置坏了"和"数据库连不上"的严重性不同 —— 前者应该降级可用，
// 后者才该拦住启动。
func (s *RuntimeConfigService) decodeAll(payloads map[string]string) *RuntimeConfig {
	out := &RuntimeConfig{}
	for _, entry := range RegisteredSections() {
		value := entry.Decode(s, payloads)
		if !entry.Apply(out, value) {
			panic(fmt.Sprintf("运行时配置：段 %s 的解码结果类型与注册表不一致", entry.Name))
		}
	}
	// 解密到内存：库里的密文只在这一层变成明文，上层（发信/上传/OAuth）无感。
	s.openForUse(out)
	return out
}

// decodeOrDefault 解析单段，失败时记 warn 并回退该段默认值。
func decodeOrDefault[T any](name SectionName, defaults T, payloads map[string]string, logger *logrus.Logger) T {
	out, err := decodeSection(name, defaults, payloads)
	if err != nil {
		if logger != nil {
			logger.Warnf("运行时配置：段 %s 解析失败，回退默认值: %v", name, err)
		}
		return defaults
	}
	return out
}

// decodeSection 把某段的默认值与库里存的 JSON 合并后解码。
//
// 合并是按字段做的：库里那段 JSON 少哪个字段就用默认值补哪个。
// 所以"新增一个配置字段"不需要写数据迁移，也不需要给老行补值。
func decodeSection[T any](name SectionName, defaults T, payloads map[string]string) (T, error) {
	var out T
	merged, err := mergeJSON(defaults, payloads[string(name)])
	if err != nil {
		return out, apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, err)
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return out, apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, err)
	}
	return out, nil
}

// seedMissing 给库里没有的段补一行默认值。
//
// 走 upsertPayload 而不是直接 Create：本表在 name 上有唯一索引，若某段曾被
// 软删除（行还在、只是 deleted_at 非空），直接 Create 会撞索引让启动失败。
// upsertPayload 会把软删除行恢复并用默认值覆盖，这正是想要的语义。
func (s *RuntimeConfigService) seedMissing(tx *gorm.DB, payloads map[string]string) error {
	for _, entry := range RegisteredSections() {
		name := string(entry.Name)
		if _, ok := payloads[name]; ok {
			continue
		}
		raw, err := json.Marshal(entry.Defaults(s.defaults))
		if err != nil {
			return apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, err)
		}
		if err := upsertPayload(tx, name, string(raw)); err != nil {
			return err
		}
	}
	return nil
}

func (s *RuntimeConfigService) setCache(cfg *RuntimeConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg == nil {
		s.cache = nil
		return
	}
	cp := cfg.clone()
	s.cache = &cp
}

// ── 更新 ──────────────────────────────────────────────────────

// Mutate 在写锁保护下对指定配置段执行原子「读-改-写」：
//  1. 校验 sections 非空且全部在 sectionRegistry 登记（去重保序）；
//  2. 在写锁内深拷贝当前配置，调用 fn(&draft) 执行校验、归一化与改写；
//     fn 返回错误时直接中止，不触碰数据库与缓存；
//  3. 对待写段在副本上加密密钥字段并序列化；
//  4. 在单个数据库事务内 upsert 所有待写段；
//  5. 事务提交后将明文 draft 原子换入内存缓存；
//  6. 执行提交后钩子（如 log 段变更后下发 logApplier）。
func (s *RuntimeConfigService) Mutate(sections []SectionName, fn func(*RuntimeConfig) error) error {
	if s.db == nil {
		return apperr.New(apperr.CodeRuntimeConfigDBMissing)
	}
	if len(sections) == 0 {
		return fmt.Errorf("运行时配置：未指定待更新的配置段")
	}
	if fn == nil {
		return fmt.Errorf("运行时配置：未提供更新回调")
	}

	entries := make([]sectionEntry, 0, len(sections))
	seen := make(map[SectionName]struct{}, len(sections))
	hasLog := false
	for _, name := range sections {
		if _, dup := seen[name]; dup {
			continue
		}
		entry, ok := LookupSection(string(name))
		if !ok {
			return fmt.Errorf("运行时配置：段 %s 未在注册表登记", name)
		}
		seen[name] = struct{}{}
		entries = append(entries, entry)
		if name == SectionLog {
			hasLog = true
		}
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.RLock()
	base := s.snapshotLocked().clone()
	box := s.sealer
	logApplier := s.logApplier
	s.mu.RUnlock()

	draft := base.clone()
	if err := fn(&draft); err != nil {
		return err
	}

	type pendingWrite struct {
		name    SectionName
		payload string
	}
	writes := make([]pendingWrite, 0, len(entries))
	for _, entry := range entries {
		persisted, err := sealSectionForStore(box, entry, draft)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(persisted)
		if err != nil {
			return apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, err)
		}
		writes = append(writes, pendingWrite{name: entry.Name, payload: string(raw)})
	}

	if err := s.db.Transaction(func(tx *gorm.DB) error {
		for _, item := range writes {
			if err := upsertPayload(tx, string(item.name), item.payload); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}

	// 仅把本次声明并已落库的段同步进缓存，避免回调误改未声明段导致内存与数据库漂移。
	committed := base.clone()
	for _, entry := range entries {
		if !entry.Apply(&committed, entry.Extract(&draft)) {
			panic(fmt.Sprintf("运行时配置：段 %s 的写入结果类型与注册表不一致", entry.Name))
		}
	}

	s.mu.Lock()
	cp := committed.clone()
	s.cache = &cp
	s.mu.Unlock()

	if hasLog && logApplier != nil {
		logApplier(committed.Log)
	}
	return nil
}

// UpdateSite 覆盖站点配置并刷新缓存。
func (s *RuntimeConfigService) UpdateSite(site conf.Site) error {
	return s.Mutate([]SectionName{SectionSite}, func(cfg *RuntimeConfig) error {
		cfg.Site = site
		return nil
	})
}

// UpdateAI 覆盖 AI 配置并刷新缓存。
func (s *RuntimeConfigService) UpdateAI(ai conf.AI) error {
	return s.Mutate([]SectionName{SectionAI}, func(cfg *RuntimeConfig) error {
		cfg.AI = ai
		return nil
	})
}

// UpdateMail 覆盖邮件配置并刷新缓存。
func (s *RuntimeConfigService) UpdateMail(mail conf.Mail) error {
	return s.Mutate([]SectionName{SectionMail}, func(cfg *RuntimeConfig) error {
		cfg.Mail = mail
		return nil
	})
}

// UpdateStorage 覆盖对象存储配置并刷新缓存。
func (s *RuntimeConfigService) UpdateStorage(storage conf.QiNiu) error {
	return s.Mutate([]SectionName{SectionStorage}, func(cfg *RuntimeConfig) error {
		cfg.Storage = storage
		return nil
	})
}

// UpdateOAuth 覆盖第三方登录配置并刷新缓存。
func (s *RuntimeConfigService) UpdateOAuth(oauth conf.QQ) error {
	return s.Mutate([]SectionName{SectionOAuth}, func(cfg *RuntimeConfig) error {
		cfg.OAuth = oauth
		return nil
	})
}

// UpdateSMS 覆盖短信通道配置并刷新缓存。
func (s *RuntimeConfigService) UpdateSMS(sms conf.SMS) error {
	return s.Mutate([]SectionName{SectionSMS}, func(cfg *RuntimeConfig) error {
		cfg.SMS = sms
		return nil
	})
}

// UpdateLog 覆盖日志配置并刷新缓存，并把级别下发给 logger。
//
// 本包不持有 logger，所以下发通过构造时注册的回调完成（见 SetLogApplier）。
func (s *RuntimeConfigService) UpdateLog(log conf.Logrus) error {
	return s.Mutate([]SectionName{SectionLog}, func(cfg *RuntimeConfig) error {
		cfg.Log = log
		return nil
	})
}

// UpdateDeco 覆盖装饰配置并刷新缓存。
func (s *RuntimeConfigService) UpdateDeco(deco conf.Deco) error {
	return s.Mutate([]SectionName{SectionDeco}, func(cfg *RuntimeConfig) error {
		cfg.Deco = deco
		return nil
	})
}

// UpdateImageGC 覆盖孤儿图回收的运行配置并刷新缓存。
func (s *RuntimeConfigService) UpdateImageGC(imageGC conf.ImageGC) error {
	return s.Mutate([]SectionName{SectionImageGC}, func(cfg *RuntimeConfig) error {
		cfg.ImageGC = imageGC
		return nil
	})
}

// UpdateContentFilter 覆盖全站词表段并刷新缓存。
//
// 缓存刷新是"立即生效"的那一半；另一半（按新词表重建过滤引擎）由站点用例层在
// 保存路径上调用，请求路径不做构建。
func (s *RuntimeConfigService) UpdateContentFilter(contentFilter conf.ContentFilter) error {
	return s.Mutate([]SectionName{SectionContentFilter}, func(cfg *RuntimeConfig) error {
		cfg.ContentFilter = contentFilter
		return nil
	})
}

// UpdateCaptcha 覆盖图形验证码段并刷新缓存。
//
// 与词表段不同，这里没有"重建"这一步：生成请求每次都按配置现值构建驱动，
// 缓存刷新本身就是全部生效路径。
func (s *RuntimeConfigService) UpdateCaptcha(captcha conf.Captcha) error {
	return s.Mutate([]SectionName{SectionCaptcha}, func(cfg *RuntimeConfig) error {
		cfg.Captcha = captcha
		return nil
	})
}

// updateSection 是单段按段名写入的包内辅助（供注册表漏登记测试使用）。
func updateSection[T any](s *RuntimeConfigService, name SectionName, value T) error {
	return s.Mutate([]SectionName{name}, func(cfg *RuntimeConfig) error {
		entry, ok := LookupSection(string(name))
		if !ok {
			return fmt.Errorf("运行时配置：段 %s 未在注册表登记", name)
		}
		if !entry.Apply(cfg, value) {
			return fmt.Errorf("运行时配置：段 %s 的值类型与注册表不一致", name)
		}
		return nil
	})
}

// upsertPayload 按 name 更新或插入一行。
//
// 查询必须带 Unscoped：本表在 name 上有唯一索引，而 gorm 的软删除只是把
// deleted_at 填上、行还在表里。若用默认 scope 查就会"看不见"被软删除的行，
// 于是走 INSERT 分支、撞唯一索引，表现为后台保存永久报错。
// 查到软删除行时把它恢复（deleted_at 置空）并写入新值。
//
// 用 Find 而不是 Take：这段在启动时会对每个缺失的段各跑一次，
// Take 的 ErrRecordNotFound 会把 gorm 的 record not found 日志刷满。
func upsertPayload(tx *gorm.DB, name, payload string) error {
	var rows []runtimeConfigRow
	if err := tx.Unscoped().Where("name = ?", name).Limit(1).Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return tx.Create(&runtimeConfigRow{Name: name, Payload: payload}).Error
	}

	row := rows[0]
	if row.DeletedAt.Valid {
		return tx.Unscoped().Model(&row).
			Updates(map[string]any{"payload": payload, "deleted_at": nil}).Error
	}
	return tx.Model(&row).Updates(map[string]any{"payload": payload}).Error
}
