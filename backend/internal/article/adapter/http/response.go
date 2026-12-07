package http

import (
	"context"
	"encoding/json"
	"strings"

	"myblogx/internal/article/app"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/risk"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/imagedisplay"
)

// displayViewer 把文章模块的操作者视图翻译成展示派生器的观看着身份。
//
// 只区分"是不是管理员"：管理员要审图，必须能看到未过审的图；
// 其余人（含作者本人）一律只看已过审的图 —— 规格里明确未过审对作者也不可见。
func displayViewer(v domain.Viewer) imagedisplay.Viewer {
	return imagedisplay.Viewer{IsAdmin: v.IsAdmin()}
}

// toDetailResponse 把用例视图转成详情响应。
//
// CoverImageID / AuthorAvatarImageID 需要把 URL 反查成图片 ID，
// 这是既有响应字段（前端据此判断"这张图是不是本站图库的"），
// 所以不能省。属于集成细节，因此放在 adapter 而不是 app。
func (h *Handler) toDetailResponse(ctx context.Context, viewer domain.Viewer, v *app.ArticleView) ArticleDetailResponse {
	a := v.Article

	resp := ArticleDetailResponse{
		ID:               a.ID(),
		CreatedAt:        a.CreatedAt(),
		UpdatedAt:        a.UpdatedAt(),
		Title:            a.Title(),
		Abstract:         a.Abstract(),
		Content:          a.Content(),
		CategoryID:       toCtypeIDPtr(a.CategoryID()),
		Cover:            "", // 下面统一派生（样式 + 审核闸门）
		ViewCount:        a.Counters().View,
		DiggCount:        a.Counters().Digg,
		CommentCount:     a.Counters().Comment,
		FavorCount:       a.Counters().Favor,
		CommentsToggle:   a.CommentsToggle(),
		Status:           ArticleStatus(a.Status()),
		PublishStatus:    ArticleStatus(a.Status()),
		VisibilityStatus: ArticleVisibility(a.Visibility()),
		AuthorID:         v.Author.ID,
		AuthorAvatar:     "", // 下面统一派生
		AuthorAbstract:   v.Author.Abstract,
		AuthorCreatedAt:  v.Author.CreatedAt,
		AuthorNickname:   v.Author.Nickname,
		AuthorUsername:   v.Author.Username,
		CategoryName:     v.CategoryName,
		IsDigg:           v.Digg,
		IsFavor:          v.Favor,
	}

	if len(v.Tags) > 0 {
		resp.TagIDs = make([]ctype.ID, 0, len(v.Tags))
		resp.Tags = make([]string, 0, len(v.Tags))
		for _, t := range v.Tags {
			resp.TagIDs = append(resp.TagIDs, t.ID)
			resp.Tags = append(resp.Tags, t.Title)
		}
	}

	// 将封面、作者头像与正文内嵌图合并为**单次** imagedisplay 批量派生与元数据查库，
	// 消除原先 2 次 VisibilityByURL + 2 次 FindImageIDByURL 的 4 次串行查库。
	var contentSrcs []string
	if h.display != nil && strings.TrimSpace(a.Content()) != "" {
		contentSrcs = imagedisplay.ExtractImgSrcs(a.Content())
	}
	items := make([]imagedisplay.Item, 2, 2+len(contentSrcs))
	items[0] = imagedisplay.Item{URL: a.Cover(), Purpose: imagedisplay.PurposeCover}
	items[1] = imagedisplay.Item{URL: v.Author.Avatar, Purpose: imagedisplay.PurposeAvatar}
	for _, src := range contentSrcs {
		items = append(items, imagedisplay.Item{URL: src, Purpose: imagedisplay.PurposeContent})
	}

	resolved := imagedisplay.MustResolveWithMeta(ctx, h.display, displayViewer(viewer), items)
	resp.Cover = resolved.URLs[0]
	resp.AuthorAvatar = resolved.URLs[1]
	if len(contentSrcs) > 0 {
		rewriteMap := make(map[string]string, len(contentSrcs))
		for i, src := range contentSrcs {
			rewriteMap[src] = resolved.URLs[2+i]
		}
		resp.ContentDisplay = imagedisplay.RewriteImgSrcs(a.Content(), rewriteMap)
	}

	// 优先直接复用同一次 MetaByURL 查询返回的图库 ID；仅对未被该查询覆盖的地址
	// （如管理员免闸门、闸门关闭或外链）补一次批量反查，失败同样忽略以保持原语义。
	coverTrim := strings.TrimSpace(a.Cover())
	avatarTrim := strings.TrimSpace(v.Author.Avatar)
	needLookup := make([]string, 0, 2)
	if coverTrim != "" {
		if resolved.Queried[coverTrim] {
			if id, ok := resolved.IDs[coverTrim]; ok {
				cp := id
				resp.CoverImageID = &cp
			}
		} else {
			needLookup = append(needLookup, coverTrim)
		}
	}
	if avatarTrim != "" {
		if resolved.Queried[avatarTrim] {
			if id, ok := resolved.IDs[avatarTrim]; ok {
				cp := id
				resp.AuthorAvatarImageID = &cp
			}
		} else if avatarTrim != coverTrim || len(needLookup) == 0 {
			needLookup = append(needLookup, avatarTrim)
		}
	}
	if h.images != nil && len(needLookup) > 0 {
		if batch, ok := h.images.(BatchImageResolver); ok {
			if ids, err := batch.FindImageIDsByURLs(ctx, needLookup); err == nil {
				if resp.CoverImageID == nil && coverTrim != "" {
					if id, found := ids[coverTrim]; found {
						cp := id
						resp.CoverImageID = &cp
					}
				}
				if resp.AuthorAvatarImageID == nil && avatarTrim != "" {
					if id, found := ids[avatarTrim]; found {
						cp := id
						resp.AuthorAvatarImageID = &cp
					}
				}
			}
		} else {
			if resp.CoverImageID == nil && coverTrim != "" && !resolved.Queried[coverTrim] {
				if id, err := h.images.FindImageIDByURL(ctx, a.Cover()); err == nil {
					resp.CoverImageID = id
				}
			}
			if resp.AuthorAvatarImageID == nil && avatarTrim != "" && !resolved.Queried[avatarTrim] {
				if id, err := h.images.FindImageIDByURL(ctx, v.Author.Avatar); err == nil {
					resp.AuthorAvatarImageID = id
				}
			}
		}
	}

	return resp
}

