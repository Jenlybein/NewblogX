package http

import (
	"time"

	"github.com/gin-gonic/gin"
	"myblogx/internal/apperr"
	"myblogx/internal/kernel"

	"myblogx/internal/article/app"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/favorite"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/article/domain/viewhistory"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/http/middleware"
	"myblogx/internal/platform/http/res"
)

// ── 分类 ──

// Categories 分类列表。
//
// @Summary 分类列表
// @Tags article
// @Produce json
// @Param user_id query string false "用户 ID"
// @Success 200 {object} kernel.Envelope[kernel.ListData[CategoryListItem]]
// @Router /articles/category [get]
func (h *Handler) Categories(c *gin.Context) {
	cr := middleware.GetBindQuery[CategoryListRequest](c)
	h.listCategories(c, cr.UserID)
}

// SaveCategory 创建或更新分类。
//
// @Summary 保存分类
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body CategoryRequest true "请求体"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/category [post]
func (h *Handler) SaveCategory(c *gin.Context) {
	cr := middleware.GetBindJson[CategoryRequest](c)

	if _, err := h.svc.SaveCategory(c.Request.Context(), h.viewerOf(c), domain.CategoryID(cr.ID), cr.Title); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "category_save", "", true, "保存分类")
	res.OkWithMsg("保存成功", c)
}

// DeleteCategories 删除分类。
//
// @Summary 删除分类
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body kernel.IDListRequest true "分类 ID 列表"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/category [delete]
func (h *Handler) DeleteCategories(c *gin.Context) {
	cr := middleware.GetBindJson[kernel.IDListRequest](c)

	ids := make([]domain.CategoryID, 0, len(cr.IDList))
	for _, id := range cr.IDList {
		ids = append(ids, id)
	}
	if _, err := h.svc.DeleteCategories(c.Request.Context(), h.viewerOf(c), ids); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "category_delete", "", true, "删除分类")
	res.OkWithMsg("删除成功", c)
}

// CategoryOptions 分类下拉项。
//
// @Summary 分类下拉
// @Tags article
// @Produce json
// @Param user_id query string false "用户 ID"
// @Success 200 {object} kernel.Envelope[kernel.ListData[CategoryListItem]]
// @Router /articles/category/options [get]
func (h *Handler) CategoryOptions(c *gin.Context) {
	// 不能复用 Categories：两个路由绑定的请求类型不同，
	// GetBindQuery 是带类型断言的，复用会 panic。这里各取各的再走同一段逻辑。
	cr := middleware.GetBindQuery[CategoryOptionsRequest](c)
	h.listCategories(c, cr.UserID)
}

// listCategories 是分类列表/下拉的公共逻辑。
func (h *Handler) listCategories(c *gin.Context, userID ctype.ID) {
	list, err := h.svc.ListCategories(c.Request.Context(), h.viewerOf(c), domain.UserID(userID))
	if err != nil {
		res.Fail(err, c)
		return
	}
	items := make([]CategoryListItem, 0, len(list))
	for _, cat := range list {
		items = append(items, CategoryListItem{
			ID:           ctype.ID(cat.ID()),
			CreatedAt:    cat.CreatedAt(),
			UpdatedAt:    cat.UpdatedAt(),
			Title:        cat.Title(),
			UserID:       ctype.ID(cat.UserID()),
			ArticleCount: cat.ArticleCount(),
			Nickname:     cat.OwnerNickname(),
			Avatar:       cat.OwnerAvatar(),
		})
	}
	res.OkWithList(items, len(items), c)
}

// ── 标签 ──

// Tags 标签列表。
//
// @Summary 标签列表
// @Tags article
// @Produce json
// @Param include_disabled query bool false "是否包含停用"
// @Success 200 {object} kernel.Envelope[kernel.ListData[TagListItem]]
// @Router /articles/tags [get]
func (h *Handler) Tags(c *gin.Context) {
	cr := middleware.GetBindQuery[TagListRequest](c)
	h.listTags(c, cr.IncludeDisabled)
}

