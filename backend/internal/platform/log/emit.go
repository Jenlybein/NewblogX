package log

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"myblogx/internal/platform/safego"
)

// MaxEventBytes 是单条日志的字节上限（L.9）。
//
// 为什么是硬上限而不是"尽量截断"：日志行是 JSON，截断必然产出非法 JSON，
// 下游（ClickHouse 的 JSONEachRow、文件采集器）会整条丢弃甚至报错。
// 所以超限就整条丢弃并计数 —— 丢一条比污染整批安全。
//
// 32KB 的依据：审计 body 已限 16KB、调用栈已限 8KB，两条加起来仍留出余量；
// 真超了说明某处把整个对象图塞进了日志，那是要修的 bug，不是要容忍的常态。
const MaxEventBytes = 32 << 10

// maxRetainedArenaBytes 限制单写协程复用字节竞技场的常驻容量上限。
//
// 512KB 足以覆盖常规 500 条/批（~250KB）零分配复用；遇到单批含多条 16KB 审计 body
// 临时扩容后立即释放回上限以内，避免 6 条管道在 3.6G 宿主机上常驻大块内存。
const maxRetainedArenaBytes = 512 << 10

// record 是入队的内部包装，size 在 Emit 时算好，出队时直接扣减预算。
//
// 三种载荷互斥：
//   - line 非空：调用方已经编码好整行 JSON（EmitLine）；
//   - enc 非空：由写协程通过 LineEncoder 直接编码到复用字节竞技场（EmitEncoded）；
//   - 两者均为空：普通结构化 Event（Emit）。
type record struct {
	ev   Event
	line []byte
	enc  LineEncoder
	size int64
}

// lineSpan 记录单条已编码行在 flushArena 中的区间，或外部零拷贝 raw 切片。
type lineSpan struct {
	start int
	end   int
	raw   []byte
}

// Emitter 是有界异步日志投递器。
//
// 生命周期：New → Emit(...)*n → Close。Close 之后再 Emit 会被静默丢弃（不会 panic）。
type Emitter struct {
	opts Options
	sink Sink

	ch   chan record
	stop chan struct{}
	done chan struct{}

	closed   atomic.Bool
	stopOnce sync.Once
	doneOnce sync.Once
	sinkOnce sync.Once
	sinkErr  error

	seq      atomic.Uint64
	buffered atomic.Int64

	emitted   atomic.Uint64
	dropped   atomic.Uint64
	written   atomic.Uint64
	batches   atomic.Uint64
	writeErrs atomic.Uint64
	oversized atomic.Uint64

	// 以下三个缓冲仅供唯一写协程 run()/flush() 复用，不存在并发访问。
	flushArena []byte
	flushSpans []lineSpan
	flushLines [][]byte
}

// New 构造并启动写协程。sink 为 nil 时只统计、不输出（用于压测与单测）。
func New(opts Options, sink Sink) *Emitter {
	o := opts.withDefaults()
	e := &Emitter{
		opts: o,
		sink: sink,
		ch:   make(chan record, o.BufferEntries),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}

	// 写协程 panic 不能让日志管道无声消失：先记一次写错误再关闭 done，
	// 避免 Close() 在 writeErrs 递增前就提前返回。
	safego.Go(func(any, []byte) {
		e.writeErrs.Add(1)
		e.finish()
	}, func() {
		e.run()
		e.finish()
	})

	return e
}

// Emit 投递一条日志。
//
// 这是请求路径上唯一的日志调用：只做级别判断、字段补全、大小估算和一次非阻塞入队。
// 队列满或字节预算超限时丢弃并计数，绝不阻塞调用方。
//
// 契约：ev.Fields 的底层数组在 Emit 返回后**不得再被修改或复用**。
// 这是为了不做防御性拷贝（避免每次投递都分配），与 zap/logrus 的约定一致。
// 需要复用同一个切片时，请每次传新的切片或先复制。
func (e *Emitter) Emit(ctx context.Context, ev Event) {
	if e == nil || e.closed.Load() {
		return
	}
	if !ev.Level.enabled(e.opts.Level) {
		return
	}
	if ctx != nil {
		select {
		case <-ctx.Done():
			e.dropped.Add(1)
			return
		default:
		}
	}

	if ev.TS.IsZero() {
		ev.TS = time.Now()
	}
	if ev.Service == "" {
		ev.Service = e.opts.Service
	}
	if ev.Env == "" {
		ev.Env = e.opts.Env
	}
	if ev.InstanceID == "" {
		ev.InstanceID = e.opts.InstanceID
	}
	if ev.EventID == 0 {
		ev.EventID = e.seq.Add(1)
	}

	sz := ev.size()
	if e.buffered.Add(sz) > e.opts.MaxBytes {
		e.buffered.Add(-sz)
		e.dropped.Add(1)
		return
	}

	select {
	case e.ch <- record{ev: ev, size: sz}:
		e.emitted.Add(1)
	default:
		// 队列满：退还预算并计损
		e.buffered.Add(-sz)
		e.dropped.Add(1)
	}
}

