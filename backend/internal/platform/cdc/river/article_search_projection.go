package river

import (
	"bytes"
	"reflect"
	"sort"
	"strings"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/es/articlesync"

	"github.com/go-mysql-org/go-mysql/canal"
)

// 以下三组列清单与 articlesync/article_sync_load.go 中查询的列严格对齐：
// 只有当 UPDATE 改动了这些真正投影进 ES 的列（或软删列 deleted_at）时才触发重算；
// 登录改 ip/addr/token_version、刷 updated_at 等非投影变更直接跳过，零 DB/ES 开销。
var (
	userProjectedColumns     = []string{"nickname", "avatar", "role", "deleted_at"}
	categoryProjectedColumns = []string{"title", "deleted_at"}
	tagProjectedColumns      = []string{"title", "sort", "deleted_at"}
)

func (r *River) handleArticleSearchProjectionEvent(e *canal.RowsEvent) (bool, error) {
	table := strings.ToLower(strings.TrimSpace(e.Table.Name))
	switch table {
	case "article_models":
		return true, r.syncArticleDocsByArticleRows(e)
	case "user_models":
		return true, r.syncArticleDocsByUserRows(e)
	case "category_models":
		return true, r.syncArticleDocsByCategoryRows(e)
	case "tag_models":
		return true, r.syncArticleDocsByTagRows(e)
	case "article_tag_models":
		return true, r.syncArticleDocsByArticleTagRows(e)
	default:
		return false, nil
	}
}

func (r *River) syncArticleDocsByArticleRows(e *canal.RowsEvent) error {
	switch e.Action {
	case canal.DeleteAction:
		articleIDs := collectRowsIDs(e, "id")
		if len(articleIDs) == 0 {
			return nil
		}
		return articlesync.SyncArticleSearchProjection(r.db, r.es, articlesync.ArticleSearchProjectionEvent{
			Type: articlesync.ArticleSearchProjectionArticleDelete,
			IDs:  articleIDs,
		})
	case canal.InsertAction:
		snapshots, err := collectArticleRowSnapshots(e)
		if err != nil {
			return err
		}
		if len(snapshots) == 0 {
			return nil
		}
		return articlesync.SyncESDocsByArticleSnapshots(r.db, r.es, snapshots)
	case canal.UpdateAction:
		deltas := collectArticleModelDeltas(e)
		if len(deltas) == 0 {
			return nil
		}
		return articlesync.UpdateESDocsByArticleDeltas(r.db, r.es, deltas)
	default:
		return nil
	}
}

func (r *River) syncArticleDocsByUserRows(e *canal.RowsEvent) error {
	userIDs := collectChangedRowsIDs(e, "id", userProjectedColumns)
	if len(userIDs) == 0 {
		return nil
	}
	// 一次事件只发一个投影事件：用户行影响的就是"作者快照"，
	// 而角色变化投影成的 author_is_admin 也在同一条快照里（ADR-0015 决策 4）。
	return articlesync.SyncArticleSearchProjection(r.db, r.es, articlesync.ArticleSearchProjectionEvent{
		Type: articlesync.ArticleSearchProjectionAuthorSnapshot,
		IDs:  userIDs,
	})
}

func (r *River) syncArticleDocsByCategoryRows(e *canal.RowsEvent) error {
	categoryIDs := collectChangedRowsIDs(e, "id", categoryProjectedColumns)
	if len(categoryIDs) == 0 {
		return nil
	}
	return articlesync.SyncArticleSearchProjection(r.db, r.es, articlesync.ArticleSearchProjectionEvent{
		Type: articlesync.ArticleSearchProjectionCategorySnapshot,
		IDs:  categoryIDs,
	})
}

