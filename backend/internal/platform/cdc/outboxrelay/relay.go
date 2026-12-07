// Package outboxrelay 投递事务型发件箱（outbox_event_models）里的事件。
//
// 职责边界：
//   - 写侧（article）只负责在业务事务里 INSERT 一条 pending 事件行，不做任何分发；
//   - 本包负责把 pending 事件投递给订阅者。
//
// 这样"业务提交"与"副作用"解耦，换来三个性质：
//   - 进程崩溃不会丢事件（事件已随业务一起落库）；
//   - 下游失败可以重试，重试耗尽进死信队列；
//   - 下游不再与业务强耦合（不再是"通知发不出去就回滚整篇文章发布"）。
//
// 两条摄入路径：
//  1. CDC（低延迟）：river 订阅 outbox 表的 binlog INSERT，调 EnqueueID 入队；
//  2. 补偿扫描（兜底）：本包周期性扫描 pending/failed 且到点的行。
//     有它在，即使 canal/river 没启用，事件照样能投递出去。
//
// 幂等：投递语义是 at-least-once（崩溃重放、扫描重复命中、binlog 重放
// 都可能让同一条事件被投递多次），所以订阅者必须幂等。
// 中继侧另外用"原子领取"（条件 UPDATE）保证同一时刻只有一个 worker
// 能领到某一行，避免并发下的重复处理。
package outboxrelay

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/safego"
)

// maxQueuedPayloadBytes 限制 Sweep 预取行随队列缓存的最大 payload 字节数：
// 1024 条队列上限下最多占 8MiB（适配 3.6G 单机内存预算），超大载荷自动退回按 ID 回查。
const maxQueuedPayloadBytes = 8 << 10

// claimableWaitingStatuses 为包级只读切片，避免每次 claim 重复分配。
var claimableWaitingStatuses = []string{OutboxStatusPending, OutboxStatusFailed}

// Event 是一条待投递事件（落库形态）。
type Event struct {
	ID            ctype.ID
	EventName     string
	AggregateType string
	AggregateID   ctype.ID
	Payload       string
	// Attempts 本次是第几次尝试（从 1 开始）。
	Attempts int
}

// Subscriber 处理一种事件。
//
// 必须幂等：中继是 at-least-once，同一条事件可能被投递多次。
// 返回 error 表示失败，会按退避重试，耗尽后进死信队列。
type Subscriber func(ctx context.Context, e Event) error

// Options 是中继参数；零值由 withDefaults 兜底，便于调用方只写关心的项。
type Options struct {
	// Workers 并发投递的 worker 数。
	Workers int
	// QueueSize 有界队列容量：满了就丢弃入队（靠补偿扫描捞回），
	// 避免下游变慢时把内存撑爆或把 canal 事件循环堵死。
	QueueSize int
	// MaxAttempts 最大尝试次数，超过即标记 dead 并写死信。
	MaxAttempts int
	// BackoffMS 退避基数（毫秒）；第 n 次失败后等待 BackoffMS*n。
	BackoffMS int
	// SweepInterval 补偿扫描间隔。
	SweepInterval time.Duration
	// SweepLimit 单次扫描最多取多少条。
	SweepLimit int
	// LeaseDuration 处理租约时长。
	//
	// worker 领取后状态变成 processing；若它在 markDone 之前崩溃，
	// 这行会一直卡在 processing。租约到期后补偿扫描会把这些行重新捞回，
	// 否则崩溃一次就永久丢一条事件。
	LeaseDuration time.Duration

	// RetentionDone 已完成（done）事件行保留时长，超期物理删除。
	//
	// done 的行已经投递过了，再留着没有投递价值，只占磁盘。
	// 不清理的话，每篇文章的创建/发布/点赞/收藏都会沉淀一行，长期只增不减。
	RetentionDone time.Duration
	// RetentionDead 死信（dead）事件行保留时长，通常比 done 长，便于事后排查。
	//
	// 死信在标记 dead 时已经同时写入 cdc_dead_letter_models，
	// 所以这里过期后物理删除是安全的：证据还在死信表里。
	RetentionDead time.Duration
	// CleanupInterval 保留期清理的检查间隔。
	CleanupInterval time.Duration
	// CleanupLimit 单批删除行数上限。
	//
	// 为什么要分批：一次 DELETE 几十万行会长时间持锁、把 undo log 撑爆。
	// 分批删能把每批的影响控制在可控范围。
	CleanupLimit int

	// SkipEventNames 是本进程**不领取**的事件名。
	//
	// 用于"下游依赖本进程内存状态"的事件：例如私信的 WS 通知只有持有连接池的
	// API 进程能推。其他角色的中继若领取了它，订阅者找不到连接池只能返回成功，
	// 事件被标记 done，通知就永久丢了。跳过的事件行保持 pending，
	// 由真正能处理它的进程在下一轮扫描/CDC 里领取。
	SkipEventNames []string
}

