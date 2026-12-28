package program

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestPostgreSQLProgramVideoDiscSnapshot(t *testing.T) {
	f := newShelvedPendingFixture(t, "release_match")
	ctx := t.Context()
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	r := f.remote
	r.Complete = true
	r.Group.Title, r.Group.PrimaryType = r.Title, "Album"
	r.Media[0].Tracks[0].Title, r.Media[0].Tracks[1].Title = "曲1", "曲2"
	t1, t2 := r.Media[0].Tracks[0], r.Media[0].Tracks[1]
	t2.Position = 1
	r.Media = []sources.Medium{
		{Position: 1, Format: "CD", TrackCount: 1, Tracks: []sources.Track{t1}},
		{Position: 2, Format: "DVD", TrackCount: 1},
		{Position: 3, Format: "CD", TrackCount: 1, Tracks: []sources.Track{t2}},
	}
	secondDisc := uuid.New()
	f.exec(t, `INSERT INTO media(id,release_id,position,title) VALUES($1,$2,2,'合成第二碟')`, secondDisc, f.releaseID)
	f.exec(t, `UPDATE tracks SET medium_id=$2,disc_number=2,position=1 WHERE title='曲2'
		AND medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID, secondDisc)
	f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
	f.exec(t, `UPDATE releases SET curation_confirmed=true,barcode=$2 WHERE id=$1`, f.releaseID, r.Barcode)
	f.refreshLayers(t, f.releaseID)
	evidence, err := f.writer.LoadCurationEvidence(ctx, []string{f.releaseID})
	requirePendingRefreshOK(t, err)
	local := evidence[f.releaseID].SortedTracks()
	if len(local) != 2 || local[0].Disc != 1 || local[1].Disc != 2 {
		t.Fatalf("本地夹具应为两张音频碟，实际 %+v", local)
	}
	raw := []byte(fmt.Sprintf(`{"id":%q,"title":%q,"barcode":%q,"media":[
		{"position":1,"format":"CD","track-count":1,"tracks":[{"id":%q,"title":"曲1","position":1,"number":"1","length":100000,"recording":{"id":%q}}]},
		{"position":2,"format":"DVD","track-count":1},
		{"position":3,"format":"CD","track-count":1,"tracks":[{"id":%q,"title":"曲2","position":1,"number":"1","length":100000,"recording":{"id":%q}}]}]}`,
		r.ID, r.Title, r.Barcode, t1.ID, t1.RecordingID, t2.ID, t2.RecordingID))
	values, err := musicbrainz.ReleaseFieldValues(raw, map[string]string{t1.ID: local[0].ID, t2.ID: local[1].ID}, catalog.NormalizeAlbumTypes, metadata.MissingLabelValue)
	requirePendingRefreshOK(t, err)
	snapshotDiscs := map[string]string{}
	for _, value := range values {
		if value.Field == "disc_number" {
			snapshotDiscs[value.TrackID] = string(value.Value)
		}
	}
	if len(snapshotDiscs) != 2 || snapshotDiscs[local[0].ID] != "1" || snapshotDiscs[local[1].ID] != "3" {
		t.Fatalf("快照 disc_number 应为 JSON 数字 1、3，实际 %q", snapshotDiscs)
	}
	snapshot := uuid.New()
	f.exec(t, `INSERT INTO external_snapshots(id,source,entity_type,entity_id,request,body,fetched_at)
		VALUES($1,'musicbrainz','release',$2,'/synthetic',$3,now())`, snapshot, r.ID, raw)
	finder := &editionQueryFixture{byBarcode: editionPage(r)}
	gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder})
	worker := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	requirePendingRefreshOK(t, worker.refreshQueueProjection(ctx))
	requirePendingRefreshOK(t, worker.walk(ctx, false, nil, false))
	var level, external string
	var uncertain, videoDifference bool
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT level,external_id,version_uncertain,
		'video_media_absent'=ANY(accepted_differences) FROM curation_edition_matches WHERE release_id=$1`, f.releaseID).
		Scan(&level, &external, &uncertain, &videoDifference))
	if level != "release" || external != r.ID || uncertain || !videoDifference {
		t.Errorf("应认到具体版本且仅记录视频碟差异，实际层级 %q、版本 %q、版本存疑=%t、视频差异=%t",
			level, external, uncertain, videoDifference)
	}
	for i, track := range local {
		var got string
		err := f.db.QueryRowContext(ctx, `SELECT value::text FROM track_external_values
			WHERE track_id=$1 AND source='musicbrainz' AND field='disc_number' AND snapshot_id=$2`, track.ID, snapshot).Scan(&got)
		if want := fmt.Sprint(i + 1); err != nil || got != want {
			t.Errorf("快照碟号 %s 应写为音频序号 %s，实际 %q，错误 %v", snapshotDiscs[track.ID], want, got, err)
		}
	}
}

