// Package http 是媒体模块的 HTTP 适配器。
package http

import (
	"bytes"
	"encoding/json"
	"io"
	"myblogx/internal/kernel/ctype"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"myblogx/internal/media/app"
	"myblogx/internal/media/domain"
	"myblogx/internal/platform/http/res"
	"myblogx/internal/platform/imagedisplay"
	// 供 swag 注解里的 kernel.Envelope 解析用（代码里不直接引用）。
	_ "myblogx/internal/kernel"
)

// Handler 是媒体 HTTP 处理器。
type Handler struct {
	svc *app.Service
	// display 是图片展示派生器（ADR-0034）。为 nil 时原样返回库里的地址，
	// 只在本模块被单独装配（测试）时出现。
	display *imagedisplay.Resolver
}

// NewHandler 构造处理器。
func NewHandler(svc *app.Service, display *imagedisplay.Resolver) *Handler {
	if svc == nil {
		panic("media/http: 用例服务未注入")
	}
	return &Handler{svc: svc, display: display}
}

// snapshotAuditStatus 仅当快照已关联图片时返回审核状态短名；任务尚未落图时为空串。
func snapshotAuditStatus(snap app.UploadSnapshot) string {
	if snap.ImageID.IsZero() {
		return ""
	}
	return snap.AuditStatus.String()
}

// toCompleteTaskResponse 把统一的上传快照映射为确认响应。
func toCompleteTaskResponse(snap app.UploadSnapshot) CompleteTaskResponse {
	return CompleteTaskResponse{
		UploadID:    snap.UploadID,
		ImageID:     snap.ImageID,
		Status:      string(snap.Status),
		URL:         snap.URL,
		AuditStatus: snapshotAuditStatus(snap),
		ErrorMsg:    snap.ErrorMsg,
	}
}

// toTaskStatusResponse 把统一的上传快照映射为轮询状态响应。
func toTaskStatusResponse(snap app.UploadSnapshot) TaskStatusResponse {
	return TaskStatusResponse{
		UploadID:    snap.UploadID,
		ImageID:     snap.ImageID,
		Status:      string(snap.Status),
		URL:         snap.URL,
		AuditStatus: snapshotAuditStatus(snap),
		ErrorMsg:    snap.ErrorMsg,
		Hash:        snap.Hash,
	}
}

// displayURL 派生单条图片地址（后台图片列表用）。
//
// 后台看的是"审核面"，所以按管理员身份派生：未过审的图也要能预览，
// 否则管理员没法判断该放行还是驳回。
func (h *Handler) displayURL(c *gin.Context, purpose imagedisplay.Purpose, raw string) string {
	if raw == "" {
		return ""
	}
	out := imagedisplay.MustResolve(c.Request.Context(), h.display,
		imagedisplay.Viewer{IsAdmin: true},
		[]imagedisplay.Item{{URL: raw, Purpose: purpose}})
	return out[0]
}

// CreateUploadTask 创建图片直传任务。
// @Summary 创建图片上传任务
// @Tags image
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body CreateTaskRequest true "请求体"
// @Success 200 {object} kernel.Envelope[CreateTaskResponse]
// @Router /images/upload-tasks [post]
func (h *Handler) CreateUploadTask(c *gin.Context) {
	var req CreateTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		res.FailWithMsg("参数错误", c)
		return
	}
	userID, ok := userIDFrom(c)
	if !ok {
		return
	}
	// 原样转发指针：nil=请求体没带 purpose，非 nil=带了（含空串，由用例层判合法）。
	result, err := h.svc.CreateTask(c.Request.Context(), userID, req.FileName, req.Size, req.MimeType, req.Hash, req.Purpose)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	if result.SkipUpload && result.Snapshot != nil {
		snap := *result.Snapshot
		res.OkWithData(CreateTaskResponse{
			SkipUpload:  true,
			ImageID:     snap.ImageID,
			Status:      string(snap.Status),
			AuditStatus: snapshotAuditStatus(snap),
			URL:         snap.URL,
			Hash:        snap.Hash,
		}, c)
		return
	}
	if result.Task == nil || result.Token == nil {
		res.FailWithMsg("创建上传任务失败", c)
		return
	}
	res.OkWithData(CreateTaskResponse{
		SkipUpload:  false,
		UploadID:    result.Task.ID,
		Provider:    string(result.Task.Provider),
		Bucket:      result.Token.Bucket,
		ObjectKey:   result.Token.ObjectKey,
		UploadToken: result.Token.Token,
		Region:      result.Region,
		ExpireAt:    result.Token.ExpireAt.Format("2006-01-02T15:04:05Z07:00"),
		MaxSize:     result.MaxSize,
		Hash:        result.Task.Hash,
	}, c)
}

