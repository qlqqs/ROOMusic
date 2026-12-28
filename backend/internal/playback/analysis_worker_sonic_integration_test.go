package playback

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

type workerTestSonicAnalyzer struct {
	analyze func(context.Context, *os.File, *int32, *int32) ([]byte, error)
	tags    []byte
}

func (a workerTestSonicAnalyzer) Analyze(ctx context.Context, file *os.File, start, end *int32) (analysis.SonicResult, error) {
	embedding, err := a.analyze(ctx, file, start, end)
	if err != nil {
		return analysis.SonicResult{}, err
	}
	tags := a.tags
	if tags == nil {
		tags = make([]byte, sonic.TagCount*2)
	}
	return analysis.SonicResult{Embedding: embedding, Tags: tags}, nil
}

func (a workerTestSonicAnalyzer) AnalyzePCM(ctx context.Context, _ io.Reader, _ analysis.PCMInput) (analysis.SonicResult, error) {
	return a.Analyze(ctx, nil, nil, nil)
}

func sonicTestEmbedding() []byte {
	value := make([]byte, 2560)
	value[1] = 0x3c
	return value
}

func newSonicTestWorker(fixture *playbackFixture, loudness *workerTestAnalyzer, upcoming func() []string, runner sourceAnalyzer[analysis.SonicResult]) *AnalysisWorker {
	return NewAnalysisWorker(fixture.database, nil, loudness, func(context.Context) (bool, error) { return false, nil },
		workerTestSettings(1, runner != nil), upcoming, analysisWorkerTestLogger()).WithSonic(runner)
}

func sonicTestNextCandidate(t *testing.T, worker *AnalysisWorker, wantID string) *analysisCandidate {
	t.Helper()
	candidate, state, err := worker.nextCandidate(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if wantID == "" {
		if candidate != nil || state != "idle" {
			t.Fatalf("候选曲目 = %+v，状态 = %q，期望无候选且 idle", candidate, state)
		}
	} else if candidate == nil || candidate.TrackID != wantID {
		t.Fatalf("候选曲目 = %+v，期望 %s", candidate, wantID)
	}
	if candidate != nil {
		selected := *candidate
		candidate = &selected
		// 这些用例直接执行候选，模拟 Run 在派发时消费候选页。
		worker.page = slices.DeleteFunc(worker.page, func(item catalog.TrackAnalysisCandidate) bool {
			return item.TrackID == candidate.TrackID
		})
	}
	return candidate
}

func sonicTestCandidate(t *testing.T, store *catalog.Store, id string) catalog.TrackAnalysisCandidate {
	t.Helper()
	filter := catalog.AnalysisCandidateFilter{Loudness: true, Only: []string{id}, Model: sonic.Model, TagsVersion: sonic.TagsVersion}
	rows, err := store.ListAnalysisCandidates(t.Context(), analysis.Version, 1, filter)
	if err != nil || len(rows) != 1 {
		t.Fatalf("读取曲目 %s 的输入快照，候选数 = %d，错误 = %v", id, len(rows), err)
	}
	return rows[0]
}

func saveSonicTestLoudness(t *testing.T, store *catalog.Store, candidate catalog.TrackAnalysisCandidate) {
	t.Helper()
	result := successfulWorkerAnalysis()
	if err := store.SaveTrackAnalysis(t.Context(), candidate, analysis.Version,
		catalog.TrackAnalysisResult{Status: "done", DurationMS: result.DurationMS, Waveform: result.Waveform}); err != nil {
		t.Fatal(err)
	}
}

func TestPostgreSQLAnalysisWorkerSonicWithoutLibraryLoudness(t *testing.T) {
	for _, mode := range []string{loudnessOff, loudnessPlayback} {
		t.Run(mode, func(t *testing.T) {
			f := newPlaybackFixture(t)
			f.insertPlayableFLAC(t, "one.flac")
			f.insertPlayableFLAC(t, "two.flac")
			settings := loadWorkerSettings(t, f, 1)
			setWorkerLoudnessMode(t, settings, mode)
			loudness := &workerTestAnalyzer{analyze: func(context.Context, *os.File) (analysis.Result, error) {
				return successfulWorkerAnalysis(), nil
			}}
			worker := NewAnalysisWorker(f.database, nil, loudness, func(context.Context) (bool, error) { return false, nil },
				settings, nil, analysisWorkerTestLogger()).WithSonic(workerTestSonicAnalyzer{
				analyze: func(context.Context, *os.File, *int32, *int32) ([]byte, error) {
					return sonicTestEmbedding(), nil
				},
			})
			provider := NewAnalysisProgressProvider(f.database, analysis.Version, worker)
			runAnalysisWorker(t, worker)
			waitAnalysisProgress(t, provider, AnalysisProgress{
				AnalysisCounts: AnalysisCounts{Total: 2, State: "off"},
				Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 2, State: "unavailable"}},
			})
			setWorkerSonic(t, settings, true)
			done := AnalysisCounts{Total: 2, Analyzed: 2, State: "idle"}
			waitAnalysisProgress(t, provider, AnalysisProgress{
				AnalysisCounts: done,
				Sonic:          SonicAnalysisCounts{AnalysisCounts: done},
			})
			var count int
			if err := f.database.QueryRowContext(t.Context(), "SELECT count(*) FROM track_analyses").Scan(&count); err != nil || count != 0 || loudness.calls.Load() != 0 {
				t.Fatalf("只做声音分析时响度执行 %d 次，落库 %d 行，错误 %v", loudness.calls.Load(), count, err)
			}
		})
	}
}

