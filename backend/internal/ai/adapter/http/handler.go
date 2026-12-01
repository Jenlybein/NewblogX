// Package http 是 AI 模块的 HTTP 适配器。
package http

import (
	"context"

	"github.com/gin-gonic/gin"

	"myblogx/internal/ai"
	"myblogx/internal/ai/agent"
	"myblogx/internal/ai/app"
	"myblogx/internal/ai/diagnose"
	"myblogx/internal/ai/overwrite"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/http/res"
	"myblogx/utils/jwts"
	"myblogx/utils/requestmeta"
	// 供 swag 注解里的 kernel.Envelope 解析用（代码里不直接引用）。
	_ "myblogx/internal/kernel"

	// 供 swag 注解里的 domain.Response 解析用（代码里不直接引用）。
	_ "myblogx/internal/search/domain"
)

// Handler 聚合 AI 相关接口。
type Handler struct {
	svc       *app.Service
	providers *app.ProviderService
	runs      *agent.RunManager
	// scoreEnabled 现读「文章质量评分」开关（2026-11-28）。
	//
	// 评分关掉之后三个 type 的评分接口必须**一起**返回「评分已关闭」：界面隐藏只是
	// 一层皮，接口还在返回分数就等于开关没生效。传函数而不是布尔：后台改完
	// 下一次请求即生效。
	scoreEnabled func() bool
}

// NewHandler 构造处理器。
//
// scoreEnabled 为 nil 表示「没接站点配置」：此时按开启处理（与原行为一致）——
// 装配缺失不该让评分接口静默变成关闭。
func NewHandler(svc *app.Service, providers *app.ProviderService, scoreEnabled func() bool) *Handler {
	if svc == nil {
		panic("ai/http: 用例服务未注入")
	}
	return &Handler{svc: svc, providers: providers, scoreEnabled: scoreEnabled}
}

// WithRunManager 注入智能体运行态管理器（供 /api/ai/agent/runs/* 端点使用）。
func (h *Handler) WithRunManager(runs *agent.RunManager) *Handler {
	h.runs = runs
	return h
}

// userID 从 claims 取当前登录用户。
func userID(c *gin.Context) uint64 {
	claims := jwts.GetClaimsByGin(c)
	if claims == nil {
		return 0
	}
	return claims.UserID.Uint64()
}

// callCtx 给下游补上"谁在用 AI"。
//
// 场景标签由 app.Service 打（那里才知道具体是哪个用例），这里只补调用方身份、
// 管理员身份与链路 ID —— handler 是唯一同时知道登录态和请求 ID 的地方。
//
// IsAdmin 放在这里而不是让收费点去查库：internal/ai 只认布尔，不认角色枚举，
// 判定留在拿到登录态的这一处（与 ADR-0022 的"豁免在用例外判"同一思路）。
func callCtx(c *gin.Context) context.Context {
	meta := ai.CallMeta{
		UserID:    ctype.NewID(userID(c)),
		RequestID: requestmeta.GetRequestID(c),
		TraceID:   requestmeta.GetTraceID(c),
	}
	if claims := jwts.GetClaimsByGin(c); claims != nil {
		meta.IsAdmin = claims.IsAdmin()
	}
	return ai.WithCallMeta(c.Request.Context(), meta)
}

// prepareSSE 设置 SSE 响应头。
func prepareSSE(c *gin.Context) {
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
}

