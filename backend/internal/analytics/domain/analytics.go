// Package domain 是统计模块的领域类型与端口。
package domain

import (
	"context"
	"errors"
	"myblogx/internal/kernel/ctype"
	"time"
)

// ErrDeadLetterNotFound 表示按主键查不到对应死信记录。
var ErrDeadLetterNotFound = errors.New("deadletter: not found")

// FlowPoint 是某一天的访问量。
type FlowPoint struct {
	Date  string
	Count int
}

// FlowCounter 读站点访问量。
//
// 访问量存在 Redis（按天计数），属于平台缓存能力，这里只声明需要什么。
type FlowCounter interface {
	// Current 返回今天截至目前的总访问量。
	Current() int
	// Recent 返回最近 days 天的访问量，按日期升序。
	Recent(days int) []FlowPoint
}

// Summary 是站点汇总数字。
type Summary struct {
	UserCount    int64
	ArticleCount int64
	MessageCount int64
	CommentCount int64
	NewSignCount int64
}

// StatsRepository 是统计所需的 MySQL 只读查询。
type StatsRepository interface {
	// Summary 统计用户/文章/私信/评论总数，以及 since 之后的新注册数。
	Summary(ctx context.Context, since time.Time) (Summary, error)
	// PublishedCountBetween 统计 [start, end) 内发布且已发布的文章数。
	PublishedCountBetween(ctx context.Context, start, end time.Time) (int, error)
	// SignupsByDay 统计 [start, end) 内每天的注册数，key 是 YYYY-MM-DD。
	SignupsByDay(ctx context.Context, start, end time.Time) (map[string]int, error)
}

// DeadLetter 是一条死信记录。
type DeadLetter struct {
	ID          ctype.ID
	Stream      string
	CdcJobID    string
	SourceTable string
	Action      string
	TargetKey   string
	PayloadJSON string
	RetryCount  int
	Status      string
	ErrorCode   string
	ErrorMsg    string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// DeadLetterQuery 是死信检索条件。
type DeadLetterQuery struct {
	Key            string
	Stream         string
	Status         string
	SourceTable    string
	Action         string
	ErrorCode      string
	StartAt        *time.Time
	EndAt          *time.Time
	CdcJobID       string
	CdcJobIDPrefix bool
	CdcJobIDs      []string
	Limit          int
	Offset         int
}

// DeadLetterReader 查死信队列，并允许管理员删掉"没法处理"的那几条。
type DeadLetterReader interface {
	Query(ctx context.Context, q DeadLetterQuery) ([]DeadLetter, error)
	Count(ctx context.Context, q DeadLetterQuery) (int64, error)
	Get(ctx context.Context, id ctype.ID) (*DeadLetter, error)
	// Delete 物理删除若干条死信，返回真正删掉的行数。
	//
	// 这张表没有 deleted_at（死信是事件快照，只做保留期清理），所以只能真删。
	// 删掉之后不会再被重投，但 outbox 的 dead 行不受影响：relay 只取 pending /
	// 到期的行，永远不会回收 dead，因此删除死信不会让任何消息被重新投递。
	Delete(ctx context.Context, ids []ctype.ID) (int64, error)
}

// DeadLetterReplayResult 是一条死信的重投结果。
//
// 词表与回放日志（replay_event_logs 的 result 列）一致：success / failed / skipped / unsupported。
type DeadLetterReplayResult struct {
	ID      ctype.ID
	Stream  string
	Status  string
	Result  string
	Message string
}

// DeadLetterReplayer 把死信重投一次。
//
// 由平台层的 dlq.Service 实现：这里只声明"能重投、能报出支持哪些流"，
// 具体怎么重投（ES bulk / 退回发件箱）属于基础设施，不进统计模块的领域。
type DeadLetterReplayer interface {
	SupportedStreams() []string
	Replay(ctx context.Context, ids []ctype.ID) ([]DeadLetterReplayResult, error)
}