// TagOptions 标签下拉项（只含启用项）。
//
// @Summary 标签下拉
// @Tags article
// @Produce json
// @Success 200 {object} kernel.Envelope[kernel.ListData[TagListItem]]
// @Router /articles/tags/options [get]
func (h *Handler) TagOptions(c *gin.Context) {
	h.listTags(c, false)
}

// listTags 是标签列表/下拉的公共逻辑。
func (h *Handler) listTags(c *gin.Context, includeDisabled bool) {
	list, err := h.svc.ListTags(c.Request.Context(), h.viewerOf(c), includeDisabled)
	if err != nil {
		res.Fail(err, c)
		return
	}
	items := make([]TagListItem, 0, len(list))
	for _, t := range list {
		items = append(items, TagListItem{
			ID:           ctype.ID(t.ID()),
			CreatedAt:    t.CreatedAt(),
			UpdatedAt:    t.UpdatedAt(),
			Title:        t.Title(),
			Sort:         t.Sort(),
			Description:  t.Description(),
			ArticleCount: t.ArticleCount(),
			IsEnabled:    t.Enabled(),
			CreatedBy:    ctype.ID(t.CreatedBy()),
		})
	}
	res.OkWithList(items, len(items), c)
}

// SaveTag 创建或更新标签（管理员）。
//
// @Summary 保存标签
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body TagRequest true "请求体"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/tags [put]
func (h *Handler) SaveTag(c *gin.Context) {
	cr := middleware.GetBindJson[TagRequest](c)

	if _, err := h.svc.SaveTag(c.Request.Context(), h.viewerOf(c), app.TagInput{
		ID:          domain.TagID(cr.ID),
		Title:       cr.Title,
		Sort:        cr.Sort,
		Description: cr.Description,
		Enabled:     cr.IsEnabled,
	}); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "tag_save", "", true, "保存标签")
	res.OkWithMsg("保存成功", c)
}

// DeleteTags 删除标签（管理员）。
//
// @Summary 删除标签
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body kernel.IDListRequest true "标签 ID 列表"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/tags [delete]
func (h *Handler) DeleteTags(c *gin.Context) {
	cr := middleware.GetBindJson[kernel.IDListRequest](c)

	ids := make([]domain.TagID, 0, len(cr.IDList))
	for _, id := range cr.IDList {
		ids = append(ids, id)
	}
	if _, err := h.svc.DeleteTags(c.Request.Context(), h.viewerOf(c), ids); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "tag_delete", "", true, "删除标签")
	res.OkWithMsg("删除成功", c)
}

// ReplaceTagSortOrder 标签之间的全量顺序替换（管理员，票 346）。
//
// 请求体是**完整且有序**的标签 ID 列表（含停用项）；与当前词库全集不一致时
// 整单拒绝（taxonomy.CheckSortOrder）。落库的是既有 tag_models.sort 列，
// 后台网格与发布页下拉都按它排序；读者站首页标签云不读该字段。
//
// @Summary 标签之间排序
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body TagOrderRequest true "请求体"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/tags/order [patch]
func (h *Handler) ReplaceTagSortOrder(c *gin.Context) {
	cr := middleware.GetBindJson[TagOrderRequest](c)

	ids := make([]domain.TagID, 0, len(cr.TagIDs))
	for _, id := range cr.TagIDs {
		ids = append(ids, domain.TagID(id))
	}
	if err := h.svc.ReplaceTagSortOrder(c.Request.Context(), h.viewerOf(c), ids); err != nil {
		res.Fail(err, c)
		return
	}
	// 批量换序没有单一目标：目标 ID 留空，不能把资源名 "tags" 当 ID 写进审计。
	h.audit(c, "tag_sort_order", "", true, "标签之间排序")
	res.OkWithMsg("排序成功", c)
}

