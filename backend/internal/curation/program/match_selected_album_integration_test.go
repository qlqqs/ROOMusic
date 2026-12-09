package program

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

func TestPostgreSQLSampledRecordingNamesParity(t *testing.T) {
	ctx := t.Context()
	f := newPendingRefreshFixture(t)
	local, remote := nelsonsAlbum(44)
	local.Artist = "Andris Nelsons"
	remote.ID = uuid.New()
	release, _ := selectedAlbumInPostgres(t, f, local, &remote)
	f.exec(t, `UPDATE releases SET album_artist=$2,catalog_number=$3,genres=ARRAY['Classical'] WHERE id=$1`, release, local.AlbumArtist, local.CatalogNumber)
	f.refreshLayers(t, release)
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	evidence, err := f.writer.LoadCurationEvidence(ctx, []string{release})
	requirePendingRefreshOK(t, err)
	e := evidence[release]
	background, _ := matchRecordingNamesByFingerprint(t, e, remote)
	if background.Method != "acoustid" || len(background.Snapshot.RecordingIDs) != 4 {
		t.Fatalf("后台应查到四首抽样录音，实际方法 %s、结果数 %d", background.Method, len(background.Snapshot.RecordingIDs))
	}
	wantSoftAlbumMatch(t, background, "release_group", remote.Group.ID, "title_artist_mismatch", "catalog_mismatch")

	// 规则 120 的待定项与工作状态可保有同一批文件的四首抽样结果。
	digest := ReleaseDigest(e)
	snapshot := background.Snapshot
	pending := pendingMatchEvidence(e, "acoustid")
	pending["match_snapshot"] = snapshot
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, curation.WorkState{
		Subject: "release", TargetID: release, RuleVersion: 120, MatchRuleVersion: 120, Status: "conflict",
		InputDigest: digest, FileDigest: e.FileDigest, Result: jsonValue(map[string]any{"method": "acoustid", "match_snapshot": snapshot}),
	}))
	requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
		TargetID: release, Kind: "release_match", RuleVersion: StoredRuleVersion, MatchRuleVersion: 120, InputDigest: digest,
		Evidence: jsonValue(pending), Candidates: jsonValue(releaseCandidates("acoustid", []sources.Release{remote})),
		Conflicts: jsonValue([]string{"title_artist_mismatch", "catalog_mismatch"}),
	}))
	matcher := newSelectedAlbumPostgresMatcher(f, map[string]sources.Release{remote.ID: remote})
	t.Run("管家独立复核", func(t *testing.T) {
		item := f.claim(t, release, "release_match")
		plan, err := matcher.Plan(t.Context(), item, remote.ID)
		requirePendingRefreshOK(t, err)
		if !plan.Verification.Direct || plan.Verification.Contradicted || plan.match.Level != background.Level || plan.match.GroupID != background.GroupID ||
			!slices.Equal(plan.Verification.AcceptedDifferences, background.AcceptedDifferences) {
			t.Fatalf("管家应直接证实发行组 %s 并接受差异 %v，实际 %s / %s、直接证实=%t、冲突=%v、接受差异=%v",
				background.GroupID, background.AcceptedDifferences, plan.match.Level, plan.match.GroupID, plan.Verification.Direct,
				plan.Verification.Conflicts, plan.Verification.AcceptedDifferences)
		}
	})
	t.Run("点名", func(t *testing.T) {
		ctx := t.Context()
		in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
		before := selectedAlbumStoredMatch(t, f)
		preview, err := matcher.PreviewExternal(ctx, in, f.adminID)
		requirePendingRefreshOK(t, err)
		if preview.Level != "release" || preview.MatchedMBID != remote.ID || preview.Edition.TrackCount != len(e.Tracks) {
			t.Fatalf("点名应预览所选发行 %s 和完整曲表，实际 %+v", remote.ID, preview)
		}
		if selectedAlbumStoredMatch(t, f) != before {
			t.Fatal("预览改变了整理数据")
		}
		out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: "chat"}, uuid.New())
		requirePendingRefreshOK(t, err)
		if out.Level != "release" || out.MatchedMBID != remote.ID {
			t.Fatalf("点名应写到所选发行 %s，实际 %+v", remote.ID, out)
		}
		requireStoredSelectedRelease(t, f, release, remote, "model", out.OperationID, testTrackPairs(e.Tracks, remote.Media[0].Tracks))
	})
}

