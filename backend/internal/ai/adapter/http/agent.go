package http

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"

	"myblogx/internal/ai/agent"
	"myblogx/internal/apperr"
	// 供 swag 注解里的 kernel.Envelope / kernel.EmptyData 解析用。
	_ "myblogx/internal/kernel"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/http/res"
	"myblogx/utils/jwts"
)

// ── 智能体运行态 DTO ────────────────────────────────────────────

// AgentMessage 是前端提交的单条对话消息。
type AgentMessage struct {
	Role    string `json:"role" binding:"required,oneof=user assistant" enums:"user,assistant"`
	Content string `json:"content" binding:"required,max=8000"`
}

// AgentPageContext 是前端提交的当前页面上下文（供阅读页伴读与导览使用）。
type AgentPageContext struct {
	Kind         string    `json:"kind,omitempty" binding:"omitempty,max=32"`
	ArticleID    *ctype.ID `json:"article_id,omitempty"`
	SelectedText string    `json:"selected_text,omitempty" binding:"omitempty,max=4000"`
}

// AgentDOMElementMeta 描述页面 DOM 快照中的单个可交互元素。
type AgentDOMElementMeta struct {
	Index       int    `json:"index"`
	Tag         string `json:"tag" binding:"omitempty,max=32"`
	Role        string `json:"role,omitempty" binding:"omitempty,max=32"`
	Type        string `json:"type,omitempty" binding:"omitempty,max=32"`
	Text        string `json:"text,omitempty" binding:"omitempty,max=200"`
	AriaLabel   string `json:"aria_label,omitempty" binding:"omitempty,max=200"`
	Href        string `json:"href,omitempty" binding:"omitempty,max=512"`
	Placeholder string `json:"placeholder,omitempty" binding:"omitempty,max=200"`
	Risk        string `json:"risk,omitempty" binding:"omitempty,max=16" enums:"read,write,high"`
}

// AgentDOMSnapshot 是前端上报的脱水页面 DOM 快照（硬上限 <= 120 元素、<= 8000 字）。
type AgentDOMSnapshot struct {
	SnapshotID string                `json:"snapshot_id" binding:"required,max=64"`
	URL        string                `json:"url" binding:"required,max=512"`
	Title      string                `json:"title,omitempty" binding:"omitempty,max=200"`
	Summary    string                `json:"summary"`
	Elements   []AgentDOMElementMeta `json:"elements,omitempty"`
}

// AgentRunCreateRequest 对应 POST /api/ai/agent/runs。
type AgentRunCreateRequest struct {
	Scope       string            `json:"scope" binding:"omitempty,max=64"`
	Messages    []AgentMessage    `json:"messages" binding:"required,min=1,max=30,dive"`
	PageContext *AgentPageContext `json:"page_context,omitempty"`
	IntentHint  string            `json:"intent_hint,omitempty" binding:"omitempty,max=64"`
	DOMMode     bool              `json:"dom_mode,omitempty"`
	DOMSnapshot *AgentDOMSnapshot `json:"dom_snapshot,omitempty"`
}

// AgentCapabilitiesResponse 返回当前登录用户的智能体能力（不暴露任何后台敏感配置）。
type AgentCapabilitiesResponse struct {
	DOMAgentAllowed   bool     `json:"dom_agent_allowed"`
	DOMAgentMode      string   `json:"dom_agent_mode" enums:"none,readonly,full"`
	DOMAllowedActions []string `json:"dom_allowed_actions"`
}

// AgentRunToolResultRequest 对应 POST /api/ai/agent/runs/:id/tool-result。
type AgentRunToolResultRequest struct {
	CallID     string            `json:"call_id" binding:"required,max=64"`
	SnapshotID string            `json:"snapshot_id,omitempty" binding:"omitempty,max=64"`
	OK         bool              `json:"ok"`
	Message    string            `json:"message,omitempty" binding:"omitempty,max=500"`
	Aborted    bool              `json:"aborted,omitempty"`
	Snapshot   *AgentDOMSnapshot `json:"snapshot,omitempty"`
}

