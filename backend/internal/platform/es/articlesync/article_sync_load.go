package articlesync

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/platform/es"
	"myblogx/internal/platform/mysql"
)

// collectArticleBulkFailures 把 ES 的逐条失败翻译成"文章视角"的失败，
// 并挑出"update 时文档已不存在"的那批 —— 后者不是错误，是需要补建。
//
// 解析由 es_service.IndexBulk 统一做了（BulkResult）；这里只做业务判断：
//   - 删除时"文档本来就不在" → 目的已达成，不算失败；
//   - 更新时命中 document_missing_exception → 文档没了，交给调用方按 id 重建。
//
// "文档本来就不在"有**两种** ES 响应形状，必须都认：
//   - `error.type = document_missing_exception`（update 打不存在的文档）；
//   - `status=404` + `result=not_found` 且**没有 error 对象**（delete 打不存在的文档）。
//
// 只认前者是 2026-11 死信的真实来源：删一篇 ES 里从没进过索引的文章（创建后 70ms
// 就被删掉、索引还没写好），响应里拿到的是后者，于是被判成"删除失败、原因 unknown"，
// 重试 5 次后进死信。删已删过的文档本来就该是幂等成功 —— 这不是错误，是目标已达成。
// bulkResultNotFound 是 ES 对"删除不存在的文档"给出的 result 值。
const bulkResultNotFound = "not_found"

func collectArticleBulkFailures(result es_service.BulkResult, reqs []*es_service.BulkRequest, maxItems int) ([]articleBulkFailure, []ctype.ID) {
	if !result.HasFailure() {
		return nil, nil
	}

	failures := make([]articleBulkFailure, 0, maxItems)
	missingUpdateIDs := make([]ctype.ID, 0)
	seenMissing := make(map[ctype.ID]struct{})

	for _, item := range result.Failures {
		action := item.Action
		docID := item.ID
		if item.Index >= 0 && item.Index < len(reqs) && reqs[item.Index] != nil {
			if reqs[item.Index].Action != "" {
				action = reqs[item.Index].Action
			}
			if docID == "" {
				docID = reqs[item.Index].ID
			}
		}

		reason := strings.TrimSpace(strings.Join([]string{item.Type, item.Reason}, ": "))
		if reason == "" || reason == ":" {
			reason = "unknown"
		}

		if action == es_service.ActionDelete && (item.Type == "document_missing_exception" || item.Result == bulkResultNotFound) {
			continue
		}
		if action == es_service.ActionUpdate && item.Type == "document_missing_exception" {
			var articleID ctype.ID
			if err := articleID.UnmarshalText([]byte(docID)); err == nil && !articleID.IsZero() {
				if _, ok := seenMissing[articleID]; !ok {
					seenMissing[articleID] = struct{}{}
					missingUpdateIDs = append(missingUpdateIDs, articleID)
				}
				continue
			}
		}

		// 兜底：reason 为空说明 ES 连 error 对象都没给（例如上面那种软 404 的其它变体），
		// 此时仅凭 status 无法判断语义，仍按失败上报，不猜。
		failures = append(failures, articleBulkFailure{
			Action:    action,
			ID:        docID,
			Status:    item.Status,
			ErrorType: item.Type,
			Reason:    reason,
		})
		if len(failures) >= maxItems {
			break
		}
	}

	return failures, missingUpdateIDs
}

func formatArticleBulkFailureSummary(failures []articleBulkFailure) string {
	if len(failures) == 0 {
		return ""
	}

	summaries := make([]string, 0, len(failures))
	for _, failure := range failures {
		if failure.Action == "" && failure.Reason != "" {
			summaries = append(summaries, failure.Reason)
			continue
		}
		summaries = append(summaries, fmt.Sprintf("%s id=%s status=%d reason=%s", failure.Action, failure.ID, failure.Status, failure.Reason))
	}
	if len(summaries) == 0 {
		return "bulk errors"
	}
	return "bulk errors: " + strings.Join(summaries, " | ")
}

