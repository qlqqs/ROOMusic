package program

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func selectedAlbumInPostgres(t *testing.T, f pendingRefreshFixture, local catalog.CurationEvidence, remote *sources.Release) (string, []string) {
	t.Helper()
	remote.Group.ID, remote.Artists[0].ArtistID = uuid.New(), uuid.New()
	for i := range remote.Media[0].Tracks {
		track := &remote.Media[0].Tracks[i]
		track.ID, track.RecordingID = uuid.New(), uuid.New()
	}

	release, first := f.release(t, local.Title, local.Artist)
	f.exec(t, `DELETE FROM tracks WHERE medium_id=(SELECT medium_id FROM tracks WHERE id=$1) AND id<>$1`, first)
	f.exec(t, `UPDATE tracks SET title=$2,duration_seconds=$3 WHERE id=$1`, first, local.Tracks[0].Title, local.Tracks[0].DurationSeconds)
	ids := []string{first}
	for _, track := range local.Tracks[1:] {
		id := uuid.New()
		f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,
 observed_at,source_kind,source_identity,duration_seconds)
 SELECT $2,medium_id,$3,$4,artist,disc_number,source_root_id,$2::uuid::text || '.flac','present',now(),'physical',$2::uuid::text,$5
 FROM tracks WHERE id=$1`, first, id, track.Position, track.Title, track.DurationSeconds)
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

func requireSelectedAlbumStoredGroup(t *testing.T, f pendingRefreshFixture, out ExternalMatchResult, release, group, rule string, differences ...string) {
	t.Helper()
	ctx := t.Context()
	if out.Level != "release_group" || out.MatchedMBID != group || len(out.OperationIDs) != 1 || out.OperationIDs[0] != out.OperationID {
		t.Fatalf("应执行一次组级对应操作，实际 %+v", out)
	}
	var objectType, objectID, externalID, operationID string
	var count int
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT object_type,object_id,external_id,operation_id,count(*) OVER() FROM external_links`).
		Scan(&objectType, &objectID, &externalID, &operationID, &count))
	if count != 1 || objectType != "release_group_match" || objectID != release || externalID != group || operationID != out.OperationID {
		t.Fatalf("应只写一条本地发行的 release_group_match，实际 %d 条，读到 %s %s → %s，操作 %s",
			count, objectType, objectID, externalID, operationID)
	}

	rows, err := f.writer.ReleaseMatchResults(ctx, release)
	requirePendingRefreshOK(t, err)
	if len(rows) != 1 || rows[0].Source != "musicbrainz" || rows[0].Status != "matched" {
		t.Fatalf("匹配结果表应记录 MusicBrainz 已匹配，实际 %+v", rows)
	}
	requireAcceptedAlbumDifferences(t, rows[0].AcceptedDifferences, differences...)

	states, err := curation.LoadWorkStates(ctx, f.db, "release", []string{release})
	requirePendingRefreshOK(t, err)
	state := states[release]
	var result struct {
		Level, Rule         string
		AcceptedDifferences []string `json:"accepted_differences"`
	}
	requirePendingRefreshOK(t, json.Unmarshal(state.Result, &result))
	if state.Status != "matched" || result.Level != "release_group" || result.Rule != rule {
		t.Fatalf("工作状态应为 matched / release_group / %s，实际 %s / %s / %s",
			rule, state.Status, result.Level, result.Rule)
	}
	requireAcceptedAlbumDifferences(t, result.AcceptedDifferences, differences...)
}