func toAgentDOMSnapshot(in *AgentDOMSnapshot) *agent.DOMSnapshot {
	if in == nil {
		return nil
	}
	var elems []agent.DOMElementMeta
	if len(in.Elements) > 0 {
		elems = make([]agent.DOMElementMeta, len(in.Elements))
		for i, el := range in.Elements {
			elems[i] = agent.DOMElementMeta{
				Index:       el.Index,
				Tag:         el.Tag,
				Role:        el.Role,
				Type:        el.Type,
				Text:        el.Text,
				AriaLabel:   el.AriaLabel,
				Href:        el.Href,
				Placeholder: el.Placeholder,
				Risk:        el.Risk,
			}
		}
	}
	return &agent.DOMSnapshot{
		SnapshotID: in.SnapshotID,
		URL:        in.URL,
		Title:      in.Title,
		Summary:    in.Summary,
		Elements:   elems,
	}
}

// AgentRunCreateResponse 返回刚启动的运行态 ID。
type AgentRunCreateResponse struct {
	RunID ctype.ID `json:"run_id"`
}

// AgentRunIDRequest 是路径里的运行态 ID。
type AgentRunIDRequest struct {
	ID ctype.ID `uri:"id" binding:"required"`
}

// ── 智能体运行态接口 ────────────────────────────────────────────

// AgentCapabilities 返回当前登录用户在读者站可用的智能体能力（如是否允许打开页面 DOM 操控开关）。
// @Summary 获取当前用户的智能体能力
// @Tags ai
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[AgentCapabilitiesResponse]
// @Router /ai/agent/capabilities [get]
func (h *Handler) AgentCapabilities(c *gin.Context) {
	if h.runs == nil {
		res.OkWithData(AgentCapabilitiesResponse{
			DOMAgentAllowed:   false,
			DOMAgentMode:      string(agent.DOMAgentModeNone),
			DOMAllowedActions: []string{},
		}, c)
		return
	}
	uid := ctype.NewID(userID(c))
	isAdmin := false
	if claims := jwts.GetClaimsByGin(c); claims != nil {
		isAdmin = claims.IsAdmin()
	}
	allowed, mode := h.runs.ResolveDOMCapability(uid, isAdmin)
	allowedActions := []string{}
	if allowed {
		allowedActions = h.runs.ResolveDOMAllowedActions()
	}
	res.OkWithData(AgentCapabilitiesResponse{
		DOMAgentAllowed:   allowed,
		DOMAgentMode:      string(mode),
		DOMAllowedActions: allowedActions,
	}, c)
}

// AgentRunCreate 创建一次智能体后台运行并立即返回 run_id。
// @Summary 创建智能体对话运行态
// @Tags ai
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body AgentRunCreateRequest true "对话请求体"
// @Success 200 {object} kernel.Envelope[AgentRunCreateResponse]
// @Router /ai/agent/runs [post]
func (h *Handler) AgentRunCreate(c *gin.Context) {
	if h.runs == nil {
		res.Fail(apperr.New(apperr.CodeAIConfigMissing), c)
		return
	}
	cr, ok := bindJSON[AgentRunCreateRequest](c)
	if !ok {
		return
	}

	uid := ctype.NewID(userID(c))
	isAdmin := false
	if claims := jwts.GetClaimsByGin(c); claims != nil {
		isAdmin = claims.IsAdmin()
	}

	msgs := make([]agent.Message, 0, len(cr.Messages))
	for _, m := range cr.Messages {
		msgs = append(msgs, agent.Message{
			Role:    m.Role,
			Content: m.Content,
		})
	}
	var pageCtx agent.PageContext
	if cr.PageContext != nil {
		pageCtx = agent.PageContext{
			Kind:         cr.PageContext.Kind,
			ArticleID:    cr.PageContext.ArticleID,
			SelectedText: cr.PageContext.SelectedText,
		}
	}

	runID, err := h.runs.CreateRun(callCtx(c), uid, isAdmin, agent.RunRequest{
		Scope:       cr.Scope,
		Messages:    msgs,
		PageContext: pageCtx,
		IntentHint:  cr.IntentHint,
		DOMMode:     cr.DOMMode,
		DOMSnapshot: toAgentDOMSnapshot(cr.DOMSnapshot),
	})
	if err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithData(AgentRunCreateResponse{RunID: runID}, c)
}

