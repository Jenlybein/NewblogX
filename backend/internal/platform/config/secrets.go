package config

import (
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"myblogx/internal/apperr"
	"myblogx/internal/platform/secretbox"
)

// 本文件负责"运行时配置里的密钥不以明文落库"，并从 sectionRegistry.Secrets
// 唯一事实源派生五处操作：落库加密、读入解密、历史明文迁移、后台回显遮蔽、占位符回滚。
//
// 三条不变量：
//
//  1. **写库前加密**：所有在 sectionRegistry.Secrets 登记的密钥字段
//     （mail.secret_key / storage.secret_key / oauth.app_key / sms.access_key_secret）
//     在序列化成 JSON 之前先过 secretbox，库里只出现 `enc:v1:...`。
//  2. **内存里是明文**：缓存与各段的 Getter 拿到的仍是明文，调用方（发信、上传、
//     OAuth 跳转、短信）无需知道加密存在。
//  3. **后台仍然可配**：接口回显的是占位符（`******`），管理员照旧能填新值覆盖；
//     只是永远读不回旧值。所以"能在后台配"与"库里不存明文"同时成立。

// SetSealer 注入主密钥。
//
// 允许为 nil：没配 `BLOGX_CONFIG_SECRET_KEY` 的部署仍要能启动（读历史明文、
// 发信、上传都正常），只是**不能再写入新的密钥** —— 那会在写入时明确报错，
// 而不是悄悄存明文。
func (s *RuntimeConfigService) SetSealer(box *secretbox.Box) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sealer = box
}

// Sealer 返回当前主密钥（测试与迁移命令用）。
func (s *RuntimeConfigService) Sealer() *secretbox.Box {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sealer
}

// MaskSecrets 返回一份配置副本，把 sectionRegistry 里全部已登记的密钥字段替换为 SensitivePlaceholder。
func MaskSecrets(cfg RuntimeConfig) RuntimeConfig {
	out := cfg.clone()
	for _, entry := range RegisteredSections() {
		for _, sf := range entry.Secrets {
			*sf.Ptr(&out) = SensitivePlaceholder
		}
	}
	return out
}

// ResolveSectionSecrets 把 incoming 中某段已登记的密钥字段相对 current 做占位符回滚：
// 占位符 = 保留 current 明文、空串 = 真清除、其它字符串 = 覆盖。
func ResolveSectionSecrets(name SectionName, incoming, current *RuntimeConfig) {
	entry, ok := LookupSection(string(name))
	if !ok || incoming == nil || current == nil {
		return
	}
	for _, sf := range entry.Secrets {
		*sf.Ptr(incoming) = ResolveSensitive(*sf.Ptr(incoming), *sf.Ptr(current))
	}
}

// errSecretPlaceholderNotAllowed 兜底拦截未经过 ResolveSensitive 回滚的占位符，
// 确保 SensitivePlaceholder（"******"）永不作为真实密钥落库。
var errSecretPlaceholderNotAllowed = errors.New("config: unresolved sensitive placeholder cannot be persisted")

// sealSectionForStore 返回某段"要落库的那一份"：已登记的密钥字段换成密文，其余原样。
//
// 在副本上操作而不是就地改：调用方传进来的是要进缓存的明文，就地改会让缓存里也变成密文。
func sealSectionForStore(box *secretbox.Box, entry sectionEntry, cfg RuntimeConfig) (any, error) {
	if len(entry.Secrets) == 0 {
		return entry.Extract(&cfg), nil
	}
	sealedCfg := cfg
	for _, sf := range entry.Secrets {
		field := sf.Ptr(&sealedCfg)
		if *field == SensitivePlaceholder {
			return nil, apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, errSecretPlaceholderNotAllowed)
		}
		sealed, err := box.Seal(*field)
		if err != nil {
			return nil, secretStoreError(err)
		}
		*field = sealed
	}
	return entry.Extract(&sealedCfg), nil
}

