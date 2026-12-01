package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/idgen"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// 白名单前端动作工具名常量（按字母序排列，与 conf.AIAgentAction* 保持单一事实源）。
const (
	ClientActionBookmarkArticle        = conf.AIAgentActionBookmarkArticle
	ClientActionCreateDraftWithOutline = conf.AIAgentActionCreateDraftWithOutline
	ClientActionFollowAuthor           = conf.AIAgentActionFollowAuthor
	ClientActionLikeArticle            = conf.AIAgentActionLikeArticle
	ClientActionNavigatePage           = conf.AIAgentActionNavigatePage
	ClientActionOpenModal              = conf.AIAgentActionOpenModal
	ClientActionScrollToHeading        = conf.AIAgentActionScrollToHeading
	ClientActionSetTheme               = conf.AIAgentActionSetTheme
)

const (
	maxNavigatePathLen     = 512
	maxActionTitleRunes    = 120
	maxActionLabelRunes    = 160
	maxHeadingParamRunes   = 200
	maxOutlineMarkdownRune = 12000
)

// UIActionPayload 是运行态 SSE `ui_action` 事件帧的数据载荷。
//
// Confirm 字段完全由服务端按动作风险分级强制决定（无副作用动作 false，有副作用写操作恒为 true），
// 绝不采信模型参数中的 confirm 覆盖。
type UIActionPayload struct {
	ActionID string         `json:"action_id"`
	Action   string         `json:"action"`
	Confirm  bool           `json:"confirm"`
	Label    string         `json:"label"`
	Params   map[string]any `json:"params"`
}

// AllClientActionNames 返回全部 8 个白名单前端动作工具名（已按字母序排序）。
func AllClientActionNames() []string {
	return []string{
		ClientActionBookmarkArticle,
		ClientActionCreateDraftWithOutline,
		ClientActionFollowAuthor,
		ClientActionLikeArticle,
		ClientActionNavigatePage,
		ClientActionOpenModal,
		ClientActionScrollToHeading,
		ClientActionSetTheme,
	}
}

// HelpClientActionNames 返回站点客服分支允许使用的无副作用前端动作（站内直达/主题/登录弹窗）。
func HelpClientActionNames() []string {
	return []string{
		ClientActionNavigatePage,
		ClientActionOpenModal,
		ClientActionSetTheme,
	}
}

