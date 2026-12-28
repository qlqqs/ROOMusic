package playback

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
)

func loadWorkerSettings(t *testing.T, f *playbackFixture, workers int) *AnalysisSettings {
	t.Helper()
	settings := NewAnalysisSettings(f.database, AnalysisDeployment{
		SonicAllowed: true, SonicReady: true, LoudnessAvailable: true, WorkersFromEnv: workers,
	})
	if err := settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return settings
}

func updateWorkerSettings(t *testing.T, settings *AnalysisSettings, patch AnalysisSettingsUpdate) AudioAnalysisSettings {
	t.Helper()
	got, err := settings.Update(t.Context(), patch)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func setWorkerSonic(t *testing.T, settings *AnalysisSettings, enabled bool) {
	t.Helper()
	updateWorkerSettings(t, settings, AnalysisSettingsUpdate{SonicEnabled: &enabled})
}

func setWorkerPaused(t *testing.T, settings *AnalysisSettings, paused bool) {
	t.Helper()
	updateWorkerSettings(t, settings, AnalysisSettingsUpdate{SonicPaused: &paused})
}

func setWorkerLoudnessMode(t *testing.T, settings *AnalysisSettings, mode string) {
	t.Helper()
	updateWorkerSettings(t, settings, AnalysisSettingsUpdate{LoudnessMode: &mode})
}

func waitAnalysisProgress(t *testing.T, provider AnalysisProgressProvider, want AnalysisProgress) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		expireAnalysisProgress(provider)
		got, err := provider.LoadProgress(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got == want {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("进度 = %+v，期望 %+v", got, want)
		case <-ticker.C:
		}
	}
}

// expireAnalysisProgress 清空提供者的进程内进度缓存。计数最多滞后 2 分钟，用例在数据变化后要立即读到新计数，不等缓存过期。
func expireAnalysisProgress(provider AnalysisProgressProvider) {
	provider.(*analysisProgressProvider).counts = &catalog.AnalysisProgressCache{}
}

func requireNoEmbeddings(t *testing.T, f *playbackFixture) {
	t.Helper()
	var count int
	if err := f.database.QueryRow("SELECT count(*) FROM track_embeddings").Scan(&count); err != nil || count != 0 {
		t.Fatalf("取消后向量结果行数 = %d，错误 %v，期望 0", count, err)
	}
}

func TestPostgreSQLAnalysisWorkerSonicRuntimeToggle(t *testing.T) {
	f := newPlaybackFixture(t)
	store := catalog.NewStore(f.database)
	for _, name := range []string{"one.flac", "two.flac"} {
		id := f.insertPlayableFLAC(t, name)
		saveSonicTestLoudness(t, store, sonicTestCandidate(t, store, id))
	}
	settings := loadWorkerSettings(t, f, 1)
	started := make(chan string, 8)
	canceled := make(chan string, 8)
	finish := make(chan struct{})
	loudnessStarted := make(chan string, 4)
	loudness := &workerTestAnalyzer{analyze: func(_ context.Context, file *os.File) (analysis.Result, error) {
		loudnessStarted <- filepath.Base(file.Name())
		return successfulWorkerAnalysis(), nil
	}}
	runner := workerTestSonicAnalyzer{analyze: func(ctx context.Context, file *os.File, _, _ *int32) ([]byte, error) {
		name := filepath.Base(file.Name())
		started <- name
		select {
		case <-ctx.Done():
			canceled <- name
			// 即使执行器返回可用结果，取消的分析也必须丢弃。
			return sonicTestEmbedding(), nil
		case <-finish:
			return sonicTestEmbedding(), nil
		}
	}}
	worker := NewAnalysisWorker(f.database, nil, loudness, func(context.Context) (bool, error) { return false, nil },
		settings, nil, analysisWorkerTestLogger()).WithSonic(runner)
	// 明确先耗尽仅响度的候选页，再启动调度，覆盖较晚开启声音分析的情景。
	sonicTestNextCandidate(t, worker, "")
	if !worker.exhausted {
		t.Fatal("未建立候选耗尽状态")
	}
	provider := NewAnalysisProgressProvider(f.database, analysis.Version, worker)
	worker.setWaitingState("waiting_for_scan")
	runAnalysisWorker(t, worker)
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 2, Analyzed: 2, State: "idle"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 2, State: "unavailable"}},
	})
	setWorkerSonic(t, settings, true)
	first := receiveAnalysisWorkerEvent(t, started)
	f.insertPlayableFLAC(t, "new.flac")
	setWorkerSonic(t, settings, false)
	if got := receiveAnalysisWorkerEvent(t, canceled); got != first {
		t.Fatalf("取消 %s，期望 %s", got, first)
	}
	if got := receiveAnalysisWorkerEvent(t, loudnessStarted); got != "new.flac" {
		t.Fatalf("关闭时响度分析 %s，期望 new.flac", got)
	}
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 3, Analyzed: 3, State: "idle"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 3, State: "unavailable"}},
	})
	requireNoEmbeddings(t, f)
	if len(started) != 0 {
		t.Fatal("关闭后又启动了声音分析")
	}
	setWorkerSonic(t, settings, true)
	close(finish)
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 3, Analyzed: 3, State: "idle"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 3, Analyzed: 3, State: "idle"}},
	})
}

