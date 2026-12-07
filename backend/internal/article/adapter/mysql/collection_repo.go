package mysql

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/collection"
	"myblogx/internal/article/domain/outline"
	"myblogx/internal/kernel/ctype"
)

// curatedStore 承载 collection_models / project_models 同构表的基础读写，
// 两个仓储各自传入独立的 GORM row 模型、表名、归属树类型与 ErrNotFound 错误。
type curatedStore struct {
	db       *gorm.DB
	table    string
	owner    outline.OwnerKind
	notFound error
	model    func() any
}

func (s curatedStore) create(ctx context.Context, e *domain.CuratedEntity) error {
	// 用 map 插入：is_display 带 default:1，GORM 对结构体 Create 会跳过零值字段。
	return s.db.WithContext(ctx).Model(s.model()).Create(map[string]any{
		"id":          e.ID(),
		"created_at":  e.CreatedAt(),
		"updated_at":  e.UpdatedAt(),
		"title":       e.Title(),
		"description": e.Description(),
		"cover":       e.Cover(),
		"is_display":  e.Displayed(),
		"sort_order":  e.SortOrder(),
		"creator_id":  e.CreatorID(),
	}).Error
}

func (s curatedStore) update(ctx context.Context, e *domain.CuratedEntity) error {
	// 用 map Updates 避免 GORM 跳过 is_display=false / sort_order=0 等零值。
	updates := map[string]any{
		"title":       e.Title(),
		"description": e.Description(),
		"cover":       e.Cover(),
		"is_display":  e.Displayed(),
		"sort_order":  e.SortOrder(),
		"updated_at":  e.UpdatedAt(),
	}
	if e.Deleted() {
		updates["deleted_at"] = e.UpdatedAt()
	}
	res := s.db.WithContext(ctx).Model(s.model()).Where("id = ?", e.ID()).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return s.notFound
	}
	return nil
}

func (s curatedStore) nextSortOrder(ctx context.Context) (int, error) {
	var maxOrder int
	err := s.db.WithContext(ctx).Model(s.model()).
		Select("COALESCE(MAX(sort_order), 0)").
		Scan(&maxOrder).Error
	if err != nil {
		return 0, err
	}
	return maxOrder + 1, nil
}

func (s curatedStore) listCards(ctx context.Context, onlyAdminAuthors bool, p domain.Page) ([]domain.CuratedCard, int64, error) {
	type row struct {
		ID          ctype.ID
		Title       string
		Description string
		Cover       string
		CreatedAt   time.Time
	}
	var rows []row
	if err := s.db.WithContext(ctx).
		Table(s.table).
		Select("id, title, description, cover, created_at").
		Where("deleted_at IS NULL AND is_display = 1").
		Order("sort_order ASC, id ASC").
		Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	stats, err := ownerCardStats(ctx, s.db, s.owner, onlyAdminAuthors)
	if err != nil {
		return nil, 0, err
	}
	cards := make([]domain.CuratedCard, 0, len(rows))
	for _, m := range rows {
		st := stats[m.ID]
		if onlyAdminAuthors && st.ArticleCount == 0 {
			continue
		}
		cover := m.Cover
		if cover == "" {
			cover = st.Cover
		}
		cards = append(cards, domain.CuratedCard{
			ID:           m.ID,
			Title:        m.Title,
			Description:  m.Description,
			Cover:        cover,
			ArticleCount: st.ArticleCount,
			CreatedAt:    m.CreatedAt,
		})
	}
	total := int64(len(cards))
	start := min(p.Offset, len(cards))
	end := min(start+p.Limit, len(cards))
	return cards[start:end], total, nil
}

func (s curatedStore) listAdminCards(ctx context.Context) ([]domain.CuratedAdminCard, error) {
	type row struct {
		ID          ctype.ID
		Title       string
		Description string
		Cover       string
		IsDisplay   bool
		SortOrder   int
	}
	var rows []row
	if err := s.db.WithContext(ctx).
		Table(s.table).
		Select("id, title, description, cover, is_display, sort_order").
		Where("deleted_at IS NULL").
		Order("sort_order ASC, id ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	stats, err := ownerCardStats(ctx, s.db, s.owner, false)
	if err != nil {
		return nil, err
	}
	out := make([]domain.CuratedAdminCard, 0, len(rows))
	for _, m := range rows {
		st := stats[m.ID]
		out = append(out, domain.CuratedAdminCard{
			ID:            m.ID,
			Title:         m.Title,
			Description:   m.Description,
			Cover:         m.Cover,
			Displayed:     m.IsDisplay,
			ArticleCount:  st.ArticleCount,
			SortOrder:     m.SortOrder,
			FallbackCover: st.Cover,
		})
	}
	return out, nil
}

// CollectionRepo 是 collection.Repository 的 MySQL 实现。
type CollectionRepo struct {
	db    *gorm.DB
	store curatedStore
}

// NewCollectionRepo 构造仓储。
func NewCollectionRepo(db *gorm.DB) *CollectionRepo {
	return &CollectionRepo{
		db: db,
		store: curatedStore{
			db:       db,
			table:    "collection_models",
			owner:    outline.OwnerCollection,
			notFound: collection.ErrNotFound,
			model:    func() any { return &collectionRow{} },
		},
	}
}

func (r *CollectionRepo) Create(ctx context.Context, c *collection.Collection) error {
	return r.store.create(ctx, &c.CuratedEntity)
}

func (r *CollectionRepo) Update(ctx context.Context, c *collection.Collection) error {
	return r.store.update(ctx, &c.CuratedEntity)
}

func (r *CollectionRepo) Find(ctx context.Context, id collection.ID) (*collection.Collection, error) {
	var row collectionRow
	err := r.db.WithContext(ctx).Take(&row, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, collection.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return collection.Restore(collection.RestoreParams{
		ID:          row.ID,
		Title:       row.Title,
		Description: row.Description,
		Cover:       row.Cover,
		CreatorID:   row.CreatorID,
		Displayed:   row.IsDisplay,
		SortOrder:   row.SortOrder,
		Deleted:     row.DeletedAt.Valid,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}), nil
}

func (r *CollectionRepo) NextSortOrder(ctx context.Context) (int, error) {
	return r.store.nextSortOrder(ctx)
}

func (r *CollectionRepo) ListCards(ctx context.Context, onlyAdminAuthors bool, p domain.Page) ([]collection.Card, int64, error) {
	return r.store.listCards(ctx, onlyAdminAuthors, p)
}

func (r *CollectionRepo) ListAdminCards(ctx context.Context) ([]collection.AdminCard, error) {
	return r.store.listAdminCards(ctx)
}