func normalizeArticleModelDeltas(deltas []ArticleModelDelta) []ArticleModelDelta {
	if len(deltas) == 0 {
		return nil
	}

	mergedChangedMap := make(map[ctype.ID]map[string]any, len(deltas))
	for _, delta := range deltas {
		if delta.ArticleID.IsZero() || len(delta.Changed) == 0 {
			continue
		}
		if _, ok := mergedChangedMap[delta.ArticleID]; !ok {
			mergedChangedMap[delta.ArticleID] = make(map[string]any, len(delta.Changed))
		}
		for field, value := range delta.Changed {
			field = strings.ToLower(strings.TrimSpace(field))
			if field == "" || field == "id" {
				continue
			}
			mergedChangedMap[delta.ArticleID][field] = value
		}
	}

	articleIDs := make([]ctype.ID, 0, len(mergedChangedMap))
	for articleID := range mergedChangedMap {
		articleIDs = append(articleIDs, articleID)
	}
	slices.SortFunc(articleIDs, func(a, b ctype.ID) int {
		return cmp.Compare(a.Uint64(), b.Uint64())
	})

	result := make([]ArticleModelDelta, 0, len(articleIDs))
	for _, articleID := range articleIDs {
		changed := mergedChangedMap[articleID]
		if len(changed) == 0 {
			continue
		}
		result = append(result, ArticleModelDelta{
			ArticleID: articleID,
			Changed:   changed,
		})
	}
	return result
}

func normalizeArticleIDs(articleIDs []ctype.ID) []ctype.ID {
	if len(articleIDs) == 0 {
		return nil
	}

	result := make([]ctype.ID, 0, len(articleIDs))
	seen := make(map[ctype.ID]struct{}, len(articleIDs))
	for _, articleID := range articleIDs {
		if articleID.IsZero() {
			continue
		}
		if _, ok := seen[articleID]; ok {
			continue
		}
		seen[articleID] = struct{}{}
		result = append(result, articleID)
	}
	slices.SortFunc(result, func(a, b ctype.ID) int {
		return cmp.Compare(a.Uint64(), b.Uint64())
	})
	return result
}

func scanStringValue(raw any) (string, bool) {
	switch value := raw.(type) {
	case string:
		return value, true
	case []byte:
		return string(value), true
	default:
		return "", false
	}
}

func scanIDValue(raw any) (ctype.ID, bool) {
	var id ctype.ID
	if err := id.Scan(raw); err != nil || id.IsZero() {
		return "", false
	}
	return id, true
}

func scanNullableIDValue(raw any) (*ctype.ID, bool) {
	if raw == nil {
		return nil, true
	}
	id, ok := scanIDValue(raw)
	if !ok {
		return nil, false
	}
	return &id, true
}

func scanIntValue(raw any) (int, bool) {
	switch value := raw.(type) {
	case int:
		return value, true
	case int8:
		return int(value), true
	case int16:
		return int(value), true
	case int32:
		return int(value), true
	case int64:
		return int(value), true
	case uint:
		return int(value), true
	case uint8:
		return int(value), true
	case uint16:
		return int(value), true
	case uint32:
		return int(value), true
	case uint64:
		return int(value), true
	case float32:
		return int(value), true
	case float64:
		return int(value), true
	case []byte:
		number, err := strconv.Atoi(string(value))
		if err != nil {
			return 0, false
		}
		return number, true
	case string:
		number, err := strconv.Atoi(value)
		if err != nil {
			return 0, false
		}
		return number, true
	default:
		return 0, false
	}
}

func scanBoolValue(raw any) (bool, bool) {
	switch value := raw.(type) {
	case bool:
		return value, true
	case int:
		return value != 0, true
	case int8:
		return value != 0, true
	case int16:
		return value != 0, true
	case int32:
		return value != 0, true
	case int64:
		return value != 0, true
	case uint:
		return value != 0, true
	case uint8:
		return value != 0, true
	case uint16:
		return value != 0, true
	case uint32:
		return value != 0, true
	case uint64:
		return value != 0, true
	case []byte:
		text := strings.TrimSpace(strings.ToLower(string(value)))
		return parseBoolText(text)
	case string:
		text := strings.TrimSpace(strings.ToLower(value))
		return parseBoolText(text)
	default:
		return false, false
	}
}

func parseBoolText(value string) (bool, bool) {
	switch value {
	case "1", "true", "t", "yes", "y", "on":
		return true, true
	case "0", "false", "f", "no", "n", "off", "":
		return false, true
	default:
		return false, false
	}
}

func scanTimeValue(raw any) (time.Time, bool) {
	switch value := raw.(type) {
	case time.Time:
		return value, true
	case []byte:
		return parseTimeText(string(value))
	case string:
		return parseTimeText(value)
	default:
		return time.Time{}, false
	}
}

func parseTimeText(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if value, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return value, true
		}
	}
	return time.Time{}, false
}