func TestPostgreSQLAnalysisWorkerSonicRechecksToggleAfterLoudness(t *testing.T) {
	f := newPlaybackFixture(t)
	f.insertPlayableFLAC(t, "both.flac")
	settings := loadWorkerSettings(t, f, 1)
	setWorkerSonic(t, settings, true)
	started, finish := make(chan struct{}, 1), make(chan struct{})
	loudness := &workerTestAnalyzer{analyze: func(ctx context.Context, _ *os.File) (analysis.Result, error) {
		started <- struct{}{}
		select {
		case <-finish:
			return successfulWorkerAnalysis(), nil
		case <-ctx.Done():
			return analysis.Result{}, ctx.Err()
		}
	}}
	var embeddingCalls atomic.Int32
	runner := workerTestSonicAnalyzer{analyze: func(context.Context, *os.File, *int32, *int32) ([]byte, error) {
		embeddingCalls.Add(1)
		return sonicTestEmbedding(), nil
	}}
	worker := NewAnalysisWorker(f.database, nil, loudness, func(context.Context) (bool, error) { return false, nil },
		settings, nil, analysisWorkerTestLogger()).WithSonic(runner)
	provider := NewAnalysisProgressProvider(f.database, analysis.Version, worker)
	runAnalysisWorker(t, worker)
	receiveAnalysisWorkerEvent(t, started)
	setWorkerSonic(t, settings, false)
	close(finish)
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 1, Analyzed: 1, State: "idle"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 1, State: "unavailable"}},
	})
	requireNoEmbeddings(t, f)
	if embeddingCalls.Load() != 0 {
		t.Fatal("响度完成后使用派发时的旧开关开始了向量分析")
	}
}

func TestPostgreSQLAnalysisWorkerSonicPauseAndResume(t *testing.T) {
	f := newPlaybackFixture(t)
	store := catalog.NewStore(f.database)
	batch := f.insertPlayableFLAC(t, "batch.flac")
	saveSonicTestLoudness(t, store, sonicTestCandidate(t, store, batch))
	settings := loadWorkerSettings(t, f, 1)
	setWorkerSonic(t, settings, true)
	var upcoming atomic.Pointer[[]string]
	started, canceled := make(chan string, 8), make(chan string, 4)
	sonicFinish, loudnessFinish := make(chan struct{}), make(chan struct{})
	loudnessStarted := make(chan string, 4)
	loudness := &workerTestAnalyzer{analyze: func(ctx context.Context, file *os.File) (analysis.Result, error) {
		loudnessStarted <- filepath.Base(file.Name())
		select {
		case <-loudnessFinish:
			return successfulWorkerAnalysis(), nil
		case <-ctx.Done():
			return analysis.Result{}, ctx.Err()
		}
	}}
	runner := workerTestSonicAnalyzer{analyze: func(ctx context.Context, file *os.File, _, _ *int32) ([]byte, error) {
		name := filepath.Base(file.Name())
		started <- name
		select {
		case <-ctx.Done():
			canceled <- name
			return nil, errors.New("合成推理取消")
		case <-sonicFinish:
			return sonicTestEmbedding(), nil
		}
	}}
	newWorker := func(s *AnalysisSettings) *AnalysisWorker {
		return NewAnalysisWorker(f.database, nil, loudness, func(context.Context) (bool, error) { return false, nil },
			s, func() []string {
				if ids := upcoming.Load(); ids != nil {
					return *ids
				}
				return nil
			}, analysisWorkerTestLogger()).WithSonic(runner)
	}
	worker := newWorker(settings)
	provider := NewAnalysisProgressProvider(f.database, analysis.Version, worker)
	cancel, stopped := runAnalysisWorker(t, worker)
	if got := receiveAnalysisWorkerEvent(t, started); got != "batch.flac" {
		t.Fatalf("先分析 %s", got)
	}
	queued := f.insertPlayableFLAC(t, "queued.flac")
	explicit := f.insertPlayableFLAC(t, "explicit.flac")
	for _, id := range []string{queued, explicit} {
		saveSonicTestLoudness(t, store, sonicTestCandidate(t, store, id))
	}
	f.insertPlayableFLAC(t, "loudness.flac")
	upcoming.Store(&[]string{queued})
	worker.Prioritize(explicit)
	setWorkerPaused(t, settings, true)
	if got := receiveAnalysisWorkerEvent(t, canceled); got != "batch.flac" {
		t.Fatalf("取消了 %s，期望 batch.flac", got)
	}
	if got := receiveAnalysisWorkerEvent(t, started); got != "queued.flac" {
		t.Fatalf("暂停后先分析 %s，期望 queued.flac", got)
	}
	requireNoEmbeddings(t, f)
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 4, State: "running"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 4, State: "running"}},
	})
	close(sonicFinish)
	if got := receiveAnalysisWorkerEvent(t, started); got != "explicit.flac" {
		t.Fatalf("暂停后的显式优先分析 %s，期望 explicit.flac", got)
	}
	if got := receiveAnalysisWorkerEvent(t, loudnessStarted); got != "loudness.flac" {
		t.Fatalf("暂停后的响度分析 %s，期望 loudness.flac", got)
	}
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 4, Analyzed: 2, State: "running"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 4, Analyzed: 2, State: "paused"}},
	})
	close(loudnessFinish)
	pausedProgress := AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 4, Analyzed: 2, State: "paused"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 4, Analyzed: 2, State: "paused"}},
	}
	waitAnalysisProgress(t, provider, pausedProgress)
	var count int
	if err := f.database.QueryRow("SELECT count(*) FROM track_embeddings WHERE track_id=$1 OR status='failed'", batch).Scan(&count); err != nil || count != 0 {
		t.Fatalf("取消的批量向量或失败结果行数 = %d，错误 %v", count, err)
	}
	cancel()
	waitForAnalysisWorkerStop(t, stopped)

	// 使用同一数据库重新载入设置并重建工作者，模拟进程重启。
	settings = loadWorkerSettings(t, f, 1)
	if got := settings.Settings(); !got.SonicPaused || got.SonicStatus != "enabled" {
		t.Fatalf("重启后设置 = %+v", got)
	}
	worker = newWorker(settings)
	provider = NewAnalysisProgressProvider(f.database, analysis.Version, worker)
	runAnalysisWorker(t, worker)
	waitAnalysisProgress(t, provider, pausedProgress)
	if len(started) != 0 {
		t.Fatal("暂停期间启动了剩余的全库分析")
	}
	setWorkerPaused(t, settings, false)
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 4, Analyzed: 4, State: "idle"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 4, Analyzed: 4, State: "idle"}},
	})
	setWorkerPaused(t, settings, true)
	waitAnalysisProgress(t, provider, AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 4, Analyzed: 4, State: "idle"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 4, Analyzed: 4, State: "paused"}},
	})
	setWorkerSonic(t, settings, false)
	setWorkerSonic(t, settings, true)
	if settings.Settings().SonicPaused || loadWorkerSettings(t, f, 1).Settings().SonicPaused {
		t.Fatal("重新开启声音分析后未清除暂停")
	}
}

