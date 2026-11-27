package library

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLScanUpdatesUnprotectedTrackInPlace(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "in-place")
	s := scannerTestApplication(f)
	const path = "Album/01.flac"
	writeAudio(t, root, path, audioFile{seed: 1, title: "First", album: "Album", track: 1})
	boundaryCompletedScan(t, s)
	before := readTracks(t, f, root.ID)
	if len(before) != 1 || before[0].Fingerprint == "" {
		t.Fatalf("首次扫描曲目 = %+v", before)
	}

	writeAudio(t, root, path, audioFile{seed: 2, title: "Second", album: "Album", track: 1})
	modified := time.Now().Add(-10 * time.Minute)
	directoryOK(t, os.Chtimes(filepath.Join(root.Path, path), modified, modified))
	id := boundaryCompletedScan(t, s)
	after := readTracks(t, f, root.ID)
	if len(after) != 1 || after[0].ID != before[0].ID || after[0].Status != "present" || !after[0].Bound ||
		after[0].Fingerprint == "" || after[0].Fingerprint == before[0].Fingerprint {
		t.Errorf("替换后曲目 = %+v，期望沿用 %s 并更新指纹", after, before[0].ID)
	}
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id=$1 AND title='Second'", 1, before[0].ID)
	requireDiagnosticCount(t, f, id, "content_replaced", 0)
}

func TestPostgreSQLScanReplacementPlansNewIdentityAfterLateFavorite(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "late-favorite")
	s := scannerTestApplication(f)
	ctx := t.Context()
	const path = "Album/01.flac"
	writeAudio(t, root, path, audioFile{seed: 1, title: "First", album: "Album", track: 1})
	boundaryCompletedScan(t, s)
	before := readTracks(t, f, root.ID)
	if len(before) != 1 {
		t.Fatalf("首次扫描曲目 = %+v", before)
	}
	oldID := before[0].ID
	oldRelease := releaseOfTrack(t, f, oldID)

	scanID := insertRunningScan(t, f)
	observation := ingest.SourceObservation{RelativePath: path, Directory: "Album", Title: "Second", Album: "Album", Artist: "Artist", TrackNumber: 1, DiscNumber: 1, SourceKind: "flac_vorbis_comment", ContentFingerprint: "flacmd5:22222222222222222222222222222222"}
	directoryOK(t, stageObservation(ctx, f.database, scanID, root.ID, observation))
	planStagedObservations(t, f, scanID, root)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM scan_observations WHERE scan_run_id=$1 AND content_changed AND planned_track_id=$2", 1, scanID, oldID)
	actor := uuid.New()
	directoryExec(t, f, "INSERT INTO users(id,username,password_hash,role) VALUES($1,'listener','fixture','admin')", actor)
	directoryExec(t, f, "INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)", actor, oldID)

	err := s.persistStagedCandidates(ctx, f.database, scanID, root, &incrementalStats{})
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM favorite_tracks WHERE user_id=$1 AND track_id=$2", 1, actor, oldID)
	if err != nil {
		if got := readTracks(t, f, root.ID); !reflect.DeepEqual(got, before) {
			t.Fatalf("候选回滚后曲目 = %+v，期望保留 %+v", got, before)
		}
		t.Fatalf("新增收藏后候选已回滚，提交返回 %v，期望同次扫描改建身份", err)
	}
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id=$1 AND source_status='missing' AND source_identity IS NULL", 1, oldID)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id<>$1 AND relative_path=$2 AND source_status='present' AND title='Second'", 1, oldID, path)

	claims, err := governance.NewStore(f.database).ListClaims(ctx, governance.ClaimListParams{Page: 1, PageSize: 20})
	directoryOK(t, err)
	if slices.ContainsFunc(claims.Items, func(entry governance.ClaimEntry) bool { return entry.Release.ID == oldRelease }) {
		t.Errorf("仅有曲目收藏的旧发行 %s 出现在待认领列表中", oldRelease)
	}
}
