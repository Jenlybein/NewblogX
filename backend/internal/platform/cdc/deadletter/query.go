package deadletter

import (
	"strings"
	"time"

	"myblogx/internal/kernel/ctype"

	"gorm.io/gorm"
)

// QueryOption 定义死信检索条件。
type QueryOption struct {
	Key            string
	Stream         string
	Status         string
	SourceTable    string
	Action         string
	ErrorCode      string
	StartAt        *time.Time
	EndAt          *time.Time
	CdcJobID       string
	CdcJobIDPrefix bool
	CdcJobIDs      []string
	Limit          int
	// Offset 跳过前 N 条（分页用）。0 表示从头开始。
	Offset int
}

// GetByID 按主键查询单条死信详情（含完整 payload_json）。
func GetByID(db *gorm.DB, id ctype.ID) (*Record, error) {
	if db == nil || id.IsZero() {
		return nil, gorm.ErrRecordNotFound
	}
	var rec Record
	if err := db.Where("id = ?", id).First(&rec).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

// Query 按条件检索死信记录，默认按 created_at 倒序返回。
func Query(db *gorm.DB, option QueryOption) ([]Record, error) {
	if db == nil {
		return nil, nil
	}

	limit := option.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	query := buildCond(db.Model(&Record{}), option)

	list := make([]Record, 0)
	if option.Offset > 0 {
		query = query.Offset(option.Offset)
	}
	if err := query.Order("created_at DESC").Limit(limit).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// Count 按同样的条件统计总数（分页要显示"共 N 条"）。
//
// 与 Query 共用 buildCond，避免"列表能查到但总数对不上"这种最难查的偏差。
func Count(db *gorm.DB, option QueryOption) (int64, error) {
	if db == nil {
		return 0, nil
	}
	var total int64
	if err := buildCond(db.Model(&Record{}), option).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

// buildCond 拼装检索条件。Query 与 Count 必须走同一份，否则分页总数会与列表不符。
func buildCond(query *gorm.DB, option QueryOption) *gorm.DB {
	if stream := strings.TrimSpace(option.Stream); stream != "" {
		query = query.Where("stream = ?", stream)
	}
	if status := strings.TrimSpace(option.Status); status != "" {
		query = query.Where("status = ?", status)
	}
	if sourceTable := strings.TrimSpace(option.SourceTable); sourceTable != "" {
		query = query.Where("source_table = ?", sourceTable)
	}
	if action := strings.TrimSpace(option.Action); action != "" {
		query = query.Where("action = ?", action)
	}
	if errorCode := strings.TrimSpace(option.ErrorCode); errorCode != "" {
		query = query.Where("error_code = ?", errorCode)
	}
	if option.StartAt != nil {
		query = query.Where("created_at >= ?", *option.StartAt)
	}
	if option.EndAt != nil {
		query = query.Where("created_at <= ?", *option.EndAt)
	}
	if jobID := strings.TrimSpace(option.CdcJobID); jobID != "" {
		if option.CdcJobIDPrefix {
			query = query.Where("cdc_job_id LIKE ?", jobID+"%")
		} else {
			query = query.Where("cdc_job_id = ?", jobID)
		}
	}
	if len(option.CdcJobIDs) > 0 {
		query = query.Where("cdc_job_id IN ?", option.CdcJobIDs)
	}
	if key := strings.TrimSpace(option.Key); key != "" {
		like := "%" + key + "%"
		query = query.Where(
			"(cdc_job_id LIKE ? OR source_table LIKE ? OR target_key LIKE ? OR error_code LIKE ? OR error_msg LIKE ?)",
			like, like, like, like, like,
		)
	}
	return query
}
