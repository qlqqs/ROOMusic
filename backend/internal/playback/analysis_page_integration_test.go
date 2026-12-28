package playback

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
)

func pageTrackIDs(page []catalog.TrackAnalysisCandidate) []string {
	ids := make([]string, len(page))
	for i, candidate := range page {
		ids[i] = candidate.TrackID
	}
	return ids
}

// takeAnalysisPage 选一次曲并核对页内曲目数；nextCandidate 不消费候选，页里仍是全部候选。
func takeAnalysisPage(t *testing.T, worker *AnalysisWorker, want int) []string {
	t.Helper()
	item, _, err := worker.nextCandidate(t.Context(), nil)
	if err != nil || item == nil || len(worker.page) != want {
		t.Fatalf("取页得到 %+v，页内 %d 首，错误 %v，期望 %d 首", item, len(worker.page), err, want)
	}
	return pageTrackIDs(worker.page)
}

func insertAnalysisScanChange(t *testing.T, f *playbackFixture, track string) {
	t.Helper()
	f.exec(t, `WITH finished AS (
 INSERT INTO scan_runs(id,status,started_at,finished_at,feedback_version,report_state)
 VALUES($1,'succeeded',now(),now(),1,'ready') RETURNING id
 ) INSERT INTO scan_catalog_changes(scan_run_id,entity_kind,entity_id,existed_before,present_before,present_after,change_mask,classification)
 SELECT id,'track',$2,true,true,true,1,'updated' FROM finished`, uuid.New(), track)
}

// 页大小只影响读取次数：处理的曲目、次序和结果与小页相同。
func TestPostgreSQLAnalysisPageSizeOnlyChangesReads(t *testing.T) {
	f := newPlaybackFixture(t)
	const tracks = 120
	for i := range tracks {
		f.insertPlayableFLAC(t, fmt.Sprintf("曲目%03d.flac", i))
	}
	type row struct {
		track, status, category string
		durationMS              int
	}
	run := func(pageSize int) (reads int32, order []string, rows []row) {
		t.Helper()
		f.exec(t, `TRUNCATE track_analyses`)
		started := make(chan string, 2*tracks)
		analyzer := &workerTestAnalyzer{analyze: func(_ context.Context, file *os.File) (analysis.Result, error) {
			name := filepath.Base(file.Name())
			started <- name
			if name == "曲目007.flac" {
				return analysis.Result{}, &analysis.Failure{Category: "parse", Err: os.ErrInvalid}
			}
			return successfulWorkerAnalysis(), nil
		}}
		queries := &analysisQueueQueries{DB: f.database}
		worker := NewAnalysisWorker(queries, nil, analyzer, func(context.Context) (bool, error) { return false, nil },
			workerTestSettings(1, false), nil, analysisWorkerTestLogger())
		if pageSize > 0 {
			worker.pageSize = pageSize
		}
		worker.setWaitingState("waiting_for_scan")
		cancel, stopped := runAnalysisWorker(t, worker)
		deadline := time.Now().Add(20 * time.Second)
		for worker.State() != "idle" || queries.retries.Load() == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("等待候选耗尽超时，已分析 %d 首，状态 %s", analyzer.calls.Load(), worker.State())
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		waitForAnalysisWorkerStop(t, stopped)
		close(started)
		for name := range started {
			order = append(order, name)
		}
		result, err := f.database.Query(`SELECT track_id::text,status,COALESCE(failure_category,''),COALESCE(duration_ms,0) FROM track_analyses ORDER BY track_id`)
		if err != nil {
			t.Fatal(err)
		}
		defer result.Close()
		for result.Next() {
			var item row
			if err := result.Scan(&item.track, &item.status, &item.category, &item.durationMS); err != nil {
				t.Fatal(err)
			}
			rows = append(rows, item)
		}
		if err := result.Err(); err != nil || len(rows) != tracks {
			t.Fatalf("落库 %d 行，错误 %v，期望 %d 行", len(rows), err, tracks)
		}
		return queries.candidates.Load(), order, rows
	}

	reads, order, rows := run(50)
	if reads != 4 {
		t.Errorf("每页 50 首时 120 首候选应读取 3 页和 1 次空页，实际 %d 次", reads)
	}
	defaultReads, defaultOrder, defaultRows := run(0)
	if defaultReads != 2 {
		t.Errorf("默认页大小应一页读完 120 首并读 1 次空页，实际 %d 次", defaultReads)
	}
	if !slices.Equal(order, defaultOrder) {
		t.Errorf("两种页大小的分析次序不同：\n%v\n%v", order, defaultOrder)
	}
	if !slices.Equal(rows, defaultRows) {
		t.Errorf("两种页大小的分析结果不同：\n%v\n%v", rows, defaultRows)
	}
}

