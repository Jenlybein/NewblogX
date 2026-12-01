package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"myblogx/internal/kernel/ctype"
)

type memoryLockEntry struct {
	runID     ctype.ID
	expiresAt time.Time
}

type memoryRunEntry struct {
	meta      RunMeta
	events    []Event
	expiresAt time.Time
	lastMs    int64
	lastSeq   int64
}

// MemoryRunStore 是 RunStore 的并发安全内存实现（供无 Redis 环境与单元测试使用）。
type MemoryRunStore struct {
	mu    sync.RWMutex
	now   func() time.Time
	locks map[ctype.ID]memoryLockEntry
	runs  map[ctype.ID]*memoryRunEntry
}

var _ RunStore = (*MemoryRunStore)(nil)

// NewMemoryRunStore 构造带 TTL 语义的内存运行态存储。
func NewMemoryRunStore() *MemoryRunStore {
	return &MemoryRunStore{
		now:   time.Now,
		locks: make(map[ctype.ID]memoryLockEntry),
		runs:  make(map[ctype.ID]*memoryRunEntry),
	}
}

// WithClock 注入自定义时钟（用于单测验证 5 分钟过期行为而不 sleep）。
func (s *MemoryRunStore) WithClock(now func() time.Time) *MemoryRunStore {
	if now != nil {
		s.mu.Lock()
		s.now = now
		s.mu.Unlock()
	}
	return s
}

func (s *MemoryRunStore) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// AcquireUserLock 实现单用户并发锁（SET NX EX 语义）。
func (s *MemoryRunStore) AcquireUserLock(_ context.Context, userID ctype.ID, runID ctype.ID, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	if existing, ok := s.locks[userID]; ok && existing.expiresAt.After(now) {
		return false, nil
	}
	s.locks[userID] = memoryLockEntry{
		runID:     runID,
		expiresAt: now.Add(ttl),
	}
	return true, nil
}

// ReleaseUserLock 仅在锁值与 runID 匹配时释放锁（与 Redis Lua compare-and-delete 等价）。
func (s *MemoryRunStore) ReleaseUserLock(_ context.Context, userID ctype.ID, runID ctype.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.locks[userID]; ok && existing.runID == runID {
		delete(s.locks, userID)
	}
	return nil
}

// CreateRun 创建运行态元数据并设置 TTL。
func (s *MemoryRunStore) CreateRun(_ context.Context, meta RunMeta, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	s.cleanupExpiredLocked(now)
	s.runs[meta.RunID] = &memoryRunEntry{
		meta:      meta,
		expiresAt: now.Add(ttl),
	}
	return nil
}

// GetRunMeta 读取运行态元数据；不存在或已过期返回 (nil, nil)。
func (s *MemoryRunStore) GetRunMeta(_ context.Context, runID ctype.ID) (*RunMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entry, ok := s.runs[runID]
	if !ok || !entry.expiresAt.After(s.currentTime()) {
		return nil, nil
	}
	cp := entry.meta
	return &cp, nil
}

// UpdateRunStatus 更新运行态状态并刷新过期时间。
func (s *MemoryRunStore) UpdateRunStatus(_ context.Context, runID ctype.ID, status RunStatus, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	entry, ok := s.runs[runID]
	if !ok || !entry.expiresAt.After(now) {
		return nil
	}
	entry.meta.Status = status
	entry.expiresAt = now.Add(ttl)
	return nil
}

// AppendEvent 追加有序事件（单调 "<ms>-<seq>" 游标 + MAXLEN 裁剪 + 刷新 TTL）。
func (s *MemoryRunStore) AppendEvent(
	_ context.Context,
	runID ctype.ID,
	eventType EventType,
	data json.RawMessage,
	ttl time.Duration,
	maxLen int64,
) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	entry, ok := s.runs[runID]
	if !ok {
		entry = &memoryRunEntry{
			meta:      RunMeta{RunID: runID, Status: RunStatusRunning, CreatedAt: now.UnixMilli()},
			expiresAt: now.Add(ttl),
		}
		s.runs[runID] = entry
	}

	ms := now.UnixMilli()
	if ms < entry.lastMs {
		ms = entry.lastMs
	}
	var seq int64
	if ms == entry.lastMs {
		seq = entry.lastSeq + 1
	}
	entry.lastMs = ms
	entry.lastSeq = seq

	copied := append(json.RawMessage(nil), data...)
	ev := Event{
		Cursor: fmt.Sprintf("%d-%d", ms, seq),
		Type:   eventType,
		Data:   copied,
	}
	entry.events = append(entry.events, ev)
	if maxLen > 0 && int64(len(entry.events)) > maxLen {
		entry.events = append([]Event(nil), entry.events[int64(len(entry.events))-maxLen:]...)
	}
	entry.expiresAt = now.Add(ttl)
	return ev, nil
}

// ReadEventsAfter 读取严格晚于 afterCursor 的全部事件（与非阻塞 XRANGE (after + 等价）。
func (s *MemoryRunStore) ReadEventsAfter(_ context.Context, runID ctype.ID, afterCursor string) ([]Event, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entry, ok := s.runs[runID]
	if !ok || !entry.expiresAt.After(s.currentTime()) {
		return nil, nil
	}
	out := make([]Event, 0, len(entry.events))
	for _, ev := range entry.events {
		if afterCursor == "" || afterCursor == "0" || afterCursor == "0-0" || CompareStreamCursor(ev.Cursor, afterCursor) > 0 {
			out = append(out, ev)
		}
	}
	return out, nil
}

func (s *MemoryRunStore) cleanupExpiredLocked(now time.Time) {
	for uid, lock := range s.locks {
		if !lock.expiresAt.After(now) {
			delete(s.locks, uid)
		}
	}
	for rid, entry := range s.runs {
		if !entry.expiresAt.After(now) {
			delete(s.runs, rid)
		}
	}
}