func TestPostgreSQLSelectedAlbumFiveOfSix(t *testing.T) {
	ctx := t.Context()
	f := newPendingRefreshFixture(t)
	local, remote := selectedFiveOfSixAlbum()
	release, ids := selectedAlbumInPostgres(t, f, local, &remote)
	ev, err := f.writer.LoadCurationEvidence(ctx, []string{release})
	requirePendingRefreshOK(t, err)
	e := ev[release]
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
	if preview.Level != "release_group" || preview.MatchedMBID != remote.Group.ID || preview.Target != local.Title ||
		preview.Edition.TrackCount != 6 || len(preview.Changes) != 0 {
		t.Fatalf("预览应认到六轨发行的组并保留字段，实际 %+v", preview)
	}
	if got := selectedAlbumStoredMatch(t, f); got != before {
		t.Fatal("预览改变了整理数据")
	}

	out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: "web"}, uuid.New())
	requirePendingRefreshOK(t, err)
	requireSelectedAlbumStoredGroup(t, f, out, release, remote.Group.ID, "partial_subset", "track_count", "isrc_mismatch")
	ev, err = f.writer.LoadCurationEvidence(ctx, []string{release})
	requirePendingRefreshOK(t, err)
	e = ev[release]
	if len(e.Tracks) != len(ids) || len(e.Automatic) != 0 {
		t.Fatalf("执行应保留五轨并且没有自动字段，实际曲目 %+v，自动字段 %+v", e.Tracks, e.Automatic)
	}
	for i, track := range e.Tracks {
		if track.ID != ids[i] || track.ExternalID != "" || track.Title != local.Tracks[i].Title ||
			!slices.Equal(track.Identifiers["isrc"], local.Tracks[i].Identifiers["isrc"]) {
			t.Fatalf("第 %d 首应该保留本地编号、原曲名和 ISRC，实际 %+v", i+1, track)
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
			var code, reason string
			switch name {
			case "同组异版标签":
				f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,'mb_release',$2,1)`, tracks[0], same.ID)
			case "混合发行标签中有别组":
				f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal)
 VALUES($1,'mb_release',$2,1),($3,'mb_release',$4,1)`, tracks[0], same.ID, tracks[1], other.ID)
				code, reason = "insufficient_corroboration", "release_tag_mismatch"
			case "显式组标签冲突":
				f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,'mb_release_group',$2,1)`, tracks[0], other.Group.ID)
				code, reason = "insufficient_corroboration", "group_tag_mismatch"
			case "发行已抑制", "配对录音已抑制":
				targetType, target, external := "release", release, remote.ID
				code = "suppressed"
				if name == "配对录音已抑制" {
					targetType, target, external = "track", tracks[0], remote.Media[0].Tracks[0].RecordingID
					reason = "suppressed"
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
			matcher := newSelectedAlbumPostgresMatcher(f, releases)
			in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
			if code != "" {
				var messageParts []string
				if name == "混合发行标签中有别组" {
					messageParts = []string{other.ID, other.Group.ID, remote.ID, remote.Group.ID}
				}
				requireSelectedAlbumPostgresRejection(t, f, matcher, in, code, reason, messageParts...)
				return
			}

			before := selectedAlbumStoredMatch(t, f)
			preview, err := matcher.PreviewExternal(ctx, in, f.adminID)
			requirePendingRefreshOK(t, err)
			if preview.Level != "release_group" || preview.MatchedMBID != remote.Group.ID || len(preview.Changes) != 0 {
				t.Fatalf("同组异版标签应允许组级预览，实际 %+v", preview)
			}
			if got := selectedAlbumStoredMatch(t, f); got != before {
				t.Fatal("预览改变了整理数据")
			}
			out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: "chat"}, uuid.New())
			requirePendingRefreshOK(t, err)
			requireSelectedAlbumStoredGroup(t, f, out, release, remote.Group.ID, "partial_subset", "track_count", "release_tag_mismatch")
		})
	}
}

func TestPostgreSQLSelectedAlbumMissingGroup(t *testing.T) {
	for _, tc := range []struct {
		name          string
		local, remote int
	}{
		{"子集", 2, 4},
		{"超集", 4, 2},
		{"完整曲表退组", 4, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPendingRefreshFixture(t)
			local, remote := selectedSubsetAlbum(max(tc.local, tc.remote), max(tc.local, tc.remote))
			local.Tracks = local.Tracks[:tc.local]
			remote.ID, remote.Media[0].Tracks, remote.Media[0].TrackCount = uuid.New(), remote.Media[0].Tracks[:tc.remote], tc.remote
			release, _ := selectedAlbumInPostgres(t, f, local, &remote)
			remote.Group.ID = ""
			if tc.local == tc.remote {
				remote.Media[0].Tracks[0].RecordingID = ""
			}
			matcher := newSelectedAlbumPostgresMatcher(f, map[string]sources.Release{remote.ID: remote})
			in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
			requireSelectedAlbumPostgresRejection(t, f, matcher, in, "insufficient_corroboration", "missing_group")
		})
	}
}

func requireSelectedAlbumPostgresRejection(t *testing.T, f pendingRefreshFixture, matcher *ModelMatcher, in ExternalMatchInput, code, reason string, messageParts ...string) {
	t.Helper()
	ctx := t.Context()
	before := selectedAlbumStoredMatch(t, f)
	preview, err := matcher.PreviewExternal(ctx, in, f.adminID)
	previewFailure := requireSelectedAlbumRejection(t, err, code, reason)
	if preview.Level != "" || preview.MatchedMBID != "" || len(preview.Changes) != 0 || selectedAlbumStoredMatch(t, f) != before {
		t.Fatalf("拒绝预览应返回空结果并保留整理数据，实际 %+v", preview)
	}
	out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: "chat"}, uuid.New())
	selectFailure := requireSelectedAlbumRejection(t, err, code, reason)
	if out.OperationID != "" || len(out.OperationIDs) != 0 || out.Level != "" || selectedAlbumStoredMatch(t, f) != before {
		t.Fatalf("拒绝执行应返回空结果并保留整理数据，实际 %+v", out)
	}
	for _, part := range messageParts {
		if !strings.Contains(previewFailure.Message, part) || !strings.Contains(selectFailure.Message, part) {
			t.Errorf("拒绝说明缺少 %q，预览 %q，执行 %q", part, previewFailure.Message, selectFailure.Message)
		}
	}
}