func TestPostgreSQLAnalysisScanMarkerCheckedOncePerMinute(t *testing.T) {
	f := newPlaybackFixture(t)
	first := f.insertPlayableFLAC(t, "a.flac")
	f.insertPlayableFLAC(t, "b.flac")
	queries := &analysisQueueQueries{DB: f.database}
	worker := NewAnalysisWorker(queries, nil, &workerTestAnalyzer{}, func(context.Context) (bool, error) { return false, nil },
		workerTestSettings(1, false), nil, analysisWorkerTestLogger())
	requireReads := func(step string, markers, pages int32) {
		t.Helper()
		if m, p := queries.markers.Load(), queries.candidates.Load(); m != markers || p != pages {
			t.Fatalf("%s：累计读扫描标记 %d 次、取页 %d 次，期望 %d、%d", step, m, p, markers, pages)
		}
	}

	takeAnalysisPage(t, worker, 2)
	requireReads("首次取页", 1, 1)
	added := f.insertPlayableFLAC(t, "c.flac")
	insertAnalysisScanChange(t, f, added)
	for range 5 {
		takeAnalysisPage(t, worker, 2)
	}
	requireReads("手里有页且未满一分钟", 1, 1)
	worker.markerCheckedAt = worker.markerCheckedAt.Add(-50 * time.Second)
	takeAnalysisPage(t, worker, 2)
	requireReads("将近一分钟", 1, 1)

	worker.markerCheckedAt = worker.markerCheckedAt.Add(-10 * time.Second)
	if ids := takeAnalysisPage(t, worker, 3); !slices.Contains(ids, added) {
		t.Fatalf("扫描标记变化后重取的页缺少新曲目：%v", ids)
	}
	requireReads("满一分钟且标记已变", 2, 2)

	worker.markerCheckedAt = worker.markerCheckedAt.Add(-time.Minute)
	takeAnalysisPage(t, worker, 3)
	requireReads("满一分钟但标记未变", 3, 2)
	takeAnalysisPage(t, worker, 3)
	requireReads("核对后重新计时", 3, 2)

	// 页用完时不受一分钟限制。
	insertAnalysisScanChange(t, f, first)
	worker.page = nil
	takeAnalysisPage(t, worker, 3)
	requireReads("页用完", 4, 3)
}

