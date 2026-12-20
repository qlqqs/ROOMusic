package playback

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
)

type progressAggregateCounter struct {
	catalog.Queryer
	aggregates atomic.Int32
}

func (c *progressAggregateCounter) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if strings.Contains(query, "WITH track_status AS") {
		c.aggregates.Add(1)
	}
	return c.Queryer.QueryRowContext(ctx, query, args...)
}

// L8：进度页、后台队列面板与“相似曲目”入口共用一个提供者；多个用户并发读取只做一次全库聚合。
func TestPostgreSQLAnalysisProgressProviderSharesAggregate(t *testing.T) {
	f := newPlaybackFixture(t)
	f.insertPlayableFLAC(t, "shared.flac")
	counter := &progressAggregateCounter{Queryer: f.database}
	provider := NewAnalysisProgressProvider(counter, analysis.Version, nil)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			var err error
			var progress AnalysisProgress
			if i%2 == 0 {
				progress, err = provider.LoadProgress(t.Context())
			} else {
				progress, _, err = provider.LoadQueueProgress(t.Context())
			}
			if err != nil || progress.Total != 1 {
				t.Errorf("进度 %+v，错误 %v，期望共 1 首", progress, err)
			}
		})
	}
	wg.Wait()
	if got := counter.aggregates.Load(); got != 1 {
		t.Fatalf("8 次并发读取聚合了 %d 次，期望 1 次", got)
	}
}