// loadArticleSnapshotsByIDs 回源装载文章主体快照。
//
// **必须 Unscoped**：全量重建（CLI `-es -s article-sync`）取的是一份"只选 id"
// 的投影，它不带 GORM 的软删作用域，所以已软删的文章 id 也会进来。若这里仍按
// 软删作用域过滤，这批 id 就全部"未加载到"，重建直接报错退出；而如果为了让
// 重建通过去改 CLI 的 id 查询，索引里就永远没有已删文档，软删标记也就永远
// 写不出 true（兜底过滤成了死代码）。
//
// 因此约定：索引是库的镜像，已软删的行也索引，用 is_deleted 标记区分；
// 读侧再按标记过滤（见 internal/search/app）。
func loadArticleSnapshotsByIDs(db *gorm.DB, articleIDs []ctype.ID) ([]ArticleRowSnapshot, error) {
	var snapshots []ArticleRowSnapshot
	err := db.Unscoped().Model(&ArticleRow{}).Select(
		"id",
		"created_at",
		"updated_at",
		"title",
		"abstract",
		"content",
		"category_id",
		"cover",
		"author_id",
		"view_count",
		"digg_count",
		"comment_count",
		"favor_count",
		"publish_status",
		"visibility_status",
		"comments_toggle",
		// 软删时间：已软删的行也会被索引，文档里的 is_deleted 由它派生。
		"deleted_at",
	).
		Where("id IN ?", articleIDs).
		Order("id asc").
		Find(&snapshots).Error
	return snapshots, err
}

func loadArticleProjectionOptions(db *gorm.DB, snapshots []ArticleRowSnapshot) (articleProjectionOptions, error) {
	deps := articleProjectionOptions{
		CategoryTitleMap: map[ctype.ID]string{},
		AuthorMap:        map[ctype.ID]authorSnapshot{},
		ArticleTagsMap:   map[ctype.ID][]ESTag{},
	}
	if len(snapshots) == 0 {
		return deps, nil
	}

	categoryIDs := make([]ctype.ID, 0, len(snapshots))
	authorIDs := make([]ctype.ID, 0, len(snapshots))
	articleIDs := make([]ctype.ID, 0, len(snapshots))
	for _, snapshot := range snapshots {
		articleIDs = append(articleIDs, snapshot.ID)
		authorIDs = append(authorIDs, snapshot.AuthorID)
		if snapshot.CategoryID != nil {
			categoryIDs = append(categoryIDs, *snapshot.CategoryID)
		}
	}

	var err error
	deps.CategoryTitleMap, err = loadCategoryTitleMap(db, categoryIDs)
	if err != nil {
		return deps, err
	}
	deps.AuthorMap, err = loadAuthorSnapshotMap(db, authorIDs)
	if err != nil {
		return deps, err
	}
	deps.ArticleTagsMap, err = loadArticleESTagsMapByArticleIDs(db, articleIDs)
	if err != nil {
		return deps, err
	}
	return deps, nil
}

func loadArticleESTagsMapByArticleIDs(db *gorm.DB, articleIDs []ctype.ID) (map[ctype.ID][]ESTag, error) {
	result := make(map[ctype.ID][]ESTag)
	articleIDs = normalizeArticleIDs(articleIDs)
	if len(articleIDs) == 0 {
		return result, nil
	}

	type articleTagRow struct {
		ArticleID ctype.ID
		TagID     ctype.ID
		Title     string
		Sort      int
	}
	var rows []articleTagRow
	if err := db.Table("article_tag_models").
		Select("article_tag_models.article_id", "tag_models.id AS tag_id", "tag_models.title", "tag_models.sort").
		Joins("JOIN tag_models ON tag_models.id = article_tag_models.tag_id AND tag_models.deleted_at IS NULL").
		Where("article_tag_models.article_id IN ?", articleIDs).
		Order("article_tag_models.article_id asc, tag_models.sort desc, tag_models.id asc").
		Find(&rows).Error; err != nil {
		return result, err
	}

	for _, row := range rows {
		result[row.ArticleID] = append(result[row.ArticleID], ESTag{
			ID:    row.TagID,
			Title: row.Title,
		})
	}
	return result, nil
}

