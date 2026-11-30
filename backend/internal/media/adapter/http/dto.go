package http

import (
	"time"

	"myblogx/internal/kernel/ctype"
)

// CreateTaskRequest 创建上传任务。
type CreateTaskRequest struct {
	FileName string `json:"file_name" binding:"required,max=255"`
	Size     int64  `json:"size" binding:"required"`
	MimeType string `json:"mime_type" binding:"required,max=128"`
	Hash     string `json:"hash" binding:"required,max=64"`
	// Purpose 声明用途：cover（16:9）/ avatar（1:1）。nil 表示请求体不带
	// 该字段（例如私信发图），确认时不校验比例；一旦出现（含空串）必须合法，
	// 非法值由用例层按明确错误码拒绝，不静默当作 cover。
	// 刻意不用 binding:"oneof"：那样非法值会被 gin 挡在适配器里，只回一句
	// 通用「参数错误」，调用方拿不到可判分支的错误码。
	Purpose *string `json:"purpose,omitempty" enums:"cover,avatar"`
}

// CreateTaskResponse 上传任务信息。
type CreateTaskResponse struct {
	SkipUpload  bool     `json:"skip_upload"`
	UploadID    ctype.ID `json:"upload_id"`
	Provider    string   `json:"provider"`
	Bucket      string   `json:"bucket"`
	ObjectKey   string   `json:"object_key"`
	UploadToken string   `json:"upload_token"`
	Region      string   `json:"region"`
	ExpireAt    string   `json:"expire_at"`
	MaxSize     int64    `json:"max_size"`
	ImageID     ctype.ID `json:"image_id"`
	// Status 是**任务**状态（pending / ready / failed）；秒传命中时任务即刻 ready。
	Status string `json:"status"`
	URL    string `json:"url"`
	Hash   string `json:"hash"`
	// AuditStatus 是**图片审核**状态（pending / pass / review / block …）。
	AuditStatus string `json:"audit_status" enums:"pending,pass,review,block,deleted,orphaned,unknown"`
}

// CompleteTaskRequest 手动完成上传。
type CompleteTaskRequest struct {
	UploadID  ctype.ID `json:"upload_id" binding:"required"`
	ObjectKey string   `json:"object_key" binding:"required"`
}

// CompleteTaskResponse 完成结果。
type CompleteTaskResponse struct {
	UploadID ctype.ID `json:"upload_id"`
	ImageID  ctype.ID `json:"image_id"`
	// Status 是**任务**状态（pending / ready / failed）。
	Status string `json:"status"`
	// URL 是可用展示地址：只有审核通过时才有值，否则为空（前端画「审核中」占位）。
	URL string `json:"url"`
	// AuditStatus 是**图片审核**状态（pending / pass / review / block …）。
	AuditStatus string `json:"audit_status" enums:"pending,pass,review,block,deleted,orphaned,unknown"`
	ErrorMsg    string `json:"error_msg,omitempty"`
}

// TaskStatusResponse 任务状态。
type TaskStatusResponse struct {
	UploadID ctype.ID `json:"upload_id"`
	ImageID  ctype.ID `json:"image_id"`
	Status   string   `json:"status"`
	// URL 同 CompleteTaskResponse：只有审核通过才有值。
	URL string `json:"url"`
	// AuditStatus 是图片审核状态，前端据此显示「审核中 / 已通过 / 已屏蔽」。
	AuditStatus string `json:"audit_status" enums:"pending,pass,review,block,deleted,orphaned,unknown"`
	ErrorMsg    string `json:"error_msg,omitempty"`
	Hash        string `json:"hash"`
}

// callbackRequest 七牛上传回调。
type callbackRequest struct {
	Key    string `json:"key"`
	Hash   string `json:"hash"`
	Bucket string `json:"bucket"`
	Fsize  int64  `json:"fsize"`
}

// ImageItem 图片列表项（字段名与旧契约一致）。
type ImageItem struct {
	ID        ctype.ID  `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UserID    ctype.ID  `json:"user_id"`
	Provider  string    `json:"provider"`
	Bucket    string    `json:"bucket"`
	ObjectKey string    `json:"object_key"`
	FileName  string    `json:"file_name"`
	URL       string    `json:"url"`
	MimeType  string    `json:"mime_type"`
	Size      int64     `json:"size"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	Hash      string    `json:"hash"`
	Status    uint      `json:"status"`
	// AuditStatus 是机读短名（pending / pass / review / block …），前端据此分支。
	AuditStatus string `json:"audit_status" enums:"pending,pass,review,block,deleted,orphaned,unknown"`
	// AuditLabel 是给人看的中文短名（待审核 / 已通过 / 违规 …），后台表格直接显示。
	AuditLabel string `json:"audit_label"`
}

// ListRequest 图片列表查询。
type ListRequest struct {
	Page  int    `form:"page"`
	Limit int    `form:"limit"`
	Key   string `form:"key"`
	// Status 按审核状态筛选：pending / review / pass / block / deleted / orphaned。
	// 空串表示不筛；**支持逗号分隔多值**（待审队列要一次拿 pending,review）。
	Status string `form:"status"`
	// StartAt / EndAt 是创建时间范围（RFC3339 或 YYYY-MM-DD；EndAt 按"当天结束"算）。
	StartAt string `form:"start_at"`
	EndAt   string `form:"end_at"`
}

// StyleProbeRequest 样式探活请求。
type StyleProbeRequest struct {
	// ObjectKey 留空时用图库里最新一张图，省得运营去翻 object key。
	ObjectKey string `json:"object_key,omitempty"`
}

// StyleProbeItem 一条探活结果。
type StyleProbeItem struct {
	Tier      string `json:"tier" enums:"original,cover,avatar,content,chat"`
	StyleName string `json:"style_name"`
	URL       string `json:"url"`
	Status    int    `json:"status"`
	Size      int64  `json:"size"`
	Error     string `json:"error"`
}

// StyleProbeResponse 样式探活结果。
type StyleProbeResponse struct {
	ObjectKey string           `json:"object_key"`
	Items     []StyleProbeItem `json:"items"`
}

// AuditRequest 人工审核一张图。
type AuditRequest struct {
	// Action 是处置动作：approve（放行）/ reject（驳回并删对象）。
	Action string `json:"action" binding:"required" enums:"approve,reject"`
}

// AuditResponse 人工审核结果。
type AuditResponse struct {
	ID          ctype.ID `json:"id"`
	AuditStatus string   `json:"audit_status" enums:"pending,pass,review,block,deleted,orphaned,unknown"`
	AuditLabel  string   `json:"audit_label"`
	URL         string   `json:"url"`
}

// RemoveRequest 批量删除。
type RemoveRequest struct {
	// IDList 用 ctype.ID 而不是 uint64：图片 ID 是雪花 ID（3.8e17 量级），
	// ADR-0007：ID 在协议上一律是字符串。
	IDList []ctype.ID `json:"id_list" binding:"required"`
}
