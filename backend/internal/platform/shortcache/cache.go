// Package shortcache 合并并发读取，并短暂保存成功的结果。
package shortcache

import (
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const defaultTTL = 5 * time.Second

type entry[T any] struct {
	value   T
	expires time.Time
}

// Cache 的零值可用。
type Cache[T any] struct {
	// TTL 是结果的有效期，为零时取 5 秒，在开始读取之前设好。
	TTL time.Duration

	mu          sync.Mutex
	generation  uint64
	invalidated time.Time
	entries     map[string]entry[T]
	flight      singleflight.Group
}

// Invalidate 让已有结果和正在进行的读取都不再复用，之后的 Get 重新读取。
// 后台要过一会儿才跟上刚做的修改，失效后的一个 TTL 内读到的结果最多复用 5 秒，不把中间状态留满整个有效期。
func (c *Cache[T]) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.invalidated = time.Now()
	c.entries = nil
}

func (c *Cache[T]) Get(key string, load func() (T, error)) (T, error) {
	c.mu.Lock()
	generation := c.generation
	c.mu.Unlock()
	// 过期检查和填充都在同键单飞内，慢请求完成后才开始计时。
	v, err, _ := c.flight.Do(strconv.FormatUint(generation, 10)+"/"+key, func() (any, error) {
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
		c.mu.Lock()
		defer c.mu.Unlock()
		now := time.Now()
		ttl := c.TTL
		if ttl == 0 || now.Before(c.invalidated.Add(ttl)) {
			ttl = defaultTTL
		}
		e = entry[T]{value, now.Add(ttl)}
		// 读取期间已失效，结果可能早于触发失效的那次修改。
		if c.generation != generation {
			return e, nil
		}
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
		return e, nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return v.(entry[T]).value, nil
}