func TestAnalysisWorkerSonicRunsOnlyMissingWorkInLibraryOrder(t *testing.T) {
	fixture := newPlaybackFixture(t)
	for _, path := range []string{"a.flac", "b.flac", "c.flac"} {
		fixture.insertPlayableFLAC(t, path)
	}
	store := catalog.NewStore(fixture.database)
	ctx := t.Context()
	candidates, err := store.ListAnalysisCandidates(ctx, analysis.Version, 10, catalog.AnalysisCandidateFilter{Loudness: true})
	if err != nil || len(candidates) != 3 {
		t.Fatalf("初始候选数 = %d，错误 = %v，期望 3 首", len(candidates), err)
	}
	// 两项都缺的曲目使用原本排在最后的一首，避免普通排序恰好满足断言。
	onlyLoudness, onlySonic, both := candidates[0], candidates[1], candidates[2]
	embedding := sonicTestEmbedding()
	if err := store.SaveTrackEmbedding(ctx, onlyLoudness, sonic.Model, sonic.TagsVersion, embedding, make([]byte, sonic.TagCount*2), ""); err != nil {
		t.Fatal(err)
	}
	saveSonicTestLoudness(t, store, onlySonic)

	events := make(chan string, 6)
	loudness := &workerTestAnalyzer{analyze: func(_ context.Context, file *os.File) (analysis.Result, error) {
		events <- "loudness:" + filepath.Base(file.Name())
		return successfulWorkerAnalysis(), nil
	}}
	runner := workerTestSonicAnalyzer{analyze: func(ctx context.Context, file *os.File, _, _ *int32) ([]byte, error) {
		path := filepath.Base(file.Name())
		events <- "sonic:" + path
		if path == both.RelativePath {
			var status string
			err := fixture.database.QueryRowContext(ctx, `SELECT status FROM track_analyses WHERE track_id=$1`, both.TrackID).Scan(&status)
			if err != nil || status != "done" {
				return nil, fmt.Errorf("向量开始时响度状态 = %q，读取错误 = %v", status, err)
			}
		}
		return embedding, nil
	}}
	worker := newSonicTestWorker(fixture, loudness, nil, runner)
	cancel, stopped := runAnalysisWorker(t, worker)
	for _, want := range []string{"loudness:" + both.RelativePath, "sonic:" + both.RelativePath} {
		if got := receiveAnalysisWorkerEvent(t, events); got != want {
			t.Fatalf("开始分析 %q，期望 %q", got, want)
		}
	}
	remaining := []string{receiveAnalysisWorkerEvent(t, events), receiveAnalysisWorkerEvent(t, events)}
	slices.Sort(remaining)
	if want := []string{"loudness:" + onlyLoudness.RelativePath, "sonic:" + onlySonic.RelativePath}; !slices.Equal(remaining, want) {
		t.Fatalf("剩余分析 = %v，期望 %v", remaining, want)
	}
	waitForAnalysisWorkerState(t, worker, "idle")
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	if len(events) != 0 {
		t.Fatalf("多执行了 %d 项分析", len(events))
	}
	counts, err := store.AnalysisProgress(ctx, analysis.Version, sonic.Model, sonic.TagsVersion, false)
	if want := (catalog.TrackAnalysisProgress{Total: 3, Analyzed: 3, SonicAnalyzed: 3, CombinedAnalyzed: 3}); err != nil || counts != want {
		t.Fatalf("持久化计数 = %+v，错误 = %v，期望 %+v", counts, err, want)
	}
}

