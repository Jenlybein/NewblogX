package tools

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	defaultCacheTTL         = 45 * time.Second
	defaultCacheMaxSize     = 512
	defaultCacheLoadTimeout = 5 * time.Second
)

type cacheEntry struct {
	value     any
	expiresAt time.Time
}

// SingleflightCache 为高频只读工具提供请求合并（singleflight）与有界短 TTL 内存缓存（30–60s），
// 避免并发热点查询击穿 MySQL / ES。
type SingleflightCache struct {
	ttl         time.Duration
	maxSize     int
	loadTimeout time.Duration

	group   singleflight.Group
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

// NewSingleflightCache 构造带 TTL 与条目上限的并发安全短缓存。
func NewSingleflightCache(ttl time.Duration, maxSize int) *SingleflightCache {
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
	if maxSize <= 0 {
		maxSize = defaultCacheMaxSize
	}
	return &SingleflightCache{
		ttl:         ttl,
		maxSize:     maxSize,
		loadTimeout: defaultCacheLoadTimeout,
		entries:     make(map[string]cacheEntry, 64),
	}
}

// Do 按 key 查缓存；未命中时经 singleflight 合并并发加载，成功结果写入短缓存（失败不缓存）。
//
// 底层回源使用脱离单调用方取消信号的有界 context（context.WithoutCancel + 5s 超时），
// 确保单个调用方提前取消或超时绝不拖垮同组等待的其它请求，同时取消方自身立刻返回 ctx.Err()。
func (c *SingleflightCache) Do(ctx context.Context, key string, loader func(context.Context) (any, error)) (any, error) {
	if c == nil {
		return loader(ctx)
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	now := time.Now()
	if val, ok := c.get(key, now); ok {
		return val, nil
	}

	ch := c.group.DoChan(key, func() (any, error) {
		// 二次检查，防止等待 singleflight 期间前序请求刚写入缓存。
		if cached, ok := c.get(key, time.Now()); ok {
			return cached, nil
		}
		baseCtx := context.Background()
		if ctx != nil {
			baseCtx = context.WithoutCancel(ctx)
		}
		loadCtx, cancel := context.WithTimeout(baseCtx, c.loadTimeout)
		defer cancel()

		loaded, loadErr := loader(loadCtx)
		if loadErr != nil {
			return nil, loadErr
		}
		c.set(key, loaded, time.Now().Add(c.ttl))
		return loaded, nil
	})

	if ctx == nil {
		res := <-ch
		return res.Val, res.Err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		return res.Val, res.Err
	}
}

func (c *SingleflightCache) get(key string, now time.Time) (any, bool) {
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return nil, false
	}
	if now.After(entry.expiresAt) {
		c.mu.Lock()
		if cur, exists := c.entries[key]; exists && now.After(cur.expiresAt) {
			delete(c.entries, key)
		}
		c.mu.Unlock()
		return nil, false
	}
	return entry.value, true
}

func (c *SingleflightCache) set(key string, val any, expiresAt time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if len(c.entries) >= c.maxSize {
		// 先清过期项；仍满时淘汰最早过期的一条，避免无限增长。
		var oldestKey string
		var oldestTime time.Time
		for k, v := range c.entries {
			if now.After(v.expiresAt) {
				delete(c.entries, k)
				continue
			}
			if oldestKey == "" || v.expiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.expiresAt
			}
		}
		if len(c.entries) >= c.maxSize && oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = cacheEntry{
		value:     val,
		expiresAt: expiresAt,
	}
}