// toCreateResponse 创建结果。
//
// filteredCount 是这次写入被内容过滤替换的处数（票 397）：只给数量、不给命中词。
func toCreateResponse(a app.ArticleView, coverImageID *ctype.ID, filteredCount int) ArticleCreateResponse {
	art := a.Article
	resp := ArticleCreateResponse{
		ID:               ctype.NewID(art.ID().Uint64()),
		Title:            art.Title(),
		CategoryID:       toCtypeIDPtr(art.CategoryID()),
		CoverImageID:     coverImageID,
		CommentsToggle:   art.CommentsToggle(),
		Status:           ArticleStatus(art.Status()),
		PublishStatus:    ArticleStatus(art.Status()),
		VisibilityStatus: ArticleVisibility(art.Visibility()),
		FilteredCount:    filteredCount,
	}
	for _, t := range a.Tags {
		resp.TagIDs = append(resp.TagIDs, ctype.NewID(t.ID.Uint64()))
	}
	return resp
}

// toTaskItem 审核任务项。
//
// 驳回原因拆成"固定枚举值 + 自由文本"两个字段出站：前端按 value 渲染文案，
// 不按中文字符串匹配（改一个字就断）。历史行没有枚举时 reason_code 为 null，
// reason 仍是整段原文，前端照原样显示。
func toTaskItem(t app.ReviewTaskView) ArticleReviewTaskItem {
	task := t.Task
	item := ArticleReviewTaskItem{
		ID:            ctype.NewID(task.ID()),
		ArticleID:     ctype.NewID(task.ArticleID().Uint64()),
		AuthorID:      ctype.NewID(task.AuthorID().Uint64()),
		ArticleTitle:  task.ArticleTitle(),
		AuthorName:    task.AuthorName(),
		PublishStatus: ArticleStatus(task.PublishStatus()),
		Stage:         ReviewTaskStage(task.Stage()),
		Source:        ReviewTaskSource(task.Source()),
		Status:        ReviewTaskStatus(task.Status()),
		Reason:        task.ReasonNote(),
		CreatedAt:     task.CreatedAt(),
		ReviewedAt:    task.ReviewedAt(),
	}
	if code := task.ReasonCode(); code != "" {
		item.ReasonCode = &code
	}
	if by := task.ReviewedBy(); by != nil {
		id := ctype.NewID(by.Uint64())
		item.ReviewedBy = &id
	}
	// 放行留痕单独出站：不要混进 reason，否则前端会把"越级放行"当成"驳回原因"。
	item.ApproveNote = task.ApproveNote()
	// 分数与放行线是列表视图里的两个事实：nil 分数照原样写 null（omitempty
	// 让它整个字段消失），前端据此区分"还没有分数"与"0 分"。
	item.QualityScore = t.QualityScore
	item.QualityPassScore = t.QualityPassScore
	item.RiskLevel = ReviewRiskLevel(t.Risk.Level)
	// nil → []：契约里这是数组，空列表比 null 更好消费（前端不用再判空）。
	labels := t.Risk.Labels()
	if labels == nil {
		labels = []string{}
	}
	item.RiskLabels = labels
	item.Compliance = toReviewCompliance(t.Compliance)
	return item
}

// toReviewCompliance 把合规记录转成展示形状；没有记录时返回 nil（未判定）。
//
// categories / reasons 存的是 JSON 数组文本：解析失败时按空数组处理而不是
// 报错——一条历史脏数据不该让整个审核列表 500。
func toReviewCompliance(record *risk.Record) *ArticleReviewCompliance {
	if record == nil {
		return nil
	}
	out := &ArticleReviewCompliance{
		Verdict:       string(record.Verdict),
		RiskLevel:     record.RiskLevel,
		Categories:    decodeStringArray(record.CategoriesJSON),
		Reasons:       decodeStringArray(record.ReasonsJSON),
		PromptVersion: record.PromptVersion,
		ModelName:     record.ModelName,
	}
	if !record.CheckedAt.IsZero() {
		checkedAt := record.CheckedAt
		out.CheckedAt = &checkedAt
	}
	return out
}

// decodeStringArray 解析 JSON 字符串数组；失败或空串一律返回空数组。
func decodeStringArray(raw string) []string {
	if raw == "" {
		return []string{}
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return []string{}
	}
	if items == nil {
		return []string{}
	}
	return items
}

// toCtypeIDPtr 转换可空分类 ID。
func toCtypeIDPtr(id *domain.CategoryID) *ctype.ID {
	if id == nil {
		return nil
	}
	v := ctype.NewID(id.Uint64())
	return &v
}
