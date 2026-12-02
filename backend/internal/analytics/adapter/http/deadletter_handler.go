package http

// 死信（DLQ）列表与重投接口。
//
// 背景：三个 CDC 子链路重试耗尽后会把失败证据写进 cdc_dead_letter，但以前没有任何
// 入口去看它、更没法照它补一次。这两个接口补齐"看得见 + 补得上"：
//
//	GET  /logs/dead-letter         列出待处理/已解决的死信
//	POST /logs/dead-letter/replay  勾选若干条重投，逐条返回结果
//
// 重投的语义与支持范围见 docs/adr/0008-dead-letter-replay.md。

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"myblogx/internal/analytics/domain"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/page"
	"myblogx/internal/platform/http/middleware"
	"myblogx/internal/platform/http/res"

	"github.com/gin-gonic/gin"
	// 供 swag 注解里的 kernel.Envelope 解析用（代码里不直接引用）。
	_ "myblogx/internal/kernel"
)

// maxReplayBatch 是单次重投的条数上限。
const maxReplayBatch = 100

// DeadLetterListRequest 是死信列表的查询参数。
type DeadLetterListRequest struct {
	page.PageInfo
	Stream      string `form:"stream"`
	Status      string `form:"status"`
	SourceTable string `form:"source_table"`
	Action      string `form:"action"`
	ErrorCode   string `form:"error_code"`
	StartAt     string `form:"start_at"`
	EndAt       string `form:"end_at"`
	// CdcJobID 支持前缀匹配（运维手里通常只有一段任务 ID）。
	CdcJobID string `form:"cdc_job_id"`
}

