package program

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestPostgreSQLSelectedParagonPartialMatch(t *testing.T) {
	for _, source := range []string{"web", "chat"} {
		t.Run(source, func(t *testing.T) {
			ctx := t.Context()
			local, remote := paragonPartialAlbum()
			remote.ID, remote.Group.ID, remote.Artists[0].ArtistID = uuid.New(), uuid.New(), uuid.New()
			for i := range remote.Media[0].Tracks {
				track := &remote.Media[0].Tracks[i]
				track.ID, track.RecordingID = uuid.New(), uuid.New()
			}
			f, worker, finder, release := newFingerprintQueueFixture(t, func(context.Context) (bool, error) { return false, nil },
				func(_ context.Context, id string) (TrackFingerprint, FingerprintStatus, error) {
					return TrackFingerprint{Value: id, DurationSeconds: 100}, FingerprintOK, nil
				}, func(string) ([]sources.FingerprintMatch, error) { return paragonFingerprintHit(remote), nil })
			requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
			finder.releases = map[string]sources.Release{remote.ID: remote}
			f.exec(t, `UPDATE releases SET title=$2,artist=$3 WHERE id=$1`, release, local.Title, local.Artist)
			f.exec(t, `DELETE FROM tracks WHERE position=1 AND medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
			f.exec(t, `UPDATE tracks SET artist=$2,duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release, local.Artist)
			f.refreshLayers(t, release)
			before, err := f.writer.LoadCurationEvidence(ctx, []string{release})
			requirePendingRefreshOK(t, err)
			original := before[release]
			if original.Title != "Paragon" || original.Artist != "A.N.O." || len(original.Tracks) != 1 || original.Tracks[0].Position != 2 {
				t.Fatalf("合成发行《Paragon》应只保留第 2 轨，实际 %+v", original)
			}
			track := original.Tracks[0]
			requirePendingRefreshOK(t, worker.refreshQueueProjection(ctx))
			requirePendingRefreshOK(t, worker.processQueueItem(ctx, requireQueueItem(t, worker, "fingerprint")))
			requirePendingRefreshOK(t, worker.processQueueItem(ctx, requireQueueItem(t, worker, "release")))
			state := testQueueWorkState(t, worker, "release", release)
			var auto struct {
				Snapshot MatchSnapshot `json:"match_snapshot"`
			}
			requirePendingRefreshOK(t, json.Unmarshal(state.Result, &auto))
			if state.Status != "conflict" || state.FileDigest != original.FileDigest ||
				!auto.Snapshot.RecordingIDs[track.ID][remote.Media[0].Tracks[1].RecordingID] {
				t.Fatalf("自动流程应保留冲突和当前文件的第 2 轨声纹证据，实际 %s，结果 %s", state.Status, state.Result)
			}

			matcher := NewModelMatcher(f.db, f.writer, worker.sources)
			in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
			previewExternal := matcher.PreviewExternal
			if source == "web" {
				previewExternal = matcher.PreviewConflictExternal
			}
			preview, err := previewExternal(ctx, in, f.adminID)
			requirePendingRefreshOK(t, err)
			if preview.Level != "release" || preview.MatchedMBID != remote.ID || preview.Target != "Paragon" ||
				preview.Edition.Title != "Paragon EP" || preview.Edition.TrackCount != 4 {
				t.Fatalf("预览应显示指定的四轨发行，实际 %+v", preview)
			}
			var links int
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM external_links`).Scan(&links))
			if links != 0 {
				t.Fatalf("预览前后应没有外部对应，实际已有 %d 条", links)
			}

			out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: source}, uuid.New())
			requirePendingRefreshOK(t, err)
			if out.Level != "release" || out.MatchedMBID != remote.ID {
				t.Fatalf("执行应认到所选发行，实际 %+v", out)
			}
			requireStoredSelectedRelease(t, f, release, remote, "model", out.OperationID, nil)
			saved := selectedEvidence(t, f, release)
			if saved.Title != "Paragon" || len(saved.Tracks) != 1 || saved.Tracks[0].ID != track.ID ||
				saved.Tracks[0].Title != track.Title || saved.Tracks[0].Position != track.Position {
				t.Fatalf("落库后应保留《Paragon》的本地标题和原曲表，实际标题 %q，曲目 %+v", saved.Title, saved.Tracks)
			}
		})
	}
}

func TestPostgreSQLSelectedCompilationSubsetSoundtrack(t *testing.T) {
	ctx := t.Context()
	f := newPendingRefreshFixture(t)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	local, remote := compilationSubsetSoundtrack(1)
	remote.ID, remote.Group.ID = uuid.New(), uuid.New()
	for i := range remote.Media[0].Tracks {
		track := &remote.Media[0].Tracks[i]
		track.ID, track.RecordingID = uuid.New(), uuid.New()
	}
	release, trackID := f.release(t, local.Title, local.Artist)
	f.exec(t, `DELETE FROM tracks WHERE medium_id=(SELECT medium_id FROM tracks WHERE id=$1) AND id<>$1`, trackID)
	f.exec(t, `UPDATE tracks SET title=$2,duration_seconds=$3 WHERE id=$1`, trackID, local.Tracks[0].Title, local.Tracks[0].DurationSeconds)
	f.refreshLayers(t, release)
	finder := &b3MatchFinder{releases: map[string]sources.Release{remote.ID: remote}}
	gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: finder})
	matcher := NewModelMatcher(f.db, f.writer, gate)
	in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}

	preview, err := matcher.PreviewExternal(ctx, in, f.adminID)
	requirePendingRefreshOK(t, err)
	if preview.Level != "release" || preview.MatchedMBID != remote.ID || preview.Target != local.Title ||
		preview.Edition.Title != remote.Title || preview.Edition.TrackCount != 18 {
		t.Fatalf("预览应显示指定的原声带发行，实际 %+v", preview)
	}
	var links int
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM external_links`).Scan(&links))
	if links != 0 {
		t.Fatalf("预览写入了 %d 条外部对应", links)
	}

	out, err := matcher.SelectExternal(ctx, in, f.adminID, uuid.New(), operations.Origin{Source: "chat"}, uuid.New())
	requirePendingRefreshOK(t, err)
	if out.Level != "release" || out.MatchedMBID != remote.ID {
		t.Fatalf("执行应认到所选原声带发行，实际 %+v", out)
	}
	requireStoredSelectedRelease(t, f, release, remote, "model", out.OperationID,
		[]TrackPair{{TrackID: trackID, RecordingID: remote.Media[0].Tracks[0].RecordingID}})

	_, err = operations.Run(ctx, f.db, operations.Spec{
		ActorID: f.adminID, Type: operations.TypeRevert, Key: uuid.New(),
		Fingerprint: operations.Fingerprint(map[string]any{"type": operations.TypeRevert, "operation_id": out.OperationID}),
	}, operations.RevertExecutor(curation.ExternalLinkOperations(f.writer), out.OperationID))
	requirePendingRefreshOK(t, err)
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM external_links`).Scan(&links))
	if links != 0 {
		t.Fatalf("撤销后仍有 %d 条外部对应", links)
	}
	evidence, err := f.writer.LoadCurationEvidence(ctx, []string{release})
	requirePendingRefreshOK(t, err)
	saved := evidence[release]
	if saved.Title != local.Title || saved.Artist != local.Artist || saved.Compilation || saved.ReleaseGroupMatchID != "" ||
		len(saved.Tracks) != 1 || saved.Tracks[0].ID != trackID || saved.Tracks[0].Title != local.Tracks[0].Title ||
		saved.Tracks[0].Artist != local.Tracks[0].Artist || saved.Tracks[0].Position != 1 {
		t.Fatalf("撤销后应保留原专辑与首曲，实际 %+v", saved)
	}
}