func TestPostgreSQLFieldProjectionMusicBrainzBackfillFromCache(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	release, track := f.release(t, "合成缓存发行", "合成艺人")
	f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, release)
	external, recording, trackMBID := uuid.New(), uuid.New(), uuid.New()
	link, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{
		ReleaseID: release, ExternalSource: "musicbrainz", Method: "tag_id", Confidence: "certain", Key: uuid.New(),
		Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成历史对应"},
		Links: []curation.LinkIntent{
			{ObjectType: "release", ObjectID: release, ExternalID: external},
			{ObjectType: "track", ObjectID: track, ExternalID: recording},
		},
		CheckEvidence: func(context.Context, *sql.Tx) error { return nil },
	})
	requirePendingRefreshOK(t, err)
	now := time.Now().UTC()
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, release, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "matched", CheckedAt: &now,
	}))
	evidence, err := f.writer.LoadCurationEvidence(ctx, []string{release})
	requirePendingRefreshOK(t, err)
	state := curation.WorkState{
		Subject: "release", TargetID: release, Status: "matched", Generation: 1,
		RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion,
		Result: jsonValue(map[string]string{"method": "tag_id", "level": "release", "track_fields": "done", "artist_links": "done", "release_merge": "done"}),
	}
	releaseInputs(evidence[release]).record(&state)
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/ws/2/release/"+external {
			t.Errorf("意外的出站请求 %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":%q,"title":"合成缓存发行","date":"2026-11-18","packaging":"Jewel Case",
			"label-info":[{"label":{"name":"缓存厂牌"}}],
			"media":[{"position":1,"track-count":1,"tracks":[{"id":%q,"position":1,"number":"1",
				"title":"曲1","recording":{"id":%q,"title":"缓存录音名"}}]}]}`, external, trackMBID, recording)
	}))
	defer server.Close()
	client := musicbrainz.New(musicbrainz.Options{
		BaseURL: server.URL + "/ws/2", DataDirectory: t.TempDir(),
		NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil },
		Limiter:   sources.NewLimiter(0, nil, nil),
	})
	_, err = client.ReleaseByID(ctx, external)
	requirePendingRefreshOK(t, err)
	if n := requests.Load(); n != 1 {
		t.Fatalf("预热冷缓存请求 %d 次，期望 1 次", n)
	}
	gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: client})
	worker := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	key := uuid.New()
	for range 2 {
		n, err := f.writer.RetryCuration(ctx, f.adminID, key, "musicbrainz_fields")
		requirePendingRefreshOK(t, err)
		if n != 1 {
			t.Fatalf("登记或同键重放返回 %d，期望 1", n)
		}
	}
	requirePendingRefreshOK(t, worker.refreshQueueProjection(ctx))
	requirePendingRefreshOK(t, worker.drainQueues(ctx, []string{"release"}))
	if n := requests.Load(); n != 1 {
		t.Errorf("命中缓存的补抓额外发出 %d 次请求，期望 0 次", n-1)
	}
	var label, version, title string
	var kept bool
	err = f.db.QueryRowContext(ctx, `SELECT e.label,coalesce(w.result->>'snapshot_fields',''),coalesce(f.value #>> '{}',''),
			EXISTS(SELECT FROM external_links WHERE object_id=e.id AND operation_id=$3)
		FROM release_effective e JOIN curation_work_states w ON w.subject='release' AND w.target_id=e.id
		LEFT JOIN catalog_field_layers f ON f.track_id=$2 AND f.field='recording_title' AND f.shown
		WHERE e.id=$1`, release, track, link.OperationID).Scan(&label, &version, &title, &kept)
	requirePendingRefreshOK(t, err)
	if label != "缓存厂牌" || version != external || title != "缓存录音名" || !kept {
		t.Errorf("补抓后发行有效厂牌=%q，完成版=%q，录音名=%q，保留原对应=%t", label, version, title, kept)
	}
	var count int
	err = f.db.QueryRowContext(ctx, `SELECT count(*) FROM release_external_values a
		JOIN external_snapshots s ON s.id=a.snapshot_id WHERE a.release_id=$1 AND a.field='packaging'
		AND a.source='musicbrainz' AND a.value='"Jewel Case"' AND s.entity_type='release' AND s.entity_id=$2`,
		release, external).Scan(&count)
	requirePendingRefreshOK(t, err)
	if count != 1 {
		t.Errorf("带缓存原文快照的包装字段有 %d 条，期望 1 条", count)
	}
	n, err := f.writer.RetryCuration(ctx, f.adminID, uuid.New(), "musicbrainz_fields")
	requirePendingRefreshOK(t, err)
	if n != 0 {
		t.Errorf("已完成版本再次登记 %d 条，期望 0 条", n)
	}

	// 模拟旧规则已删除外部日期，旧版补全标记和对应仍在。
	const dateCount = `SELECT count(*) FROM release_external_values a
		JOIN external_snapshots s ON s.id=a.snapshot_id WHERE a.release_id=$1 AND a.field='release_date'
		AND a.source='musicbrainz' AND a.value='"2026-11-18"' AND s.entity_type='release' AND s.entity_id=$2`
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, dateCount, release, external).Scan(&count))
	if count != 1 {
		t.Fatalf("首次补全写入带快照的外部日期 %d 条，期望 1 条", count)
	}
	f.exec(t, `DELETE FROM release_external_values WHERE release_id=$1 AND field='release_date' AND source='musicbrainz'`, release)
	f.exec(t, `INSERT INTO release_scan_values(release_id,field,value) VALUES($1,'release_date','"2026"')`, release)
	f.exec(t, `UPDATE curation_work_states SET result=result-'snapshot_fields_version' WHERE subject='release' AND target_id=$1`, release)
	f.refreshLayers(t, release)

	n, err = f.writer.RetryCuration(ctx, f.adminID, uuid.New(), "musicbrainz_fields")
	requirePendingRefreshOK(t, err)
	if n != 1 {
		t.Fatalf("已有对应但按旧规则完成的发行重新登记 %d 条，期望 1 条", n)
	}
	requirePendingRefreshOK(t, worker.refreshQueueProjection(ctx))
	requirePendingRefreshOK(t, worker.drainQueues(ctx, []string{"release"}))
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, dateCount, release, external).Scan(&count))
	if count != 1 {
		t.Errorf("重新补全恢复带快照的外部日期 %d 条，期望 1 条", count)
	}
	var ruleVersion int
	err = f.db.QueryRowContext(ctx, `SELECT (w.result->>'snapshot_fields_version')::integer,
		EXISTS(SELECT FROM external_links WHERE object_id=w.target_id AND operation_id=$2)
		FROM curation_work_states w WHERE w.subject='release' AND w.target_id=$1`, release, link.OperationID).Scan(&ruleVersion, &kept)
	requirePendingRefreshOK(t, err)
	if ruleVersion != curation.SnapshotFieldsVersion || !kept {
		t.Errorf("重新补全后规则版本=%d，期望 %d，保留原对应=%t", ruleVersion, curation.SnapshotFieldsVersion, kept)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("重新补全额外发出 %d 次请求，期望 0 次", n-1)
	}
	n, err = f.writer.RetryCuration(ctx, f.adminID, uuid.New(), "musicbrainz_fields")
	requirePendingRefreshOK(t, err)
	if n != 0 {
		t.Errorf("按新规则重新补全后再次登记 %d 条，期望 0 条", n)
	}
}

func TestPostgreSQLFieldProjectionMusicBrainzEditionReplacement(t *testing.T) {
	f := newEditionReviewFixture(t, editionReviewCase{identifier: "barcode", releaseLevel: true, fieldTakenOver: true})
	ctx := t.Context()
	oldSnapshot, newSnapshot := uuid.New(), uuid.New()
	var track string
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT t.id FROM tracks t
		JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND t.position=1`, f.releaseID).Scan(&track))
	remoteTrack := f.edition.Media[0].Tracks[0]
	f.exec(t, `INSERT INTO external_snapshots(id,source,entity_type,entity_id,request,body,fetched_at) VALUES
		($1,'musicbrainz','release',$2,'/synthetic/old',jsonb_build_object('id',$2::text),now()),
		($3,'musicbrainz','release',$4,'/synthetic/new',jsonb_build_object('id',$4::text,'date','2022-01-02',
		  'title',$5::text,'barcode',$6::text,'label-info',jsonb_build_array(jsonb_build_object('label',jsonb_build_object('name','新版本厂牌'))),
		  'packaging','Digipak',
		  'media',jsonb_build_array(jsonb_build_object('position',1,'tracks',jsonb_build_array(
		    jsonb_build_object('id',$7::text,'position',1,'number','1','title','曲1',
		      'recording',jsonb_build_object('id',$8::text,'title','新版录音名')))))),now())`,
		oldSnapshot, f.remote.ID, newSnapshot, f.edition.ID, f.edition.Title, f.edition.Barcode, remoteTrack.ID, remoteTrack.RecordingID)
	f.exec(t, `UPDATE release_external_values SET snapshot_id=$2 WHERE operation_id=$1`, f.oldFields, oldSnapshot)
	oldTrack, err := f.writer.ApplyTrack(ctx, curation.TrackRequest{ReleaseID: f.releaseID, TrackID: track, Key: uuid.New(),
		Source: curation.Source{Kind: "source", Provider: "musicbrainz", MatchOperationID: f.oldOwner},
		Fields: map[string]catalog.CorrectionIntent{"title": {Mode: catalog.CorrectionSet, Value: "旧版曲名"}},
	})
	requirePendingRefreshOK(t, err)
	f.exec(t, `UPDATE track_external_values SET snapshot_id=$2 WHERE operation_id=$1`, oldTrack.OperationID, oldSnapshot)
	model, err := f.writer.Apply(ctx, curation.Request{ReleaseID: f.releaseID, Key: uuid.New(),
		Source: curation.Source{Kind: "model", Provider: "fixture_model", WriterLevel: catalog.LevelModelReference},
		Fields: map[string]catalog.CorrectionIntent{"edition": {Mode: catalog.CorrectionSet, Value: "模型留存版"}},
	})
	requirePendingRefreshOK(t, err)
	f.count(t, 2, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND snapshot_id=$2`, f.releaseID, oldSnapshot)
	f.count(t, 1, `SELECT count(*) FROM track_external_values WHERE track_id=$1 AND snapshot_id=$2`, track, oldSnapshot)
	f.count(t, 1, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id=$2 AND field='title'
		AND source='musicbrainz' AND layer='external' AND value='"旧版曲名"' AND valid AND NOT shown`, f.releaseID, track)
	f.count(t, 1, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL AND field='year'
		AND source='musicbrainz' AND layer='external' AND value='1998' AND valid AND shown`, f.releaseID)
	requirePendingRefreshOK(t, f.writer.RecheckUnlisted(ctx, f.releaseID))
	if err := f.worker.processQueueItem(ctx, f.queue(t)); !errors.Is(err, errReleaseChanged) {
		t.Fatalf("换版队列应提交新对应，实际 %v", err)
	}
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2`, f.releaseID, f.edition.ID)
	f.count(t, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND snapshot_id=$2`, f.releaseID, oldSnapshot)
	f.count(t, 0, `SELECT count(*) FROM track_external_values WHERE track_id=$1 AND snapshot_id=$2`, track, oldSnapshot)
	f.count(t, 1, `SELECT count(*) FROM track_external_values v JOIN catalog_field_layers l USING(track_id,field,source,value)
		WHERE l.release_id=$1 AND v.track_id=$2 AND v.snapshot_id=$3 AND v.field='recording_title'
		AND v.value='"新版录音名"' AND l.layer='external' AND l.valid AND l.shown`, f.releaseID, track, newSnapshot)
	f.count(t, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND field='packaging'
		AND source='musicbrainz' AND value='"Digipak"' AND snapshot_id=$2`, f.releaseID, newSnapshot)
	f.count(t, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source='fixture' AND operation_id=$2`, f.releaseID, f.newerField)
	f.count(t, 1, `SELECT count(*) FROM release_unscoped_model_values WHERE release_id=$1 AND operation_id=$2`, f.releaseID, model.OperationID)
	f.count(t, 2, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL
		AND ((field='year' AND value='2022' AND layer='external') OR (field='edition' AND value='"模型留存版"' AND layer='model'))
		AND shown AND valid`, f.releaseID)
	f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND year=2022 AND edition='模型留存版' AND label='新版本厂牌'`, f.releaseID)
}