func (r *River) syncArticleDocsByTagRows(e *canal.RowsEvent) error {
	tagIDs := collectChangedRowsIDs(e, "id", tagProjectedColumns)
	if len(tagIDs) == 0 {
		return nil
	}
	return articlesync.SyncArticleSearchProjection(r.db, r.es, articlesync.ArticleSearchProjectionEvent{
		Type: articlesync.ArticleSearchProjectionTagSnapshot,
		IDs:  tagIDs,
	})
}

func (r *River) syncArticleDocsByArticleTagRows(e *canal.RowsEvent) error {
	articleIDs := collectRowsIDs(e, "article_id")
	if len(articleIDs) == 0 {
		return nil
	}
	return articlesync.SyncArticleSearchProjection(r.db, r.es, articlesync.ArticleSearchProjectionEvent{
		Type: articlesync.ArticleSearchProjectionArticleTagsChanged,
		IDs:  articleIDs,
	})
}

// collectChangedRowsIDs 在 UPDATE 事件中仅收集"至少有一个投影列发生实质变化"的行 ID；
// 非 UPDATE 动作（INSERT / DELETE）或行对不完整时退回全量收集，保证零漏同步。
func collectChangedRowsIDs(e *canal.RowsEvent, idColumn string, watchedColumns []string) []ctype.ID {
	if e == nil || e.Table == nil || len(e.Rows) == 0 {
		return nil
	}
	if e.Action != canal.UpdateAction || len(e.Rows)%2 != 0 || len(watchedColumns) == 0 {
		return collectRowsIDs(e, idColumn)
	}

	idColIdx := -1
	var watchedIdxBuf [8]int
	watchedIdxs := watchedIdxBuf[:0]
	for idx, col := range e.Table.Columns {
		name := strings.TrimSpace(col.Name)
		if strings.EqualFold(name, idColumn) {
			idColIdx = idx
			continue
		}
		for _, watched := range watchedColumns {
			if strings.EqualFold(name, watched) {
				watchedIdxs = append(watchedIdxs, idx)
				break
			}
		}
	}
	if idColIdx < 0 {
		return nil
	}
	// 如果表元数据里连一个被关注列都不存在且只有 id 列（极简夹具），保守放行避免漏同步。
	if len(watchedIdxs) == 0 {
		if len(e.Table.Columns) <= 1 {
			return collectRowsIDs(e, idColumn)
		}
		return nil
	}

	var idSet map[ctype.ID]struct{}
	var result []ctype.ID
	addID := func(raw any) {
		var id ctype.ID
		if err := id.Scan(raw); err != nil || id.IsZero() {
			return
		}
		if idSet == nil {
			idSet = make(map[ctype.ID]struct{}, len(e.Rows)/2)
			result = make([]ctype.ID, 0, len(e.Rows)/2)
		}
		if _, dup := idSet[id]; dup {
			return
		}
		idSet[id] = struct{}{}
		result = append(result, id)
	}

	for i := 0; i < len(e.Rows); i += 2 {
		before := e.Rows[i]
		after := e.Rows[i+1]
		if idColIdx >= len(before) || idColIdx >= len(after) {
			continue
		}

		changed := !binlogValuesEqual(before[idColIdx], after[idColIdx])
		if !changed {
			for _, colIdx := range watchedIdxs {
				if colIdx >= len(before) || colIdx >= len(after) {
					continue
				}
				if !binlogValuesEqual(before[colIdx], after[colIdx]) {
					changed = true
					break
				}
			}
		}
		if !changed {
			continue
		}

		addID(after[idColIdx])
		if !binlogValuesEqual(before[idColIdx], after[idColIdx]) {
			addID(before[idColIdx])
		}
	}

	if len(result) > 1 {
		sort.Slice(result, func(i, j int) bool { return result[i].Uint64() < result[j].Uint64() })
	}
	return result
}

