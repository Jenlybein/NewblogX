package apperr

// 图片与对象存储。
const (
	CodeImageUnavailable      Code = "image.unavailable"
	CodeImageUploadDisabled   Code = "image.upload_disabled"
	CodeImageTaskNotFound     Code = "image.task_not_found"
	CodeImageTaskFailed       Code = "image.task_failed"
	CodeImageTaskProcessing   Code = "image.task_processing"
	CodeImageInvalid          Code = "image.invalid"
	CodeImageTooLarge         Code = "image.too_large"
	CodeImageMismatch         Code = "image.mismatch"
	CodeImageAuditInvalid     Code = "image.audit_invalid"
	CodeImageDeleteFailed     Code = "image.delete_failed"
	CodeImageObjectKeyMissing Code = "image.object_key_missing"
	CodeImageCallbackInvalid  Code = "image.callback_invalid"
	CodeImagePurposeInvalid   Code = "image.purpose_invalid"
	CodeImageRatioMismatch    Code = "image.ratio_mismatch"

	CodeStorageBucketRequired    Code = "storage.bucket_required"
	CodeStorageObjectKeyRequired Code = "storage.object_key_required"
	CodeStorageSizeInvalid       Code = "storage.size_invalid"
	CodeStorageDomainMissing     Code = "storage.domain_missing"
	CodeStorageImageInfoInvalid  Code = "storage.image_info_invalid"
)

func init() {
	registerAll([]entry{
		{CodeImageUnavailable, ProtocolService, "图片不存在或不可用"},
		{CodeImageUploadDisabled, ProtocolService, "站点未启用图片上传"},
		{CodeImageTaskNotFound, ProtocolService, "上传任务不存在"},
		{CodeImageTaskFailed, ProtocolService, "上传任务校验失败"},
		{CodeImageTaskProcessing, ProtocolService, "上传任务处理中，请稍后重试"},
		{CodeImageInvalid, ProtocolService, "图片参数不合法"},
		{CodeImageTooLarge, ProtocolService, "图片大小超出限制"},
		{CodeImageMismatch, ProtocolService, "上传对象与任务不匹配"},
		// 显式归属 ProtocolValidation：ApproveAudit / RejectAudit 通过 NewWithMessage
		// 携带具体状态原因（已封禁不可放行 / 当前状态无需放行 / 已判定违规），归 1001 透出。
		{CodeImageAuditInvalid, ProtocolValidation, "未知的审核结论"},
		{CodeImageDeleteFailed, ProtocolService, "删除图片失败"},
		{CodeImageObjectKeyMissing, ProtocolService, "回调缺少对象 key"},
		{CodeImageCallbackInvalid, ProtocolService, "回调签名校验失败"},
		{CodeImagePurposeInvalid, ProtocolService, "上传用途不合法，只能是封面（cover）或头像（avatar）"},
		{CodeImageRatioMismatch, ProtocolService, "图片比例不符合用途要求：封面需 16:9、头像需 1:1（容差 ±1%），请重新定形后上传"},

		{CodeStorageBucketRequired, ProtocolService, "qiniu: bucket 不能为空"},
		{CodeStorageObjectKeyRequired, ProtocolService, "qiniu: object key 不能为空"},
		{CodeStorageSizeInvalid, ProtocolService, "qiniu: size limit 必须大于 0"},
		{CodeStorageDomainMissing, ProtocolService, "qiniu: 下载域名未配置"},
		{CodeStorageImageInfoInvalid, ProtocolService, "读取图片信息失败，请换一张图或稍后重试"},
	})
}