func loadArticlesForESTags(db *gorm.DB, articleIDs []ctype.ID) ([]ArticleRow, error) {
	var articleList []ArticleRow
	if err := db.Select("id", "updated_at").
		Where("id IN ?", articleIDs).
		Order("id asc").
		Find(&articleList).Error; err != nil {
		return nil, err
	}
	if len(articleList) == 0 {
		return articleList, nil
	}

	type relationRow struct {
		ArticleID ctype.ID
		TagID     ctype.ID
	}
	var relationList []relationRow
	if err := db.Model(&ArticleTagRow{}).
		Select("article_id", "tag_id").
		Where("article_id IN ?", articleIDs).
		Order("article_id asc").
		Find(&relationList).Error; err != nil {
		return nil, err
	}
	if len(relationList) == 0 {
		return articleList, nil
	}

	tagIDs := make([]ctype.ID, 0, len(relationList))
	for _, relation := range relationList {
		tagIDs = append(tagIDs, relation.TagID)
	}
	tagIDs = normalizeArticleIDs(tagIDs)

	var tagList []TagRow
	if err := db.Model(&TagRow{}).
		Select("id", "title", "sort").
		Where("id IN ?", tagIDs).
		Order("sort desc, id asc").
		Find(&tagList).Error; err != nil {
		return nil, err
	}
	tagMap := make(map[ctype.ID]TagRow, len(tagList))
	for _, tag := range tagList {
		tagMap[tag.ID] = tag
	}

	articleMap := make(map[ctype.ID]*ArticleRow, len(articleList))
	for index := range articleList {
		articleList[index].Tags = []TagRow{}
		articleMap[articleList[index].ID] = &articleList[index]
	}
	for _, relation := range relationList {
		article, ok := articleMap[relation.ArticleID]
		if !ok {
			continue
		}
		tag, ok := tagMap[relation.TagID]
		if !ok {
			continue
		}
		article.Tags = append(article.Tags, TagRow{
			BaseRow: mysql.BaseRow{ID: tag.ID},
			Title:   tag.Title,
			Sort:    tag.Sort,
		})
	}
	for index := range articleList {
		slices.SortFunc(articleList[index].Tags, func(a, b TagRow) int {
			if a.Sort != b.Sort {
				if a.Sort > b.Sort {
					return -1
				}
				return 1
			}
			if a.ID.Uint64() < b.ID.Uint64() {
				return -1
			}
			if a.ID.Uint64() > b.ID.Uint64() {
				return 1
			}
			return 0
		})
	}

	return articleList, nil
}

func loadCategoryTitleMap(db *gorm.DB, categoryIDs []ctype.ID) (map[ctype.ID]string, error) {
	result := make(map[ctype.ID]string)
	categoryIDs = normalizeArticleIDs(categoryIDs)
	if len(categoryIDs) == 0 {
		return result, nil
	}

	var rows []CategoryRow
	if err := db.Model(&CategoryRow{}).
		Select("id", "title").
		Where("id IN ?", categoryIDs).
		Find(&rows).Error; err != nil {
		return result, err
	}
	for _, row := range rows {
		result[row.ID] = row.Title
	}
	return result, nil
}

// authorSnapshot 是文档里的作者快照。
//
// IsAdmin 是作者角色的投影（`user_models.role == 管理员`），不是"这条文章被谁置顶"：
// 公开读面在「显示非管理员文章」关掉时按它过滤（ADR-0015 决策 4）。
// 用户角色变更是靠"用户行 → 重算文章文档"这条既有分支刷新的，见 SyncESDocsByAuthorIDs。
type authorSnapshot struct {
	Nickname string
	Avatar   string
	IsAdmin  bool
}

func loadAuthorSnapshotMap(db *gorm.DB, authorIDs []ctype.ID) (map[ctype.ID]authorSnapshot, error) {
	result := make(map[ctype.ID]authorSnapshot)
	authorIDs = normalizeArticleIDs(authorIDs)
	if len(authorIDs) == 0 {
		return result, nil
	}

	type authorRow struct {
		ID       ctype.ID
		Nickname string
		Avatar   string
		Role     enum.RoleType
	}
	var rows []authorRow
	if err := db.Model(&UserRow{}).
		Select("id", "nickname", "avatar", "role").
		Where("id IN ?", authorIDs).
		Find(&rows).Error; err != nil {
		return result, err
	}
	for _, row := range rows {
		result[row.ID] = authorSnapshot{
			Nickname: row.Nickname,
			Avatar:   row.Avatar,
			IsAdmin:  row.Role == enum.RoleAdmin,
		}
	}
	return result, nil
}
