package program

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func traceQueueDatabase(t *testing.T, db *sql.DB) *sql.DB {
	t.Helper()
	return tracedDatabase(t, db, scaleTracer{})
}

func tracedDatabase(t *testing.T, db *sql.DB, tracer pgx.QueryTracer) *sql.DB {
	t.Helper()
	conn, err := db.Conn(t.Context())
	requirePendingRefreshOK(t, err)
	var traced *sql.DB
	err = conn.Raw(func(raw any) error {
		config := raw.(*stdlib.Conn).Conn().Config().Copy()
		config.Tracer = tracer
		traced = stdlib.OpenDB(*config)
		return nil
	})
	requirePendingRefreshOK(t, conn.Close())
	requirePendingRefreshOK(t, err)
	t.Cleanup(func() { requirePendingRefreshOK(t, traced.Close()) })
	return traced
}

func countQueueSQL(calls []*scaleSQL, fragment string) int {
	n := 0
	for _, call := range calls {
		if strings.Contains(call.query, fragment) {
			n++
		}
	}
	return n
}

func requireQueueProjection(t *testing.T, calls []*scaleSQL, full bool, releases ...string) {
	t.Helper()
	var projected []string
	for _, call := range calls {
		if !strings.Contains(call.query, "FROM jsonb_to_recordset($1::jsonb) AS p(subject text") {
			continue
		}
		var rows []queueProjection
		requirePendingRefreshOK(t, json.Unmarshal(call.args[0].(json.RawMessage), &rows))
		for _, row := range rows {
			if row.Subject == "release" {
				projected = append(projected, row.ID)
			}
		}
	}
	slices.Sort(projected)
	slices.Sort(releases)
	didFull := countQueueSQL(calls, "ORDER BY releases.created_at DESC,releases.id DESC LIMIT") > 0
	if didFull != full || !slices.Equal(projected, releases) {
		t.Fatalf("整库巡检=%t，投影发行 %v，期望 %t、%v", didFull, projected, full, releases)
	}
}

func seedQueueTiedCandidates(t *testing.T, f pendingRefreshFixture, releases ...string) {
	t.Helper()
	f.exec(t, `INSERT INTO release_field_decisions(release_id,field_key,selected_source,confidence,action,rule_id,candidates,reason)
 SELECT id,'label','tag','low','uncertain_apply','fixture','["合成厂牌甲","合成厂牌乙"]','tied_candidates'
 FROM unnest($1::uuid[]) id`, releases)
}

