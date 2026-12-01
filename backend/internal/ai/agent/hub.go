package agent

import (
	"sync"

	"myblogx/internal/kernel/ctype"
)

const subscriberBufferSize = 128

// Subscription 代表一个在线 SSE 连接在进程内 RunHub 上的订阅句柄。
type Subscription struct {
	ch       chan Event
	overflow chan struct{}
	closed   bool
}

// Events 返回实时事件通道；通道关闭表示本次运行已结束或订阅已取消。
func (s *Subscription) Events() <-chan Event {
	return s.ch
}

// Overflowed 当订阅者消费过慢导致缓冲区满时关闭，提示调用方可按游标回源 XRANGE 补齐。
func (s *Subscription) Overflowed() <-chan struct{} {
	return s.overflow
}

// RunHub 是进程内内存扇出中心：在线 SSE 连接直接从内存收事件，不占用任何 Redis 阻塞连接。
type RunHub struct {
	mu     sync.RWMutex
	active map[ctype.ID]bool
	subs   map[ctype.ID]map[*Subscription]struct{}
}

// NewRunHub 构造进程内 RunHub。
func NewRunHub() *RunHub {
	return &RunHub{
		active: make(map[ctype.ID]bool),
		subs:   make(map[ctype.ID]map[*Subscription]struct{}),
	}
}

// OpenRun 标记一个运行态已上线，后续在线订阅者会收到它的实时事件。
func (h *RunHub) OpenRun(runID ctype.ID) {
	h.mu.Lock()
	h.active[runID] = true
	h.mu.Unlock()
}

// IsActive 报告某个运行态当前是否仍在进程内活跃执行。
func (h *RunHub) IsActive(runID ctype.ID) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.active[runID]
}

// Subscribe 注册一个订阅者，返回订阅句柄与幂等退订函数。
func (h *RunHub) Subscribe(runID ctype.ID) (*Subscription, func()) {
	sub := &Subscription{
		ch:       make(chan Event, subscriberBufferSize),
		overflow: make(chan struct{}),
	}

	h.mu.Lock()
	if h.subs[runID] == nil {
		h.subs[runID] = make(map[*Subscription]struct{})
	}
	h.subs[runID][sub] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			if set, ok := h.subs[runID]; ok {
				delete(set, sub)
				if len(set) == 0 {
					delete(h.subs, runID)
				}
			}
			if !sub.closed {
				sub.closed = true
				close(sub.ch)
			}
			h.mu.Unlock()
		})
	}
	return sub, unsubscribe
}

// Publish 向 runID 的全部在线订阅者非阻塞扇出一条事件。
func (h *RunHub) Publish(runID ctype.ID, ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()

	set := h.subs[runID]
	for sub := range set {
		if sub.closed {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
			// 单个慢消费连接绝不阻塞后台 Runner：标记溢出并关闭通道，让客户端按游标补拉。
			select {
			case <-sub.overflow:
			default:
				close(sub.overflow)
			}
			sub.closed = true
			close(sub.ch)
			delete(set, sub)
		}
	}
	if len(set) == 0 {
		delete(h.subs, runID)
	}
}

// CloseRun 标记运行态结束并关闭该 runID 下仍挂着的全部订阅者通道。
func (h *RunHub) CloseRun(runID ctype.ID) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.active, runID)
	set := h.subs[runID]
	for sub := range set {
		if !sub.closed {
			sub.closed = true
			close(sub.ch)
		}
	}
	delete(h.subs, runID)
}
