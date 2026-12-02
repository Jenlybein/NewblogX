package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"myblogx/internal/ai"
	"myblogx/internal/apperr"
	"myblogx/internal/platform/idgen"
	"myblogx/internal/platform/llm"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// 4 个最小原子 DOM 工具名称常量（按字母序排列）。
const (
	DOMToolClick   = "dom_click"
	DOMToolInput   = "dom_input"
	DOMToolObserve = "dom_observe"
	DOMToolScroll  = "dom_scroll"
)

// IsDOMTool 判断工具名是否属于页面 DOM 原子操控工具。
func IsDOMTool(name string) bool {
	switch strings.TrimSpace(name) {
	case DOMToolClick, DOMToolInput, DOMToolObserve, DOMToolScroll:
		return true
	default:
		return false
	}
}

// BuildDOMTools 构造 4 个最小原子 DOM 操控工具（按工具名字典序返回）。
func BuildDOMTools(bridge DOMBridge, nextCallID func() string) ([]tool.BaseTool, []*schema.ToolInfo, error) {
	if bridge == nil || bridge.Mode() == DOMAgentModeNone {
		return nil, nil, nil
	}
	if nextCallID == nil {
		nextCallID = defaultDOMCallID
	}
	d := &domToolDispatcher{
		bridge:     bridge,
		nextCallID: nextCallID,
	}

	tools := []tool.InvokableTool{
		&clientActionFuncTool{info: domClickToolInfo(), run: d.runClick},
		&clientActionFuncTool{info: domInputToolInfo(), run: d.runInput},
		&clientActionFuncTool{info: domObserveToolInfo(), run: d.runObserve},
		&clientActionFuncTool{info: domScrollToolInfo(), run: d.runScroll},
	}

	baseTools := make([]tool.BaseTool, 0, len(tools))
	infos := make([]*schema.ToolInfo, 0, len(tools))
	for _, t := range tools {
		info, err := t.Info(context.Background())
		if err != nil {
			return nil, nil, err
		}
		baseTools = append(baseTools, t)
		infos = append(infos, info)
	}
	return baseTools, infos, nil
}

func defaultDOMCallID() string {
	if id, err := idgen.Next(); err == nil && !id.IsZero() {
		return "dom_" + id.String()
	}
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "dom_" + hex.EncodeToString(buf[:])
	}
	return "dom_fallback"
}

type domToolDispatcher struct {
	bridge     DOMBridge
	nextCallID func() string
}

func (d *domToolDispatcher) reportAudit(ctx context.Context, toolName string, start time.Time, err error) {
	auditCtx := ai.WithCallMeta(ctx, ai.CallMeta{
		Scene:   ai.SceneAgentDOM,
		Billing: ai.BillingPrecharged,
	})
	ai.ReportCall(auditCtx, llm.CallUsage{
		Vendor:   "dom_agent",
		Model:    toolName,
		Attempts: 1,
		Duration: time.Since(start),
	}, err, false)
}

func (d *domToolDispatcher) dispatch(
	ctx context.Context,
	toolName string,
	snapshotID string,
	confirm bool,
	label string,
	params map[string]any,
) (string, error) {
	start := time.Now()
	callID := strings.TrimSpace(d.nextCallID())
	if callID == "" {
		callID = defaultDOMCallID()
	}
	timeout := d.bridge.AutoTimeout()
	if confirm {
		timeout = d.bridge.ConfirmTimeout()
	}

	res, err := d.bridge.DispatchAndWait(ctx, DOMToolCallPayload{
		CallID:     callID,
		Tool:       toolName,
		SnapshotID: snapshotID,
		Confirm:    confirm,
		Label:      truncateActionText(label, maxActionLabelRunes),
		Params:     params,
	}, timeout)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			d.reportAudit(ctx, toolName, start, err)
			return "", err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			d.reportAudit(ctx, toolName, start, apperr.New(apperr.CodeAITimeout))
			return formatDOMToolResult(toolName, ClientToolResult{
				CallID:  callID,
				OK:      false,
				Message: "页面操作等待超时，请基于当前已知信息向用户说明情况。",
			}), nil
		}
		d.reportAudit(ctx, toolName, start, err)
		return formatDOMToolResult(toolName, ClientToolResult{
			CallID:  callID,
			OK:      false,
			Message: "页面操作通道已中断，请向用户说明并结束当前操作。",
		}), nil
	}

	var auditErr error
	if !res.OK {
		auditErr = apperr.New(apperr.CodeAIRequestFailed)
	}
	d.reportAudit(ctx, toolName, start, auditErr)
	return formatDOMToolResult(toolName, res), nil
}