// ── 收藏夹 ──

// Folders 收藏夹列表。
//
// @Summary 收藏夹列表
// @Tags article
// @Produce json
// @Param user_id query string false "用户 ID"
// @Param article_id query string false "文章 ID（给出时返回各收藏夹是否已包含该文章）"
// @Success 200 {object} kernel.Envelope[kernel.ListData[FavoriteListItem]]
// @Router /articles/favorite [get]
func (h *Handler) Folders(c *gin.Context) {
	cr := middleware.GetBindQuery[FavoriteListRequest](c)

	viewer := h.viewerOf(c)
	target := domain.UserID(cr.UserID)
	if target.IsZero() {
		target = viewer.UserID
	}
	// article_id 只影响 has_article：它是"这篇文章在不在这个夹里"，
	// 与读权限无关，因此不参与 viewer/target 的判定（#344）。
	var articleID domain.ArticleID
	if cr.ArticleID != nil {
		articleID = domain.ArticleID(*cr.ArticleID)
	}
	list, err := h.svc.ListFolders(c.Request.Context(), viewer, target, articleID)
	if err != nil {
		res.Fail(err, c)
		return
	}
	items := make([]FavoriteListItem, 0, len(list))
	for _, f := range list {
		items = append(items, FavoriteListItem{
			CreatedAt:    f.CreatedAt(),
			UpdatedAt:    f.UpdatedAt(),
			ID:           ctype.ID(f.ID()),
			UserID:       ctype.ID(f.UserID()),
			Title:        f.Title(),
			Cover:        f.Cover(),
			Abstract:     f.Abstract(),
			IsDefault:    f.IsDefault(),
			ArticleCount: f.ArticleCount(),
			Nickname:     f.OwnerNickname(),
			Avatar:       f.OwnerAvatar(),
			HasArticle:   f.HasArticle(),
		})
	}
	res.OkWithList(items, len(items), c)
}

// SaveFolder 创建或更新收藏夹。
//
// @Summary 保存收藏夹
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body FavoriteRequest true "请求体"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/favorite [put]
func (h *Handler) SaveFolder(c *gin.Context) {
	cr := middleware.GetBindJson[FavoriteRequest](c)

	if _, err := h.svc.SaveFolder(c.Request.Context(), h.viewerOf(c), app.FolderInput{
		ID:       favorite.ID(cr.ID),
		Title:    cr.Title,
		Cover:    cr.Cover,
		Abstract: cr.Abstract,
	}); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "favorite_folder_save", "", true, "保存收藏夹")
	res.OkWithMsg("保存成功", c)
}

// DeleteFolders 删除收藏夹。
//
// @Summary 删除收藏夹
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body kernel.IDListRequest true "收藏夹 ID 列表"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/favorite [delete]
func (h *Handler) DeleteFolders(c *gin.Context) {
	cr := middleware.GetBindJson[kernel.IDListRequest](c)

	ids := make([]favorite.ID, 0, len(cr.IDList))
	for _, id := range cr.IDList {
		ids = append(ids, id)
	}
	if _, err := h.svc.DeleteFolders(c.Request.Context(), h.viewerOf(c), ids); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "favorite_folder_delete", "", true, "删除收藏夹")
	res.OkWithMsg("删除成功", c)
}