// IntersectClientActions 取允许子集与管理员白名单配置的交集（去重并保持字母序）。
func IntersectClientActions(allowed, configured []string) []string {
	if len(allowed) == 0 || len(configured) == 0 {
		return nil
	}
	cfgSet := make(map[string]struct{}, len(configured))
	for _, raw := range configured {
		name := strings.TrimSpace(raw)
		if name != "" {
			cfgSet[name] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(allowed))
	out := make([]string, 0, len(allowed))
	for _, raw := range allowed {
		name := strings.TrimSpace(raw)
		if _, ok := cfgSet[name]; !ok {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// IsClientActionTool 判断工具名是否属于白名单前端动作。
func IsClientActionTool(name string) bool {
	switch strings.TrimSpace(name) {
	case ClientActionBookmarkArticle,
		ClientActionCreateDraftWithOutline,
		ClientActionFollowAuthor,
		ClientActionLikeArticle,
		ClientActionNavigatePage,
		ClientActionOpenModal,
		ClientActionScrollToHeading,
		ClientActionSetTheme:
		return true
	default:
		return false
	}
}

// ValidateNavigatePath 严格校验站内同源读者页相对路径白名单。
//
// 安全底线：
//   - 仅允许以单斜杠 `/` 开头的读者站站内路径（`/`、`/articles`、`/article/...`、`/collections...`、
//     `/projects...`、`/users/...`、`/search...`、`/studio...`、`/messages...`、`/history...`）；
//   - 严格拒绝外链协议（http/https/javascript/data/vbscript/file）、协议相对路径 `//`、反斜杠 `\`、
//     控制字符、目录穿越 `..`（含 URL 编码绕过）以及 `/admin...` / `/api...`。
func ValidateNavigatePath(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("empty path")
	}
	if len(raw) > maxNavigatePathLen {
		return "", errors.New("path too long")
	}
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b <= 0x1f || b == 0x7f {
			return "", errors.New("control character in path")
		}
		if b == '\\' {
			return "", errors.New("backslash not allowed")
		}
	}

	path := strings.TrimSpace(raw)
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return "", errors.New("path must be a single-slash relative path")
	}

	lower := strings.ToLower(path)
	for _, forbidden := range []string{"://", "http:", "https:", "javascript:", "data:", "vbscript:", "file:"} {
		if strings.Contains(lower, forbidden) {
			return "", errors.New("forbidden scheme in path")
		}
	}

	parsed, err := url.Parse(path)
	if err != nil {
		return "", errors.New("malformed path")
	}
	if parsed.Scheme != "" || parsed.Host != "" || parsed.Opaque != "" {
		return "", errors.New("absolute url not allowed")
	}

	pathname := parsed.Path
	if pathname == "" || !strings.HasPrefix(pathname, "/") || strings.HasPrefix(pathname, "//") {
		return "", errors.New("invalid pathname")
	}
	unescapedPath, err := url.PathUnescape(pathname)
	if err != nil {
		return "", errors.New("invalid percent encoding in pathname")
	}
	if hasUnsafePathSegment(pathname) || hasUnsafePathSegment(unescapedPath) {
		return "", errors.New("unsafe path segment")
	}

	lowerPath := strings.ToLower(unescapedPath)
	if lowerPath == "/admin" || strings.HasPrefix(lowerPath, "/admin/") ||
		lowerPath == "/api" || strings.HasPrefix(lowerPath, "/api/") {
		return "", errors.New("disallowed route prefix")
	}

	if !matchesReaderRouteWhitelist(unescapedPath) {
		return "", errors.New("route not in reader whitelist")
	}

	// 同时校验 query / fragment 不含危险协议
	if parsed.RawQuery != "" {
		if decodedQuery, qErr := url.QueryUnescape(parsed.RawQuery); qErr == nil {
			qLower := strings.ToLower(decodedQuery)
			for _, forbidden := range []string{"javascript:", "data:", "vbscript:"} {
				if strings.Contains(qLower, forbidden) {
					return "", errors.New("forbidden scheme in query")
				}
			}
		}
	}

	return path, nil
}

func hasUnsafePathSegment(p string) bool {
	if strings.Contains(p, "\\") || strings.Contains(p, "//") {
		return true
	}
	for i := 0; i < len(p); i++ {
		if p[i] <= 0x1f || p[i] == 0x7f {
			return true
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

func matchesReaderRouteWhitelist(pathname string) bool {
	switch pathname {
	case "/", "/articles", "/collections", "/projects", "/search", "/studio", "/messages", "/history":
		return true
	}
	prefixesNeedSegment := []string{
		"/article/",
		"/collections/",
		"/projects/",
		"/users/",
		"/search/",
		"/studio/",
		"/messages/",
		"/history/",
	}
	for _, prefix := range prefixesNeedSegment {
		if strings.HasPrefix(pathname, prefix) {
			rest := strings.Trim(strings.TrimPrefix(pathname, prefix), "/")
			return rest != ""
		}
	}
	return false
}

// BuildClientActionTools 构造全部 8 个白名单前端动作工具（严格按工具名字典序排列）。
func BuildClientActionTools(emit Emitter, nextActionID func() string) ([]tool.BaseTool, []*schema.ToolInfo, error) {
	return BuildClientActionToolsSubset(emit, nextActionID, AllClientActionNames())
}

// BuildClientActionToolsSubset 按白名单子集构造前端动作工具（严格按工具名字典序排列）。
func BuildClientActionToolsSubset(emit Emitter, nextActionID func() string, allowed []string) ([]tool.BaseTool, []*schema.ToolInfo, error) {
	if emit == nil || len(allowed) == 0 {
		return nil, nil, nil
	}
	if nextActionID == nil {
		nextActionID = defaultActionID
	}

	dispatcher := &clientActionDispatcher{
		emit:         emit,
		nextActionID: nextActionID,
	}

	registry := map[string]tool.InvokableTool{
		ClientActionBookmarkArticle:        &clientActionFuncTool{info: bookmarkArticleActionInfo(), run: dispatcher.runBookmarkArticle},
		ClientActionCreateDraftWithOutline: &clientActionFuncTool{info: createDraftActionInfo(), run: dispatcher.runCreateDraftWithOutline},
		ClientActionFollowAuthor:           &clientActionFuncTool{info: followAuthorActionInfo(), run: dispatcher.runFollowAuthor},
		ClientActionLikeArticle:            &clientActionFuncTool{info: likeArticleActionInfo(), run: dispatcher.runLikeArticle},
		ClientActionNavigatePage:           &clientActionFuncTool{info: navigatePageActionInfo(), run: dispatcher.runNavigatePage},
		ClientActionOpenModal:              &clientActionFuncTool{info: openModalActionInfo(), run: dispatcher.runOpenModal},
		ClientActionScrollToHeading:        &clientActionFuncTool{info: scrollToHeadingActionInfo(), run: dispatcher.runScrollToHeading},
		ClientActionSetTheme:               &clientActionFuncTool{info: setThemeActionInfo(), run: dispatcher.runSetTheme},
	}

	seen := make(map[string]struct{}, len(allowed))
	names := make([]string, 0, len(allowed))
	for _, raw := range allowed {
		name := strings.TrimSpace(raw)
		if _, ok := registry[name]; !ok {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	sort.Strings(names)

	baseTools := make([]tool.BaseTool, 0, len(names))
	infos := make([]*schema.ToolInfo, 0, len(names))
	for _, name := range names {
		t := registry[name]
		info, err := t.Info(context.Background())
		if err != nil {
			return nil, nil, err
		}
		baseTools = append(baseTools, t)
		infos = append(infos, info)
	}
	return baseTools, infos, nil
}

func defaultActionID() string {
	if id, err := idgen.Next(); err == nil && !id.IsZero() {
		return "act_" + id.String()
	}
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "act_" + hex.EncodeToString(buf[:])
	}
	return "act_fallback"
}

type clientActionFuncTool struct {
	info *schema.ToolInfo
	run  func(ctx context.Context, argumentsInJSON string) (string, error)
}

func (t *clientActionFuncTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

func (t *clientActionFuncTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	return t.run(ctx, argumentsInJSON)
}

type clientActionDispatcher struct {
	emit         Emitter
	nextActionID func() string
}

func (d *clientActionDispatcher) emitAction(
	ctx context.Context,
	action string,
	confirm bool,
	label string,
	params map[string]any,
) (string, error) {
	actionID := strings.TrimSpace(d.nextActionID())
	if actionID == "" {
		actionID = defaultActionID()
	}
	payload := UIActionPayload{
		ActionID: actionID,
		Action:   action,
		Confirm:  confirm,
		Label:    truncateActionText(label, maxActionLabelRunes),
		Params:   params,
	}
	if err := d.emit.EmitEvent(ctx, EventUIAction, payload); err != nil {
		return "", err
	}
	status := "dispatched_auto"
	note := "前端已下发无副作用动作并自动执行，请用简洁自然的中文告知用户已完成该操作。"
	if confirm {
		status = "pending_user_confirmation"
		note = "已在对话中渲染操作确认卡片，等待用户点击确认后才真正执行，切勿声称已经完成写操作。"
	}
	raw, _ := json.Marshal(map[string]any{
		"ok":        true,
		"action_id": actionID,
		"action":    action,
		"confirm":   confirm,
		"status":    status,
		"note":      note,
	})
	return string(raw), nil
}

func actionRejectedResult(action, reason string) string {
	raw, _ := json.Marshal(map[string]any{
		"ok":     false,
		"action": action,
		"error":  "动作被服务端安全策略拒绝：" + reason,
	})
	return string(raw)
}

func sanitizeSingleLineText(raw string, maxRunes int) string {
	cleaned := strings.Map(func(r rune) rune {
		if r <= 0x1f || r == 0x7f {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	return truncateActionText(cleaned, maxRunes)
}

func truncateActionText(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

// ── Tier 2: 无副作用自动执行动作（confirm 恒为 false） ────────────────────

func navigatePageActionInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: ClientActionNavigatePage,
		Desc: "无副作用站内导航：让用户页面跳转到本站合法的读者页相对路径（如 /、/search?keyword=Go、/article/<id>、/collections/<id>、/projects/<id>、/users/<id>、/studio/write、/messages、/history）。严禁外链或管理后台路径。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"path": {Type: schema.String, Desc: "站内相对路径，必须以 / 开头，例如 /search?keyword=Go 或 /article/12345", Required: true},
		}),
	}
}

func (d *clientActionDispatcher) runNavigatePage(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return actionRejectedResult(ClientActionNavigatePage, "参数格式不是合法 JSON，需要 {\"path\":\"/...\"}。"), nil
	}
	validPath, err := ValidateNavigatePath(args.Path)
	if err != nil {
		return actionRejectedResult(ClientActionNavigatePage, "仅允许跳转本站白名单内的读者页相对路径，已拒绝非法或越权路径。"), nil
	}
	return d.emitAction(ctx, ClientActionNavigatePage, false, "跳转到站内页面："+validPath, map[string]any{
		"path": validPath,
	})
}

func scrollToHeadingActionInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: ClientActionScrollToHeading,
		Desc: "无副作用伴读定位：在当前文章阅读页平滑滚动到指定章节标题并短暂高亮。建议同时提供 heading_id（来自文章大纲的 id）与 heading_text。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"heading_id":   {Type: schema.String, Desc: "目标章节锚点 ID（来自 <article_context> 章节大纲中的 id）"},
			"heading_text": {Type: schema.String, Desc: "目标章节标题文本（用于兜底匹配与提示展示）"},
		}),
	}
}

func (d *clientActionDispatcher) runScrollToHeading(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		HeadingID   string `json:"heading_id"`
		HeadingText string `json:"heading_text"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return actionRejectedResult(ClientActionScrollToHeading, "参数格式不是合法 JSON，需要 heading_id 或 heading_text。"), nil
	}
	headingID := sanitizeSingleLineText(args.HeadingID, maxHeadingParamRunes)
	headingText := sanitizeSingleLineText(args.HeadingText, maxHeadingParamRunes)
	if headingID == "" && headingText == "" {
		return actionRejectedResult(ClientActionScrollToHeading, "heading_id 与 heading_text 至少需要提供一个非空值。"), nil
	}
	display := headingText
	if display == "" {
		display = headingID
	}
	params := map[string]any{}
	if headingID != "" {
		params["heading_id"] = headingID
	}
	if headingText != "" {
		params["heading_text"] = headingText
	}
	return d.emitAction(ctx, ClientActionScrollToHeading, false, "滚动到章节："+display, params)
}

func setThemeActionInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: ClientActionSetTheme,
		Desc: "无副作用主题切换：将站点界面切换为浅色（light）、深色（dark）或跟随系统（system）。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"theme": {Type: schema.String, Desc: "目标主题：light / dark / system", Enum: []string{"light", "dark", "system"}, Required: true},
		}),
	}
}

func (d *clientActionDispatcher) runSetTheme(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Theme string `json:"theme"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return actionRejectedResult(ClientActionSetTheme, "参数格式不是合法 JSON，需要 {\"theme\":\"light\"|\"dark\"|\"system\"}。"), nil
	}
	theme := strings.ToLower(strings.TrimSpace(args.Theme))
	var label string
	switch theme {
	case "light":
		label = "切换为浅色主题"
	case "dark":
		label = "切换为深色主题"
	case "system":
		label = "切换为跟随系统主题"
	default:
		return actionRejectedResult(ClientActionSetTheme, "theme 只能是 light、dark 或 system。"), nil
	}
	return d.emitAction(ctx, ClientActionSetTheme, false, label, map[string]any{
		"theme": theme,
	})
}

func openModalActionInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: ClientActionOpenModal,
		Desc: "无副作用弹窗控制：打开站内允许的常用弹窗（当前仅支持 auth 登录弹窗）。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"modal": {Type: schema.String, Desc: "弹窗标识，目前仅允许 auth（登录/注册弹窗）", Enum: []string{"auth"}, Required: true},
		}),
	}
}

func (d *clientActionDispatcher) runOpenModal(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Modal string `json:"modal"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return actionRejectedResult(ClientActionOpenModal, "参数格式不是合法 JSON，需要 {\"modal\":\"auth\"}。"), nil
	}
	modal := strings.ToLower(strings.TrimSpace(args.Modal))
	if modal != "auth" {
		return actionRejectedResult(ClientActionOpenModal, "modal 仅允许 auth。"), nil
	}
	return d.emitAction(ctx, ClientActionOpenModal, false, "打开登录弹窗", map[string]any{
		"modal": "auth",
	})
}

// ── Tier 3: 有副作用写操作（服务端强制 confirm: true，绝不自动执行） ──────

func likeArticleActionInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: ClientActionLikeArticle,
		Desc: "有副作用写操作（需用户点卡片确认）：为指定公开文章生成「点赞文章」确认卡片，绝不会静默自动点赞。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"article_id": {Type: schema.String, Desc: "文章雪花 ID（纯数字字符串）", Required: true},
			"title":      {Type: schema.String, Desc: "文章标题（用于确认卡片清晰展示目标）", Required: true},
		}),
	}
}

func (d *clientActionDispatcher) runLikeArticle(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		ArticleID string `json:"article_id"`
		Title     string `json:"title"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return actionRejectedResult(ClientActionLikeArticle, "参数格式不是合法 JSON，需要 article_id 与 title。"), nil
	}
	id, err := ctype.ParseID(args.ArticleID)
	if err != nil || id.IsZero() {
		return actionRejectedResult(ClientActionLikeArticle, "article_id 必须是有效的文章雪花 ID。"), nil
	}
	title := sanitizeSingleLineText(args.Title, maxActionTitleRunes)
	if title == "" {
		title = "文章 #" + id.String()
	}
	return d.emitAction(ctx, ClientActionLikeArticle, true, fmt.Sprintf("点赞文章《%s》", title), map[string]any{
		"article_id": id.String(),
		"title":      title,
	})
}

func bookmarkArticleActionInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: ClientActionBookmarkArticle,
		Desc: "有副作用写操作（需用户点卡片确认）：为指定公开文章生成「收藏文章」确认卡片，绝不会静默自动收藏。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"article_id": {Type: schema.String, Desc: "文章雪花 ID（纯数字字符串）", Required: true},
			"title":      {Type: schema.String, Desc: "文章标题（用于确认卡片清晰展示目标）", Required: true},
		}),
	}
}

func (d *clientActionDispatcher) runBookmarkArticle(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		ArticleID string `json:"article_id"`
		Title     string `json:"title"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return actionRejectedResult(ClientActionBookmarkArticle, "参数格式不是合法 JSON，需要 article_id 与 title。"), nil
	}
	id, err := ctype.ParseID(args.ArticleID)
	if err != nil || id.IsZero() {
		return actionRejectedResult(ClientActionBookmarkArticle, "article_id 必须是有效的文章雪花 ID。"), nil
	}
	title := sanitizeSingleLineText(args.Title, maxActionTitleRunes)
	if title == "" {
		title = "文章 #" + id.String()
	}
	return d.emitAction(ctx, ClientActionBookmarkArticle, true, fmt.Sprintf("收藏文章《%s》", title), map[string]any{
		"article_id": id.String(),
		"title":      title,
	})
}

func followAuthorActionInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: ClientActionFollowAuthor,
		Desc: "有副作用写操作（需用户点卡片确认）：为指定作者生成「关注作者」确认卡片，绝不会静默自动关注。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"user_id":  {Type: schema.String, Desc: "作者雪花 ID（纯数字字符串）", Required: true},
			"nickname": {Type: schema.String, Desc: "作者昵称（用于确认卡片清晰展示目标）", Required: true},
		}),
	}
}

func (d *clientActionDispatcher) runFollowAuthor(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		UserID   string `json:"user_id"`
		Nickname string `json:"nickname"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return actionRejectedResult(ClientActionFollowAuthor, "参数格式不是合法 JSON，需要 user_id 与 nickname。"), nil
	}
	id, err := ctype.ParseID(args.UserID)
	if err != nil || id.IsZero() {
		return actionRejectedResult(ClientActionFollowAuthor, "user_id 必须是有效的作者雪花 ID。"), nil
	}
	nickname := sanitizeSingleLineText(args.Nickname, maxActionTitleRunes)
	if nickname == "" {
		nickname = "用户 #" + id.String()
	}
	return d.emitAction(ctx, ClientActionFollowAuthor, true, fmt.Sprintf("关注作者「%s」", nickname), map[string]any{
		"user_id":  id.String(),
		"nickname": nickname,
	})
}

