package program

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func selectedAlbumInPostgres(t *testing.T, f pendingRefreshFixture, local catalog.CurationEvidence, remote *sources.Release) (string, []string) {
	t.Helper()
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(t.Context(), f.db))
	remote.Group.ID, remote.Artists[0].ArtistID = uuid.New(), uuid.New()
	for i := range remote.Media {
		for j := range remote.Media[i].Tracks {
			track := &remote.Media[i].Tracks[j]
			track.ID, track.RecordingID = uuid.New(), uuid.New()
		}
	}

	release, first := f.release(t, local.Title, local.Artist)
	f.exec(t, `DELETE FROM tracks WHERE medium_id=(SELECT medium_id FROM tracks WHERE id=$1) AND id<>$1`, first)
	f.exec(t, `UPDATE tracks SET title=$2,duration_seconds=$3 WHERE id=$1`, first, local.Tracks[0].Title, local.Tracks[0].DurationSeconds)
	var firstMedium string
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT medium_id FROM tracks WHERE id=$1`, first).Scan(&firstMedium))
	media := map[int]string{1: firstMedium}
	for _, disc := range local.DiscPositions()[1:] {
		media[disc] = uuid.New()
		f.exec(t, `INSERT INTO media(id,release_id,position,title) VALUES($1,$2,$3,'合成碟')`, media[disc], release, disc)
	}
	ids := []string{first}
	for _, track := range local.Tracks[1:] {
		id := uuid.New()
		f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,
 observed_at,source_kind,source_identity,duration_seconds)
 VALUES($1,$2,$3,$4,$5,$6,$7,$1::uuid::text || '.flac','present',now(),'physical',$1::uuid::text,$8)`,
			id, media[track.Disc], track.Position, track.Title, local.Artist, track.Disc, f.rootID, track.DurationSeconds)
		ids = append(ids, id)
	}
	for i, track := range local.Tracks {
		for j, isrc := range track.Identifiers["isrc"] {
			f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,'isrc',$2,$3)`, ids[i], isrc, j+1)
		}
	}
	if len(local.Barcodes) > 0 {
		f.exec(t, `UPDATE releases SET barcode=$2 WHERE id=$1`, release, local.Barcodes[0])
	}
	f.exec(t, `UPDATE releases SET catalog_number=NULLIF($2,''),label=NULLIF($3,'') WHERE id=$1`, release, local.CatalogNumber, local.Label)
	f.refreshLayers(t, release)
	return release, ids
}

func newSelectedAlbumPostgresMatcher(f pendingRefreshFixture, releases map[string]sources.Release) *ModelMatcher {
	finder := &b3MatchFinder{releases: releases}
	gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: finder})
	return NewModelMatcher(f.db, f.writer, gate)
}

func selectedAlbumStoredMatch(t *testing.T, f pendingRefreshFixture) string {
	t.Helper()
	var snapshot string
	err := f.db.QueryRowContext(t.Context(), `SELECT jsonb_build_object(
 'links', (SELECT jsonb_agg(to_jsonb(l) ORDER BY l.id) FROM external_links l),
 'operations', (SELECT jsonb_agg(to_jsonb(o) ORDER BY o.id) FROM operations o),
 'pending', (SELECT jsonb_agg(to_jsonb(p) ORDER BY p.id) FROM curation_pending_items p),
 'results', (SELECT jsonb_agg(to_jsonb(r) ORDER BY r.release_id,r.source) FROM curation_release_match_results r),
 'work', (SELECT jsonb_agg(to_jsonb(w) ORDER BY w.subject,w.target_id) FROM curation_work_states w)
 )::text`).Scan(&snapshot)
	requirePendingRefreshOK(t, err)
	return snapshot
}

func requireStoredSelectedMatch(t *testing.T, f pendingRefreshFixture, release, level, method, operationID string, links map[string]string) {
	t.Helper()
	ctx := t.Context()
	rows, err := f.db.QueryContext(ctx, `SELECT object_type,object_id,external_id,method,operation_id
 FROM external_links WHERE source='musicbrainz' AND object_type IN ('release','release_group_match','track')`)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	got := make(map[string]string)
	for rows.Next() {
		var objectType, objectID, externalID, via, owner string
		requirePendingRefreshOK(t, rows.Scan(&objectType, &objectID, &externalID, &via, &owner))
		if via != method || owner != operationID {
			t.Fatalf("对应 %s/%s 的方法 %q、所属操作 %q，期望 %q、%q", objectType, objectID, via, owner, method, operationID)
		}
		got[objectType+"/"+objectID] = externalID
	}
	requirePendingRefreshOK(t, rows.Err())
	if !maps.Equal(got, links) {
		t.Fatalf("数据库中的对应实际 %v，期望 %v", got, links)
	}

	results, err := f.writer.ReleaseMatchResults(ctx, release)
	requirePendingRefreshOK(t, err)
	if len(results) != 1 || results[0].Source != "musicbrainz" || results[0].Status != "matched" || len(results[0].AcceptedDifferences) != 0 {
		t.Fatalf("匹配结果应为已匹配且无差异记录，实际 %+v", results)
	}

	state := selectedWorkState(t, f, release)
	var result MatchResult
	requirePendingRefreshOK(t, json.Unmarshal(state.Result, &result))
	if state.Status != "matched" || result.Level != level || result.Rule != "selected" || result.Method != method ||
		len(result.AcceptedDifferences) != 0 {
		t.Fatalf("工作状态应为 matched / %s / selected / %s，实际状态 %s，结果 %s", level, method, state.Status, state.Result)
	}
}

func requireStoredSelectedRelease(t *testing.T, f pendingRefreshFixture, release string, remote sources.Release, method, operationID string, pairs []TrackPair) {
	t.Helper()
	links := map[string]string{"release/" + release: remote.ID}
	for _, pair := range pairs {
		links["track/"+pair.TrackID] = pair.RecordingID
	}
	requireStoredSelectedMatch(t, f, release, "release", method, operationID, links)
	e := selectedEvidence(t, f, release)
	if e.ExternalID != remote.ID || e.ExternalGroupID != remote.Group.ID || e.ReleaseGroupMatchID != "" {
		t.Fatalf("应保留具体发行 %s 和其发行组 %s，实际 %q、%q，独立组级对应 %q",
			remote.ID, remote.Group.ID, e.ExternalID, e.ExternalGroupID, e.ReleaseGroupMatchID)
	}
}

func selectedEvidence(t *testing.T, f pendingRefreshFixture, release string) catalog.CurationEvidence {
	t.Helper()
	ev, err := f.writer.LoadCurationEvidence(t.Context(), []string{release})
	requirePendingRefreshOK(t, err)
	entry, ok := ev[release]
	if !ok {
		t.Fatalf("未加载发行 %s", release)
	}
	return entry
}

func selectedWorkState(t *testing.T, f pendingRefreshFixture, release string) curation.WorkState {
	t.Helper()
	states, err := curation.LoadWorkStates(t.Context(), f.db, "release", []string{release})
	requirePendingRefreshOK(t, err)
	return states[release]
}

func requireSelectedOrigin(t *testing.T, f pendingRefreshFixture, operationID, channel, provider, basis string) {
	t.Helper()
	var origin operations.Origin
	var raw []byte
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT origin FROM operations WHERE id=$1`, operationID).Scan(&raw))
	requirePendingRefreshOK(t, json.Unmarshal(raw, &origin))
	if origin.Source != channel || origin.ProviderKind != "source" || origin.Provider != provider || origin.Basis != basis {
		t.Fatalf("操作来源应为 %s / source / %s / %s，实际 %+v", channel, provider, basis, origin)
	}
}

