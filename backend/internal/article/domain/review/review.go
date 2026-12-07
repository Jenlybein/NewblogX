// Package review 是文章审核任务子域。
//
// 审核任务是一条独立记录（不是文章状态本身）：文章进审核时创建任务，
// 审核通过/拒绝/撤销时改变任务状态。这样"审核队列"可以按任务查，
// 也能保留每次提交的历史，而不是只看到文章当前状态。
package review

import (
	"context"
	"strings"
	"time"

	"myblogx/internal/apperr"
	"myblogx/internal/article/domain"
	"myblogx/internal/kernel/ctype"
)

// 子域错误。文案统一在 internal/apperr 的消息表里。
var (
	// ErrTaskNotFound 审核任务不存在。
	ErrTaskNotFound = apperr.New(apperr.CodeReviewTaskNotFound)
	// ErrTaskHandled 任务已被处理，不能重复处理。
	ErrTaskHandled = apperr.New(apperr.CodeReviewTaskHandled)
	// ErrTaskForbidden 无权处理该任务。
	ErrTaskForbidden = apperr.New(apperr.CodeReviewTaskDenied)
)

// Status 是任务状态。取值与数据库 varchar 值一致。
type Status string

const (
	// StatusPending 待处理。
	StatusPending Status = "pending"
	// StatusApproved 已通过。
	StatusApproved Status = "approved"
	// StatusRejected 已拒绝。
	StatusRejected Status = "rejected"
	// StatusCanceled 已撤销（作者改回草稿或重新提交时旧任务作废）。
	StatusCanceled Status = "canceled"
)

// Stage 是审核阶段。目前只有人工审核，保留字段是为了将来接机审。
type Stage string

// StageManual 人工审核。
const StageManual Stage = "manual"

// Source 是任务的来源，决定审核列表里的文案与筛选。
type Source string

const (
	// SourceCreate 新建文章时提交。
	SourceCreate Source = "create"
	// SourceEdit 编辑已发布/审核中的文章时自动重新提交。
	SourceEdit Source = "edit"
	// SourceResubmit 作者手动重新提交。
	SourceResubmit Source = "resubmit"
)

// Task 是审核任务。
type Task struct {
	id            uint64
	articleID     domain.ArticleID
	authorID      domain.UserID
	articleTitle  string
	authorName    string
	publishStatus domain.Status
	stage         Stage
	source        Source
	status        Status
	reason        string
	// approveNote 是管理员**放行**时的留痕（见 FormatApproveNote）。
	//
	// 与 reason 分列而不是编进 reason：reason 的语义是"驳回原因"，通过时它必须
	// 保持空（前端按"有没有原因"区分驳回与通过，历史行还靠它兜底显示）。
	// 放行备注是另一件事——管理员豁免质量闸门，是**有意越级**，事后复盘要能
	// 回答"当时多少分、放行线是多少"。两者混在一列里，前端就没法只凭数据判断
	// "这条通过有没有被越级放行"。空串表示没有留痕（系统通过 / 历史行）。
	approveNote string
	reviewedAt  *time.Time
	reviewedBy  *domain.UserID
	createdAt   time.Time
}

// NewTaskParams 是创建审核任务的输入。
type NewTaskParams struct {
	ID            ctype.ID
	ArticleID     domain.ArticleID
	AuthorID      domain.UserID
	ArticleTitle  string
	AuthorName    string
	PublishStatus domain.Status
	Source        Source
	Now           time.Time
}

// NewTask 创建待审核任务。
func NewTask(p NewTaskParams) *Task {
	return &Task{
		id:            p.ID.Uint64(),
		articleID:     p.ArticleID,
		authorID:      p.AuthorID,
		articleTitle:  p.ArticleTitle,
		authorName:    p.AuthorName,
		publishStatus: p.PublishStatus,
		stage:         StageManual,
		source:        p.Source,
		status:        StatusPending,
		createdAt:     p.Now,
	}
}

// RestoreTaskParams 是重建审核任务的输入。
type RestoreTaskParams struct {
	ID            ctype.ID
	ArticleID     domain.ArticleID
	AuthorID      domain.UserID
	ArticleTitle  string
	AuthorName    string
	PublishStatus domain.Status
	Stage         Stage
	Source        Source
	Status        Status
	Reason        string
	// ApproveNote 是放行留痕（见 FormatApproveNote）；历史行与系统通过为空串。
	ApproveNote string
	ReviewedAt  *time.Time
	ReviewedBy  *domain.UserID
	CreatedAt   time.Time
}