func TestPostgreSQLAnalysisWorkerRuntimeConcurrency(t *testing.T) {
	f := newPlaybackFixture(t)
	for i := range 5 {
		f.insertPlayableFLAC(t, fmt.Sprintf("track-%d.flac", i))
	}
	settings := loadWorkerSettings(t, f, 1)
	type job struct {
		name   string
		finish chan struct{}
	}
	started := make(chan job, 5)
	canceled := make(chan string, 5)
	loudness := &workerTestAnalyzer{analyze: func(ctx context.Context, file *os.File) (analysis.Result, error) {
		j := job{filepath.Base(file.Name()), make(chan struct{})}
		started <- j
		select {
		case <-j.finish:
			return successfulWorkerAnalysis(), nil
		case <-ctx.Done():
			canceled <- j.name
			return analysis.Result{}, ctx.Err()
		}
	}}
	worker := NewAnalysisWorker(f.database, nil, loudness, func(context.Context) (bool, error) { return false, nil },
		settings, nil, analysisWorkerTestLogger())
	runAnalysisWorker(t, worker)
	first := receiveAnalysisWorkerEvent(t, started)
	noExtra := func() {
		t.Helper()
		select {
		case j := <-started:
			t.Fatalf("超出当前并发上限启动了 %s", j.name)
		case name := <-canceled:
			t.Fatalf("变更首数取消了在途曲目 %s", name)
		case <-time.After(150 * time.Millisecond):
		}
	}
	noExtra()
	workers := 3
	updateWorkerSettings(t, settings, AnalysisSettingsUpdate{Workers: &workers})
	second, third := receiveAnalysisWorkerEvent(t, started), receiveAnalysisWorkerEvent(t, started)
	noExtra()
	workers = 1
	updateWorkerSettings(t, settings, AnalysisSettingsUpdate{Workers: &workers})
	noExtra()
	close(first.finish)
	noExtra()
	close(second.finish)
	noExtra()
	close(third.finish)
	for range 2 {
		j := receiveAnalysisWorkerEvent(t, started)
		noExtra()
		close(j.finish)
	}
	waitAnalysisProgress(t, NewAnalysisProgressProvider(f.database, analysis.Version, worker), AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: 5, Analyzed: 5, State: "idle"},
		Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 5, State: "unavailable"}},
	})
	if got := loadWorkerSettings(t, f, 7).Settings().Workers; got != 1 {
		t.Fatalf("重启且环境变量改变后首数 = %d，期望已保存的 1", got)
	}
}