// FavoriteItems 收藏夹内文章。
//
// @Summary 收藏夹内容
// @Tags article
// @Produce json
// @Param favorite_id query string true "收藏夹 ID"
// @Param page query int false "页码"
// @Param limit query int false "每页数量"
// @Success 200 {object} kernel.Envelope[kernel.HasMoreListData[FavoriteArticleListItem]]
// @Router /articles/favorite/contents [get]
func (h *Handler) FavoriteItems(c *gin.Context) {
	cr := middleware.GetBindQuery[FavoriteArticlesRequest](c)

	offset := pageOffset(cr.Page, cr.Limit)
	items, total, err := h.svc.ListFavoriteItems(c.Request.Context(), h.viewerOf(c),
		favorite.ID(cr.FavorID), domain.Page{Offset: offset, Limit: cr.Limit}, h.onlyAdminAuthors())
	if err != nil {
		res.Fail(err, c)
		return
	}
	list := make([]FavoriteArticleListItem, 0, len(items))
	for _, it := range items {
		list = append(list, FavoriteArticleListItem{
			FavoritedAt:   it.FavoritedAt(),
			UpdatedAt:     it.ArticleUpdatedAt(),
			ArticleID:     ctype.ID(it.ArticleID()),
			Title:         it.ArticleTitle(),
			Abstract:      it.ArticleAbstract(),
			Cover:         it.ArticleCover(),
			ViewCount:     it.ViewCount(),
			DiggCount:     it.DiggCount(),
			CommentCount:  it.CommentCount(),
			FavorCount:    it.FavorCount(),
			UserNickname:  it.AuthorNickname(),
			UserAvatar:    it.AuthorAvatar(),
			ArticleStatus: ArticleStatus(it.ArticleStatus()),
		})
	}
	res.OkWithHasMoreList(list, int64(offset+len(list)) < total, c)
}

// SaveFavorite 收藏文章。
//
// @Summary 收藏文章
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body ArticleFavoriteRequest true "请求体"
// @Success 200 {object} kernel.Envelope[ArticleFavoriteResponse]
// @Router /articles/favorite [post]
func (h *Handler) SaveFavorite(c *gin.Context) {
	cr := middleware.GetBindJson[ArticleFavoriteRequest](c)

	result, err := h.svc.Favorite(c.Request.Context(), app.FavoriteCmd{
		Actor:     h.viewerOf(c),
		ArticleID: domain.ArticleID(cr.ArticleID),
		FolderID:  favorite.ID(cr.FavorID),
	})
	if err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "article_favorite", domain.ArticleID(cr.ArticleID), true, "收藏文章")
	// 写响应回填权威计数：前端直接 patch，不再重新取整篇正文。
	res.OkWithData(ArticleFavoriteResponse{IsFavor: result.IsFavor, FavorCount: result.FavorCount}, c)
}

// RemoveFavoriteItems 批量移除收藏。
//
// 响应按**实际语义**返回，不再把失败吞成成功（评审 #248 的 P0-2 / P0-3）：
//   - 全部成功：`code=0`，`data={is_favor, favor_count, removed_count, failed_count}`；
//   - 部分成功：`code=0`，调用方靠 `removed_count` / `failed_count` 分辨；
//   - 全部失败：非 0 业务码 + 明确文案（旧实现走 `OkWithMsg` 返回成功 + 空 data，
//     前端读 `payload.is_favor` 时直接抛 TypeError）。
//
// @Summary 取消收藏
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body FavoriteRemovePatchModel true "请求体"
// @Success 200 {object} kernel.Envelope[ArticleFavoriteRemoveResponse]
// @Router /articles/favorite/contents [delete]
func (h *Handler) RemoveFavoriteItems(c *gin.Context) {
	cr := middleware.GetBindJson[FavoriteRemovePatchModel](c)

	var (
		last     app.FavoriteResult
		removed  int
		failed   int
		firstErr error
	)
	for _, id := range cr.ArticleIDs {
		result, err := h.svc.Unfavorite(c.Request.Context(), app.FavoriteCmd{
			Actor:     h.viewerOf(c),
			ArticleID: domain.ArticleID(id),
			FolderID:  favorite.ID(cr.FavorID),
		})
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			h.logger.Warnf("取消收藏文章 %s 失败: %v", id, err)
			continue
		}
		last = result
		removed++
	}
	h.audit(c, "article_unfavorite", "", failed == 0, "取消收藏")

	// 一条都没成功：这是失败，不是"取消成功但没数据"。
	if removed == 0 {
		if firstErr == nil {
			// 请求体没有文章 ID（绑定层通常已拦下，这里兜底成参数错误）。
			res.Fail(apperr.New(apperr.CodeCommonInvalidArgument), c)
			return
		}
		res.Fail(firstErr, c)
		return
	}

	// 计数按"最后一条成功移除的文章"给出：收藏夹弹窗每次只传当前这一篇，
	// 批量的多篇场景不承诺逐篇计数（但 removed_count / failed_count 是逐条的）。
	res.OkWithData(ArticleFavoriteRemoveResponse{
		IsFavor:      last.IsFavor,
		FavorCount:   last.FavorCount,
		RemovedCount: removed,
		FailedCount:  failed,
	}, c)
}

