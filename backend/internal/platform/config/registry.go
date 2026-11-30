package config

import (
	"myblogx/conf"
)

// SectionName 是运行时配置段在库里的 name，也是 HTTP 具名端点与契约 schema
// 共用的那一份事实。十一段之外没有隐式段（原 upload 段已随 #418/#422 并入 storage 退场）。
type SectionName string

const (
	SectionSite    = "site"
	SectionAI      = "ai"
	SectionMail    = "mail"
	SectionStorage = "storage"
	SectionOAuth   = "oauth"
	SectionSMS     = "sms"
	SectionLog     = "log"
	SectionDeco    = "deco"
	SectionImageGC = "image_gc"
	// SectionContentFilter 是内容过滤词表段（ADR-0032）：全站唯一词表，只给后台读写。
	SectionContentFilter = "content_filter"
	// SectionCaptcha 是图形验证码段（ADR-0033）：图形与时效参数及入口闸门，只给后台读写。
	SectionCaptcha = "captcha"
)

// SecretField 描述一个配置段里的密钥字段，是落库加密、读入解密、历史明文迁移、
// 后台回显遮蔽与占位符回滚五处操作的唯一事实源。
type SecretField struct {
	// Label 用于日志标识，如 "mail.secret_key"。
	Label string
	// Ptr 从完整 RuntimeConfig 中取该密钥字段的指针。
	Ptr func(*RuntimeConfig) *string
}

// sectionEntry 是单段在注册表里的登记项。
type sectionEntry struct {
	Name SectionName
	// Defaults 取该段默认值（补种与空缓存回退）。
	Defaults func(conf.RuntimeDefaults) any
	// Decode 把 payloads 合并默认值后解码成该段的强类型值（单段解析失败记 warn 并回退默认值）。
	Decode func(*RuntimeConfigService, map[string]string) any
	// DecodeStrict 把 payloads 合并默认值后解码成该段的强类型值（解析失败直接返回错误，用于迁移）。
	DecodeStrict func(conf.RuntimeDefaults, map[string]string) (any, error)
	// Extract 从完整 RuntimeConfig 里取出该段的强类型值。
	Extract func(*RuntimeConfig) any
	// Apply 把已写入的值同步进缓存；返回 false 表示类型不匹配。
	Apply func(*RuntimeConfig, any) bool
	// Secrets 声明本段的敏感密钥字段（为空表示无密钥字段）。
	Secrets []SecretField
}

// sectionRegistry 是十一段唯一事实：补种、全量解码、缓存应用、加解密、迁移、
// 后台遮蔽与占位符回滚全部从它派生。漏登记的段在写入路径直接失败，不再"警告后缓存未更新"。
var sectionRegistry = []sectionEntry{
	{
		Name:     SectionSite,
		Defaults: func(d conf.RuntimeDefaults) any { return d.Site },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionSite, s.defaults.Site, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionSite, d.Site, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.Site },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.Site)
			if ok {
				c.Site = typed
			}
			return ok
		},
	},
	{
		Name:     SectionAI,
		Defaults: func(d conf.RuntimeDefaults) any { return d.AI },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionAI, s.defaults.AI, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionAI, d.AI, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.AI },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.AI)
			if ok {
				c.AI = typed
			}
			return ok
		},
	},
	{
		Name:     SectionMail,
		Defaults: func(d conf.RuntimeDefaults) any { return d.Mail },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionMail, s.defaults.Mail, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionMail, d.Mail, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.Mail },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.Mail)
			if ok {
				c.Mail = typed
			}
			return ok
		},
		Secrets: []SecretField{
			{Label: "mail.secret_key", Ptr: func(c *RuntimeConfig) *string { return &c.Mail.SecretKey }},
		},
	},
	{
		Name:     SectionStorage,
		Defaults: func(d conf.RuntimeDefaults) any { return d.Storage },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionStorage, s.defaults.Storage, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionStorage, d.Storage, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.Storage },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.QiNiu)
			if ok {
				c.Storage = typed
			}
			return ok
		},
		Secrets: []SecretField{
			{Label: "storage.secret_key", Ptr: func(c *RuntimeConfig) *string { return &c.Storage.SecretKey }},
		},
	},
	{
		Name:     SectionOAuth,
		Defaults: func(d conf.RuntimeDefaults) any { return d.OAuth },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionOAuth, s.defaults.OAuth, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionOAuth, d.OAuth, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.OAuth },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.QQ)
			if ok {
				c.OAuth = typed
			}
			return ok
		},
		Secrets: []SecretField{
			{Label: "oauth.app_key", Ptr: func(c *RuntimeConfig) *string { return &c.OAuth.AppKey }},
		},
	},
	{
		Name:     SectionSMS,
		Defaults: func(d conf.RuntimeDefaults) any { return d.SMS },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionSMS, s.defaults.SMS, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionSMS, d.SMS, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.SMS },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.SMS)
			if ok {
				c.SMS = typed
			}
			return ok
		},
		Secrets: []SecretField{
			{Label: "sms.access_key_secret", Ptr: func(c *RuntimeConfig) *string { return &c.SMS.AccessKeySecret }},
		},
	},
	{
		Name:     SectionLog,
		Defaults: func(d conf.RuntimeDefaults) any { return d.Log },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionLog, s.defaults.Log, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionLog, d.Log, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.Log },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.Logrus)
			if ok {
				c.Log = typed
			}
			return ok
		},
	},
	{
		Name:     SectionDeco,
		Defaults: func(d conf.RuntimeDefaults) any { return d.Deco },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionDeco, s.defaults.Deco, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionDeco, d.Deco, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.Deco },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.Deco)
			if ok {
				c.Deco = typed
			}
			return ok
		},
	},
	{
		Name:     SectionImageGC,
		Defaults: func(d conf.RuntimeDefaults) any { return d.ImageGC },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionImageGC, s.defaults.ImageGC, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionImageGC, d.ImageGC, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.ImageGC },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.ImageGC)
			if ok {
				c.ImageGC = typed
			}
			return ok
		},
	},
	{
		Name:     SectionContentFilter,
		Defaults: func(d conf.RuntimeDefaults) any { return d.ContentFilter },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionContentFilter, s.defaults.ContentFilter, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionContentFilter, d.ContentFilter, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.ContentFilter },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.ContentFilter)
			if ok {
				c.ContentFilter = typed
			}
			return ok
		},
	},
	{
		Name:     SectionCaptcha,
		Defaults: func(d conf.RuntimeDefaults) any { return d.Captcha },
		Decode: func(s *RuntimeConfigService, p map[string]string) any {
			return decodeOrDefault(SectionCaptcha, s.defaults.Captcha, p, s.logger)
		},
		DecodeStrict: func(d conf.RuntimeDefaults, p map[string]string) (any, error) {
			return decodeSection(SectionCaptcha, d.Captcha, p)
		},
		Extract: func(c *RuntimeConfig) any { return c.Captcha },
		Apply: func(c *RuntimeConfig, v any) bool {
			typed, ok := v.(conf.Captcha)
			if ok {
				c.Captcha = typed
			}
			return ok
		},
	},
}

// RegisteredSections 返回全部登记项（顺序稳定、只读）。
func RegisteredSections() []sectionEntry { return sectionRegistry }

// LookupSection 按段名查登记项；未登记返回 false。
func LookupSection(name string) (sectionEntry, bool) {
	for _, entry := range sectionRegistry {
		if string(entry.Name) == name {
			return entry, true
		}
	}
	return sectionEntry{}, false
}


