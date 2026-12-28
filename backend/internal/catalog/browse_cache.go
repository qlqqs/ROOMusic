package catalog

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// 目录有写入时，请求最多为新缓存等这么久，等不到就用旧缓存。
	browseRefreshWait = time.Second
	// 两次重建的最小间隔；重建越慢间隔越长，见 revisionCache.start。
	// 要明显短于 browseRefreshWait，小曲库写入后立即读取才等得到新缓存。
	browseRefreshGap = 250 * time.Millisecond
)

// browseCaches 由连接池上的 Store 持有。重建在后台另开只读快照，不占用请求的连接。
type browseCaches struct {
	lifecycle context.Context
	library   revisionCache[*browseLibrary]
	artists   revisionCache[[]BrowseArtist]
	// syncUsed 表示上次重建之后有客户端翻过同步曲目，下次重建时一并生成顺序，翻页不必在换代时再等。
	syncUsed atomic.Bool
}

// WithLifecycle 让后台重建随应用停机取消，在开始读取之前调用。
func (s *Store) WithLifecycle(ctx context.Context) *Store {
	s.browse.lifecycle = ctx
	return s
}

// revisionCache 按目录修订号缓存一份只读结果，同一时刻只有一次重建。
type revisionCache[T any] struct {
	name string

	mu       sync.Mutex
	value    T
	revision int64
	ready    bool
	flight   *cacheRebuild
	finished time.Time
	cost     time.Duration
}

type cacheRebuild struct {
	due  time.Time
	done chan struct{}
	err  error
}

// get 返回修订号不早于 latest 的缓存，返回的修订号属于实际返回的值。
// 缓存落后时触发后台重建并等待，整个请求至多等 browseRefreshWait，预计或实际等不到就返回旧值。
// 等到的重建若开始于 latest 提交之前，结果仍然落后，会再排一次。还没有缓存时等到首次构建完成。
func (c *revisionCache[T]) get(ctx, lifecycle context.Context, latest int64, build func(context.Context) (T, int64, error)) (T, int64, error) {
	deadline := time.Now().Add(browseRefreshWait)
	timer := time.NewTimer(browseRefreshWait)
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

// start 要求已持有 c.mu。首次构建立即开始，之后与上次结束至少隔 browseRefreshGap 或上次耗时的两倍。
func (c *revisionCache[T]) start(lifecycle context.Context, build func(context.Context) (T, int64, error)) {
	flight := &cacheRebuild{due: time.Now(), done: make(chan struct{})}
	if c.ready {
		if next := c.finished.Add(max(browseRefreshGap, 2*c.cost)); next.After(flight.due) {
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
				slog.Warn("浏览缓存重建失败，继续使用旧缓存", "event", "catalog_browse_cache_rebuild_failed", "module", "catalog", "cache", c.name, "error", err)
			}
			return
		}
		c.value, c.revision, c.ready = value, revision, true
	}()
}
