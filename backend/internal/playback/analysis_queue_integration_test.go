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
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

type analysisQueueQueries struct {
	*sql.DB
	candidates atomic.Int32
	markers    atomic.Int32
	retries    atomic.Int32
	aggregates atomic.Int32
}

func (q *analysisQueueQueries) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if strings.Contains(query, "FROM candidates WHERE (needs_loudness OR needs_embedding)") && !strings.Contains(query, "array_position(") {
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
	case strings.Contains(query, "WITH track_status AS"):
		q.aggregates.Add(1)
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
	worker.pageSize = 100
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

func TestPostgreSQLAnalysisQueueLoudnessModes(t *testing.T) {
	f := newPlaybackFixture(t)
	queued := f.insertPlayableFLAC(t, "queued.flac")
	explicit := f.insertPlayableFLAC(t, "explicit.flac")
	ordinary := f.insertPlayableFLAC(t, "ordinary.flac")
	settings := loadWorkerSettings(t, f, 1)
	var upcoming atomic.Pointer[[]string]
	queries := &analysisQueueQueries{DB: f.database}
	analyzer := &workerTestAnalyzer{analyze: func(context.Context, *os.File) (analysis.Result, error) {
		result := successfulWorkerAnalysis()
		lufs, peak := -20.0, -10.0
		result.IntegratedLUFS, result.TruePeakDBTP = &lufs, &peak
		return result, nil
	}}
	startWorker := func(priorities ...string) (*AnalysisWorker, context.CancelFunc, <-chan struct{}) {
		t.Helper()
		worker := NewAnalysisWorker(queries, nil, analyzer, func(context.Context) (bool, error) { return false, nil },
			settings, func() []string {
				if ids := upcoming.Load(); ids != nil {
					return *ids
				}
				return nil
			}, analysisWorkerTestLogger())
		worker.setWaitingState("waiting_for_scan")
		worker.Prioritize(priorities...)
		cancel, stopped := runAnalysisWorker(t, worker)
		return worker, cancel, stopped
	}
	store := catalog.NewStore(f.database)
	requireResult := func(id, status string) {
		t.Helper()
		result, err := store.LoadTrackAnalysis(t.Context(), id, analysis.Version)
		if err != nil || result.Status != status {
			t.Fatalf("曲目 %s 响度状态 = %s，错误 %v，期望 %s", id, result.Status, err, status)
		}
		if status == "done" && (result.Analysis == nil || result.Analysis.Waveform.Points != 1 ||
			result.Analysis.TrackGainDB == nil || *result.Analysis.TrackGainDB != 6) {
			t.Fatalf("曲目 %s 响度结果缺少预期增益或波形：%+v", id, result.Analysis)
		}
	}
	requireRows := func(want int) {
		t.Helper()
		var count int
		if err := f.database.QueryRowContext(t.Context(), "SELECT count(*) FROM track_analyses").Scan(&count); err != nil || count != want {
			t.Fatalf("响度分析行数 = %d，错误 %v，期望 %d", count, err, want)
		}
	}

	setWorkerLoudnessMode(t, settings, loudnessOff)
	upcoming.Store(&[]string{queued})
	worker, cancel, stopped := startWorker(explicit)
	waitForAnalysisWorkerState(t, worker, "idle")
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	requireRows(0)
	if analyzer.calls.Load() != 0 || queries.candidates.Load() != 0 {
		t.Fatalf("关闭后执行响度分析 %d 次，查全库候选 %d 次", analyzer.calls.Load(), queries.candidates.Load())
	}

	setWorkerLoudnessMode(t, settings, loudnessPlayback)
	upcoming.Store(nil)
	worker, _, _ = startWorker()
	waitForAnalysisWorkerState(t, worker, "idle")
	requireRows(0)
	upcoming.Store(&[]string{queued})
	worker.Prioritize(explicit)
	provider := NewAnalysisProgressProvider(f.database, analysis.Version, worker)
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 3, Analyzed: 2, State: "off"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 3, State: "unavailable"}},
	})
	waitForAnalysisWorkerState(t, worker, "idle")
	requireRows(2)
	requireResult(queued, "done")
	requireResult(explicit, "done")
	requireResult(ordinary, "pending")
	if queries.candidates.Load() != 0 {
		t.Fatalf("播放挡位仍查了 %d 次全库候选", queries.candidates.Load())
	}

	setWorkerLoudnessMode(t, settings, loudnessLibrary)
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 3, Analyzed: 3, State: "idle"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 3, State: "unavailable"}},
	})
	requireResult(ordinary, "done")
	setWorkerLoudnessMode(t, settings, loudnessOff)
	requireRows(3)
	requireResult(queued, "done")
}