// CompleteUploadTask 手动完成上传。
// @Summary 完成图片上传任务
// @Tags image
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body CompleteTaskRequest true "请求体"
// @Success 200 {object} kernel.Envelope[CompleteTaskResponse]
// @Router /images/upload-tasks/complete [post]
func (h *Handler) CompleteUploadTask(c *gin.Context) {
	var req CompleteTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		res.FailWithMsg("参数错误", c)
		return
	}
	userID, ok := userIDFrom(c)
	if !ok {
		return
	}
	result, err := h.svc.ConfirmByUser(c.Request.Context(), req.UploadID.Uint64(), userID, req.ObjectKey)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	res.OkWithData(toCompleteTaskResponse(result.Snapshot), c)
}

// UploadTaskStatus 查询任务状态。
// @Summary 查询上传任务状态
// @Tags image
// @Produce json
// @Security BearerAuth
// @Param id path string true "上传任务 ID"
// @Success 200 {object} kernel.Envelope[TaskStatusResponse]
// @Router /images/upload-tasks/{id} [get]
func (h *Handler) UploadTaskStatus(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	userID, ok := userIDFrom(c)
	if !ok {
		return
	}
	result, err := h.svc.GetStatus(c.Request.Context(), id, userID)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	res.OkWithData(toTaskStatusResponse(result.Snapshot), c)
}

// QiniuCallback 七牛上传回调。
// @Summary 七牛云上传回调
// @Tags image
// @Accept json
// @Produce json
// @Success 200 {object} kernel.Envelope[CompleteTaskResponse]
// @Router /images/qiniu/callback [post]
func (h *Handler) QiniuCallback(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))

	ok, err := h.svc.VerifyCallback(c.Request)
	if err != nil || !ok {
		res.FailWithError(err, c)
		return
	}

	var payload callbackRequest
	if err := json.Unmarshal(body, &payload); err != nil {
		res.FailWithError(err, c)
		return
	}
	if payload.Key == "" {
		res.FailWithError(apperrObjectKeyMissing(), c)
		return
	}

	result, err := h.svc.ConfirmByCallback(c.Request.Context(), payload.Key, payload.Bucket, payload.Hash, payload.Fsize)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	res.OkWithData(toCompleteTaskResponse(result.Snapshot), c)
}

// QiniuAuditCallback 七牛内容审核回调。
// @Summary 七牛内容审核回调
// @Tags image
// @Accept json
// @Produce json
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /images/qiniu/audit/callback [post]
func (h *Handler) QiniuAuditCallback(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))

	ok, err := h.svc.VerifyCallback(c.Request)
	if err != nil || !ok {
		res.FailWithError(err, c)
		return
	}
	if err := h.svc.HandleAuditCallback(c.Request.Context(), body); err != nil {
		res.FailWithError(err, c)
		return
	}
	res.OkWithMsg("七牛审核回调处理成功", c)
}

// Audit 人工审核一张图（管理员）。
// @Summary 图片人工审核
// @Tags image
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "图片 ID"
// @Param body body AuditRequest true "审核动作"
// @Success 200 {object} kernel.Envelope[AuditResponse]
// @Router /images/{id}/audit [post]
func (h *Handler) Audit(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req AuditRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		res.FailWithMsg("参数错误", c)
		return
	}

	var (
		image *domain.Image
		err   error
	)
	switch strings.TrimSpace(strings.ToLower(req.Action)) {
	case "approve":
		image, err = h.svc.ApproveAudit(c.Request.Context(), domain.ImageID(ctype.NewID(id)))
	case "reject":
		image, err = h.svc.RejectAudit(c.Request.Context(), domain.ImageID(ctype.NewID(id)))
	default:
		res.FailWithMsg("审核动作不存在（可选：approve / reject）", c)
		return
	}
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	res.OkWithData(AuditResponse{
		ID:          image.ID,
		AuditStatus: image.Status.String(),
		AuditLabel:  image.Status.Label(),
		URL:         h.displayURL(c, imagedisplay.PurposeCover, image.URL),
	}, c)
}

