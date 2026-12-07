// Package project 是「项目」子域：与合集并列的独立编排实体（主表 project_models，ADR-0019）。
package project

import (
	"context"
	"time"

	"myblogx/internal/apperr"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/outline"
	"myblogx/internal/kernel/ctype"
)

// ID 是项目标识。
type ID = ctype.ID

const (
	MaxTitleLen       = domain.CuratedMaxTitleLen
	MaxDescriptionLen = domain.CuratedMaxDescriptionLen
)

// 领域错误（文案在 internal/apperr）。
var (
	ErrTitleRequired = apperr.New(apperr.CodeProjectTitleRequired)
	ErrTitleTooLong  = apperr.New(apperr.CodeProjectTitleTooLong)
	ErrNotFound      = apperr.New(apperr.CodeProjectNotFound)
	ErrOrderMismatch = apperr.New(apperr.CodeProjectOrderMismatch)
)

// Project 是项目聚合根。
type Project struct {
	domain.CuratedEntity
}

type (
	NewParams     = domain.CuratedNewParams
	RestoreParams = domain.CuratedRestoreParams
	Card          = domain.CuratedCard
	AdminCard     = domain.CuratedAdminCard
)

// New 创建一个项目聚合。
func New(p NewParams) (*Project, error) {
	base, err := domain.NewCuratedEntity(p, MaxTitleLen, ErrTitleRequired, ErrTitleTooLong)
	if err != nil {
		return nil, err
	}
	return &Project{CuratedEntity: base}, nil
}

// Restore 从持久化数据重建聚合（不做校验）。
func Restore(p RestoreParams) *Project {
	return &Project{CuratedEntity: domain.RestoreCuratedEntity(p)}
}

// Retitle 改标题，走与创建同一条不变量。
func (p *Project) Retitle(title string, now time.Time) error {
	return p.RetitleWith(title, now, MaxTitleLen, ErrTitleRequired, ErrTitleTooLong)
}

// CheckSortOrder 校验"项目之间全量顺序替换"的输入是否为 current 的排列。
func CheckSortOrder(current, next []ID) error {
	return domain.CheckPermutation(current, next, ErrOrderMismatch)
}

// Detail 是项目详情：项目本身 + 嵌套目录树。
type Detail struct {
	Project      *Project
	Tree         []outline.ViewNode
	ArticleCount int
	Cover        string
}

// Repository 是项目的持久化契约（只碰 project_models；目录树由 outline.Repository 承载）。
type Repository interface {
	Create(ctx context.Context, p *Project) error
	Update(ctx context.Context, p *Project) error
	Find(ctx context.Context, id ID) (*Project, error)
	ListCards(ctx context.Context, onlyAdminAuthors bool, p domain.Page) ([]Card, int64, error)
	ListAdminCards(ctx context.Context) ([]AdminCard, error)
	ListIDs(ctx context.Context) ([]ID, error)
	UpdateSortOrders(ctx context.Context, ids []ID) error
	NextSortOrder(ctx context.Context) (int, error)
}