func TestAnalysisWorkerSonicDisabledKeepsLoudnessCandidates(t *testing.T) {
	fixture := newPlaybackFixture(t)
	sonicOnlyID := fixture.insertPlayableFLAC(t, "sonic-only.flac")
	missingBothID := fixture.insertPlayableFLAC(t, "missing-both.flac")
	store := catalog.NewStore(fixture.database)
	saveSonicTestLoudness(t, store, sonicTestCandidate(t, store, sonicOnlyID))
	events := make(chan string, 2)
	loudness := &workerTestAnalyzer{analyze: func(_ context.Context, file *os.File) (analysis.Result, error) {
		events <- filepath.Base(file.Name())
		return successfulWorkerAnalysis(), nil
	}}
	worker := newSonicTestWorker(fixture, loudness, func() []string { return []string{sonicOnlyID} }, nil)
	worker.Prioritize(sonicOnlyID)
	candidate := sonicTestNextCandidate(t, worker, missingBothID)
	if !candidate.NeedsLoudness || candidate.NeedsEmbedding {
		t.Fatalf("关闭向量后的候选 = %+v，期望只需响度", candidate)
	}
	cancel, stopped := runAnalysisWorker(t, worker)
	if got := receiveAnalysisWorkerEvent(t, events); got != "missing-both.flac" {
		t.Fatalf("分析了 %q，期望 missing-both.flac", got)
	}
	waitForAnalysisWorkerState(t, worker, "idle")
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	// 此时仍有两首缺向量，待分析查询应直接返回空集。
	sonicTestNextCandidate(t, worker, "")
	counts, err := store.AnalysisProgress(t.Context(), analysis.Version, sonic.Model, sonic.TagsVersion, false)
	if want := (catalog.TrackAnalysisProgress{Total: 2, Analyzed: 2}); err != nil || counts != want || loudness.calls.Load() != 1 {
		t.Fatalf("关闭时计数 = %+v，错误 = %v，响度调用 = %d，期望 %+v、调用 1 次", counts, err, loudness.calls.Load(), want)
	}
}

