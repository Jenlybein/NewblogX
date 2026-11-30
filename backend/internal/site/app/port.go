package app

import "myblogx/internal/platform/config"

// RuntimeConfig 是运行时站点配置的读写端口（窄接口，2 个方法）。
//
// 具体实现是 platform/config 的 *RuntimeConfigService（直接满足本接口，无需透传桥）。
// 放在 app 层而非 domain 层：外部配置能力端口属于应用层职责（overview.md §2.5 / A12），
// 保持 site/domain 对 internal/platform 零依赖。
type RuntimeConfig interface {
	// Snapshot 返回当前生效的完整运行时配置副本。
	Snapshot() config.RuntimeConfig
	// Mutate 在写锁保护下对指定配置段执行原子「读-改-写」（单事务写库 + 刷新缓存）。
	Mutate(sections []config.SectionName, fn func(*config.RuntimeConfig) error) error
}