// ── 置顶 ──

// Tops 置顶列表。
//
// @Summary 置顶列表
// @Tags article
// @Produce json
// @Param user_id query string false "用户 ID"
// @Success 200 {object} kernel.Envelope[kernel.ListData[ArticleTopCardResponse]]
// @Router /articles/top [get]
func (h *Handler) Tops(c *gin.Context) {
	cr := middleware.GetBindQuery[ArticleTopListRequest](c)

	target := domain.UserID(cr.UserID)
	if target.IsZero() {
		target = h.viewerOf(c).UserID
	}
	cards, err := h.svc.ListTopCards(c.Request.Context(), target)
	if err != nil {
		res.Fail(err, c)
		return
	}
	out := make([]ArticleTopCardResponse, 0, len(cards))
	for _, card := range cards {
		out = append(out, ArticleTopCardResponse{
			ID:             ctype.ID(card.ArticleID),
			Title:          card.Title,
			Abstract:       card.Abstract,
			Cover:          card.Cover,
			ViewCount:      card.ViewCount,
			AuthorNickname: card.AuthorNickname,
			CategoryTitle:  card.CategoryTitle,
		})
	}
	res.OkWithList(out, len(out), c)
}

// SetTop 批量置顶。
//
// @Summary 设置置顶
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body ArticleTopSetRequest true "请求体"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/top [post]
func (h *Handler) SetTop(c *gin.Context) {
	cr := middleware.GetBindJson[ArticleTopSetRequest](c)
	h.toggleTops(c, cr.ArticleIDs, false)
}

// RemoveTop 批量取消置顶。
//
// @Summary 取消置顶
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body ArticleTopSetRequest true "请求体"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/top [delete]
func (h *Handler) RemoveTop(c *gin.Context) {
	cr := middleware.GetBindJson[ArticleTopSetRequest](c)
	h.toggleTops(c, cr.ArticleIDs, true)
}

func (h *Handler) toggleTops(c *gin.Context, ids []ctype.ID, remove bool) {
	failed := 0
	for _, id := range ids {
		if err := h.svc.Top(c.Request.Context(), app.TopCmd{
			Actor:     h.viewerOf(c),
			ArticleID: domain.ArticleID(id),
			Remove:    remove,
		}); err != nil {
			failed++
			h.logger.Warnf("置顶操作失败 article=%s remove=%v: %v", id, remove, err)
		}
	}
	h.audit(c, "article_top", "", failed == 0, "设置置顶")
	if failed > 0 && failed == len(ids) {
		res.FailWithMsg("设置置顶失败", c)
		return
	}
	res.OkWithMsg("设置成功", c)
}

// ── 浏览历史 ──

