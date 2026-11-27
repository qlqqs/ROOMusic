package program

import (
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLProgramUpgrade109RechecksModelMatches(t *testing.T) {
	ctx := t.Context()
	f := newShelvedPendingFixture(t, "release_match")
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	clock := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	f.worker.opts.Now = func() time.Time { return clock }
	const soundtrack, single, artist = "Midnight Signals Soundtrack", "Lantern in the Rain", "Paper Harbor"
	wrongRelease := f.remote
	wrongRelease.Title, wrongRelease.Artists[0].Name = single, artist
	wrongRelease.Artists[0].ArtistID = ""
	wrongRelease.Group.Title, wrongRelease.Group.PrimaryType = single, "Single"
	wrongRelease.Media[0].Tracks = wrongRelease.Media[0].Tracks[:1]
	wrongRelease.Media[0].Tracks[0].Title = single
	wrongRelease.Complete = true
	correct := wrongRelease
	correct.ID, correct.Title = uuid.New(), soundtrack
	correct.Group = sources.Group{ID: uuid.New(), Title: soundtrack, PrimaryType: "Album", SecondaryTypes: []string{"Soundtrack"}}
	f.finder.releases = map[string]sources.Release{wrongRelease.ID: wrongRelease, correct.ID: correct}
	f.finder.search, f.finder.completePage = []sources.Release{correct}, true
	looseRecordingID := uuid.New()
	f.finder.recordings = map[string]sources.Recording{looseRecordingID: {
		ID: looseRecordingID, Title: "曲1", Artists: wrongRelease.Artists, LengthMS: wrongRelease.Media[0].Tracks[0].LengthMS,
	}}
	conversation, err := runtime.NewStore(f.db).CreateCurationConversation(ctx, f.adminID, "合成识别 108", "synthetic")
	requirePendingRefreshOK(t, err)
	model := curation.Source{Kind: "model", Provider: "synthetic", Basis: "同名录音与时长吻合"}
	const oldVersion = 108
	if MatchRuleVersion != 109 {
		t.Fatalf("本回归使用 108 → 109，当前版本为 %d", MatchRuleVersion)
	}

	load := func(id string) (catalog.CurationEvidence, curation.WorkState) {
		t.Helper()
		evidence, err := f.writer.LoadCurationEvidence(ctx, []string{id})
		requirePendingRefreshOK(t, err)
		states, err := curation.LoadWorkStates(ctx, f.db, "release", []string{id})
		requirePendingRefreshOK(t, err)
		return evidence[id], states[id]
	}
	writeOldState := func(id, method string) {
		t.Helper()
		e, _ := load(id)
		state := curation.WorkState{Subject: "release", TargetID: id, Status: "matched", RuleVersion: oldVersion,
			MatchRuleVersion: oldVersion, Generation: 7, Result: jsonValue(releaseReviewState{Method: method})}
		releaseInputs(e).record(&state)
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
		requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, id, curation.ReleaseMatchResult{
			Source: "musicbrainz", Status: "matched", FoundViaHint: method == "model", CheckedAt: &clock,
		}))
	}
	findFirst := func(release string) string {
		t.Helper()
		var id string
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id
			WHERE m.release_id=$1 AND t.position=1`, release).Scan(&id))
		return id
	}
	makeSingle := func(release, track, title, credit string) {
		t.Helper()
		f.exec(t, `UPDATE tracks SET source_status='missing' WHERE medium_id=(SELECT medium_id FROM tracks WHERE id=$1) AND id<>$1`, track)
		f.exec(t, `UPDATE tracks SET duration_seconds=100,title=$2,artist=$3 WHERE id=$1`, track, title, credit)
	}
	wrongTrack := findFirst(f.releaseID)
	f.exec(t, `UPDATE releases SET title=$2,artist=$3 WHERE id=$1`, f.releaseID, soundtrack, artist)
	makeSingle(f.releaseID, wrongTrack, single, artist)
	var linkRevision int64
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT edit_revision FROM releases WHERE id=$1`, f.releaseID).Scan(&linkRevision))
	_, err = f.writer.ApplyLinks(ctx, curation.LinkRequest{ReleaseID: f.releaseID, ExternalSource: "musicbrainz", Method: "model",
		Confidence: "certain", ExpectedRevision: linkRevision, Source: model, Key: uuid.New(), ConversationID: conversation.ID, ConfirmedBy: f.adminID, Links: []curation.LinkIntent{
			{ObjectType: "release", ObjectID: f.releaseID, ExternalID: wrongRelease.ID, ExternalGroupID: wrongRelease.Group.ID},
			{ObjectType: "track", ObjectID: wrongTrack, ExternalID: wrongRelease.Media[0].Tracks[0].RecordingID},
		}})
	requirePendingRefreshOK(t, err)
	var valueRevision int64
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT edit_revision FROM releases WHERE id=$1`, f.releaseID).Scan(&valueRevision))
	_, err = f.writer.Apply(ctx, curation.Request{ReleaseID: f.releaseID, ExpectedRevision: valueRevision, Source: model,
		Key: uuid.New(), ConversationID: conversation.ID, ConfirmedBy: f.adminID,
		Fields: map[string]catalog.CorrectionIntent{"barcode": {Mode: "set", Value: wrongRelease.Barcode}},
	})
	requirePendingRefreshOK(t, err)
	writeOldState(f.releaseID, "model")

	loose, looseTrack := f.release(t, "合成散曲目录", artist)
	f.exec(t, `UPDATE releases SET candidate_kind='loose_unknown' WHERE id=$1`, loose)
	makeSingle(loose, looseTrack, "曲1", artist)
	scanID := uuid.New()
	f.exec(t, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scanID)
	f.exec(t, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
        VALUES($1,$2,'track_number','filename',true,'1')`, looseTrack, scanID)
	programID, _ := f.release(t, "已经正确识别的另一张专辑", artist)
	programExternal := uuid.New()
	for _, row := range []struct{ kind, target, external, method string }{
		{"track", looseTrack, looseRecordingID, "model"},
		{"release", programID, programExternal, "search"},
	} {
		f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
			VALUES(gen_random_uuid(),'musicbrainz',$1,$2,$3,$4,'certain')`, row.kind, row.target, row.external, row.method)
	}
	writeOldState(loose, "model")
	writeOldState(programID, "search")

	count := func(want int, query string, args ...any) {
		t.Helper()
		var n int
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, query, args...).Scan(&n))
		if n != want {
			t.Fatalf("查询 %s 返回 %d，期望 %d", query, n, want)
		}
	}
	prepare := func(id string, recheck bool) {
		t.Helper()
		e, s := load(id)
		deferred, m, err := f.worker.prepareRelease(ctx, e, releaseInputs(e), &s)
		requirePendingRefreshOK(t, err)
		if !deferred || m != nil || (s.RequeryMatchVersion == 109) != recheck || s.MatchRuleVersion != 109 {
			t.Fatalf("升级登记异常，期望重查=%t，工作状态 %+v", recheck, s)
		}
	}
	prepare(programID, false)
	prepare(loose, true)
	prepare(f.releaseID, true)
	process := func(id string) error {
		t.Helper()
		e, s := load(id)
		return f.worker.process(ctx, &e, "release", id, pageStates{releases: map[string]curation.WorkState{id: s}})
	}
	e, _ := load(loose)
	if len(e.Tracks) != 1 || !e.Tracks[0].PositionInferred {
		t.Fatalf("散曲夹具必须没有真实曲号：%+v", e.Tracks)
	}
	if err := process(loose); err != errReleaseChanged {
		t.Fatalf("散曲复核应直接提交工作状态：%v", err)
	}
	if got, s := load(loose); got.Tracks[0].ExternalID != looseRecordingID || s.Status != "matched" || s.Generation != 7 || s.RequeryMatchVersion != 0 {
		t.Fatalf("应保留 108 的录音对应和代次：%+v / %+v", got.Tracks, s)
	}
	count(1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND found_via_hint AND accepted_differences='{}'`, loose)

	if err := process(f.releaseID); err != errReleaseChanged {
		t.Fatalf("错误单曲复核应直接提交撤回：%v", err)
	}
	if got, s := load(f.releaseID); got.ExternalID != "" || got.Tracks[0].ExternalID != "" || s.Status != "pending" || s.Generation != 8 {
		t.Fatalf("应撤回错误单曲和同次录音对应并重新排队：%+v / %+v", got, s)
	}
	count(0, `SELECT count(*) FROM release_auto_values WHERE release_id=$1 AND field='barcode'`, f.releaseID)
	count(0, `SELECT count(*) FROM curation_suppressions WHERE target_id IN ($1,$2)`, f.releaseID, wrongTrack)
	count(0, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1`, f.releaseID)
	// 重查只读取旧编号，随后新一轮才按本地原声带名查询。
	if !slices.Equal(f.finder.releaseReads, []string{wrongRelease.ID}) || !slices.Equal(f.finder.recordingReads, []string{looseRecordingID}) || f.finder.searches != 0 {
		t.Fatalf("复核的发行、录音、搜索分别为 %v、%v、%d", f.finder.releaseReads, f.finder.recordingReads, f.finder.searches)
	}
	requirePendingRefreshOK(t, process(f.releaseID))
	if got, s := load(f.releaseID); got.ExternalID != correct.ID || got.Tracks[0].ExternalID != correct.Media[0].Tracks[0].RecordingID || s.Status != "matched" || matchMethod(s) != "search" {
		t.Fatalf("第二轮应按原声带名建立正确对应：%+v / %+v", got, s)
	}
	count(1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2 AND method='search'`, programID, programExternal)
}
