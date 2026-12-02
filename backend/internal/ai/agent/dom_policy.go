package agent

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"myblogx/conf"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/config"

	"github.com/cloudwego/eino/schema"
)

// DOMAgentMode 描述当前登录用户在当前站点配置下的页面 DOM 操控权限档位。
type DOMAgentMode string

const (
	DOMAgentModeNone     DOMAgentMode = "none"
	DOMAgentModeReadOnly DOMAgentMode = "readonly"
	DOMAgentModeFull     DOMAgentMode = "full"
)

const (
	// MaxDOMSnapshotElements 单份快照允许携带的交互元素硬上限（防抓包伪造大快照）。
	MaxDOMSnapshotElements = 120
	// MaxDOMSnapshotChars 单份快照摘要文本允许的最大 rune 数硬上限。
	MaxDOMSnapshotChars = 8000
	// MaxDOMElementTextRunes 单个交互元素文本字段裁剪上限。
	MaxDOMElementTextRunes = 160
	// MaxDOMInputTextRunes dom_input 单次输入字符上限。
	MaxDOMInputTextRunes = 1000
	// DefaultDOMAutoTimeout 自动 DOM 动作等待前端执行回执的默认超时。
	DefaultDOMAutoTimeout = 15 * time.Second
	// DefaultDOMConfirmTimeout 人工确认卡等待用户点击确认或取消的默认超时。
	DefaultDOMConfirmTimeout = 60 * time.Second
)