// Scoring 读取或生成文章质量评分。
// type=1 公开摘要；type=2 作者完整视图；type=3 重新评分并落库。
// @Summary 读取或生成文章质量评分
// @Tags ai
// @Accept json
// @Produce json
// @Param body body ScoringRequest true "请求体"
// @Success 200 {object} kernel.Envelope[ScoringResponse]
// @Router /ai/scoring/article [post]
func (h *Handler) Scoring(c *gin.Context) {
	cr, ok := bindJSON[ScoringRequest](c)
	if !ok {
		return
	}
	if cr.ArticleID == nil || cr.ArticleID.IsZero() {
		res.FailWithMsg("article_id 不能为空", c)
		return
	}
	articleID := cr.ArticleID.Uint64()
	ctx := callCtx(c)

	// 站点关了「文章质量评分」：三个 type 一律拒绝。
	//
	// 位置在 switch 之前是刻意的：type=1/2 只是读库，type=3 会调模型并扣额度 ——
	// 三者都属于"评分能力"，开关关掉之后它们不该有任何一条还能用。
	// 只拦 type=3 会让读者站继续显示历史分数（界面藏了、接口没藏）。
	if h.scoreEnabled != nil && !h.scoreEnabled() {
		failScore(c, apperr.New(apperr.CodeArticleScoreDisabled))
		return
	}

	switch cr.Type {
	case 1:
		view, err := h.svc.ScoreSummary(ctx, articleID)
		if err != nil {
			res.FailWithMsg("读取文章评分失败", c)
			return
		}
		res.OkWithData(toScoringResponse(view), c)
	case 2:
		view, err := h.svc.ScoreDetail(ctx, userID(c), articleID)
		if err != nil {
			failScore(c, err)
			return
		}
		res.OkWithData(toScoringResponse(view), c)
	case 3:
		view, err := h.svc.Rescore(ctx, userID(c), app.RescoreInput{
			ArticleID: ctype.NewID(articleID),
			Title:     cr.Title,
			Content:   cr.Content,
		})
		if err != nil {
			switch {
			case apperr.IsCode(err, apperr.CodeAuthRequired):
				res.FailWithMsg("请先登录", c)
			case apperr.IsCode(err, apperr.CodeAIPermissionDenied):
				res.FailWithMsg("权限错误", c)
			case apperr.IsCode(err, apperr.CodeAIArticleMissing):
				res.FailWithMsg("文章不存在", c)
			case apperr.IsCode(err, apperr.CodeAIScoreSaveFailed):
				res.FailWithMsg("保存文章评分失败", c)
			default:
				res.Fail(err, c)
			}
			return
		}
		res.OkWithData(toScoringResponse(view), c)
	default:
		res.FailWithMsg("评分类型错误", c)
	}
}

// failScore 把评分读取错误翻译成旧文案。
func failScore(c *gin.Context, err error) {
	switch {
	// 站点关了「文章质量评分」（2026-11-28 / ADR-0037）：三个评分 type 一律被拒，
	// 文案必须是「站点已关闭文章质量评分」——落到下面的 default 会让读者看到
	// 「读取文章评分失败」，像是服务出错而不是功能被关掉。
	case apperr.IsCode(err, apperr.CodeArticleScoreDisabled):
		// 用 1001（参数 / 请求类）而不是 1002（服务异常）：功能被关掉不是后端坏了。
		res.Fail(err, c)
	case apperr.IsCode(err, apperr.CodeAuthRequired):
		res.FailWithMsg("请先登录", c)
	case apperr.IsCode(err, apperr.CodeAIPermissionDenied):
		res.FailWithMsg("权限错误", c)
	case apperr.IsCode(err, apperr.CodeAIArticleMissing):
		res.FailWithMsg("文章不存在", c)
	default:
		res.FailWithMsg("读取文章评分失败", c)
	}
}

// MetaInfo 根据正文生成文章标题、摘要、分类与标签。
// @Summary 生成文章元信息
// @Tags ai
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body BaseRequest true "请求体"
// @Success 200 {object} kernel.Envelope[MetaInfoResponse]
// @Router /ai/metainfo [post]
func (h *Handler) MetaInfo(c *gin.Context) {
	cr, ok := bindJSON[BaseRequest](c)
	if !ok {
		return
	}
	data, err := h.svc.Metainfo(callCtx(c), userID(c), cr.Content)
	if err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithData(data, c)
}

// Overwrite 对选中文本执行改写，SSE 流式输出。
// @Summary AI 文本改写（SSE 流式）
// @Tags ai
// @Accept json
// @Produce text/event-stream
// @Security BearerAuth
// @Param body body OverwriteRequest true "请求体"
// @Success 200 {string} string "SSE 流"
// @Router /ai/overwrite [post]
func (h *Handler) Overwrite(c *gin.Context) {
	cr, ok := bindJSON[OverwriteRequest](c)
	if !ok {
		return
	}
	prepareSSE(c)

	contentChan, errChan, err := h.svc.RewriteStream(callCtx(c), overwrite.RewriteRequest{
		Mode:          cr.Mode,
		SelectionText: cr.SelectionText,
		PrefixText:    cr.PrefixText,
		SuffixText:    cr.SuffixText,
		ArticleTitle:  cr.ArticleTitle,
		TargetStyle:   cr.TargetStyle,
	})
	if err != nil {
		res.SSEFail(err.Error(), c)
		return
	}
	drainStream(c, contentChan, errChan)
}