func collectRowsIDs(e *canal.RowsEvent, columnName string) []ctype.ID {
	if e == nil || e.Table == nil {
		return nil
	}
	columnIndex := -1
	for index, column := range e.Table.Columns {
		if strings.EqualFold(column.Name, columnName) {
			columnIndex = index
			break
		}
	}
	if columnIndex < 0 {
		return nil
	}

	idSet := make(map[ctype.ID]struct{}, len(e.Rows))
	for _, row := range e.Rows {
		if columnIndex >= len(row) {
			continue
		}
		var id ctype.ID
		if err := id.Scan(row[columnIndex]); err != nil || id.IsZero() {
			continue
		}
		idSet[id] = struct{}{}
	}

	result := make([]ctype.ID, 0, len(idSet))
	for id := range idSet {
		result = append(result, id)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Uint64() < result[j].Uint64() })
	return result
}

func collectArticleModelDeltas(e *canal.RowsEvent) []articlesync.ArticleModelDelta {
	if e == nil || e.Table == nil || len(e.Rows) == 0 || len(e.Rows)%2 != 0 {
		return nil
	}

	colNames := make([]string, len(e.Table.Columns))
	idColumnIndex := -1
	for index, column := range e.Table.Columns {
		name := strings.ToLower(strings.TrimSpace(column.Name))
		colNames[index] = name
		if name == "id" && idColumnIndex < 0 {
			idColumnIndex = index
		}
	}
	if idColumnIndex < 0 {
		return nil
	}

	deltas := make([]articlesync.ArticleModelDelta, 0, len(e.Rows)/2)
	for i := 0; i < len(e.Rows); i += 2 {
		before := e.Rows[i]
		after := e.Rows[i+1]
		if idColumnIndex >= len(after) || idColumnIndex >= len(before) {
			continue
		}

		var articleID ctype.ID
		if err := articleID.Scan(after[idColumnIndex]); err != nil || articleID.IsZero() {
			if err = articleID.Scan(before[idColumnIndex]); err != nil || articleID.IsZero() {
				continue
			}
		}

		var changed map[string]any
		for colIndex, columnName := range colNames {
			if columnName == "" || columnName == "id" {
				continue
			}
			if colIndex >= len(before) || colIndex >= len(after) {
				continue
			}
			if binlogValuesEqual(before[colIndex], after[colIndex]) {
				continue
			}
			if changed == nil {
				changed = make(map[string]any, 4)
			}
			changed[columnName] = after[colIndex]
		}
		if len(changed) == 0 {
			continue
		}
		deltas = append(deltas, articlesync.ArticleModelDelta{
			ArticleID: articleID,
			Changed:   changed,
		})
	}
	return deltas
}

// binlogValuesEqual 针对 go-mysql/canal 常见列类型做零反射等值比较，
// 替代每列都触发 reflect.DeepEqual（尤其对 10KB+ content / []byte / 时间列）。
func binlogValuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case []byte:
		y, ok := b.([]byte)
		return ok && (x == nil) == (y == nil) && bytes.Equal(x, y)
	case int64:
		y, ok := b.(int64)
		return ok && x == y
	case uint64:
		y, ok := b.(uint64)
		return ok && x == y
	case int32:
		y, ok := b.(int32)
		return ok && x == y
	case uint32:
		y, ok := b.(uint32)
		return ok && x == y
	case int16:
		y, ok := b.(int16)
		return ok && x == y
	case uint16:
		y, ok := b.(uint16)
		return ok && x == y
	case int8:
		y, ok := b.(int8)
		return ok && x == y
	case uint8:
		y, ok := b.(uint8)
		return ok && x == y
	case int:
		y, ok := b.(int)
		return ok && x == y
	case uint:
		y, ok := b.(uint)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case float32:
		y, ok := b.(float32)
		return ok && x == y
	case time.Time:
		y, ok := b.(time.Time)
		return ok && x.Equal(y)
	case *time.Time:
		y, ok := b.(*time.Time)
		if !ok {
			return false
		}
		if x == nil || y == nil {
			return x == nil && y == nil
		}
		return x.Equal(*y)
	default:
		return reflect.DeepEqual(a, b)
	}
}