func TestAnalysisWorkerSonicRetriesFailurePerSnapshot(t *testing.T) {
	fixture := newPlaybackFixture(t)
	id := fixture.insertPlayableFLAC(t, "retry.flac")
	store := catalog.NewStore(fixture.database)
	saveSonicTestLoudness(t, store, sonicTestCandidate(t, store, id))
	loudness := &workerTestAnalyzer{}
	runner := workerTestSonicAnalyzer{analyze: func(context.Context, *os.File, *int32, *int32) ([]byte, error) {
		return nil, &analysis.Failure{Category: "embed_exit", Err: errors.New("合成推理失败")}
	}}
	worker := newSonicTestWorker(fixture, loudness, nil, runner)
	attempt := func(wantAttempts int) {
		t.Helper()
		candidate := sonicTestNextCandidate(t, worker, id)
		if worker.processCandidate(t.Context(), *candidate) != analysisSaved {
			t.Fatal("未保存向量失败结果")
		}
		var status, category string
		var noEmbedding, noTags bool
		var attempts int
		err := fixture.database.QueryRow(`SELECT status,failure_category,embedding IS NULL,tags IS NULL,attempts FROM track_embeddings WHERE track_id=$1`, id).
			Scan(&status, &category, &noEmbedding, &noTags, &attempts)
		if err != nil || status != "failed" || category != "embed_exit" || !noEmbedding || !noTags || attempts != wantAttempts {
			t.Fatalf("失败行 = %s/%s，向量与标签为空 = %t/%t，次数 = %d，错误 = %v，期望 failed/embed_exit、空向量和空标签、次数 %d",
				status, category, noEmbedding, noTags, attempts, err, wantAttempts)
		}
	}
	ageFailure := func(hours int) {
		t.Helper()
		fixture.exec(t, `UPDATE track_embeddings SET analyzed_at=NOW() - make_interval(hours => $2) WHERE track_id=$1`, id, hours)
		if worker.nextRetry.Valid {
			// 测试将失败时间拨回时，同步拨回调度器已记住的重试期限。
			next, err := store.NextAnalysisRetry(t.Context(), analysis.Version, catalog.AnalysisCandidateFilter{Loudness: true, Model: sonic.Model})
			if err != nil {
				t.Fatal(err)
			}
			worker.nextRetry = next
		}
	}
	attempt(1)
	fixture.exec(t, `UPDATE track_embeddings SET tags_version=NULL WHERE track_id=$1`, id)
	ageFailure(23)
	sonicTestNextCandidate(t, worker, "")
	ageFailure(25)
	attempt(2)
	sonicTestNextCandidate(t, worker, "")
	ageFailure(25)
	attempt(3)
	fixture.exec(t, `UPDATE track_embeddings SET tags_version=NULL WHERE track_id=$1`, id)
	ageFailure(25)
	sonicTestNextCandidate(t, worker, "")

	fixture.exec(t, `UPDATE tracks SET content_fingerprint='updated-fingerprint' WHERE id=$1`, id)
	saveSonicTestLoudness(t, store, sonicTestCandidate(t, store, id))
	fixture.exec(t, `WITH finished AS (
 INSERT INTO scan_runs(id,status,started_at,finished_at,feedback_version,report_state)
 VALUES(gen_random_uuid(),'succeeded',now(),now(),1,'ready') RETURNING id
 ) INSERT INTO scan_catalog_changes(scan_run_id,entity_kind,entity_id,existed_before,present_before,present_after,change_mask,classification)
 SELECT id,'track',$1,true,true,true,1,'updated' FROM finished`, id)
	attempt(1)
	if got := loudness.calls.Load(); got != 0 {
		t.Fatalf("重试向量时运行了 %d 次响度", got)
	}
}

func TestAnalysisWorkerSonicReanalyzesLegacyTagsAndRefreshesIndex(t *testing.T) {
	fixture := newPlaybackFixture(t)
	id := fixture.insertPlayableFLAC(t, "legacy.flac")
	store := catalog.NewStore(fixture.database)
	ctx := t.Context()
	saveSonicTestLoudness(t, store, sonicTestCandidate(t, store, id))
	legacy := sonicTestEmbedding()
	fixture.exec(t, `INSERT INTO track_embeddings(track_id,model,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,embedding)
 SELECT id,$2,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,'done',$3 FROM tracks WHERE id=$1`, id, sonic.Model, legacy)
	fresh := sonic.Embedding{0, 1}
	embedding, err := sonic.EncodeEmbedding(fresh)
	if err != nil {
		t.Fatal(err)
	}
	tags, err := sonic.EncodeTags(sonic.Tags{0.5})
	if err != nil {
		t.Fatal(err)
	}
	loudness := &workerTestAnalyzer{}
	runner := workerTestSonicAnalyzer{
		analyze: func(context.Context, *os.File, *int32, *int32) ([]byte, error) { return embedding, nil },
		tags:    tags,
	}
	worker := newSonicTestWorker(fixture, loudness, nil, runner)
	provider := NewAnalysisProgressProvider(fixture.database, analysis.Version, worker)
	service := similar.New(store, func() bool { return true }, worker.Prioritize, nil)
	assertProgress := func(analyzed int64) {
		t.Helper()
		counts := AnalysisCounts{Total: 1, Analyzed: analyzed, State: "idle"}
		want := AnalysisProgress{AnalysisCounts: counts, Sonic: SonicAnalysisCounts{AnalysisCounts: counts}}
		expireAnalysisProgress(provider)
		if got, err := provider.LoadProgress(ctx); err != nil || got != want {
			t.Fatalf("合并与声音进度 = %+v，错误 %v，期望 %+v", got, err, want)
		}
	}
	assertProgress(0)
	if scores := sonicTestTagScore(t, service, id); scores != nil {
		t.Fatalf("旧行标签 = %v，期望无标签", scores)
	}
	if got, err := service.Query(ctx, similar.Start{Kind: "track", ID: id}, 1); err != nil || !slices.Equal(got, []string{id}) {
		t.Fatalf("旧行作为起点的结果 = %v，错误 %v，期望 %s", got, err, id)
	}
	candidate := sonicTestNextCandidate(t, worker, id)
	if candidate.NeedsLoudness || !candidate.NeedsEmbedding {
		t.Fatalf("旧行候选 = %+v，期望只需重算声音分析", candidate)
	}
	if worker.processCandidate(ctx, *candidate) != analysisSaved {
		t.Fatal("未保存重分析结果")
	}

	var gotEmbedding, gotTags []byte
	var version int16
	var sameSnapshot bool
	err = fixture.database.QueryRowContext(ctx, `SELECT e.embedding,e.tags,e.tags_version,
 ROW(e.content_fingerprint,e.source_size,e.source_modified_at,e.cue_index_frames,e.cue_end_frames)
 IS NOT DISTINCT FROM ROW(t.content_fingerprint,t.source_size,t.source_modified_at,t.cue_index_frames,t.cue_end_frames)
 FROM track_embeddings e JOIN tracks t ON t.id=e.track_id WHERE e.track_id=$1 AND e.model=$2 AND e.status='done'`, id, sonic.Model).
		Scan(&gotEmbedding, &gotTags, &version, &sameSnapshot)
	if err != nil || !sameSnapshot || version != sonic.TagsVersion || !bytes.Equal(gotEmbedding, embedding) || !bytes.Equal(gotTags, tags) {
		t.Fatalf("重分析后向量 = %d 字节、标签 = %d 字节、版本 = %d、快照一致 = %t、错误 %v，期望同一快照的新向量与标签",
			len(gotEmbedding), len(gotTags), version, sameSnapshot, err)
	}
	sonicTestNextCandidate(t, worker, "")
	assertProgress(1)
	if err := service.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if scores := sonicTestTagScore(t, service, id); len(scores) != 1 || scores[0] != 128.0/255 {
		t.Fatalf("同一索引重载后首个标签分数 = %v", scores)
	}
}