// RestoreTask 从持久化数据重建。
func RestoreTask(p RestoreTaskParams) *Task {
	return &Task{
		id:            p.ID.Uint64(),
		articleID:     p.ArticleID,
		authorID:      p.AuthorID,
		articleTitle:  p.ArticleTitle,
		authorName:    p.AuthorName,
		publishStatus: p.PublishStatus,
		stage:         p.Stage,
		source:        p.Source,
		status:        p.Status,
		reason:        p.Reason,
		approveNote:   p.ApproveNote,
		reviewedAt:    p.ReviewedAt,
		reviewedBy:    p.ReviewedBy,
		createdAt:     p.CreatedAt,
	}
}

// ID 返回任务 ID。
func (t *Task) ID() uint64 { return t.id }

// ArticleID 返回文章。
func (t *Task) ArticleID() domain.ArticleID { return t.articleID }

// AuthorID 返回作者。
func (t *Task) AuthorID() domain.UserID { return t.authorID }

// ArticleTitle 返回文章标题（快照）。
func (t *Task) ArticleTitle() string { return t.articleTitle }

// AuthorName 返回作者昵称快照。
func (t *Task) AuthorName() string { return t.authorName }

// Stage 返回审核阶段。
func (t *Task) Stage() Stage { return t.stage }

// Reason 返回审核意见/撤销原因（reason 列的原始内容）。
//
// 这是**落库形态**：驳回时是"枚举 + 换行 + 自由文本"（见 FormatReason），
// 历史行与撤销原因是纯文本。要给作者看的那句话走 ReasonText，
// 要拆分给管理后台看的走 ReasonCode / ReasonNote。
func (t *Task) Reason() string { return t.reason }

// ApproveNote 返回管理员放行时写下的留痕；空串表示没有（系统通过 / 历史行）。
//
// 与 Reason 分列：reason 只承载驳回原因，放行备注不能借它的位置——
// "这条是通过的"与"这条通过时管理员越级放行了"是两个独立事实。
func (t *Task) ApproveNote() string { return t.approveNote }

// ReasonCode 返回这条任务的驳回原因枚举；没有枚举（历史行 / 撤销）时为空串。
func (t *Task) ReasonCode() ReasonCode {
	code, _ := ParseReason(t.reason)
	return code
}

// ReasonNote 返回审核员补的那句自由文本；没有时为空串。
func (t *Task) ReasonNote() string {
	_, note := ParseReason(t.reason)
	return note
}

// CreatedAt 返回创建时间。
func (t *Task) CreatedAt() time.Time { return t.createdAt }

// Status 返回任务状态。
func (t *Task) Status() Status { return t.status }

// Source 返回任务来源。
func (t *Task) Source() Source { return t.source }

// PublishStatus 返回提交时的文章状态。
func (t *Task) PublishStatus() domain.Status { return t.publishStatus }

// ReviewedAt 返回审核时间。
func (t *Task) ReviewedAt() *time.Time { return t.reviewedAt }

// ReviewedBy 返回审核人。
func (t *Task) ReviewedBy() *domain.UserID { return t.reviewedBy }

// IsPending 判断是否待处理。
func (t *Task) IsPending() bool { return t.status == StatusPending }

// Approve 审核通过。
//
// note 是**放行留痕**（用 FormatApproveNote 拼出的那句固定中文），由用例层给：
// 管理员通过即豁免质量闸门，但不许静默——这一列让"当时多少分、放行线多少"
// 留在任务行上。空串表示没有可记的留痕（系统或脚本的通过路径），不是错误。
//
// reason 在这里仍保持空串（markReviewed 传 ""）：通过不是驳回，不能借 reason
// 的位置记东西，否则队列里会出现"approved 却带驳回原因"的行。
func (t *Task) Approve(reviewer domain.UserID, note string, now time.Time) error {
	if t.status != StatusPending {
		return ErrTaskHandled
	}
	t.status = StatusApproved
	t.approveNote = strings.TrimSpace(note)
	return t.markReviewed(reviewer, now, "")
}