// History 浏览历史列表（服务端标题搜索 + 游标分页）。
//
// @Summary 浏览历史
// @Tags article
// @Produce json
// @Security BearerAuth
// @Param keyword query string false "按文章标题模糊搜索"
// @Param before_updated_at query string false "游标：上一条的浏览时间（RFC3339，与 before_id 成对）"
// @Param before_id query string false "游标：上一条的文章 ID（与 before_updated_at 成对）"
// @Param limit query int false "每页数量（缺省 10，上限 100）"
// @Success 200 {object} kernel.Envelope[kernel.HasMoreListData[ArticleViewHistoryItem]]
// @Router /articles/history [get]
func (h *Handler) History(c *gin.Context) {
	cr := middleware.GetBindQuery[ArticleViewHistoryRequest](c)

	cursor, err := parseViewHistoryCursor(cr.BeforeUpdatedAt, cr.BeforeID)
	if err != nil {
		// 半游标/坏时间戳必须显式拒掉：静默退回第一页会让前端的"加载更多"
		// 无声地重复第一页（用户看到的是列表原地打转）。
		//
		// 错误值由 parseViewHistoryCursor 用 apperr 产生（文案集中在错误码表），
		// 响应码仍是"参数错误"的 1001 —— 不是 1002（服务异常）。
		res.Fail(err, c)
		return
	}

	page, err := h.svc.ListViewHistory(c.Request.Context(), h.viewerOf(c), app.ViewHistoryQuery{
		Keyword: cr.Keyword,
		Before:  cursor,
		Limit:   cr.Limit,
	}, h.onlyAdminAuthors())
	if err != nil {
		res.Fail(err, c)
		return
	}
	list := make([]ArticleViewHistoryItem, 0, len(page.Records))
	for _, r := range page.Records {
		list = append(list, ArticleViewHistoryItem{
			UpdatedAt: r.ViewedAt(),
			Title:     r.ArticleTitle(),
			Cover:     r.ArticleCover(),
			Nickname:  r.Nickname(),
			Avatar:    r.Avatar(),
			UserID:    ctype.ID(r.UserID()),
			ArticleID: ctype.ID(r.ArticleID()),
		})
	}
	res.OkWithHasMoreList(list, page.HasMore, c)
}

// parseViewHistoryCursor 把成对的游标参数解析成游标；两者都缺省表示第一页。
//
// 为什么成对而不是一个不透明字符串：契约里已经有 updated_at 与 article_id，
// 前端续页直接用列表最后一条的这两个字段，不必再拿一个隐藏的 row id。
//
// 失败一律返回 apperr（`common.invalid_argument`）而不是适配层 `fmt.Errorf`：
// R8 只拦 `errors.New("中文")`，`fmt.Errorf` 会因为漏网而让文案继续散落在
// 适配层，也没有稳定错误码可供调用方分支。响应码由 handler 侧选 1001（参数错误）。
func parseViewHistoryCursor(rawTime, rawID string) (*viewhistory.Cursor, error) {
	if rawTime == "" && rawID == "" {
		return nil, nil
	}
	if rawTime == "" || rawID == "" {
		return nil, apperr.New(apperr.CodeCommonInvalidArgument)
	}

	viewedAt, err := time.Parse(time.RFC3339, rawTime)
	if err != nil {
		return nil, apperr.New(apperr.CodeCommonInvalidArgument)
	}
	id, err := ctype.ParseID(rawID)
	if err != nil || id.IsZero() {
		return nil, apperr.New(apperr.CodeCommonInvalidArgument)
	}
	return &viewhistory.Cursor{ViewedAt: viewedAt, ArticleID: domain.ArticleID(id)}, nil
}

// ClearHistory 清空浏览历史。
//
// 不可逆（软删）：前端必须二次确认。没有请求体 —— 要清的只有"当前登录用户
// 的全部记录"，任何来自请求的参数都只会扩大误删面。
//
// @Summary 清空浏览历史
// @Tags article
// @Produce json
// @Security BearerAuth
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/history/all [delete]
func (h *Handler) ClearHistory(c *gin.Context) {
	if err := h.svc.ClearViewHistory(c.Request.Context(), h.viewerOf(c)); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "view_history_clear", "", true, "清空浏览历史")
	res.OkWithMsg("清空成功", c)
}