// openForUse 把内存里的密文解回明文（按 sectionRegistry.Secrets 遍历）。
//
// 解密失败**不清空也不中断**：清空会让"主密钥配错了"表现成"邮件突然发不出去"，
// 而真正的原因（密钥不匹配）只会在日志里；这里保留密文，让下一次请求继续报同样的
// 错，同时打一条明确的日志。
func (s *RuntimeConfigService) openForUse(cfg *RuntimeConfig) {
	box := s.Sealer()
	if box == nil {
		return
	}
	for _, entry := range RegisteredSections() {
		for _, sf := range entry.Secrets {
			s.openIn(box, sf.Label, sf.Ptr(cfg))
		}
	}
}

// openIn 把单个字段的密文解成明文；不是密文就跳过，解密失败只记日志并保留密文。
func (s *RuntimeConfigService) openIn(box *secretbox.Box, label string, field *string) {
	if !secretbox.IsSealed(*field) {
		return
	}
	plain, err := box.Open(*field)
	if err != nil {
		s.warnOpenFailed(label, err)
		return
	}
	*field = plain
}

// secretStoreError 把"没有主密钥"翻成面向运维的错误码。
//
// 其它错误（随机数、加密失败）原样透出：那些是真 bug，不该被一个"去配环境变量"
// 的提示盖住。
func secretStoreError(err error) error {
	if errors.Is(err, secretbox.ErrNoMasterKey) {
		return apperr.New(apperr.CodeRuntimeConfigSecretUnavailable)
	}
	return apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, err)
}

// EncryptStoredSecrets 把库里已存的明文密钥加密，返回实际改动的段数。
//
// 幂等：已是密文或空值跳过。字段清单直接派生自 sectionRegistry.Secrets，
// 只处理含密钥字段的配置段，其余配置原样保留。
func (s *RuntimeConfigService) EncryptStoredSecrets(box *secretbox.Box) (int, error) {
	if s.db == nil {
		return 0, apperr.New(apperr.CodeRuntimeConfigDBMissing)
	}
	if box == nil {
		return 0, apperr.New(apperr.CodeRuntimeConfigSecretUnavailable)
	}

	changed := 0
	err := s.db.Transaction(func(tx *gorm.DB) error {
		payloads, err := loadPayloads(tx)
		if err != nil {
			return err
		}

		for _, entry := range RegisteredSections() {
			if len(entry.Secrets) == 0 {
				continue
			}
			if _, ok := payloads[string(entry.Name)]; !ok {
				continue
			}
			decoded, err := entry.DecodeStrict(s.defaults, payloads)
			if err != nil {
				return err
			}
			var scratch RuntimeConfig
			if !entry.Apply(&scratch, decoded) {
				return fmt.Errorf("运行时配置：段 %s 的解码结果类型与注册表不一致", entry.Name)
			}
			sectionChanged := false
			for _, sf := range entry.Secrets {
				field := sf.Ptr(&scratch)
				if secretbox.IsSealed(*field) || *field == "" {
					continue
				}
				sealed, err := box.Seal(*field)
				if err != nil {
					return secretStoreError(err)
				}
				*field = sealed
				sectionChanged = true
			}
			if !sectionChanged {
				continue
			}
			if err := writeSection(tx, entry.Name, entry.Extract(&scratch)); err != nil {
				return err
			}
			changed++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return changed, nil
}

// writeSection 把一段配置序列化后 upsert 进库。
func writeSection(tx *gorm.DB, name SectionName, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return apperr.Wrap(apperr.CodeRuntimeConfigDecodeFailed, err)
	}
	return upsertPayload(tx, string(name), string(raw))
}

func (s *RuntimeConfigService) warnOpenFailed(field string, err error) {
	if s.logger != nil {
		s.logger.Errorf("运行时配置：%s 解密失败，该字段保持不可用（检查 %s 是否与加密时一致）: %v",
			field, secretbox.EnvKey, err)
	}
}