func (o Options) withDefaults() Options {
	if o.Workers <= 0 {
		o.Workers = 2
	}
	if o.QueueSize <= 0 {
		o.QueueSize = 1024
	}
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 5
	}
	if o.BackoffMS <= 0 {
		o.BackoffMS = 1000
	}
	if o.SweepInterval <= 0 {
		o.SweepInterval = 5 * time.Second
	}
	if o.SweepLimit <= 0 {
		o.SweepLimit = 100
	}
	if o.LeaseDuration <= 0 {
		o.LeaseDuration = 2 * time.Minute
	}
	if o.RetentionDone <= 0 {
		o.RetentionDone = 7 * 24 * time.Hour
	}
	if o.RetentionDead <= 0 {
		o.RetentionDead = 30 * 24 * time.Hour
	}
	if o.CleanupInterval <= 0 {
		o.CleanupInterval = time.Hour
	}
	if o.CleanupLimit <= 0 {
		o.CleanupLimit = 1000
	}
	return o
}

// claimable 拼出"这一行现在可以被领走吗"的查询条件。
//
// 两种可领取情形：
//   - pending/failed 且 available_at 已到（正常首次投递、或失败后退避结束）；
//   - processing 且租约已过期（领取它的 worker 崩溃了，需要补偿）。
func (r *Relay) claimable(q *gorm.DB, now time.Time) *gorm.DB {
	if len(r.opts.SkipEventNames) > 0 {
		q = q.Where("event_name NOT IN ?", r.opts.SkipEventNames)
	}
	return q.Where(
		"((status IN ? AND available_at <= ?) OR (status = ? AND updated_at <= ?))",
		claimableWaitingStatuses,
		now,
		OutboxStatusProcessing,
		now.Add(-r.opts.LeaseDuration),
	)
}

type queueItem struct {
	id  ctype.ID
	row *outboxRow
}

// Relay 投递 outbox 事件。
type Relay struct {
	db      *gorm.DB
	log     *logrus.Logger
	opts    Options
	skipSet map[string]struct{}

	mu   sync.RWMutex
	subs map[string][]Subscriber

	queue     chan queueItem
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	startOnce sync.Once
}

// New 构造中继。db 为 nil 时中继退化为空转（不投递）。
func New(db *gorm.DB, log *logrus.Logger, opts Options) *Relay {
	opts = opts.withDefaults()
	ctx, cancel := context.WithCancel(context.Background())

	var skipSet map[string]struct{}
	if len(opts.SkipEventNames) > 0 {
		skipSet = make(map[string]struct{}, len(opts.SkipEventNames))
		for _, name := range opts.SkipEventNames {
			skipSet[name] = struct{}{}
		}
	}

	return &Relay{
		db:      db,
		log:     log,
		opts:    opts,
		skipSet: skipSet,
		subs:    make(map[string][]Subscriber),
		queue:   make(chan queueItem, opts.QueueSize),
		ctx:     ctx,
		cancel:  cancel,
	}
}

