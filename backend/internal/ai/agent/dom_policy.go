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

// forbiddenDOMRoutePrefixes 定义页面 DOM 操控的绝对路由禁区（不可观察、不可进入）：
// 仅拦截管理后台（/admin）与裸接口（/api）；
// 个人中心账号设置（/studio/settings）改为「只读指引路由」（可访问并切换分栏指引用户，但页内一切输入与修改操作前后端双端硬禁止）。
var forbiddenDOMRoutePrefixes = []string{
	"/admin",
	"/api",
}

// IsReadOnlyGuideDOMRoute 判定路径是否属于「只读指引区」（/studio/settings）：
// 允许观察页面和点击分栏导航链接来指引用户，但严格禁止任何输入、上传、保存或修改资料/安全设置。
func IsReadOnlyGuideDOMRoute(rawURL string) bool {
	_, unescaped, ok := parseDOMURLPath(rawURL)
	if !ok {
		return false
	}
	pathname := strings.ToLower(strings.TrimSpace(unescaped))
	return pathname == "/studio/settings" || strings.HasPrefix(pathname, "/studio/settings/")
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

var domLogoutOrRevokeKeywords = []string{
	"退出登录", "退出", "登出", "注销", "下线",
	"logout", "log out", "sign out", "revoke",
}

var domBulkDestructiveKeywords = []string{
	"批量取关", "批量取消关注", "全部取消关注", "全部取关", "一键取关",
	"批量移除", "批量删除", "清空", "全选删除",
	"batch unfollow", "unfollow all", "bulk delete", "clear all",
}

var domProfileOrSecurityKeywords = []string{
	"保存资料", "修改资料", "编辑资料", "更换头像", "上传头像",
	"修改密码", "重置密码", "绑定手机", "换绑手机", "解绑手机",
	"绑定邮箱", "换绑邮箱", "解绑邮箱", "解绑",
	"封禁", "禁言", "禁用", "驳回", "下架", "退回",
	"ban", "mute", "unbind", "reject", "demote",
}

var domHighRiskKeywords = []string{
	"发布", "提交", "保存", "发送", "删除", "退回", "退出", "登出", "注销",
	"清空", "确认", "驳回", "禁用", "封禁", "禁言", "修改密码", "重置密码",
	"解绑", "绑定", "重置", "移除", "移出", "撤销", "回收", "下架", "评论", "回复",
	"点赞", "收藏", "关注", "取关", "取消关注", "私信", "新建", "创建", "重命名", "改名", "编辑", "下线",
	"publish", "submit", "save", "send", "delete", "remove", "demote",
	"logout", "log out", "sign out", "clear", "confirm", "reject", "ban",
	"mute", "reset", "revoke", "unbind", "bind", "post", "reply", "follow", "unfollow", "like", "bookmark", "favorite",
}

var domSensitiveInputKeywords = []string{
	"密码", "口令", "验证码", "图形码", "校验码", "密钥", "私钥", "令牌",
	"password", "passwd", "passcode", "otp", "captcha", "verify", "token", "secret",
}

var domCommentActionKeywords = []string{
	"发表评论", "去发表评论", "发布评论", "提交评论", "写评论", "写下你的评论", "删除评论", "回复评论", "回复",
	"post comment", "submit comment", "reply",
}

var domDirectMessageKeywords = []string{
	"发私信", "发送私信", "发送消息", "私信", "send message",
}

var domFolderEntityKeywords = []string{
	"收藏夹", "文件夹", "分类", "folder", "category",
}

var domMutateVerbKeywords = []string{
	"新建", "创建", "添加", "新增", "编辑", "修改", "重命名", "改名", "删除", "移除", "移出", "保存", "确认", "提交", "管理",
	"create", "add", "edit", "rename", "delete", "remove", "save", "submit", "confirm",
}

var domLikeFavoriteKeywords = []string{
	"取消点赞", "点赞", "取消收藏", "收藏", "like", "unlike", "bookmark", "favorite",
}

var domRelationSingleKeywords = []string{
	"取消关注", "取关", "移除粉丝", "互相关注", "已关注", "回关", "关注", "follow", "unfollow",
}

var domArticleWriteKeywords = []string{
	"发布文章", "删除文章", "保存草稿", "存草稿", "编辑文章", "更新文章", "新建文章", "发布", "更新", "保存", "删除",
	"publish", "save draft",
}

func containsAnyKeyword(combined string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

func hasDOMAllowedAction(allowed []string, target string) bool {
	for _, item := range allowed {
		if strings.TrimSpace(item) == target {
			return true
		}
	}
	return false
}

func normalizedRoutePath(rawURL string) string {
	_, unescaped, ok := parseDOMURLPath(rawURL)
	if !ok {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(unescaped))
}

func isRoutePrefix(pathname, prefix string) bool {
	return pathname == prefix || strings.HasPrefix(pathname, prefix+"/")
}

func isHardForbiddenDOMClick(elem *DOMElementMeta, pageURL string) (bool, string) {
	if elem == nil {
		return true, "目标元素不存在"
	}
	combined := strings.ToLower(strings.TrimSpace(elem.Text + " " + elem.AriaLabel + " " + elem.Placeholder))

	if elem.Type == "file" {
		return true, "禁止通过页面操作触发文件上传"
	}
	if containsAnyKeyword(combined, domLogoutOrRevokeKeywords) {
		return true, "禁止通过页面操作执行退出登录、注销或下线设备"
	}
	if containsAnyKeyword(combined, domBulkDestructiveKeywords) {
		return true, "禁止通过页面操作执行批量取关、批量删除或清空等批量破坏性操作"
	}
	if containsAnyKeyword(combined, domProfileOrSecurityKeywords) {
		return true, "禁止通过页面操作修改个人资料或账号安全设置"
	}
	if IsReadOnlyGuideDOMRoute(pageURL) {
		// /studio/settings 为只读指引区：仅放行安全站内导航/分栏切换链接，严禁点击表单按钮、开关、保存或修改控件。
		isSafeNavLink := (elem.Tag == "a" || elem.Role == "link" || elem.Role == "tab") &&
			elem.Href != "" &&
			!IsForbiddenDOMRoute(elem.Href) &&
			!strings.Contains(elem.Href, "://") &&
			!strings.HasPrefix(elem.Href, "//") &&
			!containsAnyKeyword(combined, domMutateVerbKeywords)
		if !isSafeNavLink {
			return true, "账号设置页仅允许浏览与切换分栏指引，禁止修改任何个人资料或账号安全设置"
		}
	}
	return false, ""
}

// ClassifyDOMActionCategory 将页面交互元素归类到后台可配置的 6 项 PageAgent 能力之一；
// 返回空字符串表示普通只读导览或未归类的常规元素。
func ClassifyDOMActionCategory(elem *DOMElementMeta, pageURL string) string {
	if elem == nil {
		return ""
	}
	combined := strings.ToLower(strings.TrimSpace(elem.Text + " " + elem.AriaLabel + " " + elem.Placeholder))
	pathname := normalizedRoutePath(pageURL)
	isNavLink := elem.Tag == "a" && elem.Href != ""

	// 1. 发表/回复/删除评论（默认关）
	if containsAnyKeyword(combined, domCommentActionKeywords) {
		return conf.DOMActionCommentPost
	}

	// 2. 发送私信（默认关）
	if !isNavLink && containsAnyKeyword(combined, domDirectMessageKeywords) {
		return conf.DOMActionDirectMessage
	}
	if (isRoutePrefix(pathname, "/messages") || isRoutePrefix(pathname, "/studio/inbox")) &&
		!isNavLink &&
		(elem.Type == "submit" || containsAnyKeyword(combined, []string{"发送", "提交", "回复", "send", "post"})) {
		return conf.DOMActionDirectMessage
	}

	// 3. 收藏夹与分类管理（增删改文件夹及内容；必须在 like_favorite 之前判，避免「删除收藏夹」误判为收藏）
	if !isNavLink {
		isFolderRoute := isRoutePrefix(pathname, "/studio/favorites") || isRoutePrefix(pathname, "/studio/categories")
		isMutate := elem.Type == "submit" || containsAnyKeyword(combined, domMutateVerbKeywords)
		if (containsAnyKeyword(combined, domFolderEntityKeywords) && isMutate) || (isFolderRoute && isMutate) {
			return conf.DOMActionFolderManage
		}
	}

	// 4. 点赞与收藏（简单互动：默认开且直接执行）
	if !isNavLink && containsAnyKeyword(combined, domLikeFavoriteKeywords) {
		return conf.DOMActionLikeFavorite
	}

	// 5. 单个关注 / 取关作者或粉丝（批量取关已在硬红线拦截）
	if !isNavLink && containsAnyKeyword(combined, domRelationSingleKeywords) {
		return conf.DOMActionRelationSingle
	}

	// 6. 写作与文章管理
	isWriteOrManageRoute := isRoutePrefix(pathname, "/studio/write") || isRoutePrefix(pathname, "/studio/profile")
	if !isNavLink && (containsAnyKeyword(combined, []string{"发布文章", "删除文章", "保存草稿", "存草稿", "编辑文章", "更新文章", "新建文章"}) ||
		(isWriteOrManageRoute && (elem.Type == "submit" || containsAnyKeyword(combined, domArticleWriteKeywords)))) {
		return conf.DOMActionArticleWrite
	}

	return ""
}

func domActionDeniedReason(category string) string {
	switch category {
	case conf.DOMActionCommentPost:
		return "站点未开启「发表/回复评论」页面操作权限，请由读者本人亲自发表评论"
	case conf.DOMActionDirectMessage:
		return "站点未开启「发送私信」页面操作权限"
	case conf.DOMActionLikeFavorite:
		return "站点未开启「点赞与收藏」页面操作权限"
	case conf.DOMActionFolderManage:
		return "站点未开启「收藏夹与分类管理」页面操作权限"
	case conf.DOMActionRelationSingle:
		return "站点未开启「单个关注/取关」页面操作权限"
	case conf.DOMActionArticleWrite:
		return "站点未开启「写作与文章管理」页面操作权限"
	default:
		return "当前页面操作未在站点允许的能力范围内"
	}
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

// EvaluateDOMClickPolicy 基于默认可配置能力集合对 dom_click(index) 进行快照反查与风控裁决。
func EvaluateDOMClickPolicy(mode DOMAgentMode, snap *DOMSnapshot, index int) DOMPolicyEvaluation {
	return EvaluateDOMClickPolicyWithActions(mode, conf.DefaultDOMAgentActions(), snap, index)
}

// EvaluateDOMClickPolicyWithActions 基于后端缓存快照与站点配置的 dom_allowed_actions 对 dom_click(index) 进行强制反查与分级风控裁决。
// 绝不采信模型传入的按钮名称，所有展示标签与风险级别均来自服务端缓存快照。
// 已登录普通用户（DOMAgentModeReadOnly）与站长（DOMAgentModeFull）遵循同一套后台可配置能力集合。
func EvaluateDOMClickPolicyWithActions(mode DOMAgentMode, allowedActions []string, snap *DOMSnapshot, index int) DOMPolicyEvaluation {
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

	// 1. 绝对红线：修改个人资料/账号安全、/studio/settings 页内修改、退出登录/下线设备、批量取关/批量删除、文件上传等恒定硬拒绝。
	if blocked, reason := isHardForbiddenDOMClick(elem, snap.URL); blocked {
		return DOMPolicyEvaluation{
			Decision: DOMDecisionDeny,
			Label:    displayLabel,
			Reason:   reason,
			Element:  elem,
		}
	}

	// 2. 命中后台可配置的 6 项能力分类之一：按站点 dom_allowed_actions 裁决（点赞/收藏开启时直接执行，其余写操作走确认槽）。
	if category := ClassifyDOMActionCategory(elem, snap.URL); category != "" {
		if !hasDOMAllowedAction(allowedActions, category) {
			return DOMPolicyEvaluation{
				Decision: DOMDecisionDeny,
				Label:    displayLabel,
				Reason:   domActionDeniedReason(category),
				Element:  elem,
			}
		}
		if category == conf.DOMActionLikeFavorite {
			return DOMPolicyEvaluation{
				Decision: DOMDecisionAuto,
				Label:    "点击简单互动按钮：「" + displayLabel + "」",
				Element:  elem,
			}
		}
		return DOMPolicyEvaluation{
			Decision: DOMDecisionConfirm,
			Label:    "点击高危/写操作按钮：「" + displayLabel + "」",
			Element:  elem,
		}
	}

	// 3. 其它未归类的写/高危/无语义按钮：若站点完全未勾选任何写能力则拒绝，否则强制走确认槽兜底。
	highOrWrite := isElementWriteOrHighRisk(elem)
	if highOrWrite {
		if len(allowedActions) == 0 {
			return DOMPolicyEvaluation{
				Decision: DOMDecisionDeny,
				Label:    displayLabel,
				Reason:   "站点当前仅允许只读页面导览，禁止点击写操作或语义不明按钮",
				Element:  elem,
			}
		}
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

// EvaluateDOMInputPolicy 基于默认可配置能力集合对 dom_input(index, text) 进行安全护栏裁决。
func EvaluateDOMInputPolicy(mode DOMAgentMode, snap *DOMSnapshot, index int, text string) DOMPolicyEvaluation {
	return EvaluateDOMInputPolicyWithActions(mode, conf.DefaultDOMAgentActions(), snap, index, text)
}

// EvaluateDOMInputPolicyWithActions 基于后端缓存快照与站点配置的 dom_allowed_actions 对 dom_input(index, text) 进行安全护栏裁决。
func EvaluateDOMInputPolicyWithActions(mode DOMAgentMode, allowedActions []string, snap *DOMSnapshot, index int, text string) DOMPolicyEvaluation {
	if mode == DOMAgentModeNone {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "当前角色未获得页面操作权限"}
	}
	if snap == nil {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "快照不存在或已过期，请先调用 dom_observe 获取最新页面快照"}
	}
	if IsForbiddenDOMRoute(snap.URL) {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "当前页面属于安全隔离禁区，禁止页面输入"}
	}
	if IsReadOnlyGuideDOMRoute(snap.URL) {
		return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: "账号设置页仅允许浏览与切换分栏指引，禁止填写或修改任何个人资料与安全设置"}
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

	// 按输入框归属能力检查站点白名单（搜索/筛选框不受写能力限制，恒放行）。
	pathname := normalizedRoutePath(snap.URL)
	if containsAnyKeyword(combined, []string{"评论", "回复", "comment", "reply"}) {
		if !hasDOMAllowedAction(allowedActions, conf.DOMActionCommentPost) {
			return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: domActionDeniedReason(conf.DOMActionCommentPost), Element: elem}
		}
	}
	if isRoutePrefix(pathname, "/messages") || isRoutePrefix(pathname, "/studio/inbox") || containsAnyKeyword(combined, domDirectMessageKeywords) {
		if !hasDOMAllowedAction(allowedActions, conf.DOMActionDirectMessage) {
			return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: domActionDeniedReason(conf.DOMActionDirectMessage), Element: elem}
		}
	}
	if isRoutePrefix(pathname, "/studio/write") {
		if !hasDOMAllowedAction(allowedActions, conf.DOMActionArticleWrite) {
			return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: domActionDeniedReason(conf.DOMActionArticleWrite), Element: elem}
		}
	}
	if isRoutePrefix(pathname, "/studio/favorites") || isRoutePrefix(pathname, "/studio/categories") {
		if elem.Type != "search" && !containsAnyKeyword(combined, []string{"搜索", "筛选", "search", "filter"}) {
			if !hasDOMAllowedAction(allowedActions, conf.DOMActionFolderManage) {
				return DOMPolicyEvaluation{Decision: DOMDecisionDeny, Reason: domActionDeniedReason(conf.DOMActionFolderManage), Element: elem}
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
