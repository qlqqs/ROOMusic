// Package revisioncache 按修订号缓存一份只读结果，落后时在后台重建。
package revisioncache

import (
	"context"
	"sync"
	"time"
)

// Cache 保存一份按修订号更新的结果，同一时刻只有一次重建。Wait、Gap 与 RebuildFailed 在开始读取之前设好。
type Cache[T any] struct {
	// Wait 是请求最多为新结果等待的时间，等不到就用旧结果。
	Wait time.Duration
	// Gap 是两次重建的最小间隔；重建越慢间隔越长，见 start。
	Gap time.Duration
	// RebuildFailed 在重建失败而继续使用旧结果时调用，由使用方记录日志。
	RebuildFailed func(error)

	mu       sync.Mutex
	value    T
	revision int64
	ready    bool
	flight   *rebuild
	finished time.Time
	cost     time.Duration
}

type rebuild struct {
	due  time.Time
	done chan struct{}
	err  error
}

// Set 直接放入已经算好的结果，在开始读取之前调用。
func (c *Cache[T]) Set(value T, revision int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.value, c.revision, c.ready = value, revision, true
}

// Get 返回修订号不早于 latest 的结果，返回的修订号属于实际返回的值。
// 结果落后时触发后台重建并等待，整个请求至多等 Wait，预计或实际等不到就返回旧值。
// 等到的重建若开始于 latest 提交之前，结果仍然落后，会再排一次。还没有结果时等到首次构建完成。
// build 另取数据库连接，调用方不能占着连接等待。
func (c *Cache[T]) Get(ctx, lifecycle context.Context, latest int64, build func(context.Context) (T, int64, error)) (T, int64, error) {
	deadline := time.Now().Add(c.Wait)
	timer := time.NewTimer(c.Wait)
	defer timer.Stop()
	for {
		c.mu.Lock()
		value, revision, ready := c.value, c.revision, c.ready
		// 停机后重建会立即失败，再排只会空转。
		if ready && (revision >= latest || lifecycle.Err() != nil) {
			c.mu.Unlock()
			return value, revision, nil
		}
		if c.flight == nil {
			c.start(lifecycle, build)
		}
		flight := c.flight
		late := flight.due.Add(c.cost).After(deadline)
		c.mu.Unlock()
		var expired <-chan time.Time
		if ready {
			if late {
				return value, revision, nil
			}
			expired = timer.C
		}
		select {
		case <-flight.done:
			if !ready && flight.err != nil {
				return value, 0, flight.err
			}
		case <-expired:
			return value, revision, nil
		case <-ctx.Done():
			if !ready {
				return value, 0, ctx.Err()
			}
			return value, revision, nil
		}
	}
}

// start 要求已持有 c.mu。首次构建立即开始，之后与上次结束至少隔 Gap 或上次耗时的两倍。
func (c *Cache[T]) start(lifecycle context.Context, build func(context.Context) (T, int64, error)) {
	flight := &rebuild{due: time.Now(), done: make(chan struct{})}
	if c.ready {
		if next := c.finished.Add(max(c.Gap, 2*c.cost)); next.After(flight.due) {
			flight.due = next
		}
	}
	c.flight = flight
	go func() {
		defer close(flight.done)
		select {
		case <-time.After(time.Until(flight.due)):
		case <-lifecycle.Done():
		}
		started := time.Now()
		value, revision, err := build(lifecycle)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.flight, c.finished, c.cost = nil, time.Now(), time.Since(started)
		if err != nil {
			flight.err = err
			if c.ready && lifecycle.Err() == nil {
				c.RebuildFailed(err)
			}
			return
		}
		c.value, c.revision, c.ready = value, revision, true
	}()
}
