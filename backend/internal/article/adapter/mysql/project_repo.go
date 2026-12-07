package mysql

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/outline"
	"myblogx/internal/article/domain/project"
	"myblogx/internal/kernel/ctype"
)

// ProjectRepo 是 project.Repository 的 MySQL 实现（读者侧公开读 + 管理端读写）。
type ProjectRepo struct {
	db    *gorm.DB
	store curatedStore
}

// NewProjectRepo 构造仓储。
func NewProjectRepo(db *gorm.DB) *ProjectRepo {
	return &ProjectRepo{
		db: db,
		store: curatedStore{
			db:       db,
			table:    "project_models",
			owner:    outline.OwnerProject,
			notFound: project.ErrNotFound,
			model:    func() any { return &projectRow{} },
		},
	}
}

func (r *ProjectRepo) Create(ctx context.Context, p *project.Project) error {
	return r.store.create(ctx, &p.CuratedEntity)
}

func (r *ProjectRepo) Update(ctx context.Context, p *project.Project) error {
	return r.store.update(ctx, &p.CuratedEntity)
}

func (r *ProjectRepo) NextSortOrder(ctx context.Context) (int, error) {
	return r.store.nextSortOrder(ctx)
}

func (r *ProjectRepo) Find(ctx context.Context, id project.ID) (*project.Project, error) {
	var row projectRow
	err := r.db.WithContext(ctx).Take(&row, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, project.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return project.Restore(project.RestoreParams{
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

func (r *ProjectRepo) ListAdminCards(ctx context.Context) ([]project.AdminCard, error) {
	return r.store.listAdminCards(ctx)
}

func (r *ProjectRepo) ListIDs(ctx context.Context) ([]project.ID, error) {
	var out []ctype.ID
	if err := r.db.WithContext(ctx).Model(&projectRow{}).
		Order("sort_order ASC, id ASC").
		Pluck("id", &out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ProjectRepo) UpdateSortOrders(ctx context.Context, ids []project.ID) error {
	db := r.db.WithContext(ctx)
	for i, id := range ids {
		if err := db.Model(&projectRow{}).
			Where("id = ?", id).
			Update("sort_order", i+1).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *ProjectRepo) ListCards(ctx context.Context, onlyAdminAuthors bool, p domain.Page) ([]project.Card, int64, error) {
	return r.store.listCards(ctx, onlyAdminAuthors, p)
}
