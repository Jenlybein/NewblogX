package domain

// AuditSource 是审核状态变更的来源。
//
// 用来区分自动通道（七牛回调、暂存回调、主动审核）、超时扫描与人工审核：
// 同一组状态转移对不同来源的合法性不同（例如 review → pass 只允许人工放行，
// 迟到的自动回调不得把疑似图翻回通过；timeout 只盯 pending）。
type AuditSource string

const (
	// AuditSourceCallback 七牛审核回调。
	AuditSourceCallback AuditSource = "callback"
	// AuditSourcePendingCallback 入库前已到达并暂存的七牛审核回调。
	AuditSourcePendingCallback AuditSource = "callback-pending"
	// AuditSourceActive 服务端入库后主动调用七牛内容审核。
	AuditSourceActive AuditSource = "api"
	// AuditSourceTimeout 审核超时定时扫描（仅把 pending 推入人工队列）。
	AuditSourceTimeout AuditSource = "timeout"
	// AuditSourceManual 管理员人工审核（放行 / 驳回）。
	AuditSourceManual AuditSource = "manual"
)

// CanTransition 判断在给定来源下，状态能否从 s 转移到 next。
//
// 状态机规则（ADR-0034 决策 2、4）：
//  1. 同状态不重复写（幂等）；
//  2. block 是终局，任何来源都不能把它改回其他状态；
//  3. 自动通道（callback / callback-pending / api）只产出 pass / review / block，
//     在 pending 或历史 unknown 上接受任意结论；已有结论后严格按严重度格
//     block > review > pass 单调升级，绝不允许 review → pass 或 pass → pending；
//  4. 超时扫描（timeout）只把 pending 推进 review，不重复触碰已在 review 的图；
//  5. 人工审核（manual）：放行（→ pass）只允许从 pending / review 发起；
//     驳回（→ block）允许从任意非 block 状态发起。
func (s Status) CanTransition(next Status, source AuditSource) bool {
	if s == next || s == StatusBlocked || next == StatusUnknown {
		return false
	}

	switch source {
	case AuditSourceCallback, AuditSourcePendingCallback, AuditSourceActive:
		nextRank, ok := auditVerdictRank(next)
		if !ok {
			return false
		}
		if s == StatusPending || s == StatusUnknown {
			return true
		}
		curRank, ok := auditVerdictRank(s)
		if !ok {
			// deleted / orphaned 不再接受自动审核结论覆盖。
			return false
		}
		return nextRank > curRank

	case AuditSourceTimeout:
		return s == StatusPending && next == StatusReviewing

	case AuditSourceManual:
		switch next {
		case StatusPass:
			return s == StatusPending || s == StatusReviewing
		case StatusBlocked:
			return true
		default:
			return false
		}

	default:
		return false
	}
}

// auditVerdictRank 返回自动审核结论的严重度序号（block > review > pass）。
func auditVerdictRank(s Status) (int, bool) {
	switch s {
	case StatusPass:
		return 1, true
	case StatusReviewing:
		return 2, true
	case StatusBlocked:
		return 3, true
	default:
		return 0, false
	}
}