func TestPostgreSQLSelectedAlbumFiveOfSix(t *testing.T) {
	ctx := t.Context()
	f := newPendingRefreshFixture(t)
	local, remote := selectedFiveOfSixAlbum()
	remote.Barcode = "123456789012"
	release, ids := selectedAlbumInPostgres(t, f, local, &remote)
	e := selectedEvidence(t, f, release)
	if len(e.Tracks) != 5 || !slices.Equal(e.Barcodes, local.Barcodes) ||
		!slices.Equal(e.Tracks[0].Identifiers["isrc"], local.Tracks[0].Identifiers["isrc"]) {
		t.Fatalf("应加载五轨及其本地版本证据，实际 %+v", e)
	}
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, curation.WorkState{
		Subject: "release", TargetID: release, RuleVersion: MatchRuleVersion, Status: "conflict",
		InputDigest: ReleaseDigest(e), FileDigest: e.FileDigest,
	}))
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, release, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", Conflicts: []string{"track_count"},
	}))
	matcher := newSelectedAlbumPostgresMatcher(f, map[string]sources.Release{remote.ID: remote})
	in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}

	before := selectedAlbumStoredMatch(t, f)
	preview, err := matcher.PreviewConflictExternal(ctx, in, f.adminID)
	requirePendingRefreshOK(t, err)
	if preview.Level != "release" || preview.MatchedMBID != remote.ID || preview.Target != local.Title ||
		preview.Edition.TrackCount != 6 {
		t.Fatalf("预览应显示所选六轨发行，实际 %+v", preview)
	}
	if got := selectedAlbumStoredMatch(t, f); got != before {
		t.Fatal("预览改变了整理数据")
	}

	out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: "web"}, uuid.New())
	requirePendingRefreshOK(t, err)
	if out.Level != "release" || out.MatchedMBID != remote.ID {
		t.Fatalf("执行应认到所选六轨发行，实际 %+v", out)
	}
	requireStoredSelectedRelease(t, f, release, remote, "model", out.OperationID, testTrackPairs(e.Tracks, remote.Media[0].Tracks))
	e = selectedEvidence(t, f, release)
	if len(e.Tracks) != len(ids) || !slices.Equal(e.Barcodes, local.Barcodes) {
		t.Fatalf("执行应保留本地曲表和条码，实际曲目 %+v，条码 %v", e.Tracks, e.Barcodes)
	}
	for i, track := range e.Tracks {
		if track.ID != ids[i] || track.ExternalID != remote.Media[0].Tracks[i].RecordingID || track.Title != local.Tracks[i].Title ||
			!slices.Equal(track.Identifiers["isrc"], local.Tracks[i].Identifiers["isrc"]) {
			t.Fatalf("第 %d 首应保留本地编号、曲名和 ISRC 并对应所选发行的录音，实际 %+v", i+1, track)
		}
	}
}

