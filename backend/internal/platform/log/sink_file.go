package log

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
)

// ErrSinkClosed 表示向已关闭的 sink 写入。
var ErrSinkClosed = errors.New("log: sink already closed")

// MaxRetainedLineBufBytes 限制日志批量写入复用拼接缓冲的常驻上限（512 KiB），防止偶发大批量后常驻高内存。
const MaxRetainedLineBufBytes = 512 << 10

// AppendJSONLines 将多条 JSON 行拼接为单次写入所需的换行分隔缓冲（复用 buf 容量）。
func AppendJSONLines(buf []byte, lines [][]byte) []byte {
	total := 0
	for _, line := range lines {
		total += len(line) + 1
	}
	buf = buf[:0]
	if cap(buf) < total {
		buf = make([]byte, 0, total)
	}
	for _, line := range lines {
		buf = append(buf, line...)
		buf = append(buf, '\n')
	}
	return buf
}

// RetainLineBuf 在复用缓冲未超常驻上限时清空长度保留底层数组，超限时释放给 GC。
func RetainLineBuf(buf []byte) []byte {
	if cap(buf) > MaxRetainedLineBufBytes {
		return nil
	}
	return buf[:0]
}

// Sink 是日志的最终去向（文件、ClickHouse、内存缓冲等）。
//
// WriteBatch 一次接收一批已编码好的 JSON 行；实现方应尽量一次性写入，
// 减少系统调用，且不得在 WriteBatch 返回后继续持有 lines 内部切片引用。
// 返回 error 由 Emitter 计数，不影响调用方业务。
type Sink interface {
	WriteBatch(ctx context.Context, lines [][]byte) error
	Close() error
}

// WriterSink 把 JSON 行写入任意 io.Writer，每行一条，末尾带 '\n'。
//
// 这是 L.2 的文件出口；L.4 的 ClickHouse sink 走同一个接口。
type WriterSink struct {
	mu     sync.Mutex
	w      io.Writer
	closer io.Closer
	buf    []byte
	closed bool
}

// NewFileSink 以追加方式打开文件并返回 sink。
func NewFileSink(path string, perm os.FileMode) (*WriterSink, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, perm)
	if err != nil {
		return nil, err
	}
	return &WriterSink{w: f, closer: f}, nil
}

// WriteBatch 把一批行合并成一次写入。
func (s *WriterSink) WriteBatch(_ context.Context, lines [][]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || s.w == nil {
		return ErrSinkClosed
	}
	if len(lines) == 0 {
		return nil
	}

	buf := AppendJSONLines(s.buf, lines)
	_, err := s.w.Write(buf)
	s.buf = RetainLineBuf(buf)
	return err
}

// Close 关闭底层文件（如果可关闭）。重复调用安全。
func (s *WriterSink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil
	}
	s.closed = true
	s.buf = nil
	if s.closer != nil {
		return s.closer.Close()
	}
	return nil
}