// On 注册某事件名的订阅者。nil 订阅者被忽略。
// 使用写时复制替换切片，使热路径 subscribers(name) 读锁下零分配直接返回只读切片。
func (r *Relay) On(name string, s Subscriber) *Relay {
	if r == nil || s == nil {
		return r
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.subs[name]
	next := make([]Subscriber, len(prev)+1)
	copy(next, prev)
	next[len(prev)] = s
	r.subs[name] = next
	return r
}

func (r *Relay) subscribers(name string) []Subscriber {
	r.mu.RLock()
	subs := r.subs[name]
	r.mu.RUnlock()
	return subs
}

// EnqueueID 把一个事件 ID 放进队列（CDC 路径）。
//
// 队列满时**丢弃**并返回 false：绝不能阻塞 canal 的事件循环。
// 丢掉不影响正确性——补偿扫描下一轮会把这行重新捞回来。
func (r *Relay) EnqueueID(id ctype.ID) bool {
	return r.enqueue(queueItem{id: id})
}

func (r *Relay) enqueue(item queueItem) bool {
	if r == nil {
		return false
	}
	select {
	case r.queue <- item:
		return true
	default:
		return false
	}
}

// Run 启动 worker 与补偿扫描（非阻塞）。可重复调用，只有第一次生效。
func (r *Relay) Run() {
	if r == nil || r.db == nil {
		return
	}
	r.startOnce.Do(func() {
		// 后台协程一律走 safego：裸 go 一旦 panic 会直接终止进程
		// （gin 的 Recovery 管不到后台任务）。archcheck R7 会拦裸 go。
		handler := r.panicHandler()
		for i := 0; i < r.opts.Workers; i++ {
			r.wg.Add(1)
			safego.Go(handler, r.worker)
		}
		r.wg.Add(1)
		safego.Go(handler, r.sweepLoop)
		r.wg.Add(1)
		safego.Go(handler, r.cleanupLoop)
	})
}

// Close 停止中继并等待在途投递结束。
func (r *Relay) Close() {
	if r == nil {
		return
	}
	r.cancel()
	r.wg.Wait()
}

// panicHandler 把后台协程的 panic 记进日志，而不是让进程退出。
func (r *Relay) panicHandler() safego.PanicHandler {
	return func(recovered any, stack []byte) {
		if r.log == nil {
			return
		}
		r.log.Errorf("outbox 中继协程 panic: %v\n%s", recovered, stack)
	}
}

func (r *Relay) worker() {
	defer r.wg.Done()
	for {
		select {
		case item := <-r.queue:
			if err := r.dispatchItem(r.ctx, item); err != nil && r.log != nil {
				r.log.Errorf("outbox 投递失败: id=%s 错误=%v", item.id, err)
			}
		case <-r.ctx.Done():
			return
		}
	}
}

func (r *Relay) sweepLoop() {
	defer r.wg.Done()
	ticker := time.NewTicker(r.opts.SweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			n, err := r.Sweep(r.ctx)
			if err != nil {
				if r.log != nil {
					r.log.Errorf("outbox 补偿扫描失败: %v", err)
				}
				continue
			}
			if n > 0 && r.log != nil {
				r.log.Debugf("outbox 补偿扫描入队 %d 条", n)
			}
		case <-r.ctx.Done():
			return
		}
	}
}

func (r *Relay) isSkippedEvent(name string) bool {
	if len(r.skipSet) == 0 {
		return false
	}
	_, ok := r.skipSet[name]
	return ok
}

func (r *Relay) applySkipFilter(q *gorm.DB) *gorm.DB {
	if len(r.opts.SkipEventNames) > 0 {
		return q.Where("event_name NOT IN ?", r.opts.SkipEventNames)
	}
	return q
}

// reapExhausted 把已耗尽重试且不再处于有效租约的行（末次尝试崩溃的 processing
// 或历史遗留的 exhausted failed）原子转入 dead 并写入 cdc_dead_letter（INV-OUTBOX-003）。
//
// 拆为两条复合索引友好查询（idx_outbox_status_updated + status），消除 OR 导致的全表扫。
func (r *Relay) reapExhausted(ctx context.Context) error {
	cutoff := time.Now().Add(-r.opts.LeaseDuration)
	limit := r.opts.SweepLimit
	db := r.db.WithContext(ctx)

	var expiredProc []outboxRow
	q1 := r.applySkipFilter(db.Model(&outboxRow{}).
		Where("status = ? AND updated_at <= ? AND attempts >= ?", OutboxStatusProcessing, cutoff, r.opts.MaxAttempts))
	if err := q1.Order("updated_at asc, id asc").Limit(limit).Find(&expiredProc).Error; err != nil {
		return err
	}
	for _, row := range expiredProc {
		if err := r.reapExhaustedRow(ctx, row, cutoff); err != nil {
			return err
		}
	}

	remain := limit - len(expiredProc)
	if remain <= 0 {
		return nil
	}

	var exhaustedFailed []outboxRow
	q2 := r.applySkipFilter(db.Model(&outboxRow{}).
		Where("status = ? AND attempts >= ?", OutboxStatusFailed, r.opts.MaxAttempts))
	if err := q2.Order("id asc").Limit(remain).Find(&exhaustedFailed).Error; err != nil {
		return err
	}
	for _, row := range exhaustedFailed {
		if err := r.reapExhaustedRow(ctx, row, cutoff); err != nil {
			return err
		}
	}
	return nil
}