func createDraftActionInfo() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: ClientActionCreateDraftWithOutline,
		Desc: "有副作用写操作（需用户点卡片确认）：生成「创建草稿并跳转写作页」确认卡片，用户点击确认后才以给定标题与 Markdown 大纲新建草稿并打开编辑器。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"title":            {Type: schema.String, Desc: "草稿标题（非空，不超过 120 字）", Required: true},
			"outline_markdown": {Type: schema.String, Desc: "Markdown 格式的文章大纲正文", Required: true},
		}),
	}
}

func (d *clientActionDispatcher) runCreateDraftWithOutline(ctx context.Context, rawArgs string) (string, error) {
	var args struct {
		Title           string `json:"title"`
		OutlineMarkdown string `json:"outline_markdown"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return actionRejectedResult(ClientActionCreateDraftWithOutline, "参数格式不是合法 JSON，需要 title 与 outline_markdown。"), nil
	}
	title := sanitizeSingleLineText(args.Title, maxActionTitleRunes)
	if title == "" {
		return actionRejectedResult(ClientActionCreateDraftWithOutline, "title 不能为空。"), nil
	}
	outline := strings.TrimSpace(strings.ReplaceAll(args.OutlineMarkdown, "\r\n", "\n"))
	outline = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r <= 0x1f || r == 0x7f {
			return -1
		}
		return r
	}, outline)
	outline = truncateActionText(outline, maxOutlineMarkdownRune)
	if outline == "" {
		return actionRejectedResult(ClientActionCreateDraftWithOutline, "outline_markdown 不能为空。"), nil
	}
	return d.emitAction(ctx, ClientActionCreateDraftWithOutline, true, fmt.Sprintf("创建草稿《%s》并前往写作页", title), map[string]any{
		"title":            title,
		"outline_markdown": outline,
	})
}

// mergeAndSortTools 合并多组工具并严格按工具名字典序去重排列，保证上游 KV Cache 前缀稳定。
func mergeAndSortTools(
	toolsA []tool.BaseTool, infosA []*schema.ToolInfo,
	toolsB []tool.BaseTool, infosB []*schema.ToolInfo,
) ([]tool.BaseTool, []*schema.ToolInfo) {
	type pair struct {
		name string
		tool tool.BaseTool
		info *schema.ToolInfo
	}
	seen := make(map[string]struct{}, len(infosA)+len(infosB))
	pairs := make([]pair, 0, len(infosA)+len(infosB))

	appendPairs := func(ts []tool.BaseTool, is []*schema.ToolInfo) {
		n := len(ts)
		if len(is) < n {
			n = len(is)
		}
		for i := 0; i < n; i++ {
			if ts[i] == nil || is[i] == nil || is[i].Name == "" {
				continue
			}
			if _, dup := seen[is[i].Name]; dup {
				continue
			}
			seen[is[i].Name] = struct{}{}
			pairs = append(pairs, pair{name: is[i].Name, tool: ts[i], info: is[i]})
		}
	}
	appendPairs(toolsA, infosA)
	appendPairs(toolsB, infosB)

	sort.Slice(pairs, func(i, j int) bool {
		return pairs[i].name < pairs[j].name
	})

	outTools := make([]tool.BaseTool, len(pairs))
	outInfos := make([]*schema.ToolInfo, len(pairs))
	for i, p := range pairs {
		outTools[i] = p.tool
		outInfos[i] = p.info
	}
	return outTools, outInfos
}