// Reject 审核拒绝。
//
// 原因由"固定枚举 + 可选的一句自由文本"组成：枚举是给作者与统计看的一级标签，
// 自由文本是审核员想补的话。两者在这里被编码进同一个 reason 列
// （FormatReason），因为既有表不允许加列（零 DDL）。
func (t *Task) Reject(reviewer domain.UserID, code ReasonCode, note string, now time.Time) error {
	if t.status != StatusPending {
		return ErrTaskHandled
	}
	t.status = StatusRejected
	return t.markReviewed(reviewer, now, FormatReason(code, note))
}

// Cancel 撤销任务（作者改回草稿或重新提交时，旧任务作废）。
func (t *Task) Cancel(reason string, now time.Time) error {
	// 空 ID 表示"没有审核人"：作者自己撤的任务不该在 reviewed_by 上留一个假的名字。
	return t.cancel("", reason, now)
}

// CancelBy 撤销任务并记下**执行人**（管理员强制退回草稿）。
//
// 与 Cancel 的差别只有 reviewed_by 一列：作者自己改回草稿时不存在"审核人"，
// 而管理员的强制退回是一次人工处置，事后复盘必须能追到是谁做的、为什么做。
// 复用撤销语义（而不是新造一种任务状态）的理由：这条任务行不会回到待处理队列，
// 也不再需要任何人处理 —— 撤销正是这个事实的既有表达，只是把操作人补上。
func (t *Task) CancelBy(reviewer domain.UserID, reason string, now time.Time) error {
	if reviewer.IsZero() {
		return ErrTaskForbidden
	}
	return t.cancel(reviewer, reason, now)
}

// cancel 是撤销的唯一实现：reviewer 为零表示"作者自己撤的"，不写 reviewed_by。
func (t *Task) cancel(reviewer domain.UserID, reason string, now time.Time) error {
	if t.status != StatusPending {
		return ErrTaskHandled
	}
	t.status = StatusCanceled
	t.reason = reason
	at := now
	t.reviewedAt = &at
	if !reviewer.IsZero() {
		by := reviewer
		t.reviewedBy = &by
	}
	return nil
}

func (t *Task) markReviewed(reviewer domain.UserID, now time.Time, reason string) error {
	if reviewer.IsZero() {
		return ErrTaskForbidden
	}
	at := now
	by := reviewer
	t.reviewedAt = &at
	t.reviewedBy = &by
	t.reason = reason
	return nil
}

// Repository 是审核任务的持久化契约。
type Repository interface {
	// Save 新建任务。
	Save(ctx context.Context, t *Task) error
	// Update 保存任务状态变更。
	Update(ctx context.Context, t *Task) error
	// Find 读取任务。
	Find(ctx context.Context, id uint64) (*Task, error)
	// ListPendingByArticle 取某文章当前待处理的任务。
	ListPendingByArticle(ctx context.Context, articleID domain.ArticleID) ([]*Task, error)
	// ListPendingByArticleForUpdate 在写事务内以加锁当前读（SELECT ... FOR UPDATE）取待处理任务，
	// 防止 InnoDB REPEATABLE READ 快照读写偏斜产生重复待审任务（INV-PUB-007）。
	ListPendingByArticleForUpdate(ctx context.Context, articleID domain.ArticleID) ([]*Task, error)
	// LatestRejectedByArticle 取某文章最近一条已拒绝的审核任务；不存在返回 (nil, nil)。
	LatestRejectedByArticle(ctx context.Context, articleID domain.ArticleID) (*Task, error)
	// List 分页列出任务（status 为空表示全部）。
	List(ctx context.Context, status *Status, offset, limit int) ([]*Task, int64, error)
	// ListAll 列出满足状态的全部任务。
	//
	// 只给"按风险排序"用：风险由词表与评分实时算出、不在库里，SQL 层排不了，
	// 所以必须先取整个筛选范围再在用例层排序。审核队列是人工处理的（规模受
	// 审核员吞吐约束），这里不设上限；若将来队列量级变化，应先做风险快照，
	// 而不是在这条只读路径上加截断。
	ListAll(ctx context.Context, status *Status) ([]*Task, error)
}
