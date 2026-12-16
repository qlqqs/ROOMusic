package playback

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
)

func workerTestSettings(workers int, sonic bool) *AnalysisSettings {
	settings := NewAnalysisSettings(nil, AnalysisDeployment{SonicAllowed: true, SonicReady: sonic, LoudnessAvailable: true, WorkersFromEnv: workers})
	settings.current = settings.view(sonic, false, workers, loudnessLibrary)
	return settings
}

type workerTestAnalyzer struct {
	calls   atomic.Int32
	cancel  context.CancelFunc
	analyze func(context.Context, *os.File) (analysis.Result, error)
}

func (*workerTestAnalyzer) Version() int16 { return analysis.Version }
func (a *workerTestAnalyzer) Analyze(ctx context.Context, file *os.File, _, _ *int32) (analysis.Result, error) {
	call := a.calls.Add(1)
	if a.analyze != nil {
		return a.analyze(ctx, file)
	}
	if call == 1 {
		return analysis.Result{}, &analysis.Failure{Category: "ffmpeg_exit", Err: errors.New("synthetic decode failure")}
	}
	if a.cancel != nil {
		a.cancel()
	}
	return analysis.Result{}, ctx.Err()
}

func (a *workerTestAnalyzer) AnalyzePCM(ctx context.Context, _ io.Reader, _ analysis.PCMInput) (analysis.Result, error) {
	return a.Analyze(ctx, nil, nil, nil)
}

func TestAnalysisWorkerWaitsForScanWithoutAnalyzing(t *testing.T) {
	fixture := newPlaybackFixture(t)
	fixture.insertPlayableFLAC(t, "first.flac")
	analyzer := &workerTestAnalyzer{}
	worker := NewAnalysisWorker(fixture.database, nil, analyzer, func(context.Context) (bool, error) {
		return true, nil
	}, workerTestSettings(1, false), nil, nil)
	cancel, stopped := runAnalysisWorker(t, worker)
	waitForAnalysisWorkerState(t, worker, "waiting_for_scan")
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	if analyzer.calls.Load() != 0 {
		t.Fatalf("Analyze called %d times while scan active", analyzer.calls.Load())
	}
	if worker.State() != "waiting_for_scan" {
		t.Fatalf("state = %q, want waiting_for_scan", worker.State())
	}
}

