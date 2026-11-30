package domain

// QualityClearance 是「允许将待可见文章放开为公开」的质量凭据（ADR-0030）。
//
// 用具名值对象替代裸 bool：调用方无法随手硬编码 `true` 绕过质量闸门，
// 零值 `QualityClearance{}` 无效，会被 PublishForCompliance 拒绝并返回 ErrQualityNotApproved。
// 只有两种合法来源：
//   - QualityClearancePassed：质量闸门已实际判定通过；
//   - QualityClearanceNotConfigured：当前策略未启用质量闸门（评分关、闸门关或免审核）。
type QualityClearance struct {
	reason string
}

const (
	qualityClearanceReasonPassed        = "gate_passed"
	qualityClearanceReasonNotConfigured = "gate_not_configured"
)

// QualityClearancePassed 表示质量闸门已判定通过。
func QualityClearancePassed() QualityClearance {
	return QualityClearance{reason: qualityClearanceReasonPassed}
}

// QualityClearanceNotConfigured 表示当前策略未启用质量闸门，无需质量分数即可放行。
func QualityClearanceNotConfigured() QualityClearance {
	return QualityClearance{reason: qualityClearanceReasonNotConfigured}
}

// Valid 判断凭据是否通过合法工厂获得。
func (c QualityClearance) Valid() bool {
	return c.reason == qualityClearanceReasonPassed || c.reason == qualityClearanceReasonNotConfigured
}

// Reason 返回凭据来源标识（用于日志与断言）。
func (c QualityClearance) Reason() string {
	return c.reason
}
