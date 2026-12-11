package playback

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
)

type analysisQueueQueries struct {
	*sql.DB
	candidates atomic.Int32
	markers    atomic.Int32
	retries    atomic.Int32
}

func (q *analysisQueueQueries) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if strings.Contains(query, "FROM candidates WHERE (needs_loudness OR needs_embedding)") && len(args) == 5 {
		q.candidates.Add(1)
	}
	return q.DB.QueryContext(ctx, query, args...)
}

func (q *analysisQueueQueries) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	switch {
	case strings.Contains(query, catalog.ChangedScanTimeSQL):
		q.markers.Add(1)
	case strings.Contains(query, "min(") && strings.Contains(query, "track_analyses"):
		q.retries.Add(1)
	}
	return q.DB.QueryRowContext(ctx, query, args...)
}

func TestPostgreSQLAnalysisQueueBatchAndIdleMarkers(t *testing.T) {
	f := newPlaybackFixture(t)
	const backlog = 205
	for i := range backlog {
		f.insertPlayableFLAC(t, fmt.Sprintf("合成目录/曲目%03d.flac", i))
	}
	var processed, embedded atomic.Int32
	queries := &analysisQueueQueries{DB: f.database}
	analyzer := &workerTestAnalyzer{analyze: func(context.Context, *os.File) (analysis.Result, error) {
		processed.Add(1)
		return successfulWorkerAnalysis(), nil
	}}
	worker := NewAnalysisWorker(queries, nil, analyzer, func(context.Context) (bool, error) { return false, nil }, workerTestSettings(1, true), nil, analysisWorkerTestLogger()).
		WithSonic(workerTestSonicAnalyzer{analyze: func(context.Context, *os.File, *int32, *int32) ([]byte, error) {
			embedded.Add(1)
			return sonicTestEmbedding(), nil
		}})
	worker.setWaitingState("waiting_for_scan")
	cancel, stopped := runAnalysisWorker(t, worker)
	// 等到整批结果已落库且调度进入空闲，再独立执行后续空闲轮询。
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for processed.Load() != backlog || embedded.Load() != backlog || worker.State() != "idle" || queries.retries.Load() == 0 {
		select {
		case <-deadline.C:
			t.Fatalf("等待积压耗尽超时，已分析 %d，已向量化 %d，状态 %s，候选查询 %d", processed.Load(), embedded.Load(), worker.State(), queries.candidates.Load())
		case <-ticker.C:
		}
	}
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	var saved, sonicSaved int
	if err := f.database.QueryRowContext(t.Context(), `SELECT
 (SELECT count(*) FROM track_analyses WHERE status='done'),
 (SELECT count(*) FROM track_embeddings WHERE status='done')`).Scan(&saved, &sonicSaved); err != nil || saved != backlog || sonicSaved != backlog {
		t.Fatalf("响度和声音分析各落库 %d、%d 首，期望各 %d，错误 %v", saved, sonicSaved, backlog, err)
	}
	if n := queries.candidates.Load(); n != 4 {
		t.Fatalf("205 首候选应读取 3 页和 1 次空页，实际 %d 次", n)
	}

	markers, retries := queries.markers.Load(), queries.retries.Load()
	for range 3 {
		item, state, err := worker.nextCandidate(t.Context(), nil)
		if err != nil || item != nil || state != "idle" {
			t.Fatalf("积压耗尽后应空闲，实际 %+v、%s、%v", item, state, err)
		}
	}
	if queries.markers.Load() != markers+3 || queries.candidates.Load() != 4 || queries.retries.Load() != retries {
		t.Fatalf("空闲时扫描标记、候选和失败期限查询增量为 %d、%d、%d", queries.markers.Load()-markers, queries.candidates.Load()-4, queries.retries.Load()-retries)
	}

	track := f.insertPlayableFLAC(t, "合成目录/新曲目.flac")
	f.exec(t, `WITH finished AS (
 INSERT INTO scan_runs(id,status,started_at,finished_at,feedback_version,report_state)
 VALUES($1,'succeeded',now(),now(),1,'ready') RETURNING id
 ) INSERT INTO scan_catalog_changes(scan_run_id,entity_kind,entity_id,existed_before,present_before,present_after,change_mask,classification)
 SELECT id,'track',$2,false,false,true,1,'added' FROM finished`, uuid.New(), track)
	item, state, err := worker.nextCandidate(t.Context(), nil)
	if err != nil || item == nil || item.TrackID != track || state != "" || queries.candidates.Load() != 5 {
		t.Fatalf("扫描变更应唤醒候选查询，实际 %+v、%s、%v，累计候选查询 %d 次", item, state, err, queries.candidates.Load())
	}
}