func formatDOMToolResult(toolName string, res ClientToolResult) string {
	meta := map[string]any{
		"ok":      res.OK,
		"tool":    toolName,
		"call_id": res.CallID,
		"message": res.Message,
	}
	if res.Aborted {
		meta["aborted"] = true
	}
	if res.Snapshot != nil {
		meta["snapshot_id"] = res.Snapshot.SnapshotID
		meta["url"] = res.Snapshot.URL
	}
	raw, _ := json.Marshal(meta)
	if res.Snapshot != nil {
		return string(raw) + "\n" + FormatDOMSnapshotBlock(res.Snapshot)
	}
	return string(raw)
}

func domToolRejected(toolName, reason string) string {
	raw, _ := json.Marshal(map[string]any{
		"ok":    false,
		"tool":  toolName,
		"error": "页面操作被服务端安全策略拒绝：" + reason,
	})
	return string(raw)
}

func (d *domToolDispatcher) resolveLatestSnapshot(requestedID string) (*DOMSnapshot, string) {
	latest := d.bridge.LatestSnapshot()
	if latest == nil {
		return nil, "当前尚未获取页面快照，请先调用 dom_observe 获取最新页面快照"
	}
	reqID := strings.TrimSpace(requestedID)
	if reqID == "" || reqID != latest.SnapshotID {
		return nil, fmt.Sprintf(
			"页面快照已过期（请求的 snapshot_id=%q 与最新快照 %q 不一致），请改用最新快照 %q 或重新调用 dom_observe 获取最新页面快照",
			reqID, latest.SnapshotID, latest.SnapshotID,
		)
	}
	return latest, ""
}

// ── 1. dom_observe ──────────────────────────────────────────────────────────

func domObserveToolInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: DOMToolObserve,
		Desc: "重新观察当前浏览器页面的脱水 DOM 快照，获取最新 snapshot_id 与带编号的可交互元素清单。页面发生跳转、弹窗或内容更新后请先调用它。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{}),
	}
}

func (d *domToolDispatcher) runObserve(ctx context.Context, _ string) (string, error) {
	return d.dispatch(ctx, DOMToolObserve, "", false, "观察当前页面元素", nil)
}

// ── 2. dom_scroll ───────────────────────────────────────────────────────────

func domScrollToolInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: DOMToolScroll,
		Desc: "在当前页面或指定可滚动容器内向上/向下滚动，并在滚动后返回最新页面快照。文章章节跳转请优先使用 scroll_to_heading。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"direction": {Type: schema.String, Desc: "滚动方向：down 或 up", Enum: []string{"down", "up"}, Required: true},
			"pages":     {Type: schema.Integer, Desc: "滚动页数（1–3，默认 1）"},
			"index":     {Type: schema.Integer, Desc: "可选：目标可滚动容器元素编号；省略则滚动整页"},
		}),
	}
}