// DOMElementMeta 描述快照中单个可交互元素的元数据（后端用于反查真实标签与风险）。
type DOMElementMeta struct {
	Index       int    `json:"index"`
	Tag         string `json:"tag"`
	Role        string `json:"role,omitempty"`
	Type        string `json:"type,omitempty"`
	Text        string `json:"text,omitempty"`
	AriaLabel   string `json:"aria_label,omitempty"`
	Href        string `json:"href,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Risk        string `json:"risk,omitempty"` // "read" | "write" | "high"
}

// DOMSnapshot 是前端脱水采集并上报给后端的结构化页面快照。
type DOMSnapshot struct {
	SnapshotID string           `json:"snapshot_id"`
	URL        string           `json:"url"`
	Title      string           `json:"title,omitempty"`
	Summary    string           `json:"summary"`
	Elements   []DOMElementMeta `json:"elements,omitempty"`
}

// DOMToolCallPayload 是运行态 SSE `dom_tool_call` 事件帧的数据载荷。
type DOMToolCallPayload struct {
	CallID     string         `json:"call_id"`
	Tool       string         `json:"tool"`
	SnapshotID string         `json:"snapshot_id,omitempty"`
	Confirm    bool           `json:"confirm"`
	Label      string         `json:"label"`
	Params     map[string]any `json:"params,omitempty"`
}

// ClientToolResult 是前端调用 POST /api/ai/agent/runs/:id/tool-result 回传的执行结果。
type ClientToolResult struct {
	CallID     string       `json:"call_id"`
	SnapshotID string       `json:"snapshot_id,omitempty"`
	OK         bool         `json:"ok"`
	Message    string       `json:"message,omitempty"`
	Aborted    bool         `json:"aborted,omitempty"`
	Snapshot   *DOMSnapshot `json:"snapshot,omitempty"`
}

// ResolveDOMAgentCapability 按站点配置与当前登录身份计算页面 DOM 操控权限。
// 安全底线：匿名游客（userID 为零）恒返回 (false, none)。
func ResolveDOMAgentCapability(aiConf conf.AI, userID ctype.ID, isAdmin bool) (bool, DOMAgentMode) {
	if userID.IsZero() {
		return false, DOMAgentModeNone
	}
	if !aiConf.Enable || !aiConf.AssistantEnabled {
		return false, DOMAgentModeNone
	}
	scope := config.NormalizeDOMAgentScope(aiConf.Agent.DOMAgentScope)
	switch scope {
	case conf.DOMAgentScopeDisabled:
		return false, DOMAgentModeNone
	case conf.DOMAgentScopeAdminOnly:
		if isAdmin {
			return true, DOMAgentModeFull
		}
		return false, DOMAgentModeNone
	case conf.DOMAgentScopeAuthenticatedUsers:
		if isAdmin {
			return true, DOMAgentModeFull
		}
		return true, DOMAgentModeReadOnly
	default:
		return false, DOMAgentModeNone
	}
}

var forbiddenDOMRoutePrefixes = []string{
	"/studio/settings",
	"/studio/profile",
	"/studio/recent-logins",
	"/admin",
	"/api",
}

// parseDOMURLPath 统一提取并反转义页面 URL 的路径部分，供禁区路由与写作页判定共用。
func parseDOMURLPath(rawURL string) (rawPath, unescapedPath string, ok bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", "", false
	}
	pathname := trimmed
	if strings.Contains(trimmed, "://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return "", "", false
		}
		pathname = parsed.Path
	} else if idx := strings.IndexAny(pathname, "?#"); idx >= 0 {
		pathname = pathname[:idx]
	}
	unescaped, err := url.PathUnescape(pathname)
	if err != nil {
		return pathname, "", false
	}
	return pathname, unescaped, true
}

// IsForbiddenDOMRoute 判定给定页面 URL 或路径是否命中绝对安全隔离禁区。
// 空路径或纯空白 URL 在校验快照时同样视为非法并拦截。
func IsForbiddenDOMRoute(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return true
	}
	lowerRaw := strings.ToLower(trimmed)
	for _, scheme := range []string{"javascript:", "data:", "vbscript:", "file:"} {
		if strings.Contains(lowerRaw, scheme) {
			return true
		}
	}
	if strings.Contains(trimmed, "\\") {
		return true
	}

	pathname, unescaped, ok := parseDOMURLPath(trimmed)
	if !ok {
		return true
	}
	if pathname == "" {
		return false
	}
	if !strings.HasPrefix(pathname, "/") || strings.HasPrefix(pathname, "//") {
		return true
	}
	if hasUnsafePathSegment(pathname) || hasUnsafePathSegment(unescaped) {
		return true
	}
	lowerPath := strings.ToLower(unescaped)
	for _, prefix := range forbiddenDOMRoutePrefixes {
		if lowerPath == prefix || strings.HasPrefix(lowerPath, prefix+"/") {
			return true
		}
	}
	return false
}

// IsStudioWriteRoute 判定路径是否处于写作页（禁止通用 DOM 输入改写正文或自动点击发布）。
func IsStudioWriteRoute(rawURL string) bool {
	_, unescaped, ok := parseDOMURLPath(rawURL)
	if !ok {
		return false
	}
	pathname := strings.ToLower(strings.TrimSpace(unescaped))
	return pathname == "/studio/write" || strings.HasPrefix(pathname, "/studio/write/")
}

// ValidateDOMSnapshot 严格校验并清洗前端上报的 DOM 快照（节点数、字符数、禁区路由硬上限）。
func ValidateDOMSnapshot(snap *DOMSnapshot) error {
	if snap == nil {
		return nil
	}
	snap.SnapshotID = sanitizeSingleLineText(snap.SnapshotID, 64)
	if snap.SnapshotID == "" {
		return apperr.New(apperr.CodeAIDOMSnapshotInvalid)
	}
	snap.URL = sanitizeSingleLineText(strings.TrimSpace(snap.URL), maxNavigatePathLen)
	if snap.URL == "" {
		return apperr.New(apperr.CodeAIDOMSnapshotInvalid)
	}
	if IsForbiddenDOMRoute(snap.URL) {
		return apperr.New(apperr.CodeAIDOMForbiddenRoute)
	}
	if len(snap.Elements) > MaxDOMSnapshotElements {
		return apperr.New(apperr.CodeAIDOMSnapshotInvalid)
	}
	if utf8.RuneCountInString(snap.Summary) > MaxDOMSnapshotChars {
		return apperr.New(apperr.CodeAIDOMSnapshotInvalid)
	}
	snap.Title = sanitizeSingleLineText(snap.Title, 160)
	for i := range snap.Elements {
		if snap.Elements[i].Index < 0 {
			return apperr.New(apperr.CodeAIDOMSnapshotInvalid)
		}
		snap.Elements[i].Tag = strings.ToLower(sanitizeSingleLineText(snap.Elements[i].Tag, 32))
		snap.Elements[i].Role = strings.ToLower(sanitizeSingleLineText(snap.Elements[i].Role, 32))
		snap.Elements[i].Type = strings.ToLower(sanitizeSingleLineText(snap.Elements[i].Type, 32))
		snap.Elements[i].Text = sanitizeSingleLineText(snap.Elements[i].Text, MaxDOMElementTextRunes)
		snap.Elements[i].AriaLabel = sanitizeSingleLineText(snap.Elements[i].AriaLabel, MaxDOMElementTextRunes)
		snap.Elements[i].Href = sanitizeSingleLineText(snap.Elements[i].Href, maxNavigatePathLen)
		snap.Elements[i].Placeholder = sanitizeSingleLineText(snap.Elements[i].Placeholder, MaxDOMElementTextRunes)
		snap.Elements[i].Risk = strings.ToLower(sanitizeSingleLineText(snap.Elements[i].Risk, 16))
	}
	return nil
}

// DOMActionDecision 描述后端快照反查后对单个 DOM 操作的裁决。
type DOMActionDecision string

const (
	DOMDecisionAuto    DOMActionDecision = "auto"
	DOMDecisionConfirm DOMActionDecision = "confirm"
	DOMDecisionDeny    DOMActionDecision = "deny"
)

// DOMPolicyEvaluation 是后端对 dom_click / dom_input 做快照反查与风控裁决的结果。
type DOMPolicyEvaluation struct {
	Decision DOMActionDecision
	Label    string
	Reason   string
	Element  *DOMElementMeta
}

var domHighRiskKeywords = []string{
	"发布", "提交", "保存", "发送", "删除", "退回", "退出", "登出", "注销",
	"清空", "确认", "驳回", "禁用", "封禁", "禁言", "修改密码", "重置密码",
	"解绑", "绑定", "重置", "移除", "撤销", "回收", "下架", "评论", "回复",
	"点赞", "收藏", "关注", "取消关注", "私信",
	"publish", "submit", "save", "send", "delete", "remove", "demote",
	"logout", "log out", "sign out", "clear", "confirm", "reject", "ban",
	"mute", "reset", "revoke", "unbind", "bind", "post", "reply",
}

var domSensitiveInputKeywords = []string{
	"密码", "口令", "验证码", "图形码", "校验码", "密钥", "私钥", "令牌",
	"password", "passwd", "passcode", "otp", "captcha", "verify", "token", "secret",
}

func findElementByIndex(snap *DOMSnapshot, index int) *DOMElementMeta {
	if snap == nil || index < 0 {
		return nil
	}
	for i := range snap.Elements {
		if snap.Elements[i].Index == index {
			cp := snap.Elements[i]
			return &cp
		}
	}
	return nil
}

// isCounterOrSymbolOnly 判断按钮可见文本是否仅由计数（如 "0"、"12"、"1.2k"、"3.5w"、"99+"）
// 或标点/符号（如 "×"、"…"）构成，本身缺乏可读动作语义。
// 这类图标计数按钮通常在 aria-label 中携带完整描述（如 "收藏，当前 0 次收藏"），应优先展示 aria-label。
func isCounterOrSymbolOnly(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return true
	}
	runes := []rune(trimmed)
	hasDigit := false
	for i, r := range runes {
		switch {
		case unicode.IsDigit(r):
			hasDigit = true
		case r == '.' || r == ',' || r == '+' || r == '-' || r == '/' || r == '%' || r == ' ':
			continue
		case (r == 'k' || r == 'K' || r == 'm' || r == 'M' || r == 'w' || r == 'W') && hasDigit && i == len(runes)-1:
			continue
		case unicode.IsLetter(r):
			return false
		default:
			continue
		}
	}
	return true
}

func authoritativeElementLabel(elem *DOMElementMeta) string {
	if elem == nil {
		return ""
	}
	text := strings.TrimSpace(elem.Text)
	aria := strings.TrimSpace(elem.AriaLabel)
	placeholder := strings.TrimSpace(elem.Placeholder)
	if aria != "" && (text == "" || isCounterOrSymbolOnly(text)) {
		return aria
	}
	if text != "" {
		return text
	}
	if aria != "" {
		return aria
	}
	if placeholder != "" {
		return placeholder
	}
	return ""
}

func isElementWriteOrHighRisk(elem *DOMElementMeta) bool {
	if elem == nil {
		return true
	}
	if elem.Risk == "write" || elem.Risk == "high" {
		return true
	}
	if elem.Type == "submit" || elem.Type == "reset" || elem.Type == "file" {
		return true
	}
	combined := strings.ToLower(strings.TrimSpace(elem.Text + " " + elem.AriaLabel))
	if combined == "" {
		// 语义不明的无文案按钮/控件一律按高风险处理（防绕过）。
		return true
	}
	for _, kw := range domHighRiskKeywords {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

// EvaluateDOMClickPolicy 基于后端缓存的快照对 dom_click(index) 进行强制反查与分级风控裁决。
// 绝不采信模型传入的按钮名称，所有展示标签与风险级别均来自服务端缓存快照。
func EvaluateDOMClickPolicy(mode DOMAgentMode, snap *DOMSnapshot, index int) DOMPolicyEvaluation {
	if mode == DOMAgentModeNone {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "当前角色未获得页面操作权限"}
	}
	if snap == nil {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "快照不存在或已过期，请先调用 dom_observe 获取最新页面快照"}
	}
	if IsForbiddenDOMRoute(snap.URL) {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "当前页面属于安全隔离禁区，禁止执行页面点击"}
	}
	elem := findElementByIndex(snap, index)
	if elem == nil {
		return DOMPolicyEvaluation{
			Decision: DOMDecisionDeny,
			Reason:   fmt.Sprintf("元素编号 [%d] 不存在于快照 %s 中，请先调用 dom_observe 刷新快照", index, snap.SnapshotID),
		}
	}
	if elem.Href != "" {
		if IsForbiddenDOMRoute(elem.Href) {
			return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "目标链接指向安全禁区路由，已拒绝点击"}
		}
		if strings.Contains(elem.Href, "://") || strings.HasPrefix(elem.Href, "//") {
			return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "禁止通过页面操作点击站外链接"}
		}
	}

	label := authoritativeElementLabel(elem)
	displayLabel := label
	if displayLabel == "" {
		displayLabel = fmt.Sprintf("%s #%d（未标注名称）", elem.Tag, elem.Index)
	}

	// 写作页严禁通过通用 DOM 点击发布/保存/提交按钮或编辑器正文区域。
	if IsStudioWriteRoute(snap.URL) && isElementWriteOrHighRisk(elem) {
		return DOMPolicyEvaluation{
			Decision: DOMDecisionDeny,
			Label:    displayLabel,
			Reason:   "写作页禁止通过通用页面操作触发发布、保存或提交动作，请由作者本人手动确认操作",
			Element:  elem,
		}
	}

	highOrWrite := isElementWriteOrHighRisk(elem)
	if mode == DOMAgentModeReadOnly {
		if highOrWrite {
			return DOMPolicyEvaluation{
				Decision: DOMDecisionDeny,
				Label:    displayLabel,
				Reason:   "当前为普通用户只读导览模式，禁止点击任何写操作、提交、发布、删除或语义不明按钮",
				Element:  elem,
			}
		}
		return DOMPolicyEvaluation{
			Decision: DOMDecisionAuto,
			Label:    "点击页面元素：" + displayLabel,
			Element:  elem,
		}
	}

	// 站长态（DOMAgentModeFull）：读/筛选/导航自动执行，任何写操作/高危/语义不明按钮强制确认卡片！
	if highOrWrite {
		return DOMPolicyEvaluation{
			Decision: DOMDecisionConfirm,
			Label:    "点击高危/写操作按钮：「" + displayLabel + "」",
			Element:  elem,
		}
	}
	return DOMPolicyEvaluation{
		Decision: DOMDecisionAuto,
		Label:    "点击页面元素：" + displayLabel,
		Element:  elem,
	}
}

// EvaluateDOMInputPolicy 基于后端缓存的快照对 dom_input(index, text) 进行安全护栏裁决。
func EvaluateDOMInputPolicy(mode DOMAgentMode, snap *DOMSnapshot, index int, text string) DOMPolicyEvaluation {
	if mode == DOMAgentModeNone {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "当前角色未获得页面操作权限"}
	}
	if snap == nil {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "快照不存在或已过期，请先调用 dom_observe 获取最新页面快照"}
	}
	if IsForbiddenDOMRoute(snap.URL) {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "当前页面属于安全隔离禁区，禁止页面输入"}
	}
	if utf8.RuneCountInString(text) > MaxDOMInputTextRunes {
		return DOMPolicyEvaluation{
			Decision: DOMDecisionDeny,
			Reason:   fmt.Sprintf("输入文本超过 %d 字上限", MaxDOMInputTextRunes),
		}
	}
	elem := findElementByIndex(snap, index)
	if elem == nil {
		return DOMPolicyEvaluation{
			Decision: DOMDecisionDeny,
			Reason:   fmt.Sprintf("元素编号 [%d] 不存在于快照 %s 中，请先调用 dom_observe 刷新快照", index, snap.SnapshotID),
		}
	}

	// 禁止向密码、验证码、文件或隐藏输入框填值。
	switch elem.Type {
	case "password", "hidden", "file":
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "禁止向密码、隐藏或文件输入框写入内容", Element: elem}
	}
	combined := strings.ToLower(strings.TrimSpace(elem.Text + " " + elem.AriaLabel + " " + elem.Placeholder))
	for _, kw := range domSensitiveInputKeywords {
		if strings.Contains(combined, kw) {
			return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "禁止向敏感凭证或验证码输入框写入内容", Element: elem}
		}
	}

	// 写作页严禁通用 dom_input 覆写编辑器正文。
	if IsStudioWriteRoute(snap.URL) {
		if elem.Tag == "textarea" || elem.Role == "textbox" || elem.Risk == "high" || elem.Risk == "write" {
			return DOMPolicyEvaluation{
				Decision: DOMDecisionDeny,
				Reason:   "写作页禁止使用通用页面输入修改文章正文内容",
				Element:  elem,
			}
		}
	}

	label := authoritativeElementLabel(elem)
	if label == "" {
		label = fmt.Sprintf("%s #%d", elem.Tag, elem.Index)
	}
	return DOMPolicyEvaluation{
		Decision: DOMDecisionAuto,
		Label:    "向输入框填值：" + label,
		Element:  elem,
	}
}

var pageDOMSnapshotTagPattern = regexp.MustCompile(`(?i)<(/?page_dom_snapshot)`)

// escapeDOMSnapshotTags 转义不可信页面文本中可能出现的 <page_dom_snapshot / </page_dom_snapshot 标签，
// 防止提示词边界逃逸以及绕过 FoldOldDOMSnapshots 折叠逻辑。
func escapeDOMSnapshotTags(s string) string {
	return pageDOMSnapshotTagPattern.ReplaceAllString(s, "&lt;$1")
}

// FormatDOMSnapshotBlock 把结构化快照渲染为带防提示词注入边界标签的文本块。
func FormatDOMSnapshotBlock(snap *DOMSnapshot) string {
	if snap == nil {
		return ""
	}
	safeID := escapeDOMSnapshotTags(snap.SnapshotID)
	safeURL := escapeDOMSnapshotTags(snap.URL)
	safeTitle := escapeDOMSnapshotTags(snap.Title)
	safeSummary := escapeDOMSnapshotTags(snap.Summary)

	var b strings.Builder
	fmt.Fprintf(&b, "<page_dom_snapshot snapshot_id=%q url=%q>\n", safeID, safeURL)
	if safeTitle != "" {
		fmt.Fprintf(&b, "标题: %s\n", safeTitle)
	}
	if safeSummary != "" {
		b.WriteString(safeSummary)
		if !strings.HasSuffix(safeSummary, "\n") {
			b.WriteByte('\n')
		}
	} else if len(snap.Elements) > 0 {
		for _, el := range snap.Elements {
			safeEl := DOMElementMeta{
				Index:       el.Index,
				Tag:         escapeDOMSnapshotTags(el.Tag),
				Role:        escapeDOMSnapshotTags(el.Role),
				Type:        escapeDOMSnapshotTags(el.Type),
				Text:        escapeDOMSnapshotTags(el.Text),
				AriaLabel:   escapeDOMSnapshotTags(el.AriaLabel),
				Href:        escapeDOMSnapshotTags(el.Href),
				Placeholder: escapeDOMSnapshotTags(el.Placeholder),
				Risk:        escapeDOMSnapshotTags(el.Risk),
			}
			label := authoritativeElementLabel(&safeEl)
			fmt.Fprintf(&b, "[%d]<%s", safeEl.Index, safeEl.Tag)
			if safeEl.Role != "" {
				fmt.Fprintf(&b, " role=%s", safeEl.Role)
			}
			if safeEl.Type != "" {
				fmt.Fprintf(&b, " type=%s", safeEl.Type)
			}
			if safeEl.Href != "" {
				fmt.Fprintf(&b, " href=%s", safeEl.Href)
			}
			if safeEl.Risk != "" {
				fmt.Fprintf(&b, " risk=%s", safeEl.Risk)
			}
			fmt.Fprintf(&b, ">%s\n", label)
		}
	}
	b.WriteString("</page_dom_snapshot>")
	return b.String()
}

var domSnapshotBlockPattern = regexp.MustCompile(`(?s)<page_dom_snapshot\s+snapshot_id="([^"]*)"\s+url="([^"]*)">.*?</page_dom_snapshot>`)

// FoldOldDOMSnapshots 在每轮调用模型前折叠历史旧 <page_dom_snapshot> 块为单行占位，仅保留最新一份完整快照。
// 返回新的消息切片（不原地修改调用方共享的消息对象）。
func FoldOldDOMSnapshots(messages []*schema.Message) []*schema.Message {
	if len(messages) == 0 {
		return messages
	}
	type matchLoc struct {
		msgIdx int
		start  int
		end    int
		snapID string
		url    string
	}
	var all []matchLoc
	for i, msg := range messages {
		if msg == nil || !strings.Contains(msg.Content, "<page_dom_snapshot") {
			continue
		}
		idxs := domSnapshotBlockPattern.FindAllStringSubmatchIndex(msg.Content, -1)
		for _, loc := range idxs {
			all = append(all, matchLoc{
				msgIdx: i,
				start:  loc[0],
				end:    loc[1],
				snapID: msg.Content[loc[2]:loc[3]],
				url:    msg.Content[loc[4]:loc[5]],
			})
		}
	}
	if len(all) <= 1 {
		return messages
	}

	// 只保留最后一次出现的快照块，之前的所有快照块全部折叠为 1 行占位。
	toFoldByMsg := make(map[int][]matchLoc)
	for _, m := range all[:len(all)-1] {
		toFoldByMsg[m.msgIdx] = append(toFoldByMsg[m.msgIdx], m)
	}

	out := make([]*schema.Message, len(messages))
	for i, msg := range messages {
		locs, ok := toFoldByMsg[i]
		if !ok || msg == nil {
			out[i] = msg
			continue
		}
		copied := *msg
		var b strings.Builder
		cursor := 0
		for _, loc := range locs {
			b.WriteString(msg.Content[cursor:loc.start])
			fmt.Fprintf(&b, "[历史页面快照已折叠 snapshot_id=%s url=%s]", loc.snapID, loc.url)
			cursor = loc.end
		}
		b.WriteString(msg.Content[cursor:])
		copied.Content = b.String()
		out[i] = &copied
	}
	return out
}