// sonicTestTagScore 按首个标签读出曲目分数；曲目没有标签时返回 nil。
func sonicTestTagScore(t *testing.T, service *similar.Service, id string) []float64 {
	t.Helper()
	zero := 0.0
	matches, err := service.TagMatches(t.Context(), []similar.TagCondition{{Key: "genre:Blues---Boogie Woogie", Min: &zero}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range matches {
		if m.TrackID == id {
			return m.Scores
		}
	}
	return nil
}

func TestAnalysisWorkerSonicReanalyzesStaleSnapshotOrModel(t *testing.T) {
	fixture := newPlaybackFixture(t)
	const parent = "image.flac"
	content := flacContent(8192)
	writeSource(t, fixture.musicRoot, parent, content, scanTime)
	size, modified := int64(len(content)), scanTime
	id := fixture.insertTrack(t, trackSpec{
		relativePath: "album.cue#track-1@image.flac#index-75", sourceKind: "cue_virtual",
		codec: textPointer("flac"), size: &size, modifiedAt: &modified, fingerprint: "cue-fingerprint",
	})
	fixture.exec(t, `UPDATE tracks SET cue_parent_relative_path=$2,cue_index_frames=75,cue_end_frames=150 WHERE id=$1`, id, parent)
	store := catalog.NewStore(fixture.database)
	current := sonicTestCandidate(t, store, id)
	saveSonicTestLoudness(t, store, current)
	embedding := sonicTestEmbedding()
	loudness := &workerTestAnalyzer{}
	runner := workerTestSonicAnalyzer{analyze: func(_ context.Context, file *os.File, start, end *int32) ([]byte, error) {
		if file == nil || filepath.Base(file.Name()) != parent || start == nil || *start != 75 || end == nil || *end != 150 {
			return nil, fmt.Errorf("CUE 执行器输入错误，文件 = %v，起点 = %v，终点 = %v", file, start, end)
		}
		return embedding, nil
	}}
	for _, tc := range []struct {
		name   string
		change func(*catalog.TrackAnalysisCandidate, *string)
	}{
		{"size", func(c *catalog.TrackAnalysisCandidate, _ *string) { c.SourceSize-- }},
		{"mtime", func(c *catalog.TrackAnalysisCandidate, _ *string) {
			c.SourceModifiedAt = c.SourceModifiedAt.Add(-time.Second)
		}},
		{"fingerprint", func(c *catalog.TrackAnalysisCandidate, _ *string) { c.ContentFingerprint = nil }},
		{"cue-start", func(c *catalog.TrackAnalysisCandidate, _ *string) { c.CueIndexFrames = new(int32) }},
		{"cue-end", func(c *catalog.TrackAnalysisCandidate, _ *string) { c.CueEndFrames = nil }},
		{"model", func(_ *catalog.TrackAnalysisCandidate, model *string) { *model = "previous-model" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := newSonicTestWorker(fixture, loudness, nil, runner)
			stale, model := current, sonic.Model
			tc.change(&stale, &model)
			if err := store.SaveTrackEmbedding(t.Context(), stale, model, sonic.TagsVersion, make([]byte, 2560), make([]byte, sonic.TagCount*2), ""); err != nil {
				t.Fatal(err)
			}
			candidate := sonicTestNextCandidate(t, worker, id)
			if candidate.NeedsLoudness || !candidate.NeedsEmbedding {
				t.Fatalf("过期向量的候选 = %+v，期望只需向量", candidate)
			}
			if worker.processCandidate(t.Context(), *candidate) != analysisSaved {
				t.Fatal("未保存重分析结果")
			}
			var saved []byte
			err := fixture.database.QueryRow(`SELECT embedding FROM track_embeddings WHERE track_id=$1 AND model=$2 AND status='done'`, id, sonic.Model).Scan(&saved)
			if err != nil || !bytes.Equal(saved, embedding) {
				t.Fatalf("当前模型的重分析结果长度 = %d，错误 = %v，期望保存新的向量", len(saved), err)
			}
			sonicTestNextCandidate(t, worker, "")
		})
	}
}

func TestAnalysisWorkerSonicPrioritizeDeduplicatesAndCapsQueue(t *testing.T) {
	worker := NewAnalysisWorker(nil, nil, &workerTestAnalyzer{}, nil, workerTestSettings(1, false), nil, analysisWorkerTestLogger())
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = uuid.New()
	}
	worker.Prioritize(ids[:3]...)
	worker.Prioritize(ids[1], ids[0], "", ids[1])
	if !slices.Equal(worker.priority, ids[:3]) {
		t.Fatalf("重复请求后优先队列 = %v，期望 %v", worker.priority, ids[:3])
	}
	worker.Prioritize(ids[3:]...)
	if len(worker.priority) != 50 {
		t.Fatalf("优先队列长 %d，期望 50", len(worker.priority))
	}
}

func TestAnalysisWorkerSonicPrioritizeRunsBetweenUpcomingAndLibrary(t *testing.T) {
	fixture := newPlaybackFixture(t)
	ordinary := fixture.insertPlayableFLAC(t, "ordinary.flac")
	explicit := fixture.insertPlayableFLAC(t, "explicit.flac")
	upcoming := fixture.insertPlayableFLAC(t, "upcoming.flac")
	store := catalog.NewStore(fixture.database)
	for _, id := range []string{explicit, upcoming} {
		saveSonicTestLoudness(t, store, sonicTestCandidate(t, store, id))
	}
	events := make(chan string, 4)
	loudness := &workerTestAnalyzer{analyze: func(_ context.Context, file *os.File) (analysis.Result, error) {
		events <- "loudness:" + filepath.Base(file.Name())
		return successfulWorkerAnalysis(), nil
	}}
	runner := workerTestSonicAnalyzer{analyze: func(_ context.Context, file *os.File, _, _ *int32) ([]byte, error) {
		events <- "sonic:" + filepath.Base(file.Name())
		return sonicTestEmbedding(), nil
	}}
	worker := newSonicTestWorker(fixture, loudness, func() []string { return []string{upcoming} }, runner)
	worker.Prioritize(explicit, explicit)
	cancel, stopped := runAnalysisWorker(t, worker)
	for _, want := range []string{"sonic:upcoming.flac", "sonic:explicit.flac", "loudness:ordinary.flac", "sonic:ordinary.flac"} {
		if got := receiveAnalysisWorkerEvent(t, events); got != want {
			t.Fatalf("开始分析 %q，期望 %q", got, want)
		}
	}
	worker.mu.RLock()
	queued := slices.Clone(worker.priority)
	worker.mu.RUnlock()
	if len(queued) != 0 {
		t.Fatalf("开始全库分析时优先队列仍有 %v", queued)
	}
	waitForAnalysisWorkerState(t, worker, "idle")
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	var saved int
	err := fixture.database.QueryRow(`SELECT count(*) FROM track_embeddings WHERE track_id=$1 AND status='done'`, ordinary).Scan(&saved)
	if err != nil || saved != 1 {
		t.Fatalf("普通曲目的向量结果行数 = %d，错误 = %v，期望 1", saved, err)
	}
}

func TestPostgreSQLSonicEmbeddingConstraints(t *testing.T) {
	fixture := newPlaybackFixture(t)
	id := fixture.insertPlayableFLAC(t, "constraints.flac")
	const insert = `INSERT INTO track_embeddings(track_id,model,status,embedding,failure_category) VALUES($1,$2,$3,$4,$5)`
	for _, tc := range []struct {
		name, status string
		embedding    []byte
		category     any
	}{
		{name: "done-null", status: "done"},
		{name: "done-short", status: "done", embedding: make([]byte, 2559)},
		{name: "done-long", status: "done", embedding: make([]byte, 2561)},
		{name: "failed-with-embedding", status: "failed", embedding: sonicTestEmbedding(), category: "embed_exit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := fixture.database.ExecContext(t.Context(), insert, id, sonic.Model, tc.status, tc.embedding, tc.category)
			var constraint *pgconn.PgError
			if !errors.As(err, &constraint) || constraint.Code != "23514" || constraint.ConstraintName != "track_embeddings_status_ck" {
				t.Fatalf("写无效向量行错误 = %v，期望 track_embeddings_status_ck 拒绝", err)
			}
		})
	}
	fixture.exec(t, insert, id, sonic.Model, "done", sonicTestEmbedding(), nil)
	fixture.exec(t, `DELETE FROM tracks WHERE id=$1`, id)
	var remaining int
	if err := fixture.database.QueryRow(`SELECT count(*) FROM track_embeddings WHERE track_id=$1`, id).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("删曲后向量行 = %d，错误 = %v，期望 0", remaining, err)
	}
}

