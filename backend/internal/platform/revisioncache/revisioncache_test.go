package revisioncache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

var errSynthetic = errors.New("合成故障")

// source 用假时钟模拟数据源：重建耗时 cost，得到的值与修订号都是 revision。
// 字段经 change 修改：失败后再排的重建可能已经起了 goroutine、正等着开始，读写都要经 mu。
type source struct {
	mu       sync.Mutex
	revision int64
	cost     time.Duration
	fail     error
	builds   atomic.Int64
}

func (s *source) build(ctx context.Context) (int64, int64, error) {
	s.builds.Add(1)
	s.mu.Lock()
	revision, cost, fail := s.revision, s.cost, s.fail
	s.mu.Unlock()
	select {
	case <-time.After(cost):
		return revision, revision, fail
	case <-ctx.Done():
		return 0, 0, ctx.Err()
	}
}

func (s *source) change(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// read 按 latest 读一次，核对得到的值与等待时长。
func (s *source) read(t *testing.T, c *Cache[int64], latest, want int64, wait time.Duration) {
	t.Helper()
	start := time.Now()
	value, revision, err := c.Get(t.Context(), t.Context(), latest, s.build)
	if err != nil || value != want || revision != want || time.Since(start) != wait {
		t.Errorf("修订号 %d：得到 %d/%d，错误 %v，等待 %v；期望 %d，等待 %v", latest, value, revision, err, time.Since(start), want, wait)
	}
}

func (s *source) built(t *testing.T, want int64) {
	t.Helper()
	if got := s.builds.Load(); got != want {
		t.Errorf("重建 %d 次，期望 %d 次", got, want)
	}
}

// 等待上限与间隔下限都由使用方给出。
func TestCacheUsesGivenWaitAndGap(t *testing.T) {
	const ms = time.Millisecond
	for _, tc := range []struct {
		name      string
		wait, gap time.Duration
	}{
		{"浏览缓存的参数", time.Second, 250 * ms},
		{"待认领集合的参数", time.Second, 30 * time.Second},
		{"等待长于间隔", 5 * time.Second, 2 * time.Second},
	} {
		t.Run(tc.name+"/等待上限", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, s := &Cache[int64]{Wait: tc.wait, Gap: tc.gap}, &source{revision: 1, cost: 10 * ms}
				s.read(t, c, 1, 1, 10*ms)
				// 超过间隔之后，重建立即开始，但比估计的慢得多：等满上限，返回旧值。
				time.Sleep(time.Hour)
				s.change(func() { s.revision, s.cost = 2, time.Minute })
				s.read(t, c, 2, 1, tc.wait)
				time.Sleep(time.Minute)
				s.read(t, c, 2, 2, 0)
				s.built(t, 2)
			})
		})
		t.Run(tc.name+"/间隔下限", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, s := &Cache[int64]{Wait: tc.wait, Gap: tc.gap}, &source{revision: 1, cost: 10 * ms}
				s.read(t, c, 1, 1, 10*ms)
				s.change(func() { s.revision = 2 })
				if tc.gap > tc.wait {
					// 等不到，立即返回旧值；重建仍已排定。
					s.read(t, c, 2, 1, 0)
				} else {
					go func() { _, _, _ = c.Get(t.Context(), t.Context(), 2, s.build) }()
				}
				time.Sleep(tc.gap - ms)
				synctest.Wait()
				s.built(t, 1)
				time.Sleep(ms)
				synctest.Wait()
				s.built(t, 2)
				time.Sleep(10 * ms)
				s.read(t, c, 2, 2, 0)
			})
		})
	}
}

func TestCacheReportsFailedRebuildAndKeepsValue(t *testing.T) {
	const ms = time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		var failures []error
		c := &Cache[int64]{Wait: time.Second, Gap: 250 * ms, RebuildFailed: func(err error) { failures = append(failures, err) }}
		s := &source{revision: 1, cost: 10 * ms, fail: errSynthetic}
		// 首次构建失败直接返回给请求，没有旧值可沿用，不算“重建失败”。
		if _, _, err := c.Get(t.Context(), t.Context(), 1, s.build); !errors.Is(err, errSynthetic) || len(failures) != 0 {
			t.Fatalf("首次构建失败得到 %v，回调 %v", err, failures)
		}
		s.change(func() { s.fail = nil })
		s.read(t, c, 1, 1, 10*ms)

		time.Sleep(time.Hour)
		s.change(func() { s.revision, s.cost, s.fail = 2, 900*ms, errSynthetic })
		// 失败后又排了一次，预计赶不上，返回旧值。
		s.read(t, c, 2, 1, 900*ms)
		if len(failures) != 1 || !errors.Is(failures[0], errSynthetic) {
			t.Fatalf("重建失败的回调 = %v，期望一次 %v", failures, errSynthetic)
		}
		s.change(func() { s.cost, s.fail = 10*ms, nil })
		time.Sleep(5 * time.Second)
		s.read(t, c, 2, 2, 0)
		if len(failures) != 1 {
			t.Errorf("恢复之后又报告失败：%v", failures)
		}
	})
}

func TestCacheSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, s := &Cache[int64]{Wait: time.Second, Gap: 30 * time.Second}, &source{revision: 8, cost: time.Millisecond}
		c.Set(7, 7)
		s.read(t, c, 7, 7, 0)
		s.built(t, 0)
		s.read(t, c, 8, 8, time.Millisecond)
		s.built(t, 1)
	})
}
