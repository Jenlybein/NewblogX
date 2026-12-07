// Package collection 是「合集」子域：管理员编排的一组有层次的文章（主表 collection_models，ADR-0019）。
package collection

import (
	"context"
	"time"

	"myblogx/internal/apperr"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/outline"
	"myblogx/internal/kernel/ctype"
)

// ID 是合集标识。
type ID = ctype.ID

const (
	MaxTitleLen       = domain.CuratedMaxTitleLen
	MaxDescriptionLen = domain.CuratedMaxDescriptionLen
)

// 领域错误（文案在 internal/apperr）。
var (
	ErrTitleRequired = apperr.New(apperr.CodeCollectionTitleRequired)
	ErrTitleTooLong  = apperr.New(apperr.CodeCollectionTitleTooLong)
	ErrNotFound      = apperr.New(apperr.CodeCollectionNotFound)
)

// Collection 是合集聚合根。
type Collection struct {
	domain.CuratedEntity
}

type (
	NewParams     = domain.CuratedNewParams
	RestoreParams = domain.CuratedRestoreParams
	Card          = domain.CuratedCard
	AdminCard     = domain.CuratedAdminCard
)

// New 创建一个合集聚合。
func New(p NewParams) (*Collection, error) {
	base, err := domain.NewCuratedEntity(p, MaxTitleLen, ErrTitleRequired, ErrTitleTooLong)
	if err != nil {
		return nil, err
	}
	return &Collection{CuratedEntity: base}, nil
}

// Restore 从持久化数据重建聚合（不做校验）。
func Restore(p RestoreParams) *Collection {
	return &Collection{CuratedEntity: domain.RestoreCuratedEntity(p)}
}

// Retitle 改标题，走与创建同一条不变量。
func (c *Collection) Retitle(title string, now time.Time) error {
	return c.RetitleWith(title, now, MaxTitleLen, ErrTitleRequired, ErrTitleTooLong)
}

// Detail 是合集详情：合集本身 + 公开文章目录树。
type Detail struct {
	Collection   *Collection
	Tree         []outline.ViewNode
	ArticleCount int
	Cover        string
}

// Repository 是合集的持久化契约（只碰 collection_models；目录树由 outline.Repository 承载）。
type Repository interface {
	Create(ctx context.Context, c *Collection) error
	Update(ctx context.Context, c *Collection) error
	Find(ctx context.Context, id ID) (*Collection, error)
	ListCards(ctx context.Context, onlyAdminAuthors bool, p domain.Page) ([]Card, int64, error)
	ListAdminCards(ctx context.Context) ([]AdminCard, error)
	NextSortOrder(ctx context.Context) (int, error)
}