func TestPostgreSQLAnalysisConfirmsPageHeadBeforeDispatch(t *testing.T) {
	f := newPlaybackFixture(t)
	for i := range 7 {
		f.insertPlayableFLAC(t, fmt.Sprintf("曲目%d.flac", i))
	}
	started := make(chan string, 16)
	analyzer := &workerTestAnalyzer{analyze: func(_ context.Context, file *os.File) (analysis.Result, error) {
		started <- filepath.Base(file.Name())
		return successfulWorkerAnalysis(), nil
	}}
	var log bytes.Buffer
	queries := &analysisQueueQueries{DB: f.database}
	worker := NewAnalysisWorker(queries, nil, analyzer, func(context.Context) (bool, error) { return false, nil },
		workerTestSettings(2, false), nil, slog.New(slog.NewJSONHandler(&log, nil)))
	page := takeAnalysisPage(t, worker, 7)
	paths := make(map[string]string)
	for _, candidate := range worker.page {
		paths[candidate.TrackID] = candidate.RelativePath
	}
	removed, changed, missing, removedLater := page[0], page[2], page[3], page[5]

	// 取页之后：第一批两首全部失效，第二批一首改了内容、一首缺失，第三批又删掉一首。
	f.exec(t, `DELETE FROM tracks WHERE id = ANY($1::text[]::uuid[])`, []string{removed, removedLater})
	// 模拟这一首在取页后经播放队列优先分析完。
	saveSonicTestLoudness(t, worker.store, worker.page[1])
	content := flacContent(4096)
	modified := scanTime.Add(time.Hour).Truncate(time.Microsecond)
	writeSource(t, f.musicRoot, paths[changed], content, modified)
	f.exec(t, `UPDATE tracks SET source_size=$2,source_modified_at=$3,content_fingerprint='改后的内容' WHERE id=$1`, changed, len(content), modified)
	f.exec(t, `UPDATE tracks SET source_status='missing' WHERE id=$1`, missing)

	item, state, err := worker.nextCandidate(t.Context(), nil)
	if err != nil || item == nil || item.TrackID != changed || state != "" {
		t.Fatalf("复核后选中 %+v、%s、%v，期望跳过前两首选中 %s", item, state, err, changed)
	}
	if item.SourceSize != int64(len(content)) || !item.SourceModifiedAt.Equal(modified) || item.ContentFingerprint == nil || *item.ContentFingerprint != "改后的内容" {
		t.Fatalf("派发用了取页时的旧快照：%+v", item)
	}
	if want := append([]string{changed}, page[4:]...); !slices.Equal(pageTrackIDs(worker.page), want) {
		t.Fatalf("复核一批后页内为 %v，期望 %v", pageTrackIDs(worker.page), want)
	}
	if n := queries.candidates.Load(); n != 1 {
		t.Fatalf("复核触发了整页重取，共取页 %d 次", n)
	}

	// 同一页交给调度循环派发：已删除的曲目若被派发，保存时违反外键，派发会停一分钟。
	worker.setWaitingState("waiting_for_scan")
	cancel, stopped := runAnalysisWorker(t, worker)
	waitForAnalysisWorkerState(t, worker, "idle")
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	close(started)
	var got []string
	for name := range started {
		got = append(got, name)
	}
	want := []string{paths[changed], paths[page[4]], paths[page[6]]}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("分析了 %v，期望只分析 %v", got, want)
	}
	// 取消时正在进行的候选查询也会记一条日志，只看保存是否失败。
	if strings.Contains(log.String(), "playback.analysis.save_failed") {
		t.Fatalf("派发期间保存失败：%s", log.String())
	}
	var rows, attempts int
	var status, fingerprint string
	if err := f.database.QueryRow(`SELECT count(*),
 max(status) FILTER (WHERE track_id=$1),max(content_fingerprint) FILTER (WHERE track_id=$1),max(attempts) FROM track_analyses`, changed).
		Scan(&rows, &status, &fingerprint, &attempts); err != nil || rows != 4 || status != "done" || fingerprint != "改后的内容" || attempts != 1 {
		t.Fatalf("落库 %d 行，改过的曲目为 %s/%s，最大次数 %d，错误 %v", rows, status, fingerprint, attempts, err)
	}
	var missingRows int
	if err := f.database.QueryRow(`SELECT count(*) FROM track_analyses WHERE track_id=$1`, missing).Scan(&missingRows); err != nil || missingRows != 0 {
		t.Fatalf("缺失曲目留下 %d 行分析结果，错误 %v", missingRows, err)
	}
}