func (r *Relay) reapExhaustedRow(ctx context.Context, row outboxRow, cutoff time.Time) error {
	if row.Attempts < r.opts.MaxAttempts || r.isSkippedEvent(row.EventName) {
		return nil
	}
	if row.Status != OutboxStatusFailed && !(row.Status == OutboxStatusProcessing && !row.UpdatedAt.After(cutoff)) {
		return nil
	}
	msg := row.LastError
	if msg == "" {
		msg = "outbox lease expired on final attempt"
	}
	msg = truncate(msg, 500)
	now := time.Now().Truncate(time.Millisecond)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&outboxRow{}).
			Where("id = ? AND status = ? AND attempts = ?", row.ID, row.Status, row.Attempts)
		if row.Status == OutboxStatusProcessing {
			q = q.Where("updated_at <= ?", cutoff)
		}
		res := q.Updates(map[string]any{
			"status":     OutboxStatusDead,
			"last_error": msg,
			"updated_at": now,
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		return r.saveDeadLetterTx(tx, row, row.Attempts, msg)
	})
}

// Sweep 扫描"可领取"的事件并入队（补偿路径），返回入队条数。
//
// 可领取 = 状态 pending/failed 且 available_at 已到，或 processing 且租约已过期，且未耗尽重试。
// 优化：
//  1. 拆分 OR 为三条复合索引范围扫描（idx_outbox_status_available / idx_outbox_status_updated）；
//  2. 直接预取受控体积的 outboxRow 入队，worker 跳过初始 SELECT Take（3→2 次 SQL 往返），
//     同时保持 claim() 的 (attempts, status, available_at/updated_at) CAS 围栏不变量。
func (r *Relay) Sweep(ctx context.Context) (int, error) {
	if r == nil || r.db == nil {
		return 0, nil
	}
	if err := r.reapExhausted(ctx); err != nil {
		return 0, err
	}

	now := time.Now()
	leaseCutoff := now.Add(-r.opts.LeaseDuration)
	limit := r.opts.SweepLimit
	db := r.db.WithContext(ctx)

	rows := make([]outboxRow, 0, min(limit, 32))
	var seen map[ctype.ID]struct{}
	appendUnique := func(batch []outboxRow) {
		if len(batch) == 0 {
			return
		}
		if len(rows) == 0 {
			rows = append(rows, batch...)
			return
		}
		if seen == nil {
			seen = make(map[ctype.ID]struct{}, len(rows)+len(batch))
			for i := range rows {
				seen[rows[i].ID] = struct{}{}
			}
		}
		for i := range batch {
			if _, dup := seen[batch[i].ID]; dup {
				continue
			}
			seen[batch[i].ID] = struct{}{}
			rows = append(rows, batch[i])
		}
	}

	// 1) pending & 到点：命中 idx_outbox_status_available (status, available_at, id)
	var pendingRows []outboxRow
	qPending := r.applySkipFilter(db.Model(&outboxRow{}).
		Where("status = ? AND available_at <= ? AND attempts < ?", OutboxStatusPending, now, r.opts.MaxAttempts))
	if err := qPending.Order("available_at asc, id asc").Limit(limit).Find(&pendingRows).Error; err != nil {
		return 0, err
	}
	appendUnique(pendingRows)

	// 2) failed & 退避结束：命中 idx_outbox_status_available (status, available_at, id)
	if remain := limit - len(rows); remain > 0 {
		var failedRows []outboxRow
		qFailed := r.applySkipFilter(db.Model(&outboxRow{}).
			Where("status = ? AND available_at <= ? AND attempts < ?", OutboxStatusFailed, now, r.opts.MaxAttempts))
		if err := qFailed.Order("available_at asc, id asc").Limit(remain).Find(&failedRows).Error; err != nil {
			return 0, err
		}
		appendUnique(failedRows)
	}

	// 3) processing & 租约过期：命中 idx_outbox_status_updated (status, updated_at, id)
	if remain := limit - len(rows); remain > 0 {
		var expiredRows []outboxRow
		qExpired := r.applySkipFilter(db.Model(&outboxRow{}).
			Where("status = ? AND updated_at <= ? AND attempts < ?", OutboxStatusProcessing, leaseCutoff, r.opts.MaxAttempts))
		if err := qExpired.Order("updated_at asc, id asc").Limit(remain).Find(&expiredRows).Error; err != nil {
			return 0, err
		}
		appendUnique(expiredRows)
	}

	enqueued := 0
	for i := range rows {
		item := queueItem{id: rows[i].ID}
		if len(rows[i].Payload) <= maxQueuedPayloadBytes {
			rowCopy := rows[i]
			item.row = &rowCopy
		}
		if !r.enqueue(item) {
			break // 队列满了，剩下的等下一轮
		}
		enqueued++
	}
	return enqueued, nil
}