func TestPostgreSQLQueueProjectionWithoutTiedCandidates(t *testing.T) {
	f := newPendingRefreshFixture(t)
	_, err := f.writer.SetSettings(t.Context(), f.adminID, true)
	requirePendingRefreshOK(t, err)
	release, _ := f.release(t, "无冲突发行", "合成艺人")
	w := NewWorker(f.db, f.writer, curation.NewSources(f.db), func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	requirePendingRefreshOK(t, w.refreshChanged(t.Context()))
	if got := testQueueWorkState(t, w, "release", release); got.TargetID != release {
		t.Fatalf("无并列候选的发行应进入投影，实际 %+v", got)
	}
}

func TestPostgreSQLQueueProjectionTriggers(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	a, track := f.release(t, "扫描标题", "合成甲")
	b, _ := f.release(t, "无关发行", "合成乙")
	c, _ := f.release(t, "待确认发行", "合成丙")
	seedQueueTiedCandidates(t, f, a, b, c)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	f.exec(t, `UPDATE tracks t SET relative_path=m.release_id::text||'/'||t.relative_path FROM media m WHERE m.id=t.medium_id`)
	f.exec(t, `UPDATE releases SET curation_confirmed=false WHERE id=$1`, c)
	sourcesGate := curation.NewSources(f.db,
		curation.SourceRegistration{Declaration: musicbrainz.Declaration()},
		curation.SourceRegistration{Declaration: sources.Declaration{
			ID: "plugin:synthetic-artist", DefaultEnabled: true, Capabilities: []sources.Capability{sources.ArtistBioLookup},
		}},
	)
	_, err = sourcesGate.SetEnabled(ctx, "musicbrainz", f.adminID, false)
	requirePendingRefreshOK(t, err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	w := NewWorker(traceQueueDatabase(t, f.db), f.writer, sourcesGate, func(context.Context) (bool, error) { return false, nil }, nil, Options{
		Now: func() time.Time { return now }, PollInterval: time.Second, FullPassInterval: 6 * time.Hour,
	})
	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	refresh := func(t *testing.T, full bool, want ...string) {
		t.Helper()
		calls = nil
		requirePendingRefreshOK(t, w.refreshChanged(traced))
		requireQueueProjection(t, calls, full, want...)
	}
	scan := func(t *testing.T, state string) string {
		t.Helper()
		now = now.Add(time.Second)
		id := uuid.New()
		f.exec(t, `INSERT INTO scan_runs(id,status,started_at,finished_at,feedback_version,report_state)
 VALUES($1,'succeeded',$2,$2,1,$3)`, id, now, state)
		return id
	}

	refresh(t, true, a, b, c)
	t.Run("完整扫描无变化", func(t *testing.T) {
		scan(t, "ready")
		refresh(t, false)
	})
	t.Run("扫描曲目变化", func(t *testing.T) {
		id := scan(t, "ready")
		f.exec(t, `UPDATE tracks SET title='新曲名' WHERE id=$1`, track)
		f.refreshLayers(t, a)
		f.exec(t, `INSERT INTO scan_catalog_changes(scan_run_id,entity_kind,entity_id,existed_before,present_before,present_after,change_mask,classification)
 VALUES($1,'track',$2,true,true,true,1,'updated')`, id, track)
		refresh(t, false, a)
	})
	t.Run("无目录变化的确认扫描", func(t *testing.T) {
		scan(t, "ready")
		f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, c)
		refresh(t, false, c)
		refresh(t, false)
	})
	t.Run("已提交模型修正", func(t *testing.T) {
		const split = "合成甲 feat. 新拆分艺人"
		tagRun := scan(t, "ready")
		f.exec(t, `UPDATE tracks SET artist=$2 WHERE id=$1`, track, split)
		f.exec(t, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
 VALUES($1,$2,'artist','tag',false,$3)`, track, tagRun, split)
		f.refreshLayers(t, a)
		refresh(t, false)
		requirePendingRefreshOK(t, w.refreshReleaseQueue(ctx, a))
		claims, err := f.writer.ReadyCorrections(ctx, now, []string{"release/" + b, "release/" + c})
		requirePendingRefreshOK(t, err)
		if len(claims) != 1 || !slices.Equal(claims[0].Releases, []string{a}) {
			t.Fatalf("期望领取发行 %s 的修正范围，实际 %+v", a, claims)
		}
		run := uuid.New()
		items, err := f.writer.ClaimCorrections(ctx, run, claims)
		requirePendingRefreshOK(t, err)
		if len(items) != 1 {
			t.Fatalf("应领取一项，实际 %d", len(items))
		}
		batch, err := f.writer.OpenBatch(ctx, "model")
		requirePendingRefreshOK(t, err)
		segment := 0
		file := items[0].Releases[0].Files[0].ID
		fields := []curation.FillField{{
			Target: a, Field: "album", Value: a,
			Source: curation.FillCitation{File: file, Segment: &segment, Quote: a},
		}}
		files := items[0].Releases[0].Files
		i := slices.IndexFunc(files, func(file curation.FillFile) bool { return file.TrackID == track })
		if i < 0 {
			t.Fatal("修正范围缺少带拆分署名的曲目")
		}
		for _, artist := range []string{"合成甲", "新拆分艺人"} {
			fields = append(fields, curation.FillField{Target: files[i].ID, Field: "artist", Value: artist,
				Source: curation.FillCitation{File: files[i].ID, Tag: "artist", Quote: split}})
		}
		checks := curation.CheckFillFields(items[0], fields)
		for _, check := range checks {
			if !check.Accepted {
				t.Fatalf("合成模型修正应通过校验：%+v", check)
			}
		}
		requirePendingRefreshOK(t, f.writer.CompleteCorrection(ctx, run, batch.ID, f.adminID, "合成模型", items[0], checks))
		var writes int
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM operations WHERE operation_type='model_correction' AND target_id=$1`, a).Scan(&writes))
		if writes != 1 {
			t.Fatalf("模型修正操作数 %d，期望 1，核对结果 %+v", writes, checks)
		}
		var splitArtist string
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT a.id FROM artists a JOIN artist_effective_credits c ON c.artist_id=a.id
 WHERE a.initial_name='新拆分艺人' AND c.track_id=$1 AND c.role='track_artist'`, track).Scan(&splitArtist))
		if state := testQueueWorkState(t, w, "artist_media", splitArtist); state.TargetID != "" {
			t.Fatalf("定向投影前新艺人不应已有队列项，实际 %+v", state)
		}
		refresh(t, false, a)
		var parent string
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT queue_release_id FROM curation_work_states
 WHERE subject='artist_media' AND target_id=$1 AND needs_work`, splitArtist).Scan(&parent))
		if parent != a {
			t.Fatalf("新拆分艺人的队列归属 %s，期望 %s", parent, a)
		}
		refresh(t, false)
	})
	t.Run("已登记本地归组", func(t *testing.T) {
		f.exec(t, `UPDATE releases SET title='同名版本',artist='同名艺人',album_artist='同名艺人' WHERE id=ANY($1::uuid[])`, []string{b, c})
		f.exec(t, `UPDATE tracks t SET artist='同名艺人',duration_seconds=123 FROM media m WHERE m.id=t.medium_id AND m.release_id=ANY($1::uuid[])`, []string{b, c})
		f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity,duration_seconds)
 SELECT gen_random_uuid(),m.id,3,'第三曲','同名艺人',1,$1,m.release_id::text||'/第三曲.flac','present',now(),'physical',gen_random_uuid()::text,123
 FROM media m WHERE m.release_id=ANY($2::uuid[])`, f.rootID, []string{b, c})
		f.refreshLayers(t, b)
		f.refreshLayers(t, c)
		requirePendingRefreshOK(t, f.writer.RefreshLocalAlbumGroups(ctx, []string{b, c}))
		var moved string
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT target_id FROM operations WHERE operation_type='release_group_change'
 AND origin->>'provider'='local_tracks' AND batch_id IS NULL`).Scan(&moved))
		refresh(t, false, moved)
		refresh(t, false)
	})
	t.Run("未匹配到期只刷新领取目标", func(t *testing.T) {
		f.exec(t, `UPDATE curation_work_states SET needs_work=false,
 status=CASE WHEN target_id=$1 THEN 'unmatched' ELSE 'done' END,
 next_attempt_at=CASE WHEN target_id=$1 THEN $2::timestamptz END
 WHERE subject='release'`, a, now.Add(time.Second))
		now = now.Add(2 * time.Second)
		refresh(t, false)
		calls = nil
		item, found, err := w.nextQueueItem(traced, "release")
		requirePendingRefreshOK(t, err)
		if !found || item.TargetID != a {
			t.Fatalf("应领取到期发行 %s，实际 %+v，找到=%t", a, item, found)
		}
		requireQueueProjection(t, calls, false, a)
	})
	t.Run("反馈降级", func(t *testing.T) {
		scan(t, "unavailable")
		refresh(t, true, a, b, c)
	})
	t.Run("设置变化", func(t *testing.T) {
		_, err := f.writer.SetPaused(ctx, f.adminID, false)
		requirePendingRefreshOK(t, err)
		refresh(t, true, a, b, c)
	})
	t.Run("来源变化", func(t *testing.T) {
		_, err := sourcesGate.SetEnabled(ctx, "musicbrainz", f.adminID, true)
		requirePendingRefreshOK(t, err)
		refresh(t, true, a, b, c)
	})
	t.Run("六小时巡检", func(t *testing.T) {
		now = now.Add(6 * time.Hour)
		refresh(t, true, a, b, c)
	})
}

