package domain

import (
	"strings"
	"time"

	"myblogx/internal/kernel/ctype"
)

// CuratedMaxTitleLen 与 CuratedMaxDescriptionLen 是合集 / 项目共用的卡片长度上限。
const (
	CuratedMaxTitleLen       = 128
	CuratedMaxDescriptionLen = 512
)

// CuratedNewParams 是创建合集 / 项目的共用输入。
type CuratedNewParams struct {
	ID          ctype.ID
	Title       string
	Description string
	Cover       string
	CreatorID   UserID
	Displayed   bool
	SortOrder   int
	Now         time.Time
}

// CuratedRestoreParams 是从存储重建合集 / 项目的共用输入。
type CuratedRestoreParams struct {
	ID          ctype.ID
	Title       string
	Description string
	Cover       string
	CreatorID   UserID
	Displayed   bool
	SortOrder   int
	Deleted     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// CuratedEntity 是合集与项目共用的私有状态与基础访问/修改方法。
type CuratedEntity struct {
	id          ctype.ID
	title       string
	description string
	cover       string
	creatorID   UserID
	displayed   bool
	sortOrder   int
	deleted     bool
	createdAt   time.Time
	updatedAt   time.Time
}

// NewCuratedEntity 校验标题后构造编排实体。
func NewCuratedEntity(p CuratedNewParams, maxTitle int, errReq, errLong error) (CuratedEntity, error) {
	title, err := ValidateTitle(p.Title, maxTitle, errReq, errLong)
	if err != nil {
		return CuratedEntity{}, err
	}
	return CuratedEntity{
		id:          p.ID,
		title:       title,
		description: p.Description,
		cover:       p.Cover,
		creatorID:   p.CreatorID,
		displayed:   p.Displayed,
		sortOrder:   p.SortOrder,
		createdAt:   p.Now,
		updatedAt:   p.Now,
	}, nil
}

// RestoreCuratedEntity 从持久化数据重建编排实体（不做校验）。
func RestoreCuratedEntity(p CuratedRestoreParams) CuratedEntity {
	return CuratedEntity{
		id:          p.ID,
		title:       p.Title,
		description: p.Description,
		cover:       p.Cover,
		creatorID:   p.CreatorID,
		displayed:   p.Displayed,
		sortOrder:   p.SortOrder,
		deleted:     p.Deleted,
		createdAt:   p.CreatedAt,
		updatedAt:   p.UpdatedAt,
	}
}

func (e *CuratedEntity) ID() ctype.ID         { return e.id }
func (e *CuratedEntity) Title() string        { return e.title }
func (e *CuratedEntity) Description() string  { return e.description }
func (e *CuratedEntity) Cover() string        { return e.cover }
func (e *CuratedEntity) CreatorID() UserID    { return e.creatorID }
func (e *CuratedEntity) Displayed() bool      { return e.displayed }
func (e *CuratedEntity) SortOrder() int       { return e.sortOrder }
func (e *CuratedEntity) Deleted() bool        { return e.deleted }
func (e *CuratedEntity) CreatedAt() time.Time { return e.createdAt }
func (e *CuratedEntity) UpdatedAt() time.Time { return e.updatedAt }

// RetitleWith 使用实体各自的错误码校验并修改标题。
func (e *CuratedEntity) RetitleWith(title string, now time.Time, maxTitle int, errReq, errLong error) error {
	trimmed, err := ValidateTitle(title, maxTitle, errReq, errLong)
	if err != nil {
		return err
	}
	e.title = trimmed
	e.updatedAt = now
	return nil
}

func (e *CuratedEntity) SetDescription(description string, now time.Time) {
	e.description = description
	e.updatedAt = now
}

func (e *CuratedEntity) SetCover(cover string, now time.Time) {
	e.cover = cover
	e.updatedAt = now
}

func (e *CuratedEntity) SetDisplay(displayed bool, now time.Time) {
	e.displayed = displayed
	e.updatedAt = now
}

func (e *CuratedEntity) SetSortOrder(order int, now time.Time) {
	e.sortOrder = order
	e.updatedAt = now
}

func (e *CuratedEntity) SoftDelete(now time.Time) {
	e.deleted = true
	e.updatedAt = now
}

// CuratedCard 是读者站合集 / 项目列表页的卡片读模型。
type CuratedCard struct {
	ID           ctype.ID
	Title        string
	Description  string
	Cover        string
	ArticleCount int
	CreatedAt    time.Time
}

// CuratedAdminCard 是后台合集 / 项目列表行读模型（含未展示与回退封面）。
type CuratedAdminCard struct {
	ID            ctype.ID
	Title         string
	Description   string
	Cover         string
	Displayed     bool
	ArticleCount  int
	SortOrder     int
	FallbackCover string
}

// ValidateTitle 去除首尾空白并校验非空与字符数上限。
func ValidateTitle(raw string, maxLen int, errRequired, errTooLong error) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errRequired
	}
	if len([]rune(trimmed)) > maxLen {
		return "", errTooLong
	}
	return trimmed, nil
}

// CheckPermutation 校验 next 是否为 current 的一个排列（缺、多、重均返回 errMismatch）。
func CheckPermutation[T comparable](current, next []T, errMismatch error) error {
	if len(next) != len(current) {
		return errMismatch
	}
	want := make(map[T]struct{}, len(current))
	for _, id := range current {
		want[id] = struct{}{}
	}
	seen := make(map[T]struct{}, len(next))
	for _, id := range next {
		if _, ok := want[id]; !ok {
			return errMismatch
		}
		if _, dup := seen[id]; dup {
			return errMismatch
		}
		seen[id] = struct{}{}
	}
	return nil
}