func TestPostgreSQLAnalysisQueueProgressLoudnessModes(t *testing.T) {
	f := newPlaybackFixture(t)
	store := catalog.NewStore(f.database)
	ctx := t.Context()
	both := sonicTestCandidate(t, store, f.insertPlayableFLAC(t, "both.flac"))
	sonicOnly := sonicTestCandidate(t, store, f.insertPlayableFLAC(t, "sonic.flac"))
	anotherSonic := sonicTestCandidate(t, store, f.insertPlayableFLAC(t, "another-sonic.flac"))
	loudnessOnly := sonicTestCandidate(t, store, f.insertPlayableFLAC(t, "loudness.flac"))
	sonicFailed := sonicTestCandidate(t, store, f.insertPlayableFLAC(t, "sonic-failed.flac"))
	saveSonicTestLoudness(t, store, both)
	saveSonicTestLoudness(t, store, loudnessOnly)
	if err := store.SaveTrackAnalysis(ctx, sonicOnly, analysis.Version, catalog.TrackAnalysisResult{
		Status: "failed", FailureCategory: "ffmpeg_exit",
	}); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []catalog.TrackAnalysisCandidate{both, sonicOnly, anotherSonic} {
		if err := store.SaveTrackEmbedding(ctx, candidate, sonic.Model, sonic.TagsVersion, sonicTestEmbedding(), make([]byte, sonic.TagCount*2), ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveTrackEmbedding(ctx, sonicFailed, sonic.Model, sonic.TagsVersion, nil, nil, "embed_exit"); err != nil {
		t.Fatal(err)
	}

	settings := loadWorkerSettings(t, f, 1)
	worker := NewAnalysisWorker(f.database, nil, &workerTestAnalyzer{}, nil, settings, nil, analysisWorkerTestLogger())
	for _, tc := range []struct {
		name, mode                  string
		enabled, paused             bool
		analyzed, failed            int64
		state, loudness, sonicState string
	}{
		{"library-loudness", loudnessLibrary, false, false, 2, 1, "idle", "idle", "unavailable"},
		{"library-combined", loudnessLibrary, true, false, 1, 1, "idle", "idle", "idle"},
		{"playback-sonic-paused", loudnessPlayback, true, true, 3, 1, "paused", "off", "paused"},
		{"off-sonic-enabled", loudnessOff, true, false, 3, 1, "idle", "off", "idle"},
		{"off-sonic-disabled", loudnessOff, false, false, 2, 1, "off", "off", "unavailable"},
		{"playback-sonic-disabled", loudnessPlayback, false, false, 2, 1, "off", "off", "unavailable"},
		{"deployment-unavailable", "", false, false, 2, 1, "unavailable", "unavailable", "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := worker
			if tc.mode == "" {
				current = nil
			} else {
				updateWorkerSettings(t, settings, AnalysisSettingsUpdate{LoudnessMode: &tc.mode, SonicEnabled: &tc.enabled})
				if tc.enabled {
					setWorkerPaused(t, settings, tc.paused)
				}
			}
			progress, loudness, err := NewAnalysisProgressProvider(f.database, analysis.Version, current).LoadQueueProgress(ctx)
			want := AnalysisProgress{
				AnalysisCounts: AnalysisCounts{Total: 5, Analyzed: tc.analyzed, Failed: tc.failed, State: tc.state},
				Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 5, Analyzed: 3, Failed: 1, State: tc.sonicState}},
			}
			wantLoudness := AnalysisCounts{Total: 5, Analyzed: 2, Failed: 1, State: tc.loudness, LoudnessMode: tc.mode}
			if err != nil || progress != want || loudness != wantLoudness {
				t.Fatalf("进度 = %+v，响度队列 = %+v，错误 %v，期望 %+v、%+v", progress, loudness, err, want, wantLoudness)
			}
		})
	}
}