func TestPostgreSQLSampledModelMatchRecheck(t *testing.T) {
	ctx := t.Context()
	f := newPendingRefreshFixture(t)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	local, remote := nelsonsAlbum(6)
	remote.ID = uuid.New()
	release, _ := selectedAlbumInPostgres(t, f, local, &remote)
	f.exec(t, `UPDATE releases SET album_artist=$2,catalog_number=$3,genres=ARRAY['Classical'] WHERE id=$1`, release, local.AlbumArtist, local.CatalogNumber)
	// 专辑保留多值署名，曲目使用各自的扫描署名。
	f.exec(t, `UPDATE tracks SET artist='Andris Nelsons' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
	f.refreshLayers(t, release)
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	evidence, err := f.writer.LoadCurationEvidence(ctx, []string{release})
	requirePendingRefreshOK(t, err)
	e := evidence[release]
	background, finder := matchRecordingNamesByFingerprint(t, e, remote)
	wantSoftAlbumMatch(t, background, "release_group", remote.Group.ID, "title_artist_mismatch", "catalog_mismatch")
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder,
	})
	matcher := NewModelMatcher(f.db, f.writer, gate)
	worker := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	item := curation.PendingItem{
		TargetID: release, Kind: "release_match", Status: "waiting_model", RuleVersion: StoredRuleVersion, MatchRuleVersion: MatchRuleVersion,
		InputDigest: ReleaseDigest(e), Evidence: jsonValue(pendingMatchEvidence(e, "acoustid")),
		Candidates: jsonValue(releaseCandidates("acoustid", []sources.Release{remote})),
	}
	checkCandidate := func(t *testing.T, wantDirect bool) {
		t.Helper()
		rows := releaseCandidates("acoustid", []sources.Release{remote})
		requirePendingRefreshOK(t, matcher.selectionEvidence(t.Context(), &item, rows))
		proof := rows[0].Verification
		if proof == nil || proof.Direct != wantDirect || proof.Contradicted == wantDirect {
			t.Fatalf("候选直接证实应为 %t，实际 %+v", wantDirect, proof)
		}
		if wantDirect {
			requireAcceptedAlbumDifferences(t, proof.AcceptedDifferences, background.AcceptedDifferences...)
		}
	}
	t.Run("候选无快照", func(t *testing.T) { checkCandidate(t, false) })
	state := curation.WorkState{Subject: "release", TargetID: release, RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion,
		Status: "conflict", Result: jsonValue(map[string]any{"method": "acoustid", "match_snapshot": background.Snapshot})}
	releaseInputs(e).record(&state)
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
	t.Run("候选复用工作状态快照", func(t *testing.T) { checkCandidate(t, true) })
	requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, item))
	claimed := f.claim(t, release, "release_match")
	plan, err := matcher.Plan(ctx, claimed, remote.ID)
	requirePendingRefreshOK(t, err)
	if plan.match.Snapshot.Method != "acoustid" || len(plan.match.Snapshot.RecordingIDs) != 4 || !plan.Verification.Direct {
		t.Fatalf("管家计划应带四首声纹证据并直接证实，实际 %s、%d 首、复核 %+v", plan.match.Snapshot.Method,
			len(plan.match.Snapshot.RecordingIDs), plan.Verification)
	}
	batch, err := f.writer.OpenBatch(ctx, "model")
	requirePendingRefreshOK(t, err)
	applied, err := matcher.Apply(ctx, plan, ApplyOptions{
		Key: uuid.New(), Batch: batch.ID, PendingItemID: claimed.ID,
		Source: curation.Source{Kind: "model", Provider: "synthetic", Basis: "合成录音抽样结果"},
	})
	requirePendingRefreshOK(t, err)
	checkSavedGroup := func(t *testing.T) {
		t.Helper()
		ctx := t.Context()
		evidence, err := f.writer.LoadCurationEvidence(ctx, []string{release})
		requirePendingRefreshOK(t, err)
		state := testQueueWorkState(t, worker, "release", release)
		var level string
		var uncertain bool
		err = f.db.QueryRowContext(ctx, `SELECT level,version_uncertain FROM curation_edition_matches
 WHERE release_id=$1 AND operation_id=$2 AND external_id=$3`, release, applied.OperationID, remote.Group.ID).Scan(&level, &uncertain)
		if got := evidence[release]; got.ExternalID != "" || got.ReleaseGroupMatchID != remote.Group.ID || state.Status != "matched" ||
			level != "release_group" || !uncertain || err != nil {
			t.Fatalf("应保留原发行组 %s 和版本存疑，实际组 %q、版 %q、工作状态 %s、级别 %q、存疑=%t、查询结果 %v",
				remote.Group.ID, got.ReleaseGroupMatchID, got.ExternalID, state.Status, level, uncertain, err)
		}
		rows, err := f.writer.ReleaseMatchResults(ctx, release)
		requirePendingRefreshOK(t, err)
		if len(rows) != 1 {
			t.Fatalf("应保留一条匹配结论，实际 %v", rows)
		}
		requireAcceptedAlbumDifferences(t, rows[0].AcceptedDifferences, background.AcceptedDifferences...)
	}
	checkSavedGroup(t)
	processRecheck := func(t *testing.T) {
		t.Helper()
		queued := requireQueueItem(t, worker, "release")
		if queued.TargetID != release {
			t.Fatalf("应领取 %s 重查，实际 %s", release, queued.TargetID)
		}
		if err := worker.processQueueItem(t.Context(), queued); !errors.Is(err, errReleaseChanged) {
			t.Fatalf("重查应写入状态后刷新队列，实际 %v", err)
		}
		state := testQueueWorkState(t, worker, "release", release)
		if state.ManualRequestedAt != nil || state.RequeryMatchVersion != 0 {
			t.Fatalf("重查完成后请求应清除，实际手动请求 %v、规则重查 %d", state.ManualRequestedAt, state.RequeryMatchVersion)
		}
		checkSavedGroup(t)
	}
	t.Run("手动重查", func(t *testing.T) {
		requirePendingRefreshOK(t, worker.refreshReleaseQueue(t.Context(), release))
		requirePendingRefreshOK(t, f.writer.RecheckUnlisted(t.Context(), release))
		processRecheck(t)
	})
	t.Run("规则升级重查", func(t *testing.T) {
		f.exec(t, `UPDATE curation_work_states SET rule_version=$2,match_rule_version=$2 WHERE subject='release' AND target_id=$1`, release, MatchRuleVersion-1)
		requirePendingRefreshOK(t, worker.refreshReleaseQueue(t.Context(), release))
		queued := testQueueWorkState(t, worker, "release", release)
		if queued.RequeryMatchVersion != MatchRuleVersion {
			t.Fatalf("升级应登记规则 %d 重查，实际 %d", MatchRuleVersion, queued.RequeryMatchVersion)
		}
		if queued.MatchRuleVersion != MatchRuleVersion {
			requirePendingRefreshOK(t, worker.processQueueItem(t.Context(), requireQueueItem(t, worker, "release")))
		}
		processRecheck(t)
	})
}

func TestPostgreSQLSampledModelMatchJointCredit(t *testing.T) {
	const scanArtist = "Wiener Philharmoniker / Andris Nelsons"
	const projectedArtist = "Andris Nelsons / Wiener Philharmoniker"
	for _, name := range []string{"保存时重排扫描署名", "计划后替换文件", "计划后更改录音对应"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			f := newPendingRefreshFixture(t)
			local, remote := nelsonsAlbum(6)
			remote.ID = uuid.New()
			release, ids := selectedAlbumInPostgres(t, f, local, &remote)
			// 发行组须能确认每位艺人的身份，才会写入专辑署名并触发艺人投影。
			for i := 1; i < len(remote.Artists); i++ {
				remote.Artists[i].ArtistID = uuid.New()
			}
			f.exec(t, `UPDATE releases SET album_artist=$2,catalog_number=$3,genres=ARRAY['Classical'] WHERE id=$1`, release, local.AlbumArtist, local.CatalogNumber)
			f.exec(t, `UPDATE tracks SET artist=$2,content_fingerprint='original-content',source_size=100,
 source_modified_at='2026-01-01T00:00:00Z' WHERE id=ANY($1::uuid[])`, ids, scanArtist)
			track, recording := ids[0], remote.Media[0].Tracks[0].RecordingID
			f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES($1,'musicbrainz','track',$2,$3,'search','certain')`, uuid.New(), track, recording)
			f.refreshLayers(t, release)
			_, err := f.writer.SetSettings(ctx, f.adminID, true)
			requirePendingRefreshOK(t, err)
			e := selectedEvidence(t, f, release)
			if e.AlbumArtist != scanArtist || len(e.Tracks) != 6 {
				t.Fatalf("应加载多值专辑署名和六轨，实际署名 %q、曲数 %d", e.AlbumArtist, len(e.Tracks))
			}
			for _, tr := range e.Tracks {
				if tr.ScanArtist != scanArtist || tr.Artist != scanArtist || tr.ArtistCorrected || tr.ArtistAutomatic {
					t.Fatalf("曲目 %s 应使用原扫描合署，实际扫描 %q、取值 %q、人工=%t、模型=%t",
						tr.ID, tr.ScanArtist, tr.Artist, tr.ArtistCorrected, tr.ArtistAutomatic)
				}
			}
			background, finder := matchRecordingNamesByFingerprint(t, e, remote)
			wantSoftAlbumMatch(t, background, "release_group", remote.Group.ID, "title_artist_mismatch", "catalog_mismatch")
			gate := curation.NewSources(f.db, curation.SourceRegistration{
				Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder,
			})
			pending := pendingMatchEvidence(e, "acoustid")
			pending["match_snapshot"] = background.Snapshot
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
				TargetID: release, Kind: "release_match", Status: "waiting_model", RuleVersion: StoredRuleVersion, MatchRuleVersion: MatchRuleVersion,
				InputDigest: ReleaseDigest(e), Evidence: jsonValue(pending), Candidates: jsonValue(releaseCandidates("acoustid", []sources.Release{remote})),
			}))
			claimed := f.claim(t, release, "release_match")
			matcher := NewModelMatcher(f.db, f.writer, gate)
			plan, err := matcher.Plan(ctx, claimed, remote.ID)
			requirePendingRefreshOK(t, err)
			if got := plan.write.fields["album_artist"].Value; got != credits(remote.Artists) {
				t.Fatalf("保存计划应写入专辑署名 %q，实际 %v", credits(remote.Artists), got)
			}
			if !plan.Verification.Direct || plan.match.Level != "release_group" || plan.match.GroupID != remote.Group.ID ||
				plan.match.Snapshot.Method != "acoustid" || len(plan.match.Snapshot.RecordingIDs) != 4 {
				t.Fatalf("管家计划应由四首声纹直接证实发行组 %s，实际 %+v", remote.Group.ID, plan.match)
			}
			batch, err := f.writer.OpenBatch(ctx, "model")
			requirePendingRefreshOK(t, err)
			opt := ApplyOptions{Key: uuid.New(), Batch: batch.ID, PendingItemID: claimed.ID,
				Source: curation.Source{Kind: "model", Provider: "synthetic", Basis: "合成录音抽样结果"}}
			switch name {
			case "计划后替换文件":
				f.exec(t, `UPDATE tracks SET content_fingerprint='replacement-content',source_size=200 WHERE id=$1`, track)
				if fresh := selectedEvidence(t, f, release); fresh.FileDigest == e.FileDigest || ReleaseDigest(fresh) != ReleaseDigest(e) {
					t.Fatal("文件替换应改变文件摘要，并保留匹配输入摘要")
				}
			case "计划后更改录音对应":
				replacement := uuid.New()
				f.exec(t, `UPDATE external_links SET external_id=$2 WHERE source='musicbrainz' AND object_type='track' AND object_id=$1`, track, replacement)
				if fresh := selectedEvidence(t, f, release); fresh.Tracks[0].ExternalID != replacement || fresh.FileDigest != e.FileDigest {
					t.Fatal("录音对应应换成新编号，并保留文件摘要")
				}
			}
			before := selectedAlbumStoredMatch(t, f)
			applied, err := matcher.Apply(ctx, plan, opt)
			if name != "保存时重排扫描署名" {
				requireSelectedRejection(t, err, "item_stale")
				if got := selectedAlbumStoredMatch(t, f); got != before {
					t.Fatal("过期计划改变了已存对应、操作或整理状态")
				}
				return
			}
			requirePendingRefreshOK(t, err)
			fresh := selectedEvidence(t, f, release)
			for _, tr := range fresh.Tracks {
				if tr.ScanArtist != projectedArtist || tr.Artist != projectedArtist {
					t.Fatalf("曲目 %s 保存后应重排为 %q，实际扫描 %q、取值 %q", tr.ID, projectedArtist, tr.ScanArtist, tr.Artist)
				}
			}
			state := selectedWorkState(t, f, release)
			if fresh.ReleaseGroupMatchID != remote.Group.ID || fresh.ExternalID != "" || state.Status != "matched" {
				t.Fatalf("应保存发行组 %s 和 matched 状态，实际组 %q、版 %q、状态 %q", remote.Group.ID, fresh.ReleaseGroupMatchID, fresh.ExternalID, state.Status)
			}
			var groupLinks, matchOperations int
			var owner, level string
			var uncertain bool
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT level,version_uncertain,operation_id::text,
 (SELECT count(*) FROM external_links WHERE source='musicbrainz' AND object_type='release_group_match' AND object_id=$1),
 (SELECT count(*) FROM operations WHERE operation_type='external_link' AND target_id=$1)
 FROM curation_edition_matches WHERE release_id=$1 AND external_id=$2`, release, remote.Group.ID).
				Scan(&level, &uncertain, &owner, &groupLinks, &matchOperations))
			if level != "release_group" || !uncertain || owner != applied.OperationID || groupLinks != 1 || matchOperations != 1 {
				t.Fatalf("应有唯一组对应和匹配操作 %s，且标记版本存疑，实际级别 %q、存疑=%t、操作 %q、对应数 %d、操作数 %d",
					applied.OperationID, level, uncertain, owner, groupLinks, matchOperations)
			}
		})
	}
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