// Diagnose 对选中文本做结构化诊断，SSE 返回最终结果。
// @Summary AI 文本诊断（SSE 流式）
// @Tags ai
// @Accept json
// @Produce text/event-stream
// @Security BearerAuth
// @Param body body DiagnoseRequest true "请求体"
// @Success 200 {string} string "SSE 流"
// @Router /ai/diagnose [post]
func (h *Handler) Diagnose(c *gin.Context) {
	cr, ok := bindJSON[DiagnoseRequest](c)
	if !ok {
		return
	}
	prepareSSE(c)

	data, err := h.svc.Diagnose(callCtx(c), diagnose.DiagnoseRequest{
		SelectionText: cr.SelectionText,
		PrefixText:    cr.PrefixText,
		SuffixText:    cr.SuffixText,
		ArticleTitle:  cr.ArticleTitle,
	})
	if err != nil {
		res.SSEFail(err.Error(), c)
		return
	}
	res.SSEOk(data, c)
}

// SearchList 通过 AI 意图识别改写搜索词并返回文章列表。
// @Summary AI 文章搜索（列表）
// @Tags ai
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body BaseRequest true "请求体"
// @Success 200 {object} kernel.Envelope[domain.Response]
// @Router /ai/search/list [post]
func (h *Handler) SearchList(c *gin.Context) {
	cr, ok := bindJSON[BaseRequest](c)
	if !ok {
		return
	}
	ctx := callCtx(c)
	rewrite, err := h.svc.RewriteSearch(ctx, cr.Content)
	if err != nil {
		res.Fail(err, c)
		return
	}
	if rewrite.Intent != "search" {
		res.FailWithMsg("当前输入不是文章搜索意图", c)
		return
	}
	result, err := h.svc.SearchArticles(ctx, rewrite)
	if err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithData(result, c)
}

// SearchLLM 基于检索结果生成 AI 回答，SSE 流式返回。
// @Summary AI 文章搜索（LLM 流式回答）
// @Tags ai
// @Accept json
// @Produce text/event-stream
// @Security BearerAuth
// @Param body body BaseRequest true "请求体"
// @Success 200 {string} string "SSE 流"
// @Router /ai/search/llm [post]
func (h *Handler) SearchLLM(c *gin.Context) {
	cr, ok := bindJSON[BaseRequest](c)
	if !ok {
		return
	}
	prepareSSE(c)
	ctx := callCtx(c)

	rewrite, err := h.svc.RewriteSearch(ctx, cr.Content)
	if err != nil {
		res.SSEFail(err.Error(), c)
		return
	}
	if rewrite.Intent != "search" {
		res.SSEOk(BaseResponse{Content: rewrite.Content}, c)
		return
	}
	result, err := h.svc.SearchArticles(ctx, rewrite)
	if err != nil {
		res.SSEFail(err.Error(), c)
		return
	}
	contentChan, errChan, err := h.svc.StreamAnswer(callCtx(c), cr.Content, result.List)
	if err != nil {
		res.SSEFail(err.Error(), c)
		return
	}
	drainStream(c, contentChan, errChan)
}

// drainStream 把 LLM 的流式输出逐条写成 SSE。
func drainStream(c *gin.Context, contentChan chan string, errChan chan error) {
	for contentChan != nil || errChan != nil {
		select {
		case text, ok := <-contentChan:
			if !ok {
				contentChan = nil
				continue
			}
			res.SSEOk(BaseResponse{Content: text}, c)
		case streamErr, ok := <-errChan:
			if !ok {
				errChan = nil
				continue
			}
			if streamErr != nil {
				res.SSEFail(streamErr.Error(), c)
				return
			}
		}
	}
}

// toScoringResponse 把视图转成旧契约的 JSON 形状。
func toScoringResponse(view app.ScoreView) ScoringResponse {
	resp := ScoringResponse{
		HasScore:       view.HasScore,
		TotalScore:     view.TotalScore,
		ScoreLevel:     view.ScoreLevel,
		MainIssues:     view.MainIssues,
		OverallComment: view.OverallComment,
	}
	if !view.ArticleID.IsZero() {
		id := view.ArticleID
		resp.ArticleID = &id
	}
	if view.HasScore {
		resp.AITotalScore = view.AITotalScore
		resp.ArticleType = view.ArticleType
		if !view.RecordID.IsZero() {
			id := view.RecordID
			resp.RecordID = &id
		}
		if !view.CreatedAt.IsZero() {
			at := view.CreatedAt
			resp.CreatedAt = &at
		}
		if len(view.Dimensions) > 0 {
			dims := make([]ScoreDimension, 0, len(view.Dimensions))
			for _, dim := range view.Dimensions {
				dims = append(dims, ScoreDimension{Name: dim.Name, Score: dim.Score, Reason: dim.Reason})
			}
			resp.Dimensions = dims
		}
	}
	return resp
}