// DeadLetterItemResponse 是列表里的一条死信。
type DeadLetterItemResponse struct {
	ID          ctype.ID  `json:"id"`
	Stream      string    `json:"stream"`
	CdcJobID    string    `json:"cdc_job_id"`
	SourceTable string    `json:"source_table"`
	Action      string    `json:"action"`
	TargetKey   string    `json:"target_key"`
	RetryCount  int       `json:"retry_count"`
	Status      string    `json:"status"`
	ErrorCode   string    `json:"error_code"`
	ErrorMsg    string    `json:"error_msg"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// DeadLetterDetailResponse 是单条死信详情（含完整 payload_json，供重投/清理前核验）。
type DeadLetterDetailResponse struct {
	ID          ctype.ID  `json:"id"`
	Stream      string    `json:"stream"`
	CdcJobID    string    `json:"cdc_job_id"`
	SourceTable string    `json:"source_table"`
	Action      string    `json:"action"`
	TargetKey   string    `json:"target_key"`
	PayloadJSON string    `json:"payload_json"`
	RetryCount  int       `json:"retry_count"`
	Status      string    `json:"status"`
	ErrorCode   string    `json:"error_code"`
	ErrorMsg    string    `json:"error_msg"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// DeadLetterReplayRequest 是重投请求体。
type DeadLetterReplayRequest struct {
	IDList []ctype.ID `json:"id_list" binding:"required"`
}

// DeadLetterDeleteRequest 是删除死信请求体。
//
// 与重投同一个形状（id_list）：一次只能删掉明确点出来的那几条，
// 不提供"按条件清空"——误删一整批的代价太大。
type DeadLetterDeleteRequest struct {
	IDList []ctype.ID `json:"id_list" binding:"required"`
}

// DeadLetterReplayResultResponse 是单条重投结果。
type DeadLetterReplayResultResponse struct {
	ID      ctype.ID `json:"id"`
	Stream  string   `json:"stream"`
	Status  string   `json:"status"`
	Result  string   `json:"result"`
	Message string   `json:"message"`
}

// DeadLetterDeleteResultResponse 是删除结果（真删掉的行数）。
type DeadLetterDeleteResultResponse struct {
	Deleted int `json:"deleted"`
}

// DeadLetterListView 死信列表（管理员）。
// @Summary 死信列表
// @Tags log
// @Produce json
// @Security BearerAuth
// @Param page query int false "页码"
// @Param limit query int false "每页条数"
// @Param key query string false "关键词（匹配任务 ID / 源表 / 目标键 / 错误码 / 错误信息）"
// @Param stream query string false "Stream 名称"
// @Param status query string false "状态：pending 待处理 / resolved 已解决"
// @Param source_table query string false "源表"
// @Param action query string false "动作类型"
// @Param error_code query string false "错误码"
// @Param start_at query string false "开始时间（2006-01-02 15:04:05）"
// @Param end_at query string false "结束时间（2006-01-02 15:04:05）"
// @Param cdc_job_id query string false "CDC 任务 ID（前缀匹配）"
// @Success 200 {object} kernel.Envelope[kernel.ListData[DeadLetterItemResponse]]
// @Router /logs/dead-letter [get]
func (h *Handler) DeadLetterListView(c *gin.Context) {
	cr := bindQuery[DeadLetterListRequest](c)
	if h.deadLetters == nil {
		res.FailWithMsg("死信查询未初始化", c)
		return
	}

	query, err := deadLetterQuery(cr)
	if err != nil {
		res.Fail(err, c)
		return
	}
	total, err := h.deadLetters.Count(reqCtx(c), query)
	if err != nil {
		res.Fail(err, c)
		return
	}
	// 偏移由 GetOffset 统一算：它会顺手把 page=9999 夹到最后一页。
	query.Offset = cr.GetOffset(int(total))
	query.Limit = cr.GetLimit()

	list, err := h.deadLetters.Query(reqCtx(c), query)
	if err != nil {
		res.Fail(err, c)
		return
	}

	items := make([]DeadLetterItemResponse, 0, len(list))
	for _, item := range list {
		items = append(items, DeadLetterItemResponse{
			ID:          item.ID,
			Stream:      item.Stream,
			CdcJobID:    item.CdcJobID,
			SourceTable: item.SourceTable,
			Action:      item.Action,
			TargetKey:   item.TargetKey,
			RetryCount:  item.RetryCount,
			Status:      item.Status,
			ErrorCode:   item.ErrorCode,
			ErrorMsg:    item.ErrorMsg,
			CreatedAt:   item.CreatedAt,
			UpdatedAt:   item.UpdatedAt,
		})
	}
	res.OkWithList(items, int(total), c)
}

// DeadLetterDetailView 死信单条详情（管理员）。
// @Summary 死信详情
// @Tags log
// @Produce json
// @Security BearerAuth
// @Param id path string true "死信 ID"
// @Success 200 {object} kernel.Envelope[DeadLetterDetailResponse]
// @Router /logs/dead-letter/{id} [get]
func (h *Handler) DeadLetterDetailView(c *gin.Context) {
	cr := middleware.GetBindUri[IDRequest](c)
	if h.deadLetters == nil {
		res.Fail(apperr.New(apperr.CodeDeadLetterUnavailable), c)
		return
	}
	item, err := h.deadLetters.Get(reqCtx(c), cr.ID)
	if err != nil {
		if errors.Is(err, domain.ErrDeadLetterNotFound) {
			res.Fail(apperr.New(apperr.CodeDeadLetterNotFound), c)
			return
		}
		res.Fail(err, c)
		return
	}
	if item == nil {
		res.Fail(apperr.New(apperr.CodeDeadLetterNotFound), c)
		return
	}
	res.OkWithData(DeadLetterDetailResponse{
		ID:          item.ID,
		Stream:      item.Stream,
		CdcJobID:    item.CdcJobID,
		SourceTable: item.SourceTable,
		Action:      item.Action,
		TargetKey:   item.TargetKey,
		PayloadJSON: item.PayloadJSON,
		RetryCount:  item.RetryCount,
		Status:      item.Status,
		ErrorCode:   item.ErrorCode,
		ErrorMsg:    item.ErrorMsg,
		CreatedAt:   item.CreatedAt,
		UpdatedAt:   item.UpdatedAt,
	}, c)
}

// DeadLetterReplayView 重投死信（管理员）。
//
// 逐条返回结果：一条失败不影响同批其他记录。result 取值
// success / failed / skipped / unsupported 与回放日志的 result 列同一套词。
// @Summary 重投死信
// @Tags log
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body DeadLetterReplayRequest true "死信 ID 列表"
// @Success 200 {object} kernel.Envelope[kernel.ListData[DeadLetterReplayResultResponse]]
// @Router /logs/dead-letter/replay [post]
func (h *Handler) DeadLetterReplayView(c *gin.Context) {
	cr := middleware.GetBindJson[DeadLetterReplayRequest](c)
	if h.replayer == nil {
		res.FailWithMsg("死信重投未启用（未注册任何重投执行器）", c)
		return
	}
	// 一次一批的硬上限：重投是同步逐个执行的，一批一千条会把 HTTP 请求挂在那儿，
	// 而且在 ES 抖动时会放大故障。管理端一页 10 条，正常用法远低于这个数。
	if len(cr.IDList) > maxReplayBatch {
		res.FailWithMsg(fmt.Sprintf("一次最多重投 %d 条，请分批操作", maxReplayBatch), c)
		return
	}

	results, err := h.replayer.Replay(c.Request.Context(), cr.IDList)
	if err != nil {
		res.Fail(err, c)
		return
	}

	items := make([]DeadLetterReplayResultResponse, 0, len(results))
	for _, item := range results {
		items = append(items, DeadLetterReplayResultResponse{
			ID:      item.ID,
			Stream:  item.Stream,
			Status:  item.Status,
			Result:  item.Result,
			Message: item.Message,
		})
	}
	res.OkWithList(items, len(items), c)
}

// DeadLetterDeleteView 删除死信（管理员）。
//
// 用于"这条我怎么都处理不了，别留着了"。物理删除：cdc_dead_letter 没有 deleted_at，
// 且删掉之后 outbox 的 dead 行不会被重新投递（relay 只取 pending / 到期的行）。
// @Summary 删除死信
// @Tags log
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body DeadLetterDeleteRequest true "死信 ID 列表"
// @Success 200 {object} kernel.Envelope[DeadLetterDeleteResultResponse]
// @Router /logs/dead-letter [delete]
func (h *Handler) DeadLetterDeleteView(c *gin.Context) {
	cr := middleware.GetBindJson[DeadLetterDeleteRequest](c)
	if h.deadLetters == nil {
		res.FailWithMsg("死信查询未初始化", c)
		return
	}
	if len(cr.IDList) > maxReplayBatch {
		res.FailWithMsg(fmt.Sprintf("一次最多删除 %d 条，请分批操作", maxReplayBatch), c)
		return
	}

	deleted, err := h.deadLetters.Delete(c.Request.Context(), cr.IDList)
	if err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithData(DeadLetterDeleteResultResponse{Deleted: int(deleted)}, c)
}

// deadLetterQuery 把请求参数翻译成领域查询（分页参数由调用方补，因为 Count 用不到）。
func deadLetterQuery(cr DeadLetterListRequest) (domain.DeadLetterQuery, error) {
	q := domain.DeadLetterQuery{
		Key:         cr.Key,
		Stream:      cr.Stream,
		Status:      cr.Status,
		SourceTable: cr.SourceTable,
		Action:      cr.Action,
		ErrorCode:   cr.ErrorCode,
		CdcJobID:    cr.CdcJobID,
	}
	if strings.TrimSpace(cr.CdcJobID) != "" {
		// 运维手里通常只有一段任务 ID，按前缀匹配更实用。
		q.CdcJobIDPrefix = true
	}
	if startRaw := strings.TrimSpace(cr.StartAt); startRaw != "" {
		parsed, err := time.ParseInLocation("2006-01-02 15:04:05", startRaw, time.Local)
		if err != nil {
			return domain.DeadLetterQuery{}, apperr.NewWithMessage(apperr.CodeCommonInvalidArgument, "start_at 时间格式错误，应为 2006-01-02 15:04:05")
		}
		q.StartAt = &parsed
	}
	if endRaw := strings.TrimSpace(cr.EndAt); endRaw != "" {
		parsed, err := time.ParseInLocation("2006-01-02 15:04:05", endRaw, time.Local)
		if err != nil {
			return domain.DeadLetterQuery{}, apperr.NewWithMessage(apperr.CodeCommonInvalidArgument, "end_at 时间格式错误，应为 2006-01-02 15:04:05")
		}
		q.EndAt = &parsed
	}
	if q.StartAt != nil && q.EndAt != nil && q.EndAt.Before(*q.StartAt) {
		return domain.DeadLetterQuery{}, apperr.NewWithMessage(apperr.CodeCommonInvalidArgument, "end_at 不能早于 start_at")
	}
	return q, nil
}