func TestPostgreSQLAnalysisSettingsChangeDropsPage(t *testing.T) {
	f := newPlaybackFixture(t)
	settings := loadWorkerSettings(t, f, 1)
	setWorkerSonic(t, settings, true)
	queries := &analysisQueueQueries{DB: f.database}
	worker := NewAnalysisWorker(queries, nil, &workerTestAnalyzer{}, func(context.Context) (bool, error) { return false, nil },
		settings, nil, analysisWorkerTestLogger())
	f.insertPlayableFLAC(t, "0.flac")
	tracks := 1
	next := func() (*analysisCandidate, string) {
		t.Helper()
		item, state, err := worker.nextCandidate(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return item, state
	}
	next()
	if n := queries.candidates.Load(); n != 1 {
		t.Fatalf("首次取页 %d 次", n)
	}

	playback, library := loudnessPlayback, loudnessLibrary
	enabled, disabled := true, false
	for _, step := range []struct {
		name            string
		patch           AnalysisSettingsUpdate
		loudness, sonic bool
	}{
		{"响度改为只分析播放", AnalysisSettingsUpdate{LoudnessMode: &playback}, false, true},
		{"响度改回全库", AnalysisSettingsUpdate{LoudnessMode: &library}, true, true},
		{"暂停声音分析", AnalysisSettingsUpdate{SonicPaused: &enabled}, true, false},
		{"恢复声音分析", AnalysisSettingsUpdate{SonicPaused: &disabled}, true, true},
		{"关闭声音分析", AnalysisSettingsUpdate{SonicEnabled: &disabled}, true, false},
		{"开启声音分析", AnalysisSettingsUpdate{SonicEnabled: &enabled}, true, true},
	} {
		// 旧页取自加入这首之前；没有丢页就看不到它。扫描标记没变，不会因此重取。
		added := f.insertPlayableFLAC(t, fmt.Sprintf("%d.flac", tracks))
		tracks++
		pages := queries.candidates.Load()
		next()
		if queries.candidates.Load() != pages || slices.Contains(pageTrackIDs(worker.page), added) {
			t.Fatalf("%s：设置没变时已重取页", step.name)
		}
		updateWorkerSettings(t, settings, step.patch)
		item, _ := next()
		if queries.candidates.Load() != pages+1 || len(worker.page) != tracks || !slices.Contains(pageTrackIDs(worker.page), added) {
			t.Fatalf("%s：重取页 %d 次，页内 %d 首，期望重取 1 次共 %d 首", step.name, queries.candidates.Load()-pages, len(worker.page), tracks)
		}
		if item.NeedsLoudness != step.loudness || item.NeedsEmbedding != step.sonic {
			t.Fatalf("%s：派发 %+v，期望响度 %t、声音 %t", step.name, item, step.loudness, step.sonic)
		}
	}

	// 两项都不再派发时页也作废，恢复后重新取页。
	updateWorkerSettings(t, settings, AnalysisSettingsUpdate{LoudnessMode: &playback})
	setWorkerPaused(t, settings, true)
	pages := queries.candidates.Load()
	if item, state := next(); item != nil || state != "idle" || len(worker.page) != 0 || queries.candidates.Load() != pages {
		t.Fatalf("全库分析都停用后得到 %+v、%s，页内剩 %d 首，取页 %d 次", item, state, len(worker.page), queries.candidates.Load()-pages)
	}
}

// analysisProgressLog 只收集进度日志的计数。
func analysisProgressLog(t *testing.T, log *bytes.Buffer) (lines []struct{ Analyzed, Total int64 }) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(log.Bytes()))
	for decoder.More() {
		var line struct {
			Event           string `json:"event"`
			Analyzed, Total int64
		}
		if err := decoder.Decode(&line); err != nil {
			t.Fatal(err)
		}
		if line.Event == "playback.analysis.progress" {
			lines = append(lines, struct{ Analyzed, Total int64 }{line.Analyzed, line.Total})
		}
	}
	return lines
}