func TestPostgreSQLSelectedAlbumTagsAndBlocks(t *testing.T) {
	for _, name := range []string{"同组异版标签", "混合发行标签中有别组", "显式组标签冲突", "发行已抑制", "配对录音已抑制", "已有发行对应"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			f := newPendingRefreshFixture(t)
			local, remote := selectedSubsetAlbum(2, 4)
			remote.ID = uuid.New()
			release, tracks := selectedAlbumInPostgres(t, f, local, &remote)
			same := sources.Release{ID: uuid.New(), Group: remote.Group}
			other := sources.Release{ID: uuid.New(), Group: sources.Group{ID: uuid.New()}}
			releases := map[string]sources.Release{remote.ID: remote, same.ID: same, other.ID: other}
			var code string
			switch name {
			case "同组异版标签":
				f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,'mb_release',$2,1)`, tracks[0], same.ID)
			case "混合发行标签中有别组":
				f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal)
 VALUES($1,'mb_release',$2,1),($3,'mb_release',$4,1)`, tracks[0], same.ID, tracks[1], other.ID)
			case "显式组标签冲突":
				f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,'mb_release_group',$2,1)`, tracks[0], other.Group.ID)
			case "发行已抑制", "配对录音已抑制":
				targetType, target, external := "release", release, remote.ID
				code = "suppressed"
				if name == "配对录音已抑制" {
					targetType, target, external = "track", tracks[0], remote.Media[0].Tracks[0].RecordingID
				}
				hash := sha256.Sum256([]byte("musicbrainz\x00" + external))
				f.exec(t, `INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,created_by)
 VALUES($1,$2,'external_link',$3,jsonb_build_object('source','musicbrainz','external_id',$4::text),$5)`,
					targetType, target, hex.EncodeToString(hash[:]), external, f.adminID)
			case "已有发行对应":
				f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES($1,'musicbrainz','release',$2,$3,'search','certain')`, uuid.New(), release, other.ID)
				code = "already_matched"
			}
			if name == "混合发行标签中有别组" {
				e := selectedEvidence(t, f, release)
				if !slices.Equal(e.Tracks[0].Identifiers["mb_release"], []string{same.ID}) ||
					!slices.Equal(e.Tracks[1].Identifiers["mb_release"], []string{other.ID}) || other.Group.ID == remote.Group.ID {
					t.Fatalf("应加载分属两个发行组的文件版本标签，实际 %+v", e.Tracks)
				}
			}
			matcher := newSelectedAlbumPostgresMatcher(f, releases)
			in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
			if code != "" {
				requireSelectedAlbumPostgresRejection(t, f, matcher, in, code)
				return
			}

			before := selectedAlbumStoredMatch(t, f)
			preview, err := matcher.PreviewExternal(ctx, in, f.adminID)
			requirePendingRefreshOK(t, err)
			if preview.Level != "release" || preview.MatchedMBID != remote.ID {
				t.Fatalf("有异版或异组标签时也应预览所选具体发行，实际 %+v", preview)
			}
			if got := selectedAlbumStoredMatch(t, f); got != before {
				t.Fatal("预览改变了整理数据")
			}
			out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: "chat"}, uuid.New())
			requirePendingRefreshOK(t, err)
			if out.Level != "release" || out.MatchedMBID != remote.ID {
				t.Fatalf("有异版或异组标签时也应写到所选具体发行，实际 %+v", out)
			}
			e := selectedEvidence(t, f, release)
			requireStoredSelectedRelease(t, f, release, remote, "model", out.OperationID, testTrackPairs(e.Tracks, remote.Media[0].Tracks))
		})
	}
}

func requireSelectedAlbumPostgresRejection(t *testing.T, f pendingRefreshFixture, matcher *ModelMatcher, in ExternalMatchInput, code string) {
	t.Helper()
	ctx := t.Context()
	before := selectedAlbumStoredMatch(t, f)
	preview, err := matcher.PreviewExternal(ctx, in, f.adminID)
	requireSelectedRejection(t, err, code)
	if preview.Level != "" || preview.MatchedMBID != "" || len(preview.Changes) != 0 || selectedAlbumStoredMatch(t, f) != before {
		t.Fatalf("拒绝预览应返回空结果并保留整理数据，实际 %+v", preview)
	}
	out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: "chat"}, uuid.New())
	requireSelectedRejection(t, err, code)
	if out.OperationID != "" || len(out.OperationIDs) != 0 || out.Level != "" || selectedAlbumStoredMatch(t, f) != before {
		t.Fatalf("拒绝执行应返回空结果并保留整理数据，实际 %+v", out)
	}
}