func TestPostgreSQLSonicAnalysisProgress(t *testing.T) {
	fixture := newPlaybackFixture(t)
	store := catalog.NewStore(fixture.database)
	seed := func(f *playbackFixture, name string, loudnessFailed, sonicFailed bool) string {
		t.Helper()
		id := f.insertPlayableFLAC(t, name)
		candidate := sonicTestCandidate(t, store, id)
		if loudnessFailed {
			if err := store.SaveTrackAnalysis(t.Context(), candidate, analysis.Version, catalog.TrackAnalysisResult{
				Status: "failed", FailureCategory: "ffmpeg_exit",
			}); err != nil {
				t.Fatal(err)
			}
		} else {
			saveSonicTestLoudness(t, store, candidate)
		}
		var embedding, tags []byte
		var failureCategory string
		if sonicFailed {
			failureCategory = "embed_exit"
		} else {
			embedding = sonicTestEmbedding()
			tags = make([]byte, sonic.TagCount*2)
		}
		if err := store.SaveTrackEmbedding(t.Context(), candidate, sonic.Model, sonic.TagsVersion, embedding, tags, failureCategory); err != nil {
			t.Fatal(err)
		}
		return id
	}
	seed(fixture, "done.flac", false, false)
	seed(fixture, "failed.flac", true, true)
	sonicOnly := seed(fixture, "sonic-only.flac", false, false)
	fixture.exec(t, `DELETE FROM track_analyses WHERE track_id=$1`, sonicOnly)
	loudnessOnly := seed(fixture, "loudness-only.flac", true, true)
	fixture.exec(t, `DELETE FROM track_embeddings WHERE track_id=$1`, loudnessOnly)
	retryable := seed(fixture, "retryable.flac", true, true)
	fixture.exec(t, `UPDATE track_analyses SET analyzed_at=NOW()-INTERVAL '25 hours' WHERE track_id=$1`, retryable)
	fixture.exec(t, `UPDATE track_embeddings SET analyzed_at=NOW()-INTERVAL '25 hours' WHERE track_id=$1`, retryable)
	disabled := *fixture
	disabled.rootID = uuid.New()
	disabled.musicRoot = filepath.Join(fixture.allowedRoot, "disabled")
	if err := os.Mkdir(disabled.musicRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.exec(t, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, disabled.rootID, disabled.musicRoot)
	for _, tc := range []struct {
		name   string
		failed bool
	}{
		{"done", false},
		{"failed", true},
	} {
		seed(&disabled, "disabled-"+tc.name+".flac", tc.failed, tc.failed)
		missing := seed(fixture, "missing-"+tc.name+".flac", tc.failed, tc.failed)
		fixture.exec(t, `UPDATE tracks SET source_status='missing' WHERE id=$1`, missing)
		stale := seed(fixture, "stale-"+tc.name+".flac", tc.failed, tc.failed)
		fixture.exec(t, `UPDATE tracks SET content_fingerprint='changed' WHERE id=$1`, stale)
	}
	fixture.exec(t, `UPDATE library_roots SET status='disabled' WHERE id=$1`, disabled.rootID)
	loudness := &workerTestAnalyzer{}
	sonicRunner := workerTestSonicAnalyzer{}
	enabledWorker := newSonicTestWorker(fixture, loudness, nil, sonicRunner)
	enabledProvider := NewAnalysisProgressProvider(fixture.database, analysis.Version, enabledWorker)
	disabledWorker := newSonicTestWorker(fixture, loudness, nil, nil)
	disabledProvider := NewAnalysisProgressProvider(fixture.database, analysis.Version, disabledWorker)
	assertCounts := func(t *testing.T, provider AnalysisProgressProvider, want AnalysisCounts) {
		t.Helper()
		expireAnalysisProgress(provider)
		progress, err := provider.LoadProgress(t.Context())
		if err != nil || progress.AnalysisCounts != want {
			t.Fatalf("顶层进度 = %+v，错误 = %v，期望 %+v", progress.AnalysisCounts, err, want)
		}
	}
	t.Run("baseline", func(t *testing.T) {
		assertCounts(t, enabledProvider, AnalysisCounts{Total: 7, Analyzed: 1, Failed: 1, State: "idle"})
		assertCounts(t, disabledProvider, AnalysisCounts{Total: 7, Analyzed: 1, Failed: 2, State: "idle"})
	})
	// 逐首加入曲目并检查合并计数，避免不同组合的计数错误互相抵消。
	for i, tc := range []struct {
		name           string
		loudnessFailed bool
		sonicFailed    bool
		update         string
		wantFailed     int64
	}{
		{"loudness-done-sonic-failed", false, true, `UPDATE track_embeddings SET attempts=3 WHERE track_id=$1`, 2},
		{"loudness-failed-sonic-done", true, false, `UPDATE track_analyses SET attempts=3 WHERE track_id=$1`, 3},
		{"loudness-done-sonic-retryable", false, true, `UPDATE track_embeddings SET analyzed_at=NOW()-INTERVAL '25 hours' WHERE track_id=$1`, 3},
		{"loudness-done-sonic-missing", false, false, `DELETE FROM track_embeddings WHERE track_id=$1`, 3},
	} {
		id := seed(fixture, tc.name+".flac", tc.loudnessFailed, tc.sonicFailed)
		fixture.exec(t, tc.update, id)
		t.Run(tc.name, func(t *testing.T) {
			assertCounts(t, enabledProvider, AnalysisCounts{Total: 8 + int64(i), Analyzed: 1, Failed: tc.wantFailed, State: "idle"})
		})
	}
	for _, tc := range []struct {
		name         string
		provider     AnalysisProgressProvider
		state        string
		wantAnalyzed int64
		wantFailed   int64
	}{
		{"enabled", enabledProvider, "idle", 1, 3},
		{"disabled", disabledProvider, "unavailable", 4, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expireAnalysisProgress(tc.provider)
			progress, err := tc.provider.LoadProgress(t.Context())
			want := AnalysisProgress{
				AnalysisCounts: AnalysisCounts{Total: 11, Analyzed: tc.wantAnalyzed, Failed: tc.wantFailed, State: "idle"},
				Sonic:          SonicAnalysisCounts{AnalysisCounts: AnalysisCounts{Total: 11, Analyzed: 3, Failed: 2, State: tc.state}},
			}
			if err != nil || progress != want {
				t.Fatalf("进度 = %+v，错误 = %v，期望 %+v", progress, err, want)
			}
		})
	}
}
