package shortcache

import (
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// counter 的每次读取返回递增的序号，读到旧序号就是复用了缓存。
type counter struct {
	reads int
	delay time.Duration
	err   error
}

func (c *counter) load() (int, error) {
	time.Sleep(c.delay)
	c.reads++
	return c.reads, c.err
}

func requireValue(t *testing.T, cache *Cache[int], c *counter, want int) {
	t.Helper()
	if got, err := cache.Get("键", c.load); err != nil || got != want {
		t.Fatalf("读到第 %d 次的结果，错误 %v，期望第 %d 次", got, err, want)
	}
}

func TestCacheReusesUntilTTL(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ttl, want time.Duration
	}{
		{"零值取 5 秒", 0, 5 * time.Second},
		{"按设定的 30 秒", 30 * time.Second, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cache := &Cache[int]{TTL: tc.ttl}
				// 慢读取完成后才开始计时。
				c := &counter{delay: 20 * time.Second}
				requireValue(t, cache, c, 1)
				time.Sleep(tc.want - time.Nanosecond)
				requireValue(t, cache, c, 1)
				time.Sleep(time.Nanosecond)
				requireValue(t, cache, c, 2)
			})
		})
	}
}

func TestCacheSeparatesKeysAndSkipsFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := &Cache[int]{TTL: 30 * time.Second}
		c := &counter{err: errors.New("读取失败")}
		if _, err := cache.Get("键", c.load); !errors.Is(err, c.err) {
			t.Fatalf("应返回读取的错误，得到 %v", err)
		}
		c.err = nil
		requireValue(t, cache, c, 2)
		if got, err := cache.Get("另一个键", c.load); err != nil || got != 3 {
			t.Fatalf("另一个键读到 %d，错误 %v，期望单独读取", got, err)
		}
		requireValue(t, cache, c, 2)
	})
}

func TestCacheCoalescesConcurrentReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := &Cache[int]{TTL: 30 * time.Second}
		c := &counter{delay: time.Second}
		var group sync.WaitGroup
		for range 10 {
			group.Go(func() {
				if got, err := cache.Get("键", c.load); err != nil || got != 1 {
					t.Errorf("并发读取得到 %d，错误 %v", got, err)
				}
			})
		}
		group.Wait()
		if c.reads != 1 {
			t.Fatalf("十个并发请求读取 %d 次，期望一次", c.reads)
		}
	})
}

func TestCacheInvalidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := &Cache[int]{TTL: 30 * time.Second}
		c := &counter{}
		requireValue(t, cache, c, 1)
		cache.Invalidate()
		requireValue(t, cache, c, 2)

		// 失效后的 30 秒内每个结果最多复用 5 秒。
		for reads := 2; reads < 7; reads++ {
			time.Sleep(5*time.Second - time.Nanosecond)
			requireValue(t, cache, c, reads)
			time.Sleep(time.Nanosecond)
			requireValue(t, cache, c, reads+1)
		}
		// 失效满 30 秒后读到的结果恢复完整的有效期。
		time.Sleep(5 * time.Second)
		requireValue(t, cache, c, 8)
		time.Sleep(30*time.Second - time.Nanosecond)
		requireValue(t, cache, c, 8)
		time.Sleep(time.Nanosecond)
		requireValue(t, cache, c, 9)
	})
}

// 读取途中失效：结果可能早于触发失效的修改，只交给当时的请求，之后的请求不等它也不复用它。
func TestCacheDropsReadInvalidatedMidway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := &Cache[int]{TTL: 30 * time.Second}
		release := make(chan struct{})
		slow := make(chan int, 1)
		go func() {
			got, _ := cache.Get("键", func() (int, error) { <-release; return -1, nil })
			slow <- got
		}()
		synctest.Wait()
		cache.Invalidate()

		c := &counter{}
		requireValue(t, cache, c, 1)
		close(release)
		if got := <-slow; got != -1 {
			t.Fatalf("原请求应得到自己的结果，实际 %d", got)
		}
		requireValue(t, cache, c, 1)
	})

	synctest.Test(t, func(t *testing.T) {
		cache := &Cache[int]{TTL: 30 * time.Second}
		if got, err := cache.Get("键", func() (int, error) { cache.Invalidate(); return -1, nil }); err != nil || got != -1 {
			t.Fatalf("途中失效的读取返回 %d，错误 %v", got, err)
		}
		requireValue(t, cache, &counter{}, 1)
	})
}