// EmitLine 投递一条**已经编码好**的 JSON 行（不含换行符）。
//
// 用途：表格式日志（runtime / audit / login / cdc / replay）的行结构由业务侧
// 的 typed struct 决定，字段名与 ClickHouse 列名一一对应；这类日志不适合塞进
// Event 的封闭字段集合，所以在这里直接接收编码结果，复用同一套有界队列、
// 批量、WAL 与统计逻辑。
//
// 与 Emit 的差别：
//  1. 不做字段补全——时间、service 等由调用方负责，因为这些列本来就在行里；
//  2. 不重新估算大小——按字节数直接计入预算，比 Event 的估算更准；
//  3. 级别必须由调用方显式传入（不解析 JSON 去猜）。
//
// 契约：line 的底层数组在 EmitLine 返回后**不得再被修改或复用**，
// 与 Emit 对 Fields 的约定一致——避免每次投递都做防御性拷贝。
func (e *Emitter) EmitLine(ctx context.Context, level Level, line []byte) {
	if e == nil || e.closed.Load() || len(line) == 0 {
		return
	}
	if !level.enabled(e.opts.Level) {
		return
	}
	if len(line) > MaxEventBytes {
		// 见 MaxEventBytes：超限整条丢弃，不截断。
		e.oversized.Add(1)
		e.dropped.Add(1)
		return
	}
	if ctx != nil {
		select {
		case <-ctx.Done():
			e.dropped.Add(1)
			return
		default:
		}
	}

	// 队列里每条记录还有 channel/mutex 等固定开销，按 64 字节预留。
	sz := int64(len(line)) + 64
	if e.buffered.Add(sz) > e.opts.MaxBytes {
		e.buffered.Add(-sz)
		e.dropped.Add(1)
		return
	}

	select {
	case e.ch <- record{line: line, size: sz}:
		e.emitted.Add(1)
	default:
		e.buffered.Add(-sz)
		e.dropped.Add(1)
	}
}

// EmitEncoded 投递一条延迟到后台写协程编码的表格式日志。
//
// 请求路径只做级别判断、大小估算与一次非阻塞入队，零 json.Marshal、零序列化缓冲分配；
// 真正编码在写协程里直接追加到复用字节竞技场，超 MaxEventBytes 时整条丢弃并计 Oversized。
func (e *Emitter) EmitEncoded(ctx context.Context, level Level, enc LineEncoder) {
	if e == nil || e.closed.Load() || enc == nil {
		return
	}
	if !level.enabled(e.opts.Level) {
		return
	}
	if ctx != nil {
		select {
		case <-ctx.Done():
			e.dropped.Add(1)
			return
		default:
		}
	}

	sz := enc.EstimateSize()
	if sz <= 0 {
		sz = 256
	}
	if e.buffered.Add(sz) > e.opts.MaxBytes {
		e.buffered.Add(-sz)
		e.dropped.Add(1)
		return
	}

	select {
	case e.ch <- record{enc: enc, size: sz}:
		e.emitted.Add(1)
	default:
		e.buffered.Add(-sz)
		e.dropped.Add(1)
	}
}

// Stats 返回管道健康快照，供 /healthz 与指标导出使用。
type Stats struct {
	Emitted       uint64
	Dropped       uint64
	Written       uint64
	Batches       uint64
	WriteErrors   uint64
	Oversized     uint64
	QueueDepth    int
	BufferedBytes int64
}

// Stats 取当前统计。
func (e *Emitter) Stats() Stats {
	if e == nil {
		return Stats{}
	}
	return Stats{
		Emitted:       e.emitted.Load(),
		Dropped:       e.dropped.Load(),
		Written:       e.written.Load(),
		Batches:       e.batches.Load(),
		WriteErrors:   e.writeErrs.Load(),
		Oversized:     e.oversized.Load(),
		QueueDepth:    len(e.ch),
		BufferedBytes: e.buffered.Load(),
	}
}