func TestAnalysisWorkerPersistsFailureAndContinuesToNextCandidate(t *testing.T) {
	fixture := newPlaybackFixture(t)
	fixture.insertPlayableFLAC(t, "first.flac")
	fixture.insertPlayableFLAC(t, "second.flac")
	candidates, err := catalog.NewStore(fixture.database).ListAnalysisCandidates(context.Background(), analysis.Version, 10, catalog.AnalysisCandidateFilter{Loudness: true})
	if err != nil || len(candidates) != 2 {
		t.Fatalf("candidates = %d, err=%v", len(candidates), err)
	}
	firstID, secondID := candidates[0].TrackID, candidates[1].TrackID
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	analyzer := &workerTestAnalyzer{cancel: cancel}
	worker := NewAnalysisWorker(fixture.database, nil, analyzer, func(context.Context) (bool, error) { return false, nil }, workerTestSettings(1, false), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	worker.Run(ctx)
	if analyzer.calls.Load() != 2 {
		t.Fatalf("Analyze called %d times, want failure then next candidate", analyzer.calls.Load())
	}
	var status, category string
	if err := fixture.database.QueryRow(`SELECT status,failure_category FROM track_analyses WHERE track_id=$1::uuid`, firstID).Scan(&status, &category); err != nil {
		t.Fatalf("read failed analysis: %v", err)
	}
	if status != "failed" || category != "ffmpeg_exit" {
		t.Fatalf("first analysis = %s/%s", status, category)
	}
	var secondRows int
	if err := fixture.database.QueryRow(`SELECT count(*) FROM track_analyses WHERE track_id=$1::uuid`, secondID).Scan(&secondRows); err != nil {
		t.Fatal(err)
	}
	if secondRows != 0 {
		t.Fatalf("second analysis unexpectedly persisted after cancellation: %d rows", secondRows)
	}
}

func TestAnalysisWorkerRunReturnsWhenContextIsCanceled(t *testing.T) {
	fixture := newPlaybackFixture(t)
	fixture.insertPlayableFLAC(t, "first.flac")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	worker := NewAnalysisWorker(fixture.database, nil, &workerTestAnalyzer{}, func(context.Context) (bool, error) { return false, nil }, workerTestSettings(1, false), nil, nil)
	worker.Run(ctx)
	if worker.State() != "idle" {
		t.Fatalf("state = %q after canceled Run", worker.State())
	}
}

func TestAnalysisWorkerStartsNextTrackWithoutFixedDelay(t *testing.T) {
	fixture := newPlaybackFixture(t)
	fixture.insertPlayableFLAC(t, "first.flac")
	fixture.insertPlayableFLAC(t, "second.flac")
	started := make(chan time.Time, 2)
	analyzer := &workerTestAnalyzer{analyze: func(context.Context, *os.File) (analysis.Result, error) {
		started <- time.Now()
		return successfulWorkerAnalysis(), nil
	}}
	worker := NewAnalysisWorker(fixture.database, nil, analyzer,
		func(context.Context) (bool, error) { return false, nil }, workerTestSettings(1, false), nil, analysisWorkerTestLogger())
	runAnalysisWorker(t, worker)

	first := receiveAnalysisWorkerEvent(t, started)
	// 数据库往返留出 1.8 秒；旧实现即使分析瞬间结束也会等待至少 2 秒。
	const maxInterval = 1800 * time.Millisecond
	deadline := time.NewTimer(time.Until(first.Add(maxInterval)))
	defer deadline.Stop()
	select {
	case second := <-started:
		if interval := second.Sub(first); interval >= maxInterval {
			t.Fatalf("连续两首间隔 %s，期望小于 1.8 秒", interval)
		}
	case <-deadline.C:
		t.Fatal("第一首开始后 1.8 秒内未开始下一首")
	}
}

func TestAnalysisWorkerPrioritizesPendingQueueTracks(t *testing.T) {
	fixture := newPlaybackFixture(t)
	for _, path := range []string{"a.flac", "b.flac", "c.flac", "d.flac", "e.flac"} {
		fixture.insertPlayableFLAC(t, path)
	}
	store := catalog.NewStore(fixture.database)
	ctx := t.Context()
	candidates, err := store.ListAnalysisCandidates(ctx, analysis.Version, 10, catalog.AnalysisCandidateFilter{Loudness: true})
	if err != nil || len(candidates) != 5 {
		t.Fatalf("初始候选数 = %d，错误 %v，期望 5", len(candidates), err)
	}
	ordinary, earlier, later, done, cooling := candidates[0], candidates[1], candidates[2], candidates[3], candidates[4]
	duration := int32(1000)
	if err := store.SaveTrackAnalysis(ctx, done, analysis.Version, catalog.TrackAnalysisResult{
		Status: "done", DurationMS: &duration, Waveform: []byte{1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveTrackAnalysis(ctx, cooling, analysis.Version, catalog.TrackAnalysisResult{
		Status: "failed", FailureCategory: "ffmpeg_exit",
	}); err != nil {
		t.Fatal(err)
	}

	started := make(chan string, len(candidates))
	analyzer := &workerTestAnalyzer{analyze: func(_ context.Context, file *os.File) (analysis.Result, error) {
		started <- filepath.Base(file.Name())
		return successfulWorkerAnalysis(), nil
	}}
	worker := NewAnalysisWorker(fixture.database, nil, analyzer, func(context.Context) (bool, error) { return false, nil },
		workerTestSettings(1, false), func() []string { return []string{done.TrackID, cooling.TrackID, later.TrackID, earlier.TrackID} }, analysisWorkerTestLogger())
	cancel, stopped := runAnalysisWorker(t, worker)
	for _, candidate := range []catalog.TrackAnalysisCandidate{later, earlier, ordinary} {
		if got := receiveAnalysisWorkerEvent(t, started); got != candidate.RelativePath {
			t.Fatalf("分析曲目 %q，期望 %q", got, candidate.RelativePath)
		}
	}
	waitForAnalysisWorkerState(t, worker, "idle")
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	if calls := analyzer.calls.Load(); calls != 3 {
		t.Fatalf("分析了 %d 首，期望只分析两首优先曲目和一首普通曲目", calls)
	}
}

func TestAnalysisWorkerAnalyzesOnlyPriorityTracksDuringScan(t *testing.T) {
	fixture := newPlaybackFixture(t)
	ordinary := fixture.insertPlayableFLAC(t, "ordinary.flac")
	first := fixture.insertPlayableFLAC(t, "priority-first.flac")
	second := fixture.insertPlayableFLAC(t, "priority-second.flac")
	started := make(chan string, 3)
	analyzer := &workerTestAnalyzer{analyze: func(_ context.Context, file *os.File) (analysis.Result, error) {
		started <- filepath.Base(file.Name())
		return successfulWorkerAnalysis(), nil
	}}
	worker := NewAnalysisWorker(fixture.database, nil, analyzer, func(context.Context) (bool, error) { return true, nil },
		workerTestSettings(1, false), func() []string { return []string{first, second} }, analysisWorkerTestLogger())
	cancel, stopped := runAnalysisWorker(t, worker)
	for _, want := range []string{"priority-first.flac", "priority-second.flac"} {
		if got := receiveAnalysisWorkerEvent(t, started); got != want {
			t.Fatalf("扫描期间开始分析 %q，期望 %q", got, want)
		}
	}
	waitForAnalysisWorkerState(t, worker, "waiting_for_scan")
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	if calls := analyzer.calls.Load(); calls != 2 {
		t.Fatalf("扫描期间分析了 %d 首，期望只分析两首优先曲目", calls)
	}
	candidates, err := catalog.NewStore(fixture.database).ListAnalysisCandidates(t.Context(), analysis.Version, 10, catalog.AnalysisCandidateFilter{Loudness: true})
	if err != nil || len(candidates) != 1 || candidates[0].TrackID != ordinary {
		t.Fatalf("扫描结束前的待分析曲目 = %+v，错误 %v，期望只剩普通曲目", candidates, err)
	}
}

func TestAnalysisWorkerLimitsConcurrentTracksAndJoinsRunners(t *testing.T) {
	fixture := newPlaybackFixture(t)
	priority := make([]string, 0, 4)
	for _, path := range []string{"a.flac", "b.flac", "c.flac", "d.flac"} {
		priority = append(priority, fixture.insertPlayableFLAC(t, path))
	}
	started := make(chan string, len(priority))
	canceled := make(chan string, len(priority))
	exited := make(chan string, len(priority))
	finishTrack := make(chan struct{}, 1)
	exitGate := make(chan struct{})
	allowExit := sync.OnceFunc(func() { close(exitGate) })
	defer allowExit()
	analyzer := &workerTestAnalyzer{analyze: func(ctx context.Context, file *os.File) (analysis.Result, error) {
		path := filepath.Base(file.Name())
		started <- path
		defer func() { exited <- path }()
		select {
		case <-finishTrack:
			return successfulWorkerAnalysis(), nil
		case <-ctx.Done():
			canceled <- path
			<-exitGate
			return analysis.Result{}, ctx.Err()
		}
	}}
	worker := NewAnalysisWorker(fixture.database, nil, analyzer, func(context.Context) (bool, error) { return false, nil },
		workerTestSettings(2, false), func() []string { return priority }, analysisWorkerTestLogger())
	cancel, stopped := runAnalysisWorker(t, worker)
	active := make(map[string]bool)
	seen := make(map[string]bool)
	recordStart := func() {
		path := receiveAnalysisWorkerEvent(t, started)
		if seen[path] {
			t.Fatalf("同一曲目启动了多次：%q", path)
		}
		seen[path] = true
		active[path] = true
	}
	recordStart()
	recordStart()
	if got := worker.State(); got != "running" {
		t.Fatalf("两首正在分析时状态为 %q，期望 running", got)
	}
	select {
	case path := <-started:
		t.Fatalf("两首尚未完成时启动了第三次分析：%q", path)
	case <-time.After(200 * time.Millisecond):
	}
	finishTrack <- struct{}{}
	delete(active, receiveAnalysisWorkerEvent(t, exited))
	recordStart()
	cancel()
	for range 2 {
		path := receiveAnalysisWorkerEvent(t, canceled)
		if !active[path] {
			t.Fatalf("收到非在途曲目的取消通知：%q", path)
		}
		delete(active, path)
	}
	select {
	case <-stopped:
		t.Fatal("分析协程仍在处理取消时 Run 已返回")
	case <-time.After(100 * time.Millisecond):
	}
	allowExit()
	waitForAnalysisWorkerStop(t, stopped)
	if len(exited) != 2 || analyzer.calls.Load() != 3 || worker.State() == "running" {
		t.Fatalf("Run 返回时剩余退出通知 %d，分析调用 %d，状态 %q", len(exited), analyzer.calls.Load(), worker.State())
	}
}

func TestAnalysisWorkerKeepsScanErrorBackoffAfterCompletion(t *testing.T) {
	fixture := newPlaybackFixture(t)
	fixture.insertPlayableFLAC(t, "first.flac")
	fixture.insertPlayableFLAC(t, "second.flac")
	started := make(chan struct{}, 2)
	finishTrack := make(chan struct{})
	analyzer := &workerTestAnalyzer{analyze: func(ctx context.Context, _ *os.File) (analysis.Result, error) {
		started <- struct{}{}
		select {
		case <-finishTrack:
			return successfulWorkerAnalysis(), nil
		case <-ctx.Done():
			return analysis.Result{}, ctx.Err()
		}
	}}
	var scanChecks atomic.Int32
	scanError := make(chan struct{})
	rechecked := make(chan struct{}, 1)
	worker := NewAnalysisWorker(fixture.database, nil, analyzer, func(context.Context) (bool, error) {
		switch scanChecks.Add(1) {
		case 1:
			return false, nil
		case 2:
			close(scanError)
		case 3:
			rechecked <- struct{}{}
		}
		return false, errors.New("合成的扫描状态查询失败")
	}, workerTestSettings(2, false), nil, analysisWorkerTestLogger())
	runAnalysisWorker(t, worker)
	receiveAnalysisWorkerEvent(t, started)
	receiveAnalysisWorkerEvent(t, scanError)
	close(finishTrack)
	select {
	case <-rechecked:
		t.Fatal("在途分析完成后立刻重查了扫描状态，期望继续等待数据库退避")
	case <-time.After(time.Second):
	}
	counts, err := catalog.NewStore(fixture.database).AnalysisProgress(t.Context(), analysis.Version, "", 0, false)
	if err != nil || counts.Analyzed != 1 {
		t.Fatalf("已完成分析 = %d，错误 %v，期望在途曲目已保存", counts.Analyzed, err)
	}
}

func successfulWorkerAnalysis() analysis.Result {
	duration := int32(1000)
	return analysis.Result{DurationMS: &duration, Waveform: []byte{1}}
}

func analysisWorkerTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func runAnalysisWorker(t *testing.T, worker *AnalysisWorker) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		worker.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		waitForAnalysisWorkerStop(t, stopped)
	})
	return cancel, stopped
}

func waitForAnalysisWorkerStop(t *testing.T, stopped <-chan struct{}) {
	t.Helper()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("取消后 Run 未在 5 秒内返回")
	}
}

func waitForAnalysisWorkerState(t *testing.T, worker *AnalysisWorker, want string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for worker.State() != want {
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatalf("分析状态 = %q，期望 %q", worker.State(), want)
		}
	}
}

func receiveAnalysisWorkerEvent[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("等待分析事件超过 5 秒")
		var zero T
		return zero
	}
}