type queueMediaFixture struct {
	png []byte
}

func (queueMediaFixture) LyricsFor(_ context.Context, q sources.LyricsQuery) (sources.Lyrics, error) {
	return sources.Lyrics{ID: "合成歌词", Title: q.Title, Artist: q.Artist, DurationSeconds: float64(q.DurationSeconds), Plain: "合成歌词第一行\n合成歌词第二行"}, nil
}

func (queueMediaFixture) SearchLyrics(context.Context, sources.LyricsQuery) ([]sources.Lyrics, error) {
	return nil, sources.ErrNotFound
}

func (f queueMediaFixture) Covers(_ context.Context, target sources.CoverTarget) ([]sources.CoverImage, error) {
	return []sources.CoverImage{{ID: "合成封面", ReleaseID: target.ID, Front: true}}, nil
}

func (f queueMediaFixture) FrontCover(_ context.Context, target sources.CoverTarget) (sources.CoverFile, error) {
	return sources.CoverFile{Data: f.png, Image: sources.CoverImage{ID: "合成封面", ReleaseID: target.ID, Front: true}}, nil
}

func TestPostgreSQLQueueMediaCompletionProjection(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	release, track := f.release(t, "合成唱片", "合成艺人")
	seedQueueTiedCandidates(t, f, release)
	f.exec(t, `UPDATE tracks SET duration_seconds=123 WHERE id=$1`, track)
	f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES(gen_random_uuid(),'musicbrainz','release',$1,gen_random_uuid()::text,'search','certain')`, release)
	f.refreshLayers(t, release)
	var cover bytes.Buffer
	requirePendingRefreshOK(t, png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	provider := queueMediaFixture{png: cover.Bytes()}
	db := traceQueueDatabase(t, f.db)
	writer := curation.NewWriter(db, t.TempDir(), nil)
	gate := curation.NewSources(db,
		curation.SourceRegistration{Declaration: sources.Declaration{ID: "lrclib", DefaultEnabled: true, Capabilities: []sources.Capability{sources.LyricsLookup}}, Lyrics: provider},
		curation.SourceRegistration{Declaration: sources.Declaration{ID: "coverartarchive", DefaultEnabled: true, Capabilities: []sources.Capability{sources.CoverArt}}, Covers: provider},
	)
	w := NewWorker(db, writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	t.Cleanup(func() { requirePendingRefreshOK(t, w.closeBatch(context.WithoutCancel(ctx))) })
	requirePendingRefreshOK(t, w.refreshChanged(ctx))
	for _, subject := range []string{"lyrics", "artwork", "release"} {
		t.Run(subject, func(t *testing.T) {
			item := queueItem{Subject: subject, TargetID: release, ReleaseID: release}
			if subject != "release" {
				item = requireQueueItem(t, w, subject)
				requirePendingRefreshOK(t, w.processQueueItem(t.Context(), item))
				requirePendingRefreshOK(t, w.acknowledgeQueueItem(t.Context(), item))
				var saved bool
				query, target := `SELECT EXISTS(SELECT FROM release_external_artworks WHERE release_id=$1)`, release
				if subject == "lyrics" {
					query, target = `SELECT EXISTS(SELECT FROM track_external_lyrics WHERE track_id=$1)`, track
				}
				requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), query, target).Scan(&saved))
				if !saved {
					t.Fatalf("%s 完成后没有保存合成媒体", subject)
				}
			}
			var calls []*scaleSQL
			traced := context.WithValue(t.Context(), scaleTraceKey{}, &calls)
			requirePendingRefreshOK(t, w.refreshItem(traced, item))
			requireQueueProjection(t, calls, false, release)
			want := 0
			if item.Subject == "release" {
				want = 1
			}
			for _, fragment := range []string{"WITH audio AS NOT MATERIALIZED", "FROM curation_correction_scopes", "kind='local_cleanup'", "f.field='album_title' AND f.shown", "artist_id FROM credits ORDER BY artist_id"} {
				n := countQueueSQL(calls, fragment)
				if (want == 0 && n != 0) || (want > 0 && n == 0) {
					t.Errorf("%s 投影 SQL %q 执行 %d 次，期望出现=%t", item.Subject, fragment, n, want > 0)
				}
			}
			if n := countQueueSQL(calls, "WITH audio AS NOT MATERIALIZED"); n != want {
				t.Errorf("同页目录事实读取 %d 次，期望 %d", n, want)
			}
		})
	}
}

func TestPostgreSQLQueueBatchCandidatesAndManualWake(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	release, track := f.release(t, "合成队列", "合成艺人")
	seedQueueTiedCandidates(t, f, release)
	const backlog = 1000
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity)
 SELECT s.id,t.medium_id,n,'合成曲目',t.artist,1,t.source_root_id,s.id||'.flac','present',now(),'physical',s.id::text
 FROM tracks t CROSS JOIN (SELECT n,gen_random_uuid() id FROM generate_series(3,$2::int) n) s WHERE t.id=$1`, track, backlog)
	f.exec(t, `INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,input_digest,status,needs_work)
 SELECT 'lyrics',id,$1,$2,'合成依据','pending',true FROM tracks`, release, LyricsRuleVersion)
	w := NewWorker(traceQueueDatabase(t, f.db), f.writer, curation.NewSources(f.db), func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	first, found, err := w.nextQueueItem(traced, "lyrics")
	requirePendingRefreshOK(t, err)
	if !found || len(w.candidates["lyrics"].items) < 2 {
		t.Fatalf("首项应带回候选页，实际 %+v", first)
	}
	stale, next := w.candidates["lyrics"].items[0].id, w.candidates["lyrics"].items[1].id
	f.exec(t, `UPDATE curation_work_states SET needs_work=false,status='done' WHERE subject='lyrics' AND target_id=$1`, stale)
	requirePendingRefreshOK(t, w.acknowledgeQueueItem(traced, first))
	seen := map[string]bool{first.TargetID: true, stale: true}
	for i := 0; i < backlog-2; i++ {
		item, found, err := w.nextQueueItem(traced, "lyrics")
		requirePendingRefreshOK(t, err)
		if !found || seen[item.TargetID] || i == 0 && item.TargetID != next {
			t.Fatalf("第 %d 项未按序跳过已处理项，实际 %+v，找到=%t", i+2, item, found)
		}
		seen[item.TargetID] = true
		requirePendingRefreshOK(t, w.acknowledgeQueueItem(traced, item))
	}
	_, found, err = w.nextQueueItem(traced, "lyrics")
	requirePendingRefreshOK(t, err)
	if n := countQueueSQL(calls, "SELECT target_id,coalesce(queue_release_id"); found || n != (backlog+pageSize-1)/pageSize+1 {
		t.Fatalf("领取耗尽后找到候选=%t，候选页查询 %d 次", found, n)
	}
	if n := countQueueSQL(calls, "FROM candidates WHERE target_id=$5::uuid"); n != backlog {
		t.Fatalf("主键复核 %d 次，期望 %d", n, backlog)
	}

	// 插入人工重查时仍有普通候选缓存，刷新标记后应先领取人工项。
	requirePendingRefreshOK(t, w.refreshChanged(ctx))
	manual, _ := f.release(t, "人工优先发行", "合成艺人")
	f.exec(t, `UPDATE curation_work_states SET status='pending',needs_work=true WHERE subject='release' AND target_id=$1`, release)
	f.exec(t, `INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,input_digest,status,needs_work)
 VALUES('release',$1,$1,$2,'合成依据','unmatched',false)`, manual, MatchRuleVersion)
	w.candidates["release"] = &candidateQueue{items: []queueCandidate{{id: release, release: release, rank: 3}}, touched: map[string]bool{}}
	requirePendingRefreshOK(t, f.writer.RecheckUnlisted(ctx, manual))
	calls = nil
	requirePendingRefreshOK(t, w.refreshChanged(traced))
	requireQueueProjection(t, calls, false)
	item := requireQueueItem(t, w, "release")
	if item.TargetID != manual || item.Rank != 0 {
		t.Fatalf("人工重查应先于已缓存的普通候选，实际 %+v", item)
	}
}