// RemoveHistory 删除浏览历史。
//
// @Summary 删除浏览历史
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body kernel.IDListRequest true "文章 ID 列表"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /articles/history [delete]
func (h *Handler) RemoveHistory(c *gin.Context) {
	cr := middleware.GetBindJson[kernel.IDListRequest](c)

	ids := make([]domain.ArticleID, 0, len(cr.IDList))
	for _, id := range cr.IDList {
		ids = append(ids, id)
	}
	if err := h.svc.RemoveViewHistory(c.Request.Context(), h.viewerOf(c), ids); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "view_history_delete", "", true, "删除浏览历史")
	res.OkWithMsg("删除成功", c)
}

// ── 审核任务 ──

// ReviewTasks 审核任务列表。
//
// @Summary 审核任务列表
// @Tags article
// @Produce json
// @Security BearerAuth
// @Param status query string false "任务状态"
// @Param sort query string false "排序：created_at（默认）或 risk（风险优先）"
// @Param page query int false "页码"
// @Param limit query int false "每页数量"
// @Success 200 {object} kernel.Envelope[ArticleReviewTaskListResponse]
// @Router /article-review [get]
func (h *Handler) ReviewTasks(c *gin.Context) {
	cr := middleware.GetBindQuery[ArticleReviewTaskListRequest](c)

	var status *review.Status
	if cr.Status != "" {
		s := review.Status(cr.Status)
		status = &s
	}

	sortBy := app.ReviewSortCreatedAt
	if cr.Sort == ReviewTaskSortRisk {
		sortBy = app.ReviewSortRisk
	}

	// 闸门配置快照随列表一起给用例层：条目要带「当前分数 + 放行线」，
	// 而 app 层不读配置（与提交链路同一条口径，见 h.qualityGate）。
	tasks, total, err := h.svc.ListReviewTasks(c.Request.Context(), h.viewerOf(c), status, sortBy,
		h.svc.QualityGatePolicy(), domain.Page{Offset: pageOffset(cr.Page, cr.Limit), Limit: cr.Limit})
	if err != nil {
		res.Fail(err, c)
		return
	}

	items := make([]ArticleReviewTaskItem, 0, len(tasks))
	for _, t := range tasks {
		items = append(items, toTaskItem(t))
	}
	res.OkWithData(ArticleReviewTaskListResponse{Count: total, List: items}, c)
}

// ReviewTaskContent 读某条审核任务对应文章的完整正文。
//
// 列表不再带正文（2026-11-13），审核员要看全文时点一次这里。
// 单独一个接口而不是塞进详情：正文可能很大，按需取才不会让列表变成"每次都传全文"。
// @Summary 审核任务正文
// @Tags article
// @Produce json
// @Security BearerAuth
// @Param id path string true "任务 ID"
// @Success 200 {object} kernel.Envelope[ArticleReviewTaskContentResponse]
// @Router /article-review-tasks/{id}/content [get]
func (h *Handler) ReviewTaskContent(c *gin.Context) {
	uri := middleware.GetBindUri[kernel.IDRequest](c)
	content, err := h.svc.ReviewTaskContent(c.Request.Context(), h.viewerOf(c), ctype.NewID(uri.ID.Uint64()))
	if err != nil {
		res.Fail(err, c)
		return
	}
	res.OkWithData(ArticleReviewTaskContentResponse{Content: content}, c)
}

// HandleReviewTask 处理审核任务。
//
// @Summary 处理审核任务
// @Tags article
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "任务 ID"
// @Param body body ArticleReviewHandleRequest true "请求体"
// @Success 200 {object} kernel.Envelope[kernel.EmptyData]
// @Router /article-review-tasks/{id}/review [post]
func (h *Handler) HandleReviewTask(c *gin.Context) {
	uri := middleware.GetBindUri[kernel.IDRequest](c)
	cr := middleware.GetBindJson[ArticleReviewHandleRequest](c)

	approve := cr.Status == ArticleStatusPublished
	// 驳回原因的校验在用例层（app.reviewReason）：这里再挡一次没有额外收益，
	// 只会让"哪些值算合法"多一处手抄的清单。用例层在开事务之前就返回错误码，
	// 所以空原因同样进不了事务。
	if _, err := h.svc.HandleReviewTask(c.Request.Context(), h.viewerOf(c), uri.ID, approve, cr.ReasonCode, cr.Reason, h.svc.QualityGatePolicy()); err != nil {
		res.Fail(err, c)
		return
	}
	h.audit(c, "article_review_handle", "", true, "处理审核任务")
	res.OkWithMsg("处理成功", c)
}

