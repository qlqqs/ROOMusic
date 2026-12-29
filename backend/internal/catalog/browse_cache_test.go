package catalog

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/revisioncache"
)

var errSyntheticRebuild = errors.New("合成故障")

// cacheProbe 用假时钟驱动浏览缓存。current 模拟目录修订号，重建在开始时读取它，值与修订号相同。
type cacheProbe struct {
	t         *testing.T
	cache     *revisioncache.Cache[int64]
	lifecycle context.Context
	stop      context.CancelFunc

	mu      sync.Mutex
	current int64
	cost    time.Duration
	fail    error
	builds  int
	running int
}

func newCacheProbe(t *testing.T) *cacheProbe {
	p := &cacheProbe{t: t, cache: newBrowseCache[int64]("probe")}
	p.lifecycle, p.stop = context.WithCancel(t.Context())
	t.Cleanup(p.stop)
	return p
}

// write 模拟一次提交，并设定之后开始的重建的耗时与结果。
func (p *cacheProbe) write(revision int64, cost time.Duration, fail error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.current, p.cost, p.fail = revision, cost, fail
}

func (p *cacheProbe) build(ctx context.Context) (int64, int64, error) {
	p.mu.Lock()
	p.builds++
	p.running++
	if p.running > 1 {
		p.t.Error("同一时刻有两次重建")
	}
	revision, cost, fail := p.current, p.cost, p.fail
	spinning := p.builds > 100
	p.mu.Unlock()
	if spinning {
		// 空转时假时钟不会前进，让它走到截止时间，用例才能失败而不是挂到超时。
		p.t.Error("重建空转")
		time.Sleep(browseRefreshWait)
	}
	defer func() {
		p.mu.Lock()
		p.running--
		p.mu.Unlock()
	}()
	select {
	case <-time.After(cost):
		return revision, revision, fail
	case <-ctx.Done():
		return 0, 0, ctx.Err()
	}
}

// read 按 latest 读一次，核对返回的修订号和等待时长。
func (p *cacheProbe) read(name string, latest, want int64, wait time.Duration) {
	p.t.Helper()
	start := time.Now()
	value, revision, err := p.cache.Get(p.t.Context(), p.lifecycle, latest, p.build)
	if err != nil || value != want || revision != want || time.Since(start) != wait {
		p.t.Errorf("%s：得到 %d/%d，错误 %v，等待 %v；期望 %d，等待 %v", name, value, revision, err, time.Since(start), want, wait)
	}
}

func (p *cacheProbe) built(name string, want int) {
	p.t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.builds != want {
		p.t.Errorf("%s：重建 %d 次，期望 %d 次", name, p.builds, want)
	}
}

// warm 以 cost 完成首次构建，再过足够久，让后面的重建不受间隔限制。
func (p *cacheProbe) warm(cost time.Duration) {
	p.t.Helper()
	p.write(1, cost, nil)
	p.read("首次构建", 1, 1, cost)
	time.Sleep(time.Minute)
}

func cacheTest(t *testing.T, name string, run func(*testing.T, *cacheProbe)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { run(t, newCacheProbe(t)) })
	})
}

func TestBrowseCacheFirstBuild(t *testing.T) {
	cacheTest(t, "同时到达的请求共用一次构建", func(t *testing.T, p *cacheProbe) {
		// 首次构建没有旧值可用，超过等待上限也要等完。
		p.write(1, 3*time.Second, nil)
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() { p.read("首次共用", 1, 1, 3*time.Second) })
		}
		wg.Wait()
		p.built("首次共用", 1)
		time.Sleep(time.Hour)
		p.read("修订号未变", 1, 1, 0)
		p.built("修订号未变", 1)
	})
	cacheTest(t, "失败返回给请求，下一次请求重试", func(t *testing.T, p *cacheProbe) {
		p.write(1, 20*time.Millisecond, errSyntheticRebuild)
		if _, _, err := p.cache.Get(t.Context(), p.lifecycle, 1, p.build); !errors.Is(err, errSyntheticRebuild) {
			t.Fatalf("首次构建失败得到 %v", err)
		}
		p.write(1, 20*time.Millisecond, nil)
		p.read("失败后重试", 1, 1, 20*time.Millisecond)
		p.built("失败后重试", 2)
	})
	cacheTest(t, "请求取消不影响构建", func(t *testing.T, p *cacheProbe) {
		p.write(1, time.Second, nil)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if _, _, err := p.cache.Get(ctx, p.lifecycle, 1, p.build); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("取消的请求得到 %v", err)
		}
		p.read("接着等同一次构建", 1, 1, 900*time.Millisecond)
		p.built("接着等同一次构建", 1)
	})
}