// cleanupLoop 周期性删除超过保留期的已终结事件行。
func (r *Relay) cleanupLoop() {
	defer r.wg.Done()
	ticker := time.NewTicker(r.opts.CleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			n, err := r.Cleanup(r.ctx)
			if err != nil {
				if r.log != nil {
					r.log.Errorf("outbox 保留期清理失败: %v", err)
				}
				continue
			}
			if n > 0 && r.log != nil {
				r.log.Infof("outbox 保留期清理删除 %d 条已终结事件", n)
			}
		case <-r.ctx.Done():
			return
		}
	}
}

// maxCleanupBatches 单轮清理最多删多少批。
//
// 首次上线时表里可能已有存量，一轮删太久会拖慢停机；
// 删不完的留给下一轮，反正清理是幂等的。
const maxCleanupBatches = 20

// Cleanup 删除超过保留期的已终结事件行（done / dead），返回删除条数。
//
// 只删 done 与 dead：pending/failed/processing 都代表"还欠一次投递"，
// 无论多老都不能删，否则等于把事件丢掉。dead 之所以能删，是因为它在
// 进入 dead 时已经把证据写进 cdc_dead_letter_models。
//
// 用 Unscoped 硬删：模型内嵌了软删的 deleted_at，软删并不回收磁盘，
// 而保留期清理的目的就是回收磁盘，必须物理删除。
func (r *Relay) Cleanup(ctx context.Context) (int, error) {
	if r == nil || r.db == nil {
		return 0, nil
	}

	now := time.Now()
	// 再跑一次 withDefaults：万一有调用方绕过 New 直接构造 Relay，
	// 也不会因为 Retention 为 0 把 done/dead 全删光。
	opts := r.opts.withDefaults()
	total := 0
	for _, spec := range []struct {
		status string
		before time.Time
	}{
		{OutboxStatusDone, now.Add(-opts.RetentionDone)},
		{OutboxStatusDead, now.Add(-opts.RetentionDead)},
	} {
		n, err := r.purge(ctx, spec.status, spec.before, opts.CleanupLimit)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// purge 按状态分批删除 updated_at 早于 before 的行。
//
// 先查 ID 再按 ID 删，而不是 DELETE ... LIMIT：
//   - 不依赖 MySQL 方言（sqlite 默认不支持 DELETE ... LIMIT）；
//   - 单批删除量严格可控，且能准确拿到 RowsAffected。
func (r *Relay) purge(ctx context.Context, status string, before time.Time, limit int) (int, error) {
	deleted := 0
	ids := make([]ctype.ID, 0, min(limit, 256))
	for batch := 0; batch < maxCleanupBatches; batch++ {
		ids = ids[:0]
		err := r.db.WithContext(ctx).Model(&outboxRow{}).
			Where("status = ? AND updated_at < ?", status, before).
			Order("updated_at asc, id asc").
			Limit(limit).
			Pluck("id", &ids).Error
		if err != nil {
			return deleted, err
		}
		if len(ids) == 0 {
			break
		}

		res := r.db.WithContext(ctx).Unscoped().
			Where("id IN ? AND status = ? AND updated_at < ?", ids, status, before).
			Delete(&outboxRow{})
		if res.Error != nil {
			return deleted, res.Error
		}
		deleted += int(res.RowsAffected)

		if len(ids) < limit {
			break // 不足一批，说明已经清完
		}
	}
	return deleted, nil
}

func (r *Relay) dispatchItem(ctx context.Context, item queueItem) error {
	if item.row != nil {
		return r.dispatchRow(ctx, *item.row)
	}
	return r.Dispatch(ctx, item.id)
}

// Dispatch 领取并投递一条事件。
//
// 流程：读行 → 原子领取（条件 UPDATE）→ 执行订阅者 → 记账（done / failed / dead）。
// 任何"不该由我处理"的情形都返回 nil 而非错误——那是并发下的正常竞争结果，
// 不是故障（例如已被别的 worker 领走、已经完成、还没到可重试时间）。
func (r *Relay) Dispatch(ctx context.Context, id ctype.ID) error {
	if r == nil || r.db == nil {
		return nil
	}

	var row outboxRow
	if err := r.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	return r.dispatchRow(ctx, row)
}

func (r *Relay) dispatchRow(ctx context.Context, row outboxRow) error {
	if r == nil || r.db == nil {
		return nil
	}
	// 终态行与本进程跳过事件无需发起无效的条件 UPDATE 往返。
	if r.isSkippedEvent(row.EventName) || row.Status == OutboxStatusDone || row.Status == OutboxStatusDead {
		return nil
	}

	claimedAttempts, leaseAt, claimed, err := r.claim(ctx, row)
	if err != nil {
		return err
	}
	if !claimed {
		if row.Attempts >= r.opts.MaxAttempts {
			return r.reapExhaustedRow(ctx, row, time.Now().Add(-r.opts.LeaseDuration))
		}
		return nil
	}

	dispatchErr := r.runSubscribers(ctx, row, claimedAttempts)
	if dispatchErr == nil {
		return r.markDone(ctx, row.ID, claimedAttempts, leaseAt)
	}
	// 订阅者可以要求「把这条事件推迟到将来」：它既不是完成也不是失败，
	// 记账阶段必须走第三条路径，否则会被 markDone / markFailed 覆盖。
	var reschedule *RescheduleError
	if errors.As(dispatchErr, &reschedule) && reschedule != nil {
		return r.markScheduled(ctx, row.ID, claimedAttempts, leaseAt, reschedule)
	}
	return r.markFailed(ctx, row, claimedAttempts, leaseAt, dispatchErr)
}

// claim 原子领取：按 attempts 快照做 CAS 条件 UPDATE，确保只有一个 worker 赢家
// 且返回精确的 (claimedAttempts, leaseAt) 作为后续记账的租约围栏（INV-OUTBOX-003/004）。
func (r *Relay) claim(ctx context.Context, row outboxRow) (int, time.Time, bool, error) {
	now := time.Now()
	leaseAt := now.Truncate(time.Millisecond)
	q := r.claimable(r.db.WithContext(ctx).Model(&outboxRow{}).Where("id = ?", row.ID), now)
	res := q.
		Where("attempts = ? AND attempts < ?", row.Attempts, r.opts.MaxAttempts).
		Updates(map[string]any{
			"status":     OutboxStatusProcessing,
			"attempts":   gorm.Expr("attempts + 1"),
			"updated_at": leaseAt,
		})
	if res.Error != nil {
		return 0, time.Time{}, false, res.Error
	}
	if res.RowsAffected == 0 {
		return 0, time.Time{}, false, nil
	}
	return row.Attempts + 1, leaseAt, true, nil
}

func (r *Relay) runSubscribers(ctx context.Context, row outboxRow, claimedAttempts int) error {
	subs := r.subscribers(row.EventName)
	// 没人订阅不算失败：事件已经发生，只是当前没有下游关心它。
	if len(subs) == 0 {
		return nil
	}

	e := Event{
		ID:            row.ID,
		EventName:     row.EventName,
		AggregateType: row.AggregateType,
		AggregateID:   row.AggregateID,
		Payload:       row.Payload,
		Attempts:      claimedAttempts,
	}

	if len(subs) == 1 {
		return subs[0](ctx, e)
	}

	var errs []error
	for _, s := range subs {
		if err := s(ctx, e); err != nil {
			var reschedule *RescheduleError
			if errors.As(err, &reschedule) && reschedule != nil {
				// 推迟重投立即短路后续订阅者，避免前置判定未通过却触发下游通知。
				return err
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (r *Relay) markDone(ctx context.Context, id ctype.ID, claimedAttempts int, leaseAt time.Time) error {
	now := time.Now().Truncate(time.Millisecond)
	return r.db.WithContext(ctx).Model(&outboxRow{}).
		Where("id = ? AND status = ? AND attempts = ? AND updated_at = ?",
			id, OutboxStatusProcessing, claimedAttempts, leaseAt).
		Updates(map[string]any{
			"status":        OutboxStatusDone,
			"dispatched_at": now,
			"last_error":    "",
			"updated_at":    now,
		}).Error
}

func (r *Relay) markFailed(ctx context.Context, row outboxRow, claimedAttempts int, leaseAt time.Time, dispatchErr error) error {
	msg := truncate(dispatchErr.Error(), 500)
	now := time.Now().Truncate(time.Millisecond)

	if claimedAttempts >= r.opts.MaxAttempts {
		// 重试耗尽：同事务原子标记 dead 并写入死信队列（INV-OUTBOX-003）。
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&outboxRow{}).
				Where("id = ? AND status = ? AND attempts = ? AND updated_at = ?",
					row.ID, OutboxStatusProcessing, claimedAttempts, leaseAt).
				Updates(map[string]any{
					"status":     OutboxStatusDead,
					"last_error": msg,
					"updated_at": now,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return nil
			}
			return r.saveDeadLetterTx(tx, row, claimedAttempts, msg)
		})
	}

	backoff := time.Duration(r.opts.BackoffMS*claimedAttempts) * time.Millisecond
	return r.db.WithContext(ctx).Model(&outboxRow{}).
		Where("id = ? AND status = ? AND attempts = ? AND updated_at = ?",
			row.ID, OutboxStatusProcessing, claimedAttempts, leaseAt).
		Updates(map[string]any{
			"status":       OutboxStatusFailed,
			"available_at": time.Now().Add(backoff),
			"last_error":   msg,
			"updated_at":   now,
		}).Error
}

func (r *Relay) saveDeadLetterTx(tx *gorm.DB, row outboxRow, attempts int, msg string) error {
	return deadletter.SaveBatch(tx, []deadletter.Item{{
		Stream:      "outbox_relay",
		CdcJobID:    fmt.Sprintf("outbox:%s", row.ID),
		SourceTable: "outbox_event_models",
		Action:      row.EventName,
		TargetKey:   fmt.Sprintf("%s:%s", row.AggregateType, row.AggregateID),
		Payload:     map[string]any{"payload": row.Payload},
		RetryCount:  attempts,
		Status:      "pending",
		ErrorCode:   "OUTBOX_DISPATCH_FAILED",
		ErrorMsg:    msg,
	}})
}

// truncate 按 UTF-8 字符边界截断字符串，避免超长错误撑爆列宽或劈开多字节中文序列（last_error 列宽 512）。
func truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

var (
	currentMu sync.RWMutex
	current   *Relay
)

// SetCurrent 注册进程内唯一的中继实例。
//
// 为什么是进程级单例而不是到处传参：river（CDC 摄入）和独立 worker
// （补偿扫描）必须共用同一个实例，否则会跑出两套 worker 重复扫描同一个表。
// 一个进程本来就只需要一个 outbox 中继，用单例换取"不用改 NewRiver 签名"。
func SetCurrent(r *Relay) {
	currentMu.Lock()
	current = r
	currentMu.Unlock()
}

// Current 返回已注册的中继；未注册返回 nil（此时 CDC 路径静默跳过，靠扫描兜底）。
func Current() *Relay {
	currentMu.RLock()
	defer currentMu.RUnlock()
	return current
}
