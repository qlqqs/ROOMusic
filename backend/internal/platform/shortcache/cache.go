// Package shortcache 合并并发读取，并短暂保存成功的结果。
package shortcache

import (
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

type entry[T any] struct {
	value   T
	expires time.Time
}
type Cache[T any] struct {
	mu      sync.Mutex
	entries map[string]entry[T]
	flight  singleflight.Group
}

func (c *Cache[T]) Get(key string, load func() (T, error)) (T, error) {
	// 过期检查和填充都在同键单飞内，慢请求完成后才开始计时。
	v, err, _ := c.flight.Do(key, func() (any, error) {
		c.mu.Lock()
		e, ok := c.entries[key]
		c.mu.Unlock()
		if ok && time.Now().Before(e.expires) {
			return e, nil
		}
		value, err := load()
		if err != nil {
			return nil, err
		}
		now := time.Now()
		e = entry[T]{value, now.Add(5 * time.Second)}
		c.mu.Lock()
		if c.entries == nil {
			c.entries = make(map[string]entry[T])
		}
		for k, old := range c.entries {
			if !now.Before(old.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) < 64 {
			c.entries[key] = e
		}
		c.mu.Unlock()
		return e, nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return v.(entry[T]).value, nil
}
