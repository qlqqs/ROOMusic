package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	playbackapi "github.com/qlqq/roomusic/backend/internal/playback/httpapi"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

const audioAnalysisProgressSamples = "audio-analysis-progress"
const audioAnalysisProgressURL = "/api/v1/audio-analysis/progress"

type sampleProgressSonicAnalyzer struct{ started chan struct{} }

func (a sampleProgressSonicAnalyzer) Analyze(ctx context.Context, _ *os.File, _, _ *int32) (analysis.SonicResult, error) {
	a.started <- struct{}{}
	<-ctx.Done()
	return analysis.SonicResult{}, ctx.Err()
}

func (a sampleProgressSonicAnalyzer) AnalyzePCM(ctx context.Context, _ io.Reader, _ analysis.PCMInput) (analysis.SonicResult, error) {
	return a.Analyze(ctx, nil, nil, nil)
}

func TestPostgreSQLAudioAnalysisProgressAPISamples(t *testing.T) {
	ffmpeg := requireTestFFmpeg(t)
	app := newIntegrationTestApplication(t)
	ctx := t.Context()
	member := app.createUser(t, "user")
	library := createPlaybackLibrary(t, app)
	samples := newAPISampleRecorder(t, app)
	samples.scope = audioAnalysisProgressSamples
	samples.forbid(member.token)
	store := catalog.NewStore(app.database)
	addTracks := func(from, until int) {
		t.Helper()
		for i := from; i < until; i++ {
			library.addTrack(t, app, playbackTrackSpec{relative: fmt.Sprintf("eta-%02d.flac", i), content: flacBytes(1234)})
		}
	}
	listCandidates := func(filter catalog.AnalysisCandidateFilter, want int) []catalog.TrackAnalysisCandidate {
		t.Helper()
		candidates, err := store.ListAnalysisCandidates(ctx, analysis.Version, 20, filter)
		if err != nil || len(candidates) != want {
			t.Fatalf("合成候选数 = %d，期望 %d，错误 %v", len(candidates), want, err)
		}
		return candidates
	}
	saveLoudness := func(candidate catalog.TrackAnalysisCandidate, result catalog.TrackAnalysisResult) {
		t.Helper()
		if err := store.SaveTrackAnalysis(ctx, candidate, analysis.Version, result); err != nil {
			t.Fatal(err)
		}
	}
	done := catalog.TrackAnalysisResult{Status: "done", DurationMS: int32Ptr(1000), Waveform: []byte{1}}
	addTracks(0, 9)
	initial := listCandidates(catalog.AnalysisCandidateFilter{Loudness: true}, 9)
	saveLoudness(initial[0], done)
	saveLoudness(initial[1], catalog.TrackAnalysisResult{Status: "failed", FailureCategory: "ffmpeg_exit"})
	samples.record("audio-analysis/progress", app.request(t, "GET", audioAnalysisProgressURL, nil, &member, nil), 200)

	addTracks(9, 12)
	filter := catalog.AnalysisCandidateFilter{Loudness: true, Model: sonic.Model, TagsVersion: sonic.TagsVersion}
	candidates := listCandidates(filter, 12)
	embedding, err := sonic.EncodeEmbedding(sonic.Embedding{1})
	if err != nil {
		t.Fatal(err)
	}
	for i, candidate := range candidates {
		saveLoudness(candidate, done)
		if i < 9 {
			err = store.SaveTrackEmbedding(ctx, candidate, sonic.Model, sonic.TagsVersion, embedding, make([]byte, sonic.TagCount*2), "")
		} else if i == 9 {
			err = store.SaveTrackEmbedding(ctx, candidate, sonic.Model, sonic.TagsVersion, nil, nil, "embed_exit")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	analyzer, err := analysis.Open(ctx, ffmpeg)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, app, "UPDATE audio_analysis_settings SET sonic_enabled=true")
	settings := playback.NewAnalysisSettings(app.database, playback.AnalysisDeployment{SonicAllowed: true, SonicReady: true, LoudnessAvailable: true})
	if err := settings.Load(ctx); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := sampleProgressSonicAnalyzer{started: make(chan struct{}, 1)}
	worker := playback.NewAnalysisWorker(app.database, nil, analyzer, func(context.Context) (bool, error) { return false, nil },
		settings, nil, logger).WithSonic(runner)
	workerCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		worker.Run(workerCtx)
	}()
	defer func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Error("等待分析工作者退出超时")
		}
	}()
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("等待合成声音分析开始超时")
	}

	// 进度查询与合成样本共用事务时钟。剩余 2 首，完成 10 首耗时 1200 秒。
	tx, err := app.database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE track_embeddings SET analyzed_at=NOW()-INTERVAL '20 minutes' WHERE model=$1`, sonic.Model); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	guard := identity.NewGuardWithSameHost(app.database)
	playbackapi.New(guard, nil, ctx, logger, playbackapi.Options{
		AnalysisProgress: playback.NewAnalysisProgressProvider(tx, analysis.Version, worker),
	}).Register(mux)
	handler := *app
	handler.handler = mux
	response := handler.request(t, "GET", audioAnalysisProgressURL, nil, &member, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("运行中进度 HTTP %d：%s", response.Code, response.Body)
	}
	body := decodeJSONMap(t, response)
	if sonic, ok := body["sonic"].(map[string]any); !ok || sonic["state"] != "running" || sonic["remaining_seconds"] != float64(240) {
		t.Fatalf("运行中进度 = %v，期望预估剩余 240 秒", body)
	}
	samples.record("audio-analysis/progress-running-eta", response, 200)
	samples.finish()
}