// AgentRunStream 按游标断点续传订阅智能体运行态 SSE 事件流。
// @Summary 订阅智能体运行态 SSE 事件流
// @Tags ai
// @Produce text/event-stream
// @Security BearerAuth
// @Param id path string true "运行态 ID"
// @Param after query string false "断点游标（Redis Stream ID）"
// @Success 200 {string} string "SSE 事件流"
// @Router /ai/agent/runs/{id}/stream [get]
func (h *Handler) AgentRunStream(c *gin.Context) {
	if h.runs == nil {
		res.Fail(apperr.New(apperr.CodeAIConfigMissing), c)
		return
	}
	uri, ok := bindURI[AgentRunIDRequest](c)
	if !ok {
		return
	}
	uid := ctype.NewID(userID(c))
	after := strings.TrimSpace(c.Query("after"))

	// 在切换 SSE 头之前校验存在性与跨用户归属，非法/过期返回清晰 JSON 错误包。
	if _, err := h.runs.VerifyAccess(c.Request.Context(), uid, uri.ID); err != nil {
		res.Fail(err, c)
		return
	}

	prepareSSE(c)
	c.Writer.WriteHeaderNow()
	c.Writer.Flush()

	err := h.runs.Subscribe(c.Request.Context(), uid, uri.ID, after, func(ev agent.Event) error {
		return writeAgentSSEEvent(c, ev)
	})
	if err != nil {
		// 流已经建立后再出错，按 error 帧收尾，绝不混写 JSON 响应头。
		payload, _ := json.Marshal(agent.ErrorPayload{
			Code:    string(apperr.CodeCommonServiceFailed),
			Message: apperr.Message(apperr.CodeCommonServiceFailed),
		})
		_ = writeAgentSSEEvent(c, agent.Event{
			Type: agent.EventError,
			Data: payload,
		})
	}
}

// AgentRunCancel 主动停止进行中的智能体运行态（立即中止上游 LLM 调用）。
// @Summary 取消智能体运行态
// @Tags ai
// @Produce json
// @Security BearerAuth
// @Param id path string true "运行态 ID"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /ai/agent/runs/{id}/cancel [post]
func (h *Handler) AgentRunCancel(c *gin.Context) {
	if h.runs == nil {
		res.Fail(apperr.New(apperr.CodeAIConfigMissing), c)
		return
	}
	uri, ok := bindURI[AgentRunIDRequest](c)
	if !ok {
		return
	}
	uid := ctype.NewID(userID(c))
	if err := h.runs.CancelRun(c.Request.Context(), uid, uri.ID); err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("已停止生成", c)
}

// AgentRunToolResult 接收浏览器端执行的 DOM 原子工具回执并唤醒后端挂起协程。
// @Summary 上报智能体页面 DOM 工具执行结果
// @Tags ai
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "运行态 ID"
// @Param body body AgentRunToolResultRequest true "DOM 工具执行回执"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /ai/agent/runs/{id}/tool-result [post]
func (h *Handler) AgentRunToolResult(c *gin.Context) {
	if h.runs == nil {
		res.Fail(apperr.New(apperr.CodeAIConfigMissing), c)
		return
	}
	uri, ok := bindURI[AgentRunIDRequest](c)
	if !ok {
		return
	}
	cr, ok := bindJSON[AgentRunToolResultRequest](c)
	if !ok {
		return
	}

	uid := ctype.NewID(userID(c))
	isAdmin := false
	if claims := jwts.GetClaimsByGin(c); claims != nil {
		isAdmin = claims.IsAdmin()
	}

	err := h.runs.SubmitToolResult(c.Request.Context(), uid, isAdmin, uri.ID, agent.ClientToolResult{
		CallID:     cr.CallID,
		SnapshotID: cr.SnapshotID,
		OK:         cr.OK,
		Message:    cr.Message,
		Aborted:    cr.Aborted,
		Snapshot:   toAgentDOMSnapshot(cr.Snapshot),
	})
	if err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithMsg("已接收工具执行回执", c)
}

func writeAgentSSEEvent(c *gin.Context, ev agent.Event) error {
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if ev.Cursor != "" {
		if _, err := fmt.Fprintf(c.Writer, "id: %s\n", ev.Cursor); err != nil {
			return err
		}
	}
	if ev.Type != "" {
		if _, err := fmt.Fprintf(c.Writer, "event: %s\n", ev.Type); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", string(raw)); err != nil {
		return err
	}
	c.Writer.Flush()
	return nil
}
