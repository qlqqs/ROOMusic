package playback

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

func TestPostgreSQLSonicAnalysisRemainingSeconds(t *testing.T) {
	f := newPlaybackFixture(t)
	store := catalog.NewStore(f.database)
	settings := loadWorkerSettings(t, f, 1)
	setWorkerSonic(t, settings, true)
	ctx := t.Context()
	const total = 16
	var ids [total]string
	for i := range ids {
		id := f.insertPlayableFLAC(t, fmt.Sprintf("eta-%02d.flac", i))
		ids[i] = id
		candidate := sonicTestCandidate(t, store, id)
		saveSonicTestLoudness(t, store, candidate)
		switch {
		case i == 0:
			if err := store.SaveTrackEmbedding(ctx, candidate, sonic.Model, sonic.TagsVersion, nil, nil, "embed_exit"); err != nil {
				t.Fatal(err)
			}
		case i < 12:
			model := sonic.Model
			if i == 11 {
				model = "old-model"
			}
			if err := store.SaveTrackEmbedding(ctx, candidate, model, sonic.TagsVersion, sonicTestEmbedding(), make([]byte, sonic.TagCount*2), ""); err != nil {
				t.Fatal(err)
			}
		}
	}

	started := make(chan struct{}, 1)
	runner := workerTestSonicAnalyzer{analyze: func(ctx context.Context, _ *os.File, _, _ *int32) ([]byte, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	worker := NewAnalysisWorker(f.database, nil, &workerTestAnalyzer{}, func(context.Context) (bool, error) { return false, nil },
		settings, nil, analysisWorkerTestLogger()).WithSonic(runner)
	cancel, stopped := runAnalysisWorker(t, worker)
	receiveAnalysisWorkerEvent(t, started)

	// 同一事务中的 NOW() 固定，调整样本年龄后按同一时点读取进度。
	tx, err := f.database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	setAge := func(id string, seconds int) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, `UPDATE track_embeddings SET analyzed_at=NOW()-make_interval(secs => $2) WHERE track_id=$1`, id, seconds); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 9; i++ {
		setAge(ids[i], 2521-i)
	}
	setAge(ids[9], 3660)
	setAge(ids[10], 3720)
	setAge(ids[11], 2700)
	provider := NewAnalysisProgressProvider(tx, analysis.Version, worker)
	check := func(t *testing.T, state string, want *int64) {
		t.Helper()
		expireAnalysisProgress(provider)
		progress, err := provider.LoadProgress(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		sonic := progress.Sonic
		if sonic.AnalysisCounts != (AnalysisCounts{Total: total, Analyzed: 10, Failed: 1, State: state}) {
			t.Fatalf("声音进度 = %+v，期望 %s、已完成 10、失败 1、共 %d", sonic.AnalysisCounts, state, total)
		}
		if want == nil {
			if sonic.RemainingSeconds != nil {
				t.Fatalf("状态 %s 的预估为 %d 秒，期望 null", state, *sonic.RemainingSeconds)
			}
		} else if got := sonic.RemainingSeconds; got == nil || *got < *want-1 || *got > *want+1 {
			t.Fatalf("状态 %s 的预估为 %v，期望 %d ± 1 秒", state, got, *want)
		}
	}
	t.Run("only-nine-current-recent-rows", func(t *testing.T) {
		check(t, "running", nil)
	})
	t.Run("ten-current-recent-rows-with-failure", func(t *testing.T) {
		setAge(ids[9], 900)
		// 剩 5 首，最近完成 10 首，最早距今 2521 秒，向上取整得 1261 秒。
		want := int64(1261)
		check(t, "running", &want)
	})
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	t.Run("idle", func(t *testing.T) { check(t, "idle", nil) })
	setWorkerPaused(t, settings, true)
	t.Run("paused", func(t *testing.T) { check(t, "paused", nil) })
	setWorkerSonic(t, settings, false)
	t.Run("disabled", func(t *testing.T) { check(t, "unavailable", nil) })
}