// Close 停止接收新日志，把队列里剩余的条目刷完，然后关闭 sink。
// ctx 控制等待上限；超时返回 ctx.Err()，不阻塞进程退出。
func (e *Emitter) Close(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.closed.Store(true)
	e.stopOnce.Do(func() { close(e.stop) })

	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-e.done:
	case <-ctx.Done():
		return ctx.Err()
	}

	if e.sink == nil {
		return nil
	}
	e.sinkOnce.Do(func() { e.sinkErr = e.sink.Close() })
	return e.sinkErr
}

// run 是唯一的写协程：批量聚合、定时刷盘、退出前 drain。
func (e *Emitter) run() {
	ticker := time.NewTicker(e.opts.FlushInterval)
	defer ticker.Stop()

	batch := make([]record, 0, e.opts.BatchSize)

	for {
		select {
		case rec := <-e.ch:
			batch = append(batch, rec)
			e.buffered.Add(-rec.size)
			if len(batch) >= e.opts.BatchSize {
				e.flush(batch)
				clear(batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			if len(batch) > 0 {
				e.flush(batch)
				clear(batch)
				batch = batch[:0]
			}
		case <-e.stop:
			e.drain(&batch)
			if len(batch) > 0 {
				e.flush(batch)
				clear(batch)
				batch = batch[:0]
			}
			return
		}
	}
}

// drain 把当前队列里剩余条目全部取到 batch，直到队列为空。
func (e *Emitter) drain(batch *[]record) {
	for {
		select {
		case rec := <-e.ch:
			*batch = append(*batch, rec)
			e.buffered.Add(-rec.size)
			if len(*batch) >= e.opts.BatchSize {
				e.flush(*batch)
				clear(*batch)
				*batch = (*batch)[:0]
			}
		default:
			return
		}
	}
}

// flush 在写协程里序列化并交给 sink。这里的编码发生在后台，不在请求路径上。
//
// 复用单一字节竞技场（flushArena）与切片（flushSpans/flushLines），
// 稳态 500 条/批几乎零堆分配，且完成后将超大竞技场回收到 maxRetainedArenaBytes 内。
func (e *Emitter) flush(batch []record) {
	if len(batch) == 0 {
		return
	}
	if e.sink == nil {
		e.batches.Add(1)
		e.written.Add(uint64(len(batch)))
		return
	}

	arena := e.flushArena[:0]
	if arena == nil {
		initCap := len(batch) * 256
		if initCap > maxRetainedArenaBytes {
			initCap = maxRetainedArenaBytes
		}
		arena = make([]byte, 0, initCap)
	}
	spans := e.flushSpans[:0]
	if cap(spans) < len(batch) {
		spans = make([]lineSpan, 0, len(batch))
	}

	for i := range batch {
		rec := &batch[i]
		if rec.line != nil {
			// 已由调用方编码：直接交出所有权，不再复制。
			spans = append(spans, lineSpan{raw: rec.line})
			continue
		}

		start := len(arena)
		if rec.enc != nil {
			arena = rec.enc.AppendJSON(arena)
		} else {
			arena = encodeEvent(arena, &rec.ev, e.opts.TimeFormat)
		}

		n := len(arena) - start
		if n == 0 || n > MaxEventBytes {
			// 整条丢弃：截断会产出非法 JSON，比丢一条更糟。
			arena = arena[:start]
			if n > MaxEventBytes {
				e.oversized.Add(1)
			}
			continue
		}
		spans = append(spans, lineSpan{start: start, end: len(arena)})
	}

	if len(spans) == 0 {
		e.batches.Add(1)
		e.retainScratch(arena, spans, e.flushLines[:0])
		return
	}

	lines := e.flushLines[:0]
	if cap(lines) < len(spans) {
		lines = make([][]byte, 0, len(spans))
	}
	for _, sp := range spans {
		if sp.raw != nil {
			lines = append(lines, sp.raw)
		} else {
			lines = append(lines, arena[sp.start:sp.end:sp.end])
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err := e.sink.WriteBatch(ctx, lines)
	cancel()

	e.batches.Add(1)
	if err != nil {
		e.writeErrs.Add(1)
	} else {
		e.written.Add(uint64(len(lines)))
	}

	clear(spans)
	clear(lines)
	e.retainScratch(arena, spans[:0], lines[:0])
}

func (e *Emitter) retainScratch(arena []byte, spans []lineSpan, lines [][]byte) {
	if cap(arena) > maxRetainedArenaBytes {
		e.flushArena = nil
	} else {
		e.flushArena = arena[:0]
	}
	e.flushSpans = spans
	e.flushLines = lines
}

// finish 保证 done 只关一次（正常退出与 panic 退出都会走到）。
func (e *Emitter) finish() {
	e.doneOnce.Do(func() { close(e.done) })
}
