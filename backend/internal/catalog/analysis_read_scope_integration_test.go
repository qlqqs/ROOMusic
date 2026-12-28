package catalog

import (
	"context"
	"database/sql"
	"math"
	"strings"
	"testing"
)

// 合并、分类与收件箱的缓存以 merge_inputs 为键：分析结果只在改变扫描时长时才让它们失效。
func TestPostgreSQLAnalysisWritesPublishMergeOnlyWhenDurationChanges(t *testing.T) {
	f := newPlacementFixture(t)
	release := f.release("合成专辑")
	version := func() int64 {
		t.Helper()
		var value int64
		if err := f.database.QueryRow(`SELECT merge_inputs FROM catalog_read_versions WHERE id`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	newTrack := func() string {
		t.Helper()
		id := f.track(release, "曲目", "present", 180)
		f.exec(`UPDATE tracks SET source_size=1024,source_modified_at='2026-01-01',content_fingerprint='合成指纹' WHERE id=$1`, id)
		return id
	}
	// 每行沿用曲目当前快照；解码时长 180500 毫秒在阈值内，150000 毫秒超过阈值。
	const insert = `INSERT INTO track_analyses(track_id,analyzer_version,content_fingerprint,source_size,source_modified_at,status,duration_ms,waveform)
 SELECT id,2,content_fingerprint,source_size,source_modified_at,'done',$2,'\x01' FROM tracks WHERE id=$1`
	const within, beyond = 180500, 150000
	analyzed := func(durationMS int) string {
		t.Helper()
		id := newTrack()
		f.exec(insert, id, durationMS)
		return id
	}
	inTx := func(statements ...func(*sql.Tx) error) {
		t.Helper()
		tx, err := f.database.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		for _, run := range statements {
			if err := run(tx); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(statement string, args ...any) func(*sql.Tx) error {
		return func(tx *sql.Tx) error {
			_, err := tx.ExecContext(context.Background(), statement, args...)
			return err
		}
	}
	const toFailed = `UPDATE track_analyses SET status='failed',failure_category='ffmpeg_exit',waveform=NULL,duration_ms=NULL WHERE track_id=$1`
	const rebase = `UPDATE track_analyses SET source_size=2048,source_modified_at='2026-01-02' WHERE track_id=$1`

	// prepare 的写入不计入比较；write 是被检查的一次提交。
	for _, tc := range []struct {
		name    string
		prepare func() string
		write   func(id string)
		publish bool
	}{
		{"插入阈值内结果", newTrack, func(id string) { f.exec(insert, id, within) }, false},
		{"插入超过阈值的结果", newTrack, func(id string) { f.exec(insert, id, beyond) }, true},
		{"插入失败行", newTrack, func(id string) {
			f.exec(`INSERT INTO track_analyses(track_id,analyzer_version,content_fingerprint,source_size,source_modified_at,status,duration_ms,failure_category)
 SELECT id,2,content_fingerprint,source_size,source_modified_at,'failed',150000,'ffmpeg_exit' FROM tracks WHERE id=$1`, id)
		}, false},
		{"插入快照不符的结果", newTrack, func(id string) {
			f.exec(`INSERT INTO track_analyses(track_id,analyzer_version,status,duration_ms,waveform) VALUES($1,2,'done',150000,'\x01')`, id)
		}, false},
		{"一条语句插入多行且只有一行超过阈值", newTrack, func(id string) {
			f.exec(`INSERT INTO track_analyses(track_id,analyzer_version,content_fingerprint,source_size,source_modified_at,status,duration_ms,waveform)
 SELECT id,2,content_fingerprint,source_size,source_modified_at,'done',CASE WHEN id=$1 THEN 150000 ELSE 180500 END,'\x01'
 FROM tracks WHERE id IN ($1,$2)`, id, newTrack())
		}, true},
		{"同结果更新", func() string { return analyzed(within) }, func(id string) {
			f.exec(`UPDATE track_analyses SET duration_ms=duration_ms,analyzed_at=now() WHERE track_id=$1`, id)
		}, false},
		{"阈值内时长变化", func() string { return analyzed(within) }, func(id string) {
			f.exec(`UPDATE track_analyses SET duration_ms=179500 WHERE track_id=$1`, id)
		}, false},
		{"超过阈值但显示时长不变", func() string { return analyzed(beyond) }, func(id string) {
			f.exec(`UPDATE track_analyses SET waveform='\x0203',integrated_lufs=-14,true_peak_dbtp=-1,analyzer_version=3,attempts=2 WHERE track_id=$1`, id)
		}, false},
		{"零行更新", func() string { return analyzed(beyond) }, func(id string) {
			f.exec(`UPDATE track_analyses SET duration_ms=1 WHERE track_id=$1 AND false`, id)
		}, false},
		{"更新为超过阈值", func() string { return analyzed(within) }, func(id string) {
			f.exec(`UPDATE track_analyses SET duration_ms=150000 WHERE track_id=$1`, id)
		}, true},
		{"超过阈值的结果转为失败", func() string { return analyzed(beyond) }, func(id string) { f.exec(toFailed, id) }, true},
		{"阈值内的结果转为失败", func() string { return analyzed(within) }, func(id string) { f.exec(toFailed, id) }, false},
		{"快照失配后恢复", func() string {
			id := analyzed(beyond)
			f.exec(rebase, id)
			return id
		}, func(id string) {
			f.exec(`UPDATE track_analyses a SET source_size=t.source_size,source_modified_at=t.source_modified_at FROM tracks t WHERE t.id=a.track_id AND t.id=$1`, id)
		}, true},
		{"改曲目编号", func() string { return analyzed(beyond) }, func(id string) {
			f.exec(`UPDATE track_analyses SET track_id=$2 WHERE track_id=$1`, id, newTrack())
		}, true},
		{"标签回写改基", func() string { return analyzed(beyond) }, func(id string) {
			inTx(exec(`SET LOCAL roomusic.tag_writeback_rebase='on'`), exec(rebase, id))
		}, false},
		{"改基之外改掉同样的列", func() string { return analyzed(beyond) }, func(id string) { f.exec(rebase, id) }, true},
		{"删除", func() string { return analyzed(within) }, func(id string) {
			f.exec(`DELETE FROM track_analyses WHERE track_id=$1`, id)
		}, true},
		// 清空会影响前面各例留下的行，放在最后。
		{"清空", func() string { return analyzed(within) }, func(string) { f.exec(`TRUNCATE track_analyses`) }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := tc.prepare()
			before := version()
			tc.write(id)
			if after := version(); (after != before) != tc.publish {
				t.Fatalf("merge_inputs %d → %d，期望推进 = %t", before, after, tc.publish)
			}
		})
	}
}

// 工作者保存结果走 UPSERT，会同时触发插入与更新触发器；全库分析的绝大多数保存不应推进版本。
func TestPostgreSQLSaveTrackAnalysisPublishesMergeOnlyWhenDurationChanges(t *testing.T) {
	f := newPlacementFixture(t)
	id := f.track(f.release("合成专辑"), "曲目", "present", 180)
	f.exec(`UPDATE tracks SET source_size=1024,source_modified_at='2026-01-01' WHERE id=$1`, id)
	candidates, err := f.store.ListAnalysisCandidates(t.Context(), 1, 1, AnalysisCandidateFilter{Loudness: true})
	if err != nil || len(candidates) != 1 {
		t.Fatalf("候选 %d 首，错误 %v", len(candidates), err)
	}
	version := func() (value int64) {
		t.Helper()
		if err := f.database.QueryRow(`SELECT merge_inputs FROM catalog_read_versions WHERE id`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	done := func(durationMS int32) TrackAnalysisResult {
		return TrackAnalysisResult{Status: "done", DurationMS: &durationMS, Waveform: []byte{1}}
	}
	for _, step := range []struct {
		name    string
		result  TrackAnalysisResult
		publish bool
	}{
		{"首次保存阈值内结果", done(180400), false},
		{"重新分析得到同一结果", done(180400), false},
		{"重新分析后超过阈值", done(150000), true},
		{"再次得到超过阈值的同一结果", done(150000), false},
		{"重新分析失败", TrackAnalysisResult{Status: "failed", FailureCategory: "ffmpeg_exit"}, true},
		{"再次失败", TrackAnalysisResult{Status: "failed", FailureCategory: "ffmpeg_exit"}, false},
	} {
		before := version()
		if err := f.store.SaveTrackAnalysis(t.Context(), candidates[0], 1, step.result); err != nil {
			t.Fatal(err)
		}
		if after := version(); (after != before) != step.publish {
			t.Fatalf("%s：merge_inputs %d → %d，期望推进 = %t", step.name, before, after, step.publish)
		}
	}
}

func TestPostgreSQLScannedAndDisplayDurationValues(t *testing.T) {
	f := newPlacementFixture(t)
	release := f.release("合成专辑")
	type analysis struct {
		status     string
		durationMS any
		// mismatch 改掉分析行的一个来源列，使快照与曲目不符。
		mismatch string
	}
	done := func(durationMS int) *analysis { return &analysis{status: "done", durationMS: durationMS} }
	stale := func(assignment string) *analysis {
		return &analysis{status: "done", durationMS: 10000, mismatch: assignment}
	}
	for _, tc := range []struct {
		name     string
		scanned  any
		analysis *analysis
		want     any
	}{
		{"没有分析结果", 8.5, nil, 8.5},
		{"没有分析结果且扫描时长为空", nil, nil, nil},
		{"没有分析结果且扫描时长为零", 0.0, nil, 0.0},
		{"没有分析结果且扫描时长不是数", "NaN", nil, math.NaN()},
		{"扫描时长为空", nil, done(10000), 10.0},
		{"扫描时长为零", 0.0, done(10000), 10.0},
		{"扫描时长为负", -3.0, done(10000), 10.0},
		{"扫描时长不是数", "NaN", done(10000), 10.0},
		{"扫描时长为正无穷", "Infinity", done(10000), 10.0},
		{"扫描时长为负无穷", "-Infinity", done(10000), 10.0},
		{"相差恰好一秒", 9.0, done(10000), 9.0},
		{"相差略超一秒", 8.999, done(10000), 10.0},
		{"多出恰好一秒", 11.0, done(10000), 11.0},
		{"多出略超一秒", 11.001, done(10000), 10.0},
		{"长曲相差恰好百分之一", 202.0, done(200000), 202.0},
		{"长曲相差略超百分之一", 202.001, done(200000), 200.0},
		{"解码时长为零", 8.5, done(0), 8.5},
		{"解码时长为零且扫描时长为空", nil, done(0), nil},
		{"失败行", 8.5, &analysis{status: "failed", durationMS: 10000}, 8.5},
		{"失败行且扫描时长为空", nil, &analysis{status: "failed"}, nil},
		{"内容指纹不符", 8.5, stale(`content_fingerprint='别的内容'`), 8.5},
		{"内容指纹缺失", 8.5, stale(`content_fingerprint=NULL`), 8.5},
		{"文件大小不符", 8.5, stale(`source_size=source_size+1`), 8.5},
		{"修改时间不符", 8.5, stale(`source_modified_at=source_modified_at+interval '1 second'`), 8.5},
		{"分轨起点不符", 8.5, stale(`cue_index_frames=1`), 8.5},
		{"分轨终点不符", 8.5, stale(`cue_end_frames=99`), 8.5},
		{"来源不符且扫描时长为空", nil, stale(`source_size=source_size+1`), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := f.track(release, tc.name, "present", tc.scanned)
			f.exec(`UPDATE tracks SET source_size=1024,source_modified_at='2026-01-01',content_fingerprint='合成指纹' WHERE id=$1`, id)
			if a := tc.analysis; a != nil {
				f.exec(`INSERT INTO track_analyses(track_id,analyzer_version,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,duration_ms,waveform,failure_category)
 SELECT id,2,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,$2::text,$3::int,
 CASE WHEN $2='done' THEN '\x01'::bytea END,CASE WHEN $2='failed' THEN 'ffmpeg_exit' END FROM tracks WHERE id=$1`, id, a.status, a.durationMS)
				if a.mismatch != "" {
					f.exec(`UPDATE track_analyses SET `+a.mismatch+` WHERE track_id=$1`, id)
				}
			}
			var scanned, displayed sql.NullFloat64
			read := func() {
				t.Helper()
				if err := f.database.QueryRow(`SELECT s.duration_seconds,d.duration_seconds FROM track_scanned_durations s
 JOIN track_display_durations d USING(track_id) WHERE track_id=$1`, id).Scan(&scanned, &displayed); err != nil {
					t.Fatal(err)
				}
			}
			same := func(got sql.NullFloat64, want any) bool {
				value, ok := want.(float64)
				return got.Valid == ok && (!ok || got.Float64 == value || math.IsNaN(got.Float64) && math.IsNaN(value))
			}
			read()
			if !same(scanned, tc.want) || !same(displayed, tc.want) {
				t.Fatalf("扫描时长 %v、显示时长 %v，期望都为 %v", scanned, displayed, tc.want)
			}
			// 显示其他层的时长时只改显示时长，扫描时长仍按上面的规则。
			f.exec(`INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,$2,'duration_ms','external','musicbrainz',50,'123000',true,true)`, release.releaseID, id)
			read()
			if !same(scanned, tc.want) || !same(displayed, 123.0) {
				t.Fatalf("选中外部时长后扫描时长 %v、显示时长 %v，期望 %v 与 123", scanned, displayed, tc.want)
			}
		})
	}
}

// 候选、进度与重试期限靠这两个索引避免整读带波形、标签的主表；少一列就会退回整表扫描。
func TestPostgreSQLAnalysisStateIndexDefinitions(t *testing.T) {
	f := newPlacementFixture(t)
	for name, want := range map[string]string{
		"track_analyses_state_idx": "CREATE INDEX track_analyses_state_idx ON track_analyses USING btree (analyzed_at) " +
			"INCLUDE (track_id, analyzer_version, content_fingerprint, source_size, source_modified_at, cue_index_frames, cue_end_frames, status, attempts)",
		"track_embeddings_state_idx": "CREATE INDEX track_embeddings_state_idx ON track_embeddings USING btree (analyzed_at) " +
			"INCLUDE (model, track_id, content_fingerprint, source_size, source_modified_at, cue_index_frames, cue_end_frames, status, attempts, tags_version)",
	} {
		var definition, schema string
		if err := f.database.QueryRow(`SELECT indexdef,schemaname FROM pg_indexes WHERE schemaname=current_schema() AND indexname=$1`, name).
			Scan(&definition, &schema); err != nil {
			t.Fatalf("读取索引 %s：%v", name, err)
		}
		if got := strings.Replace(definition, schema+".", "", 1); got != want {
			t.Errorf("索引定义不符：\n实际 %s\n期望 %s", got, want)
		}
	}
}