func TestBrowseCacheRefresh(t *testing.T) {
	const ms = time.Millisecond
	cacheTest(t, "写入后立即读取拿到新数据", func(t *testing.T, p *cacheProbe) {
		p.write(1, 20*ms, nil)
		p.read("首次构建", 1, 1, 20*ms)
		p.write(2, 20*ms, nil)
		p.read("间隔 250 毫秒加构建", 2, 2, 270*ms)
		p.write(3, 20*ms, nil)
		p.read("连续写入", 3, 3, 270*ms)
		p.built("连续写入", 3)
	})
	cacheTest(t, "在跑的重建早于写入时再等一轮", func(t *testing.T, p *cacheProbe) {
		p.warm(20 * ms)
		p.write(2, 20*ms, nil)
		var wg sync.WaitGroup
		wg.Go(func() { p.read("先到的请求", 2, 2, 20*ms) })
		time.Sleep(10 * ms)
		p.write(3, 20*ms, nil)
		p.read("后到的请求", 3, 3, 280*ms)
		wg.Wait()
		p.built("两轮重建", 3)
	})
	cacheTest(t, "估计赶不上时立即用旧缓存", func(t *testing.T, p *cacheProbe) {
		p.warm(3 * time.Second)
		p.write(2, 3*time.Second, nil)
		p.read("大曲库写后读", 2, 1, 0)
		time.Sleep(3*time.Second + ms)
		p.built("后台重建", 2)
		p.read("重建完成后", 2, 2, 0)
		// 间隔不少于上次耗时的两倍：期间反复读取只排一次，到点才开始。
		p.write(3, 3*time.Second, nil)
		for range 5 {
			p.read("间隔内", 3, 2, 0)
			time.Sleep(time.Second)
		}
		p.built("间隔内不重建", 2)
		time.Sleep(time.Second)
		p.built("间隔后重建", 3)
	})
	cacheTest(t, "比估计的慢时等到截止时间", func(t *testing.T, p *cacheProbe) {
		p.warm(20 * ms)
		p.write(2, 3*time.Second, nil)
		p.read("超过一秒", 2, 1, time.Second)
	})
	cacheTest(t, "再等一轮赶不上时返回刚建好的", func(t *testing.T, p *cacheProbe) {
		p.warm(700 * ms)
		p.write(2, 700*ms, nil)
		var wg sync.WaitGroup
		wg.Go(func() { p.read("先到的请求", 2, 2, 700*ms) })
		time.Sleep(100 * ms)
		p.write(3, 700*ms, nil)
		p.read("后到的请求", 3, 2, 600*ms)
		wg.Wait()
	})
	cacheTest(t, "失败保留旧缓存，间隔后重试", func(t *testing.T, p *cacheProbe) {
		p.warm(700 * ms)
		p.write(2, 700*ms, errSyntheticRebuild)
		p.read("失败", 2, 1, 700*ms)
		p.built("失败", 2)
		p.write(2, 20*ms, nil)
		time.Sleep(5 * time.Second)
		p.built("失败时已排的重试", 3)
		p.read("重试之后", 2, 2, 0)
	})
	cacheTest(t, "请求取消时返回旧缓存", func(t *testing.T, p *cacheProbe) {
		p.warm(500 * ms)
		p.write(2, 500*ms, nil)
		ctx, cancel := context.WithTimeout(t.Context(), 100*ms)
		defer cancel()
		start := time.Now()
		if value, revision, err := p.cache.Get(ctx, p.lifecycle, 2, p.build); value != 1 || revision != 1 || err != nil || time.Since(start) != 100*ms {
			t.Fatalf("取消的请求得到 %d/%d，%v，等待 %v", value, revision, err, time.Since(start))
		}
	})
}

func TestBrowseCacheShutdown(t *testing.T) {
	const ms = time.Millisecond
	cacheTest(t, "重建进行中停机", func(t *testing.T, p *cacheProbe) {
		p.warm(20 * ms)
		p.write(2, time.Minute, nil)
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() { p.read("停机时等待的请求", 2, 1, 10*ms) })
		}
		time.Sleep(10 * ms)
		p.stop()
		wg.Wait()
		p.built("停机取消重建", 2)
		p.read("停机后的请求", 2, 1, 0)
		time.Sleep(time.Hour)
		p.built("停机后不再重建", 2)
	})
	cacheTest(t, "间隔内停机", func(t *testing.T, p *cacheProbe) {
		p.write(1, 20*ms, nil)
		p.read("首次构建", 1, 1, 20*ms)
		p.write(2, 20*ms, nil)
		var wg sync.WaitGroup
		wg.Go(func() { p.read("等间隔的请求", 2, 1, 10*ms) })
		time.Sleep(10 * ms)
		p.stop()
		wg.Wait()
	})
}