func TestPostgreSQLQueueProjectionStabilityAndDueFingerprint(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	due, _ := f.release(t, "未匹配发行", "合成甲")
	other, _ := f.release(t, "其他发行", "合成乙")
	stabilizing, _ := f.release(t, "待确认发行", "合成丙")
	seedQueueTiedCandidates(t, f, due, other, stabilizing)
	f.exec(t, `UPDATE releases SET curation_confirmed=false WHERE id=$1`, stabilizing)
	f.exec(t, `UPDATE tracks SET duration_seconds=123`)
	gate := curation.NewSources(f.db,
		curation.SourceRegistration{Declaration: musicbrainz.Declaration()},
		curation.SourceRegistration{Declaration: sources.Declaration{ID: "acoustid", DefaultEnabled: true, Capabilities: []sources.Capability{sources.FingerprintLookup}},
			Fingerprints: b3FingerprintFinder(func(string) ([]sources.FingerprintMatch, error) { return nil, nil })})
	now := time.Now().UTC().Truncate(time.Microsecond)
	w := NewWorker(traceQueueDatabase(t, f.db), f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{
		Now: func() time.Time { return now }, PollInterval: time.Second,
		Fingerprints: b3Prints(func(string) FingerprintStatus { return FingerprintOK }),
	})
	requirePendingRefreshOK(t, w.refreshChanged(ctx))
	fingerprints := func(t *testing.T, release string, want int) {
		t.Helper()
		var got int
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM curation_work_states
 WHERE subject='fingerprint' AND queue_release_id=$1 AND needs_work`, release).Scan(&got))
		if got != want {
			t.Fatalf("发行 %s 有 %d 条声纹需求，期望 %d 条", release, got, want)
		}
	}
	fingerprints(t, stabilizing, 0)
	now = now.Add(2 * time.Second)
	f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, stabilizing)
	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	requirePendingRefreshOK(t, w.refreshChanged(traced))
	requireQueueProjection(t, calls, false, stabilizing)
	fingerprints(t, stabilizing, 2)

	f.exec(t, `DELETE FROM curation_work_states WHERE subject='fingerprint' AND queue_release_id=ANY($1::uuid[])`, []string{due, other})
	f.exec(t, `UPDATE curation_work_states SET
 status=CASE WHEN target_id=$1 THEN 'unmatched' ELSE 'pending' END,
 needs_work=target_id=$2, queue_added_at=CASE WHEN target_id=$1 THEN $3::timestamptz END,
 next_attempt_at=CASE WHEN target_id=$1 THEN $4::timestamptz END
 WHERE subject='release'`, due, other, now, now.Add(-time.Second))
	calls = nil
	item, found, err := w.nextQueueItem(traced, "release")
	requirePendingRefreshOK(t, err)
	if !found || item.TargetID != other {
		t.Fatalf("先复核到期发行声纹，再领取其他就绪发行，实际 %+v，找到=%t", item, found)
	}
	requireQueueProjection(t, calls, false, due)
	fingerprints(t, due, 2)
}

func TestPostgreSQLQueueProjectionRetriesOnlyConflictingScanPage(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	w := NewWorker(traceQueueDatabase(t, f.db), f.writer, curation.NewSources(f.db), func(context.Context) (bool, error) { return false, nil }, nil, Options{
		Now: func() time.Time { return now },
	})
	requirePendingRefreshOK(t, w.refreshChanged(ctx))

	ids := make([]string, pageSize+1)
	for i := range ids {
		ids[i] = uuid.New()
	}
	slices.Sort(ids)
	f.exec(t, `INSERT INTO release_groups(id) SELECT unnest($1::uuid[])`, ids)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,source_root_id,candidate_kind)
 SELECT id,id,'合成发行'||n,'合成艺人',$2,'ordinary_directory'
 FROM unnest($1::uuid[]) WITH ORDINALITY AS seed(id,n)`, ids, f.rootID)
	f.exec(t, `INSERT INTO media(id,release_id,position,title) SELECT id,id,1,'合成碟' FROM unnest($1::uuid[]) id`, ids)
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at,source_kind)
 SELECT id,id,1,'合成曲','合成艺人',$2,id||'.flac','present',now(),'physical' FROM unnest($1::uuid[]) id`, ids, f.rootID)
	seedQueueTiedCandidates(t, f, ids...)
	now = now.Add(time.Second)
	f.exec(t, `WITH finished AS (
 INSERT INTO scan_runs(id,status,started_at,finished_at,feedback_version,report_state)
 VALUES($1,'succeeded',$2,$2,1,'ready') RETURNING id
 ) INSERT INTO scan_catalog_changes(scan_run_id,entity_kind,entity_id,existed_before,present_before,present_after,change_mask,classification)
 SELECT finished.id,'release',seed.id,false,false,true,1,'added' FROM finished CROSS JOIN unnest($3::uuid[]) seed(id)`, uuid.New(), now, ids)
	// 首次执行第二页投影写入时注入 40001。序列在回滚后保留次数。
	f.exec(t, `CREATE SEQUENCE queue_projection_page_writes;
 CREATE FUNCTION fail_second_queue_projection_page() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
   IF nextval('queue_projection_page_writes')=2 THEN
     RAISE EXCEPTION '合成第二页序列化冲突' USING ERRCODE='40001';
   END IF;
   RETURN NULL;
 END $$;
 CREATE TRIGGER fail_second_queue_projection_page BEFORE INSERT ON curation_work_states
 FOR EACH STATEMENT EXECUTE FUNCTION fail_second_queue_projection_page()`)
	var calls []*scaleSQL
	requirePendingRefreshOK(t, w.refreshChanged(context.WithValue(ctx, scaleTraceKey{}, &calls)))
	want := append(slices.Clone(ids), ids[len(ids)-1])
	requireQueueProjection(t, calls, false, want...)
	var present int
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_work_states WHERE subject='release'`).Scan(&present))
	if present != len(ids) {
		t.Fatalf("失败页重试后保存了 %d 张发行，期望 %d 张", present, len(ids))
	}
}
