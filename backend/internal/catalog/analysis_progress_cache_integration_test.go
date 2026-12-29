package catalog

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// progressQueryCounter 记录全库分析进度聚合实际执行的次数。
type progressQueryCounter struct {
	Queryer
	aggregates atomic.Int32
}

func (c *progressQueryCounter) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if strings.Contains(query, "WITH track_status AS") {
		c.aggregates.Add(1)
	}
	return c.Queryer.QueryRowContext(ctx, query, args...)
}

// L8：进度缓存进程内共享。并发读取只聚合一次；2 分钟内复用旧计数；过期或参数变化后重查。
func TestPostgreSQLAnalysisProgressCacheSharesOneAggregate(t *testing.T) {
	f := newPlacementFixture(t)
	release := f.release("进度专辑")
	eligible := func(id string) {
		t.Helper()
		f.exec(`UPDATE tracks SET source_size=1024,source_modified_at=now() WHERE id=$1::uuid`, id)
	}
	eligible(f.track(release, "第一首", "present", 120))
	counter := &progressQueryCounter{Queryer: f.database}
	store := NewStore(counter)
	cache := &AnalysisProgressCache{}
	ctx := t.Context()
	load := func(estimate bool) TrackAnalysisProgress {
		t.Helper()
		progress, err := cache.Load(ctx, store, 1, "model-a", 1, estimate)
		if err != nil {
			t.Fatal(err)
		}
		return progress
	}

	var wg sync.WaitGroup
	results := make([]TrackAnalysisProgress, 16)
	for i := range results {
		wg.Go(func() {
			progress, err := cache.Load(ctx, store, 1, "model-a", 1, false)
			if err != nil {
				t.Error(err)
			}
			results[i] = progress
		})
	}
	wg.Wait()
	if got := counter.aggregates.Load(); got != 1 {
		t.Fatalf("16 个并发读取聚合了 %d 次，期望 1 次", got)
	}
	for i, progress := range results {
		if progress.Total != 1 {
			t.Fatalf("第 %d 个读取的总数为 %d，期望 1", i, progress.Total)
		}
	}

	// 2 分钟内新增曲目仍复用上次计数，不再聚合。
	eligible(f.track(release, "第二首", "present", 120))
	if got := load(false); got.Total != 1 || counter.aggregates.Load() != 1 {
		t.Fatalf("缓存期内读到 %+v，聚合 %d 次，期望复用总数 1", got, counter.aggregates.Load())
	}
	// 把上次查询时间往回拨，不实际等待：将近两分钟时仍复用，满两分钟后重查。
	cache.at = cache.at.Add(-110 * time.Second)
	if got := load(false); got.Total != 1 || counter.aggregates.Load() != 1 {
		t.Fatalf("将近两分钟时读到 %+v，聚合 %d 次，期望仍复用总数 1", got, counter.aggregates.Load())
	}
	cache.at = cache.at.Add(-10 * time.Second)
	if got := load(false); got.Total != 2 || counter.aggregates.Load() != 2 {
		t.Fatalf("过期后读到 %+v，聚合 %d 次，期望重查得到总数 2", got, counter.aggregates.Load())
	}
	// 参数不同（例如开始估算剩余时间）时不复用。
	load(true)
	if got := counter.aggregates.Load(); got != 3 {
		t.Fatalf("参数变化后聚合 %d 次，期望 3 次", got)
	}
	load(true)
	if got := counter.aggregates.Load(); got != 3 {
		t.Fatalf("同参数再次读取聚合 %d 次，期望仍为 3 次", got)
	}
}