// ── 作者信息 ──

// BatchHandleReviewTasks 批量通过或驳回审核任务（spec 决策 32）。
//
// @Summary 批量处理审核任务
// @Tags article
// @Accept json
// @Produce json
// @Param body body ArticleReviewBatchRequest true "批量处理入参"
// @Success 200 {object} kernel.Envelope[ArticleReviewBatchResponse]
// @Router /article-review-tasks/batch-review [post]
func (h *Handler) BatchHandleReviewTasks(c *gin.Context) {
	cr := middleware.GetBindJson[ArticleReviewBatchRequest](c)

	approve := cr.Status == ArticleStatusPublished
	result, err := h.svc.BatchHandleReviewTasks(
		c.Request.Context(), h.viewerOf(c), cr.IDs, approve, cr.ReasonCode, cr.Reason, h.svc.QualityGatePolicy())
	if err != nil {
		res.Fail(err, c)
		return
	}

	// 半成功是正常结局：逐条失败的任务给 ID + 错误码，前端据此提示
	// "哪几条没成功"，而不是把整批当失败（一条已被别人处理不该拖垮整批）。
	failed := make([]ArticleReviewBatchFailedItem, 0, len(result.Failed))
	for _, item := range result.Failed {
		failed = append(failed, ArticleReviewBatchFailedItem{
			TaskID: item.TaskID,
			Code:   string(item.Code),
		})
	}
	h.audit(c, "article_review_batch", "", true, "批量处理审核任务")
	// nolint:gocritic // 与其它 handler 同一写法：OkWithData 接收任意载荷。
	res.OkWithData(ArticleReviewBatchResponse{
		Succeeded: result.Succeeded,
		Failed:    failed,
	}, c)
}

// AuthorInfo 作者信息。
//
// @Summary 作者信息
// @Tags article
// @Produce json
// @Param author_id query string true "作者 ID"
// @Success 200 {object} kernel.Envelope[ArticleAuthorInfoResponse]
// @Router /articles/author_info [get]
func (h *Handler) AuthorInfo(c *gin.Context) {
	cr := middleware.GetBindQuery[ArticleAuthorInfoBindRequest](c)

	// 作者信息本身是公开数据；只返回展示所需字段，
	// 不暴露邮箱等敏感信息（旧实现同样只返回这些）。
	profile, err := h.svc.AuthorProfile(c.Request.Context(), domain.UserID(cr.AuthorID))
	if err != nil {
		res.Fail(err, c)
		return
	}
	if profile.ID.IsZero() {
		res.FailWithMsg("用户不存在", c)
		return
	}
	res.OkWithData(ArticleAuthorInfoResponse{
		ID:                  profile.ID,
		Username:            profile.Username,
		Nickname:            profile.Nickname,
		Avatar:              profile.Avatar,
		ArticleCount:        profile.ArticleCount,
		ArticleVisitedCount: profile.ArticleVisitedCount,
		FansCount:           profile.FansCount,
	}, c)
}

// pageOffset 把 1-based 页码转成 offset。
//
// 旧接口用 page/page_size；为空时取第 1 页、每页 10。
func pageOffset(page, limit int) int {
	if limit <= 0 {
		limit = 10
	}
	if page <= 1 {
		return 0
	}
	return (page - 1) * limit
}