func (d *domToolDispatcher) runScroll(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Direction string `json:"direction"`
		Pages     int    `json:"pages"`
		Index     *int   `json:"index"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return domToolRejected(DOMToolScroll, "参数不是合法 JSON，需要 {\"direction\":\"down\"|\"up\"}"), nil
	}
	dir := strings.ToLower(strings.TrimSpace(args.Direction))
	if dir != "down" && dir != "up" {
		return domToolRejected(DOMToolScroll, "direction 仅允许 down 或 up"), nil
	}
	pages := args.Pages
	if pages < 1 {
		pages = 1
	}
	if pages > 3 {
		pages = 3
	}
	params := map[string]any{
		"direction": dir,
		"pages":     pages,
	}
	if args.Index != nil && *args.Index >= 0 {
		params["index"] = *args.Index
	}
	label := "向下滚动页面"
	if dir == "up" {
		label = "向上滚动页面"
	}
	return d.dispatch(ctx, DOMToolScroll, "", false, label, params)
}

// ── 3. dom_input ────────────────────────────────────────────────────────────

func domInputToolInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: DOMToolInput,
		Desc: "向最新页面快照中指定编号的安全输入框（搜索框、筛选框、普通表单预填）写入文本。严禁写入密码、验证码或写作页文章正文。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"snapshot_id": {Type: schema.String, Desc: "对应快照的 snapshot_id", Required: true},
			"index":       {Type: schema.Integer, Desc: "目标输入框在快照中的编号", Required: true},
			"text":        {Type: schema.String, Desc: "要填入的纯文本内容（不超过 1000 字）", Required: true},
		}),
	}
}

func (d *domToolDispatcher) runInput(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		SnapshotID string `json:"snapshot_id"`
		Index      *int   `json:"index"`
		Text       string `json:"text"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return domToolRejected(DOMToolInput, "参数不是合法 JSON，需要 snapshot_id、index 与 text"), nil
	}
	if args.Index == nil || *args.Index < 0 {
		return domToolRejected(DOMToolInput, "必须提供有效的非负元素编号 index"), nil
	}
	snap, staleReason := d.resolveLatestSnapshot(args.SnapshotID)
	if snap == nil {
		d.reportAudit(ctx, DOMToolInput, time.Now(), apperr.New(apperr.CodeAIDOMSnapshotInvalid))
		return domToolRejected(DOMToolInput, staleReason), nil
	}
	eval := EvaluateDOMInputPolicyWithActions(d.bridge.Mode(), d.bridge.AllowedActions(), snap, *args.Index, args.Text)
	if eval.Decision == DOMDecisionDeny {
		d.reportAudit(ctx, DOMToolInput, time.Now(), apperr.New(apperr.CodeAIDOMForbidden))
		return domToolRejected(DOMToolInput, eval.Reason), nil
	}
	return d.dispatch(ctx, DOMToolInput, snap.SnapshotID, false, eval.Label, map[string]any{
		"index": *args.Index,
		"text":  args.Text,
	})
}

// ── 4. dom_click ────────────────────────────────────────────────────────────

func domClickToolInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: DOMToolClick,
		Desc: "点击最新页面快照中指定编号的交互元素（筛选、标签页、翻页、展开/收起、站内导航等）。后端会基于缓存快照反查元素真实文案与风险级别：写操作与高危按钮对普通用户强制拒绝，对站长强制弹出确认卡片等待确认。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"snapshot_id": {Type: schema.String, Desc: "对应快照的 snapshot_id", Required: true},
			"index":       {Type: schema.Integer, Desc: "目标元素在快照中的编号", Required: true},
		}),
	}
}

func (d *domToolDispatcher) runClick(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		SnapshotID string `json:"snapshot_id"`
		Index      *int   `json:"index"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return domToolRejected(DOMToolClick, "参数不是合法 JSON，需要 snapshot_id 与 index"), nil
	}
	if args.Index == nil || *args.Index < 0 {
		return domToolRejected(DOMToolClick, "必须提供有效的非负元素编号 index"), nil
	}
	snap, staleReason := d.resolveLatestSnapshot(args.SnapshotID)
	if snap == nil {
		d.reportAudit(ctx, DOMToolClick, time.Now(), apperr.New(apperr.CodeAIDOMSnapshotInvalid))
		return domToolRejected(DOMToolClick, staleReason), nil
	}
	eval := EvaluateDOMClickPolicyWithActions(d.bridge.Mode(), d.bridge.AllowedActions(), snap, *args.Index)
	if eval.Decision == DOMDecisionDeny {
		d.reportAudit(ctx, DOMToolClick, time.Now(), apperr.New(apperr.CodeAIDOMForbidden))
		return domToolRejected(DOMToolClick, eval.Reason), nil
	}
	confirm := eval.Decision == DOMDecisionConfirm
	return d.dispatch(ctx, DOMToolClick, snap.SnapshotID, confirm, eval.Label, map[string]any{
		"index": *args.Index,
	})
}