func TestPostgreSQLAnalysisProgressLogEveryThousandSharesCache(t *testing.T) {
	f := newPlaybackFixture(t)
	const tracks = 1001
	// 不写音频文件：来源打不开也算处理过一首，这里只关心日志频率。
	f.exec(t, `WITH new_group AS (INSERT INTO release_groups(id) VALUES(gen_random_uuid()) RETURNING id), release AS (
 INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 SELECT gen_random_uuid(),id,'合成专辑','合成艺人',$1::uuid,'大目录','anchor','ordinary_directory' FROM new_group RETURNING id
 ), medium AS (INSERT INTO media(id,release_id,position,title) SELECT gen_random_uuid(),id,1,'碟' FROM release RETURNING id)
 INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,codec,source_size,source_modified_at)
 SELECT gen_random_uuid(),medium.id,n,'曲目','合成艺人',1,$1::uuid,'大目录/'||n||'.flac','present',now(),'flac_vorbis_comment','flac',1024,now()
 FROM medium,generate_series(1,$2::int) n`, f.rootID, tracks)
	counter := &analysisQueueQueries{DB: f.database}
	analyzer := &workerTestAnalyzer{analyze: func(context.Context, *os.File) (analysis.Result, error) {
		return successfulWorkerAnalysis(), nil
	}}
	var log bytes.Buffer
	worker := NewAnalysisWorker(counter, nil, analyzer, func(context.Context) (bool, error) { return false, nil },
		workerTestSettings(4, false), nil, slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{Level: slog.LevelInfo})))
	provider := NewAnalysisProgressProvider(counter, analysis.Version, worker)
	before, err := provider.LoadProgress(t.Context())
	if err != nil || before.Total != tracks || before.Analyzed+before.Failed != 0 {
		t.Fatalf("分析前进度 %+v，错误 %v", before, err)
	}

	worker.setWaitingState("waiting_for_scan")
	cancel, stopped := runAnalysisWorker(t, worker)
	deadline := time.Now().Add(60 * time.Second)
	for worker.State() != "idle" {
		if time.Now().After(deadline) {
			t.Fatal("等待 1001 首处理完超时")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	waitForAnalysisWorkerStop(t, stopped)
	var rows int
	if err := f.database.QueryRow(`SELECT count(*) FROM track_analyses`).Scan(&rows); err != nil || rows != tracks {
		t.Fatalf("处理了 %d 首，错误 %v，期望 %d 首", rows, err, tracks)
	}
	lines := analysisProgressLog(t, &log)
	if len(lines) != 1 {
		t.Fatalf("处理 1001 首记了 %d 条进度日志，期望 1 条", len(lines))
	}
	// 两分钟内日志与接口都沿用分析前的同一次聚合。
	if lines[0].Total != tracks || lines[0].Analyzed != 0 {
		t.Fatalf("进度日志为 %+v，期望沿用接口缓存的计数", lines[0])
	}
	after, err := provider.LoadProgress(t.Context())
	if err != nil || after.Total != before.Total || after.Failed != before.Failed {
		t.Fatalf("有效期内再读进度 %+v，错误 %v，期望沿用 %+v", after, err, before)
	}
	if n := counter.aggregates.Load(); n != 1 {
		t.Fatalf("接口两次读取加一条日志共聚合 %d 次，期望 1 次", n)
	}
}

// 声音分析进行时接口要估算剩余时间，日志须用同一个键，不能与接口互相挤掉缓存。
func TestPostgreSQLAnalysisProgressLogSharesKeyWithRunningSonic(t *testing.T) {
	f := newPlaybackFixture(t)
	f.insertPlayableFLAC(t, "one.flac")
	settings := loadWorkerSettings(t, f, 1)
	setWorkerSonic(t, settings, true)
	counter := &analysisQueueQueries{DB: f.database}
	var log bytes.Buffer
	worker := NewAnalysisWorker(counter, nil, &workerTestAnalyzer{}, nil, settings, nil, slog.New(slog.NewJSONHandler(&log, nil)))
	provider := NewAnalysisProgressProvider(counter, analysis.Version, worker)
	worker.running = 1
	for range 3 {
		worker.logProgress(t.Context(), settings.Settings())
		progress, err := provider.LoadProgress(t.Context())
		if err != nil || progress.Total != 1 || progress.Sonic.State != "running" {
			t.Fatalf("进度 %+v，错误 %v", progress, err)
		}
	}
	if n, lines := counter.aggregates.Load(), len(analysisProgressLog(t, &log)); n != 1 || lines != 3 {
		t.Fatalf("日志 %d 条，共聚合 %d 次，期望 3 条共用 1 次", lines, n)
	}
	// 暂停后两边都不再估算剩余时间，仍共用一次新的聚合。
	setWorkerPaused(t, settings, true)
	for range 2 {
		worker.logProgress(t.Context(), settings.Settings())
		if _, err := provider.LoadProgress(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if n := counter.aggregates.Load(); n != 2 {
		t.Fatalf("暂停后共聚合 %d 次，期望 2 次", n)
	}
}
