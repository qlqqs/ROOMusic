package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

const (
	scanWriteAlbums       = 3000
	scanWriteAlbumTracks  = 15
	scanWriteBatchAlbums  = 50
	scanWriteMissingCount = 500
	scanWriteTrials       = 3
)

type scanWriteTrial struct {
	first, rescan, missing, remove time.Duration
	firstBatches, rescanBatches    []time.Duration
}

func TestPostgreSQLScanWriteBench(t *testing.T) {
	if os.Getenv("ROOMUSIC_SCAN_WRITE_BENCH") != "1" {
		t.Skip("设置 ROOMUSIC_SCAN_WRITE_BENCH=1 运行扫描写入诊断")
	}
	output := os.Getenv("ROOMUSIC_SCAN_WRITE_BENCH_OUTPUT")
	if !filepath.IsAbs(output) {
		t.Fatal("ROOMUSIC_SCAN_WRITE_BENCH_OUTPUT 需要绝对路径")
	}
	var environment string
	var trials []scanWriteTrial
	for i := 1; i <= scanWriteTrials; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			f := newProjectionFixture(t)
			f.db.SetMaxOpenConns(1)
			if err := f.db.QueryRowContext(t.Context(), `SELECT version()||'；jit='||current_setting('jit')||
				'；work_mem='||current_setting('work_mem')||'；fsync='||current_setting('fsync')||
				'；synchronous_commit='||current_setting('synchronous_commit')`).Scan(&environment); err != nil {
				t.Fatal(err)
			}
			result := measureScanWriteTrial(t, f.db, f.root)
			t.Logf("首次 %s，重扫 %s，缺失源 %s，删除根 %s", result.first, result.rescan, result.missing, result.remove)
			trials = append(trials, result)
		})
	}
	if t.Failed() {
		return
	}
	if err := os.WriteFile(output, []byte(scanWriteReport(environment, trials)), 0600); err != nil {
		t.Fatal(err)
	}
}

func measureScanWriteTrial(t *testing.T, db *sql.DB, root string) scanWriteTrial {
	t.Helper()
	var result scanWriteTrial
	first := feedbackRun(t, db)
	firstInputs := prepareScanWriteInputs(t, db, first, root, false)
	result.first, result.firstBatches = measureCandidateWrites(t, db, first, root, firstInputs)
	feedbackExec(t, db, `CREATE TEMP TABLE scan_write_before AS
		SELECT track_id, release_id, xmin::text AS row_version FROM catalog_field_layers
		WHERE layer='scan' AND ((track_id IS NULL AND field='title') OR field='track_number')`)
	finishScanWriteFixture(t, db, first, root)
	postgrestest.AnalyzeSchema(t, t.Context(), db)

	rescan := feedbackRun(t, db)
	rescanInputs := prepareScanWriteInputs(t, db, rescan, root, true)
	result.rescan, result.rescanBatches = measureCandidateWrites(t, db, rescan, root, rescanInputs)
	checkScanWriteRescan(t, db, rescan)
	finishScanWriteFixture(t, db, rescan, root)
	postgrestest.AnalyzeSchema(t, t.Context(), db)

	result.missing = measureScanWriteMissing(t, db, root)
	result.remove = measureScanWriteRemove(t, db, root)
	return result
}