// ProbeStyles 图片样式探活（管理员）。
// @Summary 图片样式探活
// @Tags image
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body StyleProbeRequest false "探活参数"
// @Success 200 {object} kernel.Envelope[StyleProbeResponse]
// @Router /images/style-probe [post]
func (h *Handler) ProbeStyles(c *gin.Context) {
	var req StyleProbeRequest
	// 允许空请求体：运营想直接探"最新一张图"时不该被迫构造 body。
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			res.FailWithMsg("参数错误", c)
			return
		}
	}
	report, err := h.svc.ProbeImageStyles(c.Request.Context(), req.ObjectKey)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	items := make([]StyleProbeItem, 0, len(report.Items))
	for _, row := range report.Items {
		items = append(items, StyleProbeItem{
			Tier:      row.Tier,
			StyleName: row.StyleName,
			URL:       row.URL,
			Status:    row.Status,
			Size:      row.Size,
			Error:     row.Error,
		})
	}
	res.OkWithData(StyleProbeResponse{ObjectKey: report.ObjectKey, Items: items}, c)
}

// List 图片列表（管理员）。
// @Summary 图片列表
// @Tags image
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[kernel.ListData[ImageItem]]
// @Router /images [get]
func (h *Handler) List(c *gin.Context) {
	var req ListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		res.FailWithMsg("参数错误", c)
		return
	}
	query := domain.Query{Page: req.Page, Limit: req.Limit, Key: req.Key}
	for _, raw := range strings.Split(req.Status, ",") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		status := domain.StatusFromSuggestion(trimmed)
		if status == domain.StatusUnknown {
			res.FailWithMsg("状态筛选值不存在（可选：pending / review / pass / block / deleted / orphaned）", c)
			return
		}
		query.Statuses = append(query.Statuses, status)
	}
	if start, ok := parseDayBoundary(req.StartAt, false); ok {
		query.StartAt = &start
	}
	if end, ok := parseDayBoundary(req.EndAt, true); ok {
		query.EndAt = &end
	}

	images, total, err := h.svc.List(c.Request.Context(), query)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	items := make([]ImageItem, 0, len(images))
	for _, img := range images {
		items = append(items, ImageItem{
			ID:          img.ID,
			CreatedAt:   img.CreatedAt,
			UserID:      img.UserID,
			Provider:    string(img.Provider),
			Bucket:      img.Bucket,
			ObjectKey:   img.ObjectKey,
			FileName:    img.FileName,
			URL:         h.displayURL(c, imagedisplay.PurposeCover, img.URL),
			MimeType:    img.MimeType,
			Size:        img.Size,
			Width:       img.Width,
			Height:      img.Height,
			Hash:        img.Hash,
			Status:      uint(img.Status),
			AuditStatus: img.Status.String(),
			AuditLabel:  img.Status.Label(),
		})
	}
	res.OkWithList(items, int(total), c)
}

// Remove 批量删除图片（管理员）。
// @Summary 删除图片
// @Tags image
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body RemoveRequest true "图片 ID 列表"
// @Success 200 {object} kernel.Envelope[string]
// @Router /images [delete]
func (h *Handler) Remove(c *gin.Context) {
	var req RemoveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		res.FailWithMsg("参数错误", c)
		return
	}
	count, err := h.svc.Remove(c.Request.Context(), req.IDList)
	if err != nil {
		res.FailWithError(err, c)
		return
	}
	res.OkWithData(sprintfDelete(count), c)
}

// parseDayBoundary 把后台传的日期解析成时间边界。
func parseDayBoundary(raw string, end bool) (time.Time, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return time.Time{}, false
	}
	if day, err := time.ParseInLocation("2006-01-02", text, time.Local); err == nil {
		if end {
			return day.AddDate(0, 0, 1), true
		}
		return day, true
	}
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return at, true
	}
	return time.Time{}, false
}