// 曲目身份与内容指纹跨两轮保持一致，修改专辑标签并互换前两轨曲号。
func prepareScanWriteInputs(t *testing.T, db *sql.DB, scan, root string, rescan bool) []BatchCandidate {
	t.Helper()
	ctx := t.Context()
	inputs := make([]BatchCandidate, 0, scanWriteAlbums)
	for start := 0; start < scanWriteAlbums; start += scanWriteBatchAlbums {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer tx.Rollback()
			for album := start; album < start+scanWriteBatchAlbums; album++ {
				directory := scanWriteDirectory(album)
				name, artist := fmt.Sprintf("合成专辑 %04d", album), fmt.Sprintf("合成艺人 %03d", album/5)
				if rescan {
					name += "（标签更新）"
				}
				observations := make([]SourceObservation, 0, scanWriteAlbumTracks)
				for track := 1; track <= scanWriteAlbumTracks; track++ {
					title := fmt.Sprintf("曲目 %02d", track)
					o := observation(fmt.Sprintf("%s/%02d.flac", directory, track), title, track)
					o.Directory, o.Album, o.AlbumArtist, o.Artist = directory, name, artist, artist
					o.Format, o.SourceKind, o.DurationSeconds = "flac", "flac_vorbis_comment", float64(160+track)
					o.ContentFingerprint = "synthetic:" + o.RelativePath
					if rescan && track <= 2 {
						o.TrackNumber = 3 - track
					}
					if err := StageObservation(ctx, tx, scan, root, o); err != nil {
						t.Fatal(err)
					}
					observations = append(observations, o)
				}
				inputs = append(inputs, BatchCandidate{CandidateWrite: PrepareCandidate(organizeSingleCandidate(t, observations...), nil)})
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}()
	}
	plan, err := PlanStagedRoot(ctx, db, scan, root, PlanOptions{
		Mode: "full", WalkComplete: true, Fingerprinter: planningProgressFingerprinter{},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantMatched := 0
	if rescan {
		wantMatched = scanWriteAlbums * scanWriteAlbumTracks
	}
	if plan.Matched != wantMatched || plan.ScopeFailures != 0 || plan.FingerprintFailures != 0 || plan.DeferredScopes != 0 {
		t.Fatalf("扫描身份规划不符：%+v，预期匹配 %d 首", plan, wantMatched)
	}
	return inputs
}

func scanWriteDirectory(album int) string {
	return fmt.Sprintf("艺人%03d/专辑%04d", album/5, album)
}

func measureCandidateWrites(t *testing.T, db *sql.DB, scan, root string, inputs []BatchCandidate) (time.Duration, []time.Duration) {
	t.Helper()
	ctx := t.Context()
	feedback := NewScanFeedback(scan)
	batches := make([]time.Duration, 0, len(inputs)/scanWriteBatchAlbums)
	total := time.Now()
	for candidates := range slices.Chunk(inputs, scanWriteBatchAlbums) {
		start := time.Now()
		batch, err := BeginCandidateBatch(ctx, db, scan, root, feedback, candidates)
		if err != nil {
			t.Fatalf("开启保存批次 %d：%v", len(batches)+1, err)
		}
		func() {
			defer batch.Rollback()
			for i := range candidates {
				if _, err := batch.Persist(ctx, i, nil); err != nil {
					t.Fatalf("保存批次 %d 候选 %d：%v", len(batches)+1, i+1, err)
				}
			}
			if err := batch.Finish(ctx); err != nil {
				t.Fatalf("提交保存批次 %d：%v", len(batches)+1, err)
			}
		}()
		batches = append(batches, time.Since(start))
		if feedback.Broken() {
			t.Fatal(feedback.Err())
		}
	}
	return time.Since(total), batches
}

func finishScanWriteFixture(t *testing.T, db *sql.DB, scan, root string) {
	t.Helper()
	feedbackExec(t, db, `DELETE FROM scan_observations WHERE scan_run_id=$1 AND root_id=$2`, scan, root)
	feedbackExec(t, db, `UPDATE scan_runs SET status='succeeded',finished_at=NOW(),progress_ppm=1000000,report_state='ready' WHERE id=$1`, scan)
}

func checkScanWriteRescan(t *testing.T, db *sql.DB, scan string) {
	t.Helper()
	const tracks = scanWriteAlbums * scanWriteAlbumTracks
	// 重扫改了每张的标题和前两轨的曲号，其余曲号的字段行原样保留。
	const renumbered = scanWriteAlbums * 2
	var releases, present, observations, titles, trackNumbers int
	err := db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM releases),
		(SELECT count(*) FROM tracks WHERE source_status='present'),
		(SELECT count(*) FROM track_observations WHERE field_name='album' AND scan_run_id=$1
			AND value LIKE '%（标签更新）' AND NOT inferred),
		count(*) FILTER (WHERE b.track_id IS NULL AND f.xmin::text<>b.row_version),
		count(*) FILTER (WHERE b.track_id IS NOT NULL AND f.xmin::text<>b.row_version)
	FROM scan_write_before b JOIN catalog_field_layers f
	ON f.release_id=b.release_id AND f.layer='scan'
	AND ((b.track_id IS NULL AND f.track_id IS NULL AND f.field='title')
		OR (b.track_id=f.track_id AND f.field='track_number'))`, scan).
		Scan(&releases, &present, &observations, &titles, &trackNumbers)
	if err != nil {
		t.Fatal(err)
	}
	if releases != scanWriteAlbums || present != tracks || observations != tracks || titles != scanWriteAlbums || trackNumbers != renumbered {
		t.Fatalf("重扫结果不符：发行 %d，在库轨 %d，新专辑观测 %d，改写标题层 %d，改写曲号层 %d",
			releases, present, observations, titles, trackNumbers)
	}
}

func measureScanWriteMissing(t *testing.T, db *sql.DB, root string) time.Duration {
	t.Helper()
	directories := make([]string, scanWriteMissingCount)
	for i := range directories {
		directories[i] = scanWriteDirectory(i)
	}
	coverage, err := json.Marshal(map[string][]string{root: directories})
	if err != nil {
		t.Fatal(err)
	}
	scan := feedbackRun(t, db)
	feedback := NewScanFeedback(scan)
	elapsed := timeScanWriteTransaction(t, db, func(ctx context.Context, tx *sql.Tx) error {
		return MarkMissingInDirectories(ctx, tx, scan, []string{root}, coverage, feedback)
	})
	if feedback.Broken() {
		t.Fatal(feedback.Err())
	}
	var releases, tracks int
	err = db.QueryRowContext(t.Context(), `SELECT count(DISTINCT m.release_id),count(*)
		FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_root_id=$1 AND t.source_status='missing'`, root).Scan(&releases, &tracks)
	if err != nil {
		t.Fatal(err)
	}
	if releases != scanWriteMissingCount || tracks != scanWriteMissingCount*scanWriteAlbumTracks {
		t.Fatalf("缺失标记不符：%d 张 %d 首", releases, tracks)
	}
	finishScanWriteFixture(t, db, scan, root)
	return elapsed
}

func measureScanWriteRemove(t *testing.T, db *sql.DB, root string) time.Duration {
	t.Helper()
	var removed RemovedRootCatalog
	elapsed := timeScanWriteTransaction(t, db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM library_roots WHERE id=$1 FOR UPDATE`, root); err != nil {
			return err
		}
		var err error
		// 合成曲库没有播放队列。
		removed, err = RemoveRootCatalog(ctx, tx, root, func([]string) error { return nil })
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM library_roots WHERE id=$1`, root)
		return err
	})
	if removed.ReleaseCount != scanWriteAlbums || removed.TrackCount != scanWriteAlbums*scanWriteAlbumTracks {
		t.Fatalf("删除根计数不符：%d 张 %d 首", removed.ReleaseCount, removed.TrackCount)
	}
	return elapsed
}

func timeScanWriteTransaction(t *testing.T, db *sql.DB, run func(context.Context, *sql.Tx) error) time.Duration {
	t.Helper()
	ctx := t.Context()
	start := time.Now()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := run(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return time.Since(start)
}

func scanWriteReport(environment string, trials []scanWriteTrial) string {
	var report strings.Builder
	report.WriteString("# 扫描写入吞吐诊断\n\n")
	fmt.Fprintf(&report, "%s。独立 PostgreSQL 测试库，每轮新建 schema。每轮同一根写入 %d 张专辑，每张 %d 首，按每批 %d 张完整提交。\n\n",
		environment, scanWriteAlbums, scanWriteAlbumTracks, scanWriteBatchAlbums)
	report.WriteString("首次入库与重扫的总耗时计入保存批次的开启、候选写入、字段层和投影刷新、反馈及提交。暂存、身份规划和数据核对在计时外。重扫保留曲目身份，修改所有专辑标签并交换每张专辑的前两轨曲号，核对新版观测值与扫描字段层的行版本。随后标记 500 张（7,500 首）缺失，再删除整个根（3,000 张、45,000 首，含缺失来源）。两项均计入事务提交。\n")
	report.WriteString("\n| 操作 | 第 1 轮 (ms) | 第 2 轮 (ms) | 第 3 轮 (ms) | 中位数 (ms) |\n|---|---:|---:|---:|---:|\n")
	ms := func(d time.Duration) float64 { return d.Seconds() * 1000 }
	row := func(name string, selectDuration func(scanWriteTrial) time.Duration) {
		values := make([]time.Duration, 0, len(trials))
		fmt.Fprintf(&report, "| %s", name)
		for _, trial := range trials {
			d := selectDuration(trial)
			values = append(values, d)
			fmt.Fprintf(&report, " | %.3f", ms(d))
		}
		slices.Sort(values)
		fmt.Fprintf(&report, " | %.3f |\n", ms(values[len(values)/2]))
	}
	row("首次入库", func(r scanWriteTrial) time.Duration { return r.first })
	row("重扫", func(r scanWriteTrial) time.Duration { return r.rescan })
	row("缺失源标记", func(r scanWriteTrial) time.Duration { return r.missing })
	row("删除曲库根", func(r scanWriteTrial) time.Duration { return r.remove })
	report.WriteString("\n## 每批耗时\n\n| 批次 | 首次第 1 轮 | 首次第 2 轮 | 首次第 3 轮 | 首次中位数 | 重扫第 1 轮 | 重扫第 2 轮 | 重扫第 3 轮 | 重扫中位数 |\n|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for i := range trials[0].firstBatches {
		fmt.Fprintf(&report, "| %d", i+1)
		for _, rescan := range []bool{false, true} {
			values := make([]time.Duration, 0, len(trials))
			for _, trial := range trials {
				batches := trial.firstBatches
				if rescan {
					batches = trial.rescanBatches
				}
				values = append(values, batches[i])
				fmt.Fprintf(&report, " | %.3f", ms(batches[i]))
			}
			slices.Sort(values)
			fmt.Fprintf(&report, " | %.3f", ms(values[len(values)/2]))
		}
		report.WriteString(" |\n")
	}
	return report.String()
}
