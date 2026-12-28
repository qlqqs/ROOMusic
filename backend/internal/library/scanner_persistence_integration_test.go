package library

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/catalog/maintenance"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

type scannedFieldKey struct {
	trackID string
	name    string
}

type scannedFieldRow struct {
	id, scanID, xmin, source string
	value                    sql.NullString
	inferred                 bool
	observedAt               time.Time
}

func readScannedFields(t *testing.T, fixture *libraryFixture, rootID string) map[scannedFieldKey]scannedFieldRow {
	t.Helper()
	rows, err := fixture.database.Query(`SELECT o.track_id::text,o.field_name,o.id::text,o.scan_run_id::text,
		o.xmin::text,o.source_kind,o.value,o.inferred,o.observed_at
		FROM track_observations o JOIN tracks t ON t.id=o.track_id WHERE t.source_root_id=$1::uuid`, rootID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	fields := make(map[scannedFieldKey]scannedFieldRow)
	for rows.Next() {
		var key scannedFieldKey
		var row scannedFieldRow
		if err := rows.Scan(&key.trackID, &key.name, &row.id, &row.scanID, &row.xmin, &row.source, &row.value, &row.inferred, &row.observedAt); err != nil {
			t.Fatal(err)
		}
		if _, exists := fields[key]; exists {
			t.Fatalf("重复的字段观察：%+v", key)
		}
		fields[key] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return fields
}

func requireTitleObservationReplaced(t *testing.T, before, after map[scannedFieldKey]scannedFieldRow, trackID, scanID, title string) {
	t.Helper()
	key := scannedFieldKey{trackID, "title"}
	old, exists := before[key]
	newRow := after[key]
	if !exists || newRow.id == old.id || newRow.xmin == old.xmin || newRow.scanID != scanID ||
		!newRow.observedAt.After(old.observedAt) || newRow.value != (sql.NullString{String: title, Valid: true}) ||
		newRow.source != old.source || newRow.inferred != old.inferred {
		t.Fatalf("标题观察应以本轮扫描更新为 %q：重扫前 %+v，重扫后 %+v", title, old, newRow)
	}
	// 将预期中的标题替换为已核验的新行，再比较整组观察。
	before[key] = newRow
}

func requireScannedFieldsEqual(t *testing.T, before, after map[scannedFieldKey]scannedFieldRow) {
	t.Helper()
	if len(after) != len(before) {
		t.Fatalf("重扫后的字段观察共 %d 行，期望 %d 行", len(after), len(before))
	}
	for key, want := range before {
		if got := after[key]; got != want {
			t.Errorf("字段观察 %+v 发生意外变化：重扫前 %+v，重扫后 %+v", key, want, got)
		}
	}
}

func TestPostgreSQLCandidatePersistenceIsIdempotentAndReplacesCurrentEvidence(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "candidate-idempotency")
	application := scannerTestApplication(fixture)
	firstScan := insertRunningScan(t, fixture)
	artwork := minimalPNGArtwork()
	observations := []ingest.SourceObservation{
		{RelativePath: "Album/01.flac", Directory: "Album", Title: "First", Album: "Release", AlbumArtist: "Album Artist", Artist: "Track Artist / Guest Artist", Year: 2024, TrackNumber: 1, DiscNumber: 1, SourceKind: "flac_vorbis_comment", DurationSeconds: 60, Codec: "flac", BitDepth: 24, SampleRate: 96000, Channels: 2, Bitrate: 1800, Edition: "Deluxe Edition", Label: "Example Label", Barcode: "012345678901", Credits: []metadata.Credit{{Role: "composer", Name: "Composer One"}, {Role: "composer", Name: "Composer Two"}}, Artwork: artwork, ArtworkMIME: "image/png"},
		{RelativePath: "Album/02.flac", Directory: "Album", Title: "Second", Album: "Release", AlbumArtist: "Album Artist", Artist: "Track Artist", Year: 1999, TrackNumber: 2, DiscNumber: 1, SourceKind: "flac_vorbis_comment", InferredFields: map[string]bool{"year": true}},
	}
	if err := persistTestObservations(context.Background(), application, fixture, firstScan, root, observations...); err != nil {
		t.Fatalf("persist first candidate: %v", err)
	}

	var releaseID, groupID string
	if err := fixture.database.QueryRow(`SELECT id::text,group_id::text FROM releases WHERE source_root_id=$1::uuid`, root.ID).Scan(&releaseID, &groupID); err != nil {
		t.Fatalf("read release identity: %v", err)
	}
	trackIDs := readTrackIDs(t, fixture, root.ID)
	if len(trackIDs) != 2 {
		t.Fatalf("track count = %d, want 2", len(trackIDs))
	}
	firstTrack := presentTrackIDs(t, fixture, root.ID)["Album/01.flac"]
	firstFields := readScannedFields(t, fixture, root.ID)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM track_observations o JOIN tracks t ON t.id=o.track_id WHERE t.source_root_id=$1::uuid AND o.scan_run_id<>$2::uuid`, 0, root.ID, firstScan)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_grouping_evidence WHERE release_id=$1::uuid`, 1, releaseID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_credits WHERE release_id=$1::uuid AND role='album_artist' AND name='Album Artist'`, 1, releaseID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM track_credits credits JOIN tracks ON tracks.id=credits.track_id WHERE tracks.source_root_id=$1::uuid AND credits.role='composer'`, 2, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_artworks WHERE release_id=$1::uuid`, 1, releaseID)
	var edition, label, barcode string
	if err := fixture.database.QueryRow(`SELECT edition,label,barcode FROM releases WHERE id=$1::uuid`, releaseID).Scan(&edition, &label, &barcode); err != nil {
		t.Fatalf("read release metadata: %v", err)
	}
	if edition != "Deluxe Edition" || label != "Example Label" || barcode != "012345678901" {
		t.Fatalf("release metadata = %q/%q/%q", edition, label, barcode)
	}
	var trackArtist string
	if err := fixture.database.QueryRow(`SELECT artist FROM tracks WHERE source_root_id=$1::uuid AND relative_path='Album/01.flac'`, root.ID).Scan(&trackArtist); err != nil {
		t.Fatalf("read canonical track artist: %v", err)
	}
	if trackArtist != "Guest Artist / Track Artist" {
		t.Fatalf("canonical track artist = %q", trackArtist)
	}
	var releaseYear int
	if err := fixture.database.QueryRow(`SELECT year FROM releases WHERE id=$1::uuid`, releaseID).Scan(&releaseYear); err != nil {
		t.Fatalf("read selected release year: %v", err)
	}
	if releaseYear != 2024 {
		t.Fatalf("release year = %d, want authoritative year 2024", releaseYear)
	}
	var artworkKey string
	if err := fixture.database.QueryRow(`SELECT storage_key FROM release_artworks WHERE release_id=$1::uuid`, releaseID).Scan(&artworkKey); err != nil {
		t.Fatalf("read artwork key: %v", err)
	}

	secondScan := insertRunningScan(t, fixture)
	observations[0].Title = "First (rescanned)"
	observations[0].BitDepth = 16
	observations[0].Credits = []metadata.Credit{{Role: "composer", Name: "Composer Three"}}
	observations = []ingest.SourceObservation{observations[1], observations[0]}
	if err := persistTestObservations(context.Background(), application, fixture, secondScan, root, observations...); err != nil {
		t.Fatalf("persist repeated candidate: %v", err)
	}

	var repeatedReleaseID, repeatedGroupID string
	if err := fixture.database.QueryRow(`SELECT id::text,group_id::text FROM releases WHERE source_root_id=$1::uuid`, root.ID).Scan(&repeatedReleaseID, &repeatedGroupID); err != nil {
		t.Fatalf("read repeated identity: %v", err)
	}
	if repeatedReleaseID != releaseID || repeatedGroupID != groupID {
		t.Fatalf("release identity changed: %s/%s -> %s/%s", releaseID, groupID, repeatedReleaseID, repeatedGroupID)
	}
	if repeatedTracks := readTrackIDs(t, fixture, root.ID); fmt.Sprint(repeatedTracks) != fmt.Sprint(trackIDs) {
		t.Fatalf("track identities changed: %v -> %v", trackIDs, repeatedTracks)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM releases WHERE source_root_id=$1::uuid`, 1, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM media WHERE release_id=$1::uuid`, 1, releaseID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_grouping_evidence WHERE release_id=$1::uuid`, 1, releaseID)
	secondFields := readScannedFields(t, fixture, root.ID)
	requireTitleObservationReplaced(t, firstFields, secondFields, firstTrack, secondScan, "First (rescanned)")
	requireScannedFieldsEqual(t, firstFields, secondFields)
	var title string
	var bitDepth int
	if err := fixture.database.QueryRow(`SELECT title,bit_depth FROM tracks WHERE source_root_id=$1::uuid AND relative_path='Album/01.flac'`, root.ID).Scan(&title, &bitDepth); err != nil {
		t.Fatalf("read updated track: %v", err)
	}
	if title != "First (rescanned)" || bitDepth != 16 {
		t.Fatalf("track facts were not replaced: title=%q bit_depth=%d", title, bitDepth)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM track_credits credits JOIN tracks ON tracks.id=credits.track_id WHERE tracks.source_root_id=$1::uuid AND credits.role='composer' AND credits.name='Composer Three'`, 1, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM track_credits credits JOIN tracks ON tracks.id=credits.track_id WHERE tracks.source_root_id=$1::uuid AND credits.name IN ('Composer One','Composer Two')`, 0, root.ID)

	thirdScan := insertRunningScan(t, fixture)
	observations[1].Artwork = nil
	observations[1].ArtworkMIME = ""
	if err := persistTestObservations(context.Background(), application, fixture, thirdScan, root, observations...); err != nil {
		t.Fatalf("persist candidate without artwork: %v", err)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_artworks WHERE release_id=$1::uuid`, 0, releaseID)
	if _, err := os.Stat(filepath.Join(application.dataDirectory, "artwork", artworkKey)); !os.IsNotExist(err) {
		t.Fatalf("unreferenced artwork was not removed: %v", err)
	}
}

func TestPostgreSQLCandidatePersistencePreservesUnchangedChildRows(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "child-row-differences")
	service, logs := newIncrementalTestService(t, fixture)
	service.WithFileIDKeys(func() map[string][]string { return map[string][]string{".flac": {"ARCHIVE_ID"}} })
	const firstPath, secondPath = "Album/01.flac", "Album/02.flac"
	writeTrack := func(path, title, number, fileID, mbid string, seed byte) {
		t.Helper()
		writeFixtureFile(t, root, path, parsertest.FLACWithAudio(t, [16]byte{seed}, []byte{seed},
			"TITLE="+title, "ALBUM=Album", "ARTIST=Artist", "TRACKNUMBER="+number,
			"MUSICBRAINZ_TRACKID="+mbid, "ARCHIVE_ID="+fileID, "COMPOSER=Composer"))
	}
	writeTrack(firstPath, "First", "1", "archive-1", scanMBID1, 1)
	writeTrack(secondPath, "Second", "2", "archive-2", scanMBID2, 2)
	firstScan, _ := runIncrementalTestScan(t, service, logs, root)
	ids := presentTrackIDs(t, fixture, root.ID)
	if len(ids) != 2 || ids[firstPath] == "" || ids[secondPath] == "" {
		t.Fatalf("首次扫描应入库两首曲目：%v", ids)
	}
	fieldsBefore := readScannedFields(t, fixture, root.ID)
	for key, row := range fieldsBefore {
		if row.scanID != firstScan.ID {
			t.Fatalf("首次的字段观察 %+v 归属扫描 %s，期望 %s", key, row.scanID, firstScan.ID)
		}
	}
	// 整行快照包含业务列、行 ID（表有该列时）和原始事务版本。
	readChildRows := func(table, trackID string) string {
		t.Helper()
		var snapshot sql.NullString
		if err := fixture.database.QueryRow(`SELECT jsonb_agg(row ORDER BY row)::text FROM
			(SELECT to_jsonb(c) || jsonb_build_object('xmin',c.xmin::text) AS row FROM `+table+` c WHERE c.track_id=$1::uuid) AS children`, trackID).Scan(&snapshot); err != nil {
			t.Fatalf("读取 %s 的子表行：%v", table, err)
		}
		if !snapshot.Valid {
			t.Fatalf("曲目 %s 的 %s 没有测试行", trackID, table)
		}
		return snapshot.String
	}
	tables := []string{"track_identifiers", "track_file_ids", "track_credits", "artist_tag_evidence"}
	childrenBefore := make(map[string]map[string]string, len(tables))
	for _, table := range tables {
		childrenBefore[table] = map[string]string{
			firstPath:  readChildRows(table, ids[firstPath]),
			secondPath: readChildRows(table, ids[secondPath]),
		}
	}

	const newTitle = "First after retagging"
	writeTrack(firstPath, newTitle, "1", "archive-1", scanMBID1, 1)
	secondScan, stats := runIncrementalTestScan(t, service, logs, root)
	if stats.CandidatesWritten != 1 {
		t.Fatalf("应实际保存一个候选：%+v", stats)
	}
	afterIDs := presentTrackIDs(t, fixture, root.ID)
	requireTrackAt(t, afterIDs, firstPath, ids[firstPath])
	requireTrackAt(t, afterIDs, secondPath, ids[secondPath])
	fieldsAfter := readScannedFields(t, fixture, root.ID)
	requireTitleObservationReplaced(t, fieldsBefore, fieldsAfter, ids[firstPath], secondScan.ID, newTitle)
	requireScannedFieldsEqual(t, fieldsBefore, fieldsAfter)
	for _, table := range tables {
		for _, path := range []string{firstPath, secondPath} {
			if got, want := readChildRows(table, ids[path]), childrenBefore[table][path]; got != want {
				t.Errorf("%s 的 %s 发生变化，重扫前 %s，重扫后 %s", path, table, want, got)
			}
		}
	}
}

func TestPostgreSQLCandidatePersistenceComparesNullableChildValues(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "nullable-child-values")
	service, logs := newIncrementalTestService(t, fixture)
	const path = "Album/01.flac"
	writeLyricsFLAC(t, root, path, 39, 1, "PERFORMER=Soloist", "COMPOSER=Composer")
	runIncrementalTestScan(t, service, logs, root)
	trackID := presentTrackIDs(t, fixture, root.ID)[path]
	readCredit := func(role string, wantDetail sql.NullString) string {
		t.Helper()
		var detail sql.NullString
		var xmin string
		if err := fixture.database.QueryRow(`SELECT detail,xmin::text FROM track_credits WHERE track_id=$1::uuid AND role=$2`, trackID, role).Scan(&detail, &xmin); err != nil {
			t.Fatalf("读取 %s 署名：%v", role, err)
		}
		if detail != wantDetail {
			t.Fatalf("%s 署名 detail = %+v，期望 %+v", role, detail, wantDetail)
		}
		return xmin
	}
	plainDetail := sql.NullString{}
	violinDetail := sql.NullString{String: "violin", Valid: true}
	composerXmin := readCredit("composer", plainDetail)
	performerXmin := readCredit("performer", plainDetail)
	// 扫描生成文本字段或省略可选字段。直接构造数据库允许保存的旧 NULL 观察。
	if _, err := fixture.database.Exec(`UPDATE track_observations SET value=NULL WHERE track_id=$1::uuid AND field_name='title'`, trackID); err != nil {
		t.Fatal(err)
	}
	fieldsBefore := readScannedFields(t, fixture, root.ID)
	if title := fieldsBefore[scannedFieldKey{trackID, "title"}]; title.id == "" || title.value.Valid {
		t.Fatalf("夹具应包含 NULL 标题观察：%+v", title)
	}

	writeLyricsFLAC(t, root, path, 39, 1, "PERFORMER=Soloist (violin)", "COMPOSER=Composer")
	scan, _ := runIncrementalTestScan(t, service, logs, root)
	requireTrackAt(t, presentTrackIDs(t, fixture, root.ID), path, trackID)
	withDetailXmin := readCredit("performer", violinDetail)
	if withDetailXmin == performerXmin || readCredit("composer", plainDetail) != composerXmin {
		t.Fatal("应仅替换 detail 变化的署名")
	}
	fieldsAfter := readScannedFields(t, fixture, root.ID)
	requireTitleObservationReplaced(t, fieldsBefore, fieldsAfter, trackID, scan.ID, "Track 1")
	requireScannedFieldsEqual(t, fieldsBefore, fieldsAfter)

	writeLyricsFLAC(t, root, path, 39, 1, "PERFORMER=Soloist", "COMPOSER=Composer")
	runIncrementalTestScan(t, service, logs, root)
	requireTrackAt(t, presentTrackIDs(t, fixture, root.ID), path, trackID)
	if readCredit("performer", plainDetail) == withDetailXmin || readCredit("composer", plainDetail) != composerXmin {
		t.Fatal("恢复 NULL detail 时应仅替换演奏者署名")
	}
	requireScannedFieldsEqual(t, fieldsAfter, readScannedFields(t, fixture, root.ID))
}

func TestPostgreSQLCandidatePersistenceMixesNewAndReusedTracksAcrossDiscs(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "mixed-candidate-tracks")
	service, logs := newIncrementalTestService(t, fixture)
	// 加入两轨后原成员仍占多数，扫描会沿用发行，把两种曲目写入同一候选。
	writeLyricsFLAC(t, root, "Album/z.flac", 11, 2, "DISCNUMBER=1")
	writeLyricsFLAC(t, root, "Album/y.flac", 12, 3, "DISCNUMBER=1")
	writeLyricsFLAC(t, root, "Album/x.flac", 13, 2, "DISCNUMBER=2")
	runIncrementalTestScan(t, service, logs, root)
	beforeIDs := presentTrackIDs(t, fixture, root.ID)
	if len(beforeIDs) != 3 {
		t.Fatalf("首次扫描应有三首曲目：%v", beforeIDs)
	}
	oldRelease := releaseOfTrack(t, fixture, beforeIDs["Album/z.flac"])

	writeLyricsFLAC(t, root, "Album/b.flac", 14, 1, "DISCNUMBER=1")
	writeLyricsFLAC(t, root, "Album/a.flac", 15, 1, "DISCNUMBER=2")
	scan, stats := runIncrementalTestScan(t, service, logs, root)
	if stats.CandidatesWritten != 1 {
		t.Fatalf("原曲目和新曲目应在同一候选中保存：%+v", stats)
	}
	ids := presentTrackIDs(t, fixture, root.ID)
	for path, id := range beforeIDs {
		requireTrackAt(t, ids, path, id)
	}
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks WHERE source_root_id=$1::uuid`, 5, root.ID)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM releases WHERE source_root_id=$1::uuid`, 1, root.ID)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM media WHERE release_id=$1::uuid`, 2, oldRelease)
	for _, want := range []struct {
		path           string
		disc, position int
	}{
		{"Album/b.flac", 1, 1},
		{"Album/z.flac", 1, 2},
		{"Album/y.flac", 1, 3},
		{"Album/a.flac", 2, 1},
		{"Album/x.flac", 2, 2},
	} {
		trackID := ids[want.path]
		if trackID == "" {
			t.Fatalf("曲目 %s 没有保存", want.path)
		}
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id
			JOIN scan_runs s ON s.id=$5::uuid WHERE t.id=$1::uuid AND m.release_id=$2::uuid
			AND t.disc_number=$3 AND m.position=$3 AND t.position=$4 AND t.observed_at>=s.started_at`, 1,
			trackID, oldRelease, want.disc, want.position, scan.ID)
	}
}

func TestPostgreSQLCandidateTransactionRollsBackOnEvidenceFailure(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "candidate-rollback")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	if _, err := fixture.database.Exec(`CREATE FUNCTION reject_grouping_evidence() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test rejection'; END $$; CREATE TRIGGER reject_grouping_evidence BEFORE INSERT ON release_grouping_evidence FOR EACH ROW EXECUTE FUNCTION reject_grouping_evidence()`); err != nil {
		t.Fatalf("install rejection trigger: %v", err)
	}
	observations := []ingest.SourceObservation{{RelativePath: "Album/01.flac", Directory: "Album", Title: "Track", Album: "Release", TrackNumber: 1, DiscNumber: 1, SourceKind: "flac_vorbis_comment"}}
	if err := persistTestObservations(context.Background(), application, fixture, scanID, root, observations...); err == nil {
		t.Fatal("candidate persistence unexpectedly succeeded")
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM releases WHERE source_root_id=$1::uuid`, 0, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid`, 0, root.ID)
}

func TestPostgreSQLScanLifecycleParseFailurePersistsValidCandidatesAndCleansStaging(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "partial-root")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	albumDirectory := filepath.Join(root.Path, "Album")
	if err := os.MkdirAll(albumDirectory, 0o755); err != nil {
		t.Fatalf("create album directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(albumDirectory, "good.flac"), parsertest.FLACWithComments(t, []string{"TITLE=Good", "ARTIST=Artist", "ALBUM=Release", "TRACKNUMBER=1"}), 0o644); err != nil {
		t.Fatalf("write valid fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(albumDirectory, "bad.mp3"), []byte("not-an-mp3"), 0o644); err != nil {
		t.Fatalf("write invalid fixture: %v", err)
	}
	if err := application.scanRoot(context.Background(), fixture.database, scanID, root); err != nil {
		t.Fatalf("单文件解析失败不应阻断有效候选或令根目录不完整：%v", err)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid AND source_status='present'`, 1, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM scan_observations WHERE scan_run_id=$1::uuid`, 0, scanID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM scan_diagnostics WHERE scan_run_id=$1::uuid AND kind='unsupported_format'`, 1, scanID)
}

func TestPostgreSQLScanRootReportsTerminalStagingCleanupFailure(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "staging-cleanup-failure")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	albumDirectory := filepath.Join(root.Path, "Album")
	if err := os.MkdirAll(albumDirectory, 0o755); err != nil {
		t.Fatalf("create album directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(albumDirectory, "track.flac"), parsertest.FLACWithComments(t, []string{"TITLE=Track", "ARTIST=Artist", "ALBUM=Release", "TRACKNUMBER=1"}), 0o644); err != nil {
		t.Fatalf("write audio fixture: %v", err)
	}
	if _, err := fixture.database.Exec(`
		CREATE FUNCTION reject_staging_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'test staging cleanup failure';
		END
		$$;
		CREATE TRIGGER reject_staging_cleanup BEFORE DELETE ON scan_observations
		FOR EACH ROW EXECUTE FUNCTION reject_staging_cleanup()`); err != nil {
		t.Fatalf("install staging cleanup rejection: %v", err)
	}

	if err := application.scanRoot(context.Background(), fixture.database, scanID, root); err == nil {
		t.Fatal("terminal staging cleanup failure was reported as a complete root")
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid AND source_status='present'`, 1, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM scan_observations WHERE scan_run_id=$1::uuid AND root_id=$2::uuid`, 1, scanID, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM scan_diagnostics WHERE scan_run_id=$1::uuid AND kind='staging_write_failure'`, 1, scanID)
}

func TestPostgreSQLScanRootRejectsNonRegularAudioSource(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "non-regular-audio")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	pipePath := filepath.Join(root.Path, "blocked.flac")
	if err := syscall.Mkfifo(pipePath, 0o600); err != nil {
		t.Fatalf("create audio-named FIFO: %v", err)
	}

	if err := application.scanRoot(context.Background(), fixture.database, scanID, root); err != nil {
		t.Fatalf("非普通音频来源应被跳过，不应令根目录不完整：%v", err)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid`, 0, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM scan_diagnostics WHERE scan_run_id=$1::uuid AND kind='non_regular_file'`, 1, scanID)
}

func TestPostgreSQLScanPersistsExplicitRipLogCDSemantics(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "rip-log-evidence")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	albumDirectory := filepath.Join(root.Path, "Album")
	if err := os.MkdirAll(albumDirectory, 0o755); err != nil {
		t.Fatalf("create album directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(albumDirectory, "01.flac"), parsertest.FLACWithComments(t, []string{"TITLE=Track", "ARTIST=Artist", "ALBUM=Release", "TRACKNUMBER=1"}), 0o644); err != nil {
		t.Fatalf("write audio fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(albumDirectory, "rip.log"), []byte("Exact Audio Copy V1.6\nEAC extraction logfile"), 0o644); err != nil {
		t.Fatalf("write rip-log fixture: %v", err)
	}
	if err := application.scanRoot(context.Background(), fixture.database, scanID, root); err != nil {
		t.Fatalf("scan root with rip-log evidence: %v", err)
	}

	var releaseID, sourceType, mediaType string
	if err := fixture.database.QueryRow(`SELECT id::text,source_type,media_type FROM releases WHERE source_root_id=$1::uuid`, root.ID).Scan(&releaseID, &sourceType, &mediaType); err != nil {
		t.Fatalf("read release source/media: %v", err)
	}
	if sourceType != "CD" || mediaType != "CD" {
		t.Fatalf("release source/media = %q/%q, want CD/CD", sourceType, mediaType)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_field_decisions WHERE release_id=$1::uuid AND field_key IN ('source_type','media_type') AND selected_source='rip_log' AND confidence='high' AND action='auto_apply'`, 2, releaseID)
	var sourceRefs string
	if err := fixture.database.QueryRow(`SELECT source_refs::text FROM release_grouping_evidence WHERE release_id=$1::uuid`, releaseID).Scan(&sourceRefs); err != nil {
		t.Fatalf("read rip-log grouping evidence: %v", err)
	}
	if !strings.Contains(sourceRefs, "Album/rip.log") {
		t.Fatalf("rip-log source reference was not retained: %s", sourceRefs)
	}
}

func TestPostgreSQLScanRootPersistsCueSheetMetadata(t *testing.T) {
	fixture := newLibraryFixture(t)
	if err := maintenance.Initialize(context.Background(), fixture.database); err != nil {
		t.Fatalf("initialize catalog projections: %v", err)
	}
	root := insertScannerRoot(t, fixture, "cue-sheet-metadata")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	albumDirectory := filepath.Join(root.Path, "Album")
	if err := os.MkdirAll(albumDirectory, 0o755); err != nil {
		t.Fatalf("create album directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(albumDirectory, "image.flac"), parsertest.FLACStream(), 0o644); err != nil {
		t.Fatalf("write CUE parent fixture: %v", err)
	}
	cue := strings.Join([]string{
		`TITLE "Cue Release"`,
		`PERFORMER "Cue Album Artist"`,
		`REM DATE 2024`,
		`REM GENRE "Ambient; Electronic"`,
		`CATALOG 0123456789012`,
		`FILE "image.flac" FLAC`,
		`  TRACK 01 AUDIO`,
		`    TITLE "First"`,
		`    PERFORMER "First Artist"`,
		`    ISRC CN-A01-24-00001`,
		`    INDEX 01 00:00:00`,
		`  TRACK 02 AUDIO`,
		`    TITLE "Second"`,
		`    PERFORMER "Second Artist"`,
		`    ISRC CN-A01-24-00002`,
		`    INDEX 01 01:00:00`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(albumDirectory, "album.cue"), []byte(cue), 0o644); err != nil {
		t.Fatalf("write CUE fixture: %v", err)
	}

	if err := application.scanRoot(context.Background(), fixture.database, scanID, root); err != nil {
		t.Fatalf("scan CUE root: %v", err)
	}
	var releaseID, title, albumArtist, genresJSON, barcode string
	var genres []string
	var year int
	if err := fixture.database.QueryRow(`SELECT id::text,title,album_artist,year,to_jsonb(genres)::text,barcode FROM releases WHERE source_root_id=$1::uuid`, root.ID).Scan(&releaseID, &title, &albumArtist, &year, &genresJSON, &barcode); err != nil {
		t.Fatalf("read CUE release metadata: %v", err)
	}
	if err := json.Unmarshal([]byte(genresJSON), &genres); err != nil {
		t.Fatalf("decode CUE release genres: %v", err)
	}
	if title != "Cue Release" || albumArtist != "Cue Album Artist" || year != 2024 || !slices.Equal(genres, []string{"Ambient", "Electronic"}) || barcode != "0123456789012" {
		t.Fatalf("unexpected CUE release metadata: title=%q album_artist=%q year=%d genres=%q barcode=%q", title, albumArtist, year, genres, barcode)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_credits WHERE release_id=$1::uuid AND role='album_artist' AND name='Cue Album Artist'`, 1, releaseID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid AND source_kind='cue_virtual'`, 2, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(DISTINCT position) FROM tracks WHERE source_root_id=$1::uuid AND position IN (1,2)`, 2, root.ID)
	for _, field := range []struct {
		name   string
		source string
		count  int
	}{
		{name: "album", source: "cue_sheet", count: 2},
		{name: "album_artist", source: "cue_sheet", count: 2},
		{name: "year", source: "cue_sheet", count: 2},
		{name: "genre", source: "cue_sheet", count: 2},
		{name: "barcode", source: "cue_sheet", count: 2},
		{name: "isrc", source: "cue_track", count: 2},
	} {
		assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM track_observations observations JOIN tracks ON tracks.id=observations.track_id WHERE tracks.source_root_id=$1::uuid AND observations.field_name=$2 AND observations.source_kind=$3 AND NOT observations.inferred`, field.count, root.ID, field.name, field.source)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM track_observations observations JOIN tracks ON tracks.id=observations.track_id WHERE tracks.source_root_id=$1::uuid AND observations.field_name='genre' AND observations.value='Ambient; Electronic'`, 2, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM scan_observations WHERE scan_run_id=$1::uuid`, 0, scanID)
}

func TestPostgreSQLScanFieldCueCatalogOnPhysicalTrack(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cue-catalog-physical")
	cases := []struct {
		dir, catalog, barcode, number string
	}{
		{"Valid", "0123456789012", "0123456789012", ""},
		{"Zero", "0000000000000", "", ""},
		{"Invalid", "0123456789013", "", "0123456789013"},
	}
	for i, tc := range cases {
		writeScanFixtureFile(t, root, tc.dir+"/one.flac", taggedTrack(t, byte(i+1), 0, tc.dir))
		writeScanFixtureFile(t, root, tc.dir+"/one.cue", []byte(fmt.Sprintf(
			"TITLE %q\nPERFORMER \"Artist\"\nCATALOG %s\nFILE \"one.flac\" FLAC\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n",
			tc.dir, tc.catalog)))
	}
	scanFixtureRoot(t, f, root)
	releases := releaseIDsByTitle(t, f, root.ID)
	for _, tc := range cases {
		t.Run(tc.dir, func(t *testing.T) {
			id := releases[tc.dir]
			if id == "" {
				t.Fatalf("没有扫描出专辑 %q", tc.dir)
			}
			var barcode, number string
			err := f.database.QueryRow(`SELECT COALESCE(barcode,''),COALESCE(catalog_number,'') FROM releases WHERE id=$1`, id).Scan(&barcode, &number)
			if err != nil {
				t.Fatal(err)
			}
			if barcode != tc.barcode || number != tc.number {
				t.Errorf("条码、编号 = %q、%q，期望 %q、%q", barcode, number, tc.barcode, tc.number)
			}
			assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path=$2 AND source_kind<>'cue_virtual'`,
				1, root.ID, tc.dir+"/one.flac")
		})
	}
}

func TestPostgreSQLScanCueWindows1252FileReference(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cue-windows-1252")
	const file = "Album/You Can’t.flac"
	const title = "You Can’t Stop Me Loving You"
	writeScanFixtureFile(t, root, file, parsertest.FLACStream())
	writeScanFixtureFile(t, root, "Album/album.cue", []byte(
		"TITLE \"Album\"\nPERFORMER \"Artist\"\nFILE \"You Can\x92t.wav\" WAVE\n"+
			"TRACK 01 AUDIO\nTITLE \"You Can\x92t Stop Me Loving You\"\nINDEX 01 00:00:00\n"+
			"TRACK 02 AUDIO\nTITLE \"Second\"\nINDEX 01 00:01:00\n"))
	scanFixtureRoot(t, f, root)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND source_kind='cue_virtual'
		AND cue_parent_relative_path=$2 AND position=1 AND title=$3`, 1, root.ID, file, title)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND source_kind='cue_virtual'
		AND cue_parent_relative_path=$2`, 2, root.ID, file)
}

func TestPostgreSQLScanCuePerDiscBarcodesReachRecognition(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cue-per-disc-barcodes")
	const album = "Synthetic Box"
	want := []string{"0123456789012", "0123456789029", "0123456789036"}
	for i, barcode := range want {
		disc := i + 1
		dir := fmt.Sprintf("Box/CD%d", disc)
		writeScanFixtureFile(t, root, dir+"/image.flac", taggedTrack(t, byte(disc), disc, album))
		writeScanFixtureFile(t, root, dir+"/album.cue", []byte(fmt.Sprintf(
			"TITLE %q\nPERFORMER \"Artist\"\nCATALOG %s\nFILE \"image.flac\" FLAC\n"+
				"TRACK 01 AUDIO\nTITLE \"First\"\nINDEX 01 00:00:00\n"+
				"TRACK 02 AUDIO\nTITLE \"Second\"\nINDEX 01 00:01:00\n", album, barcode)))
	}
	scanFixtureRoot(t, f, root)
	release := releaseIDsByTitle(t, f, root.ID)[album]
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE id=$1 AND COALESCE(barcode,'')=''`, 1, release)
	assertDatabaseCount(t, f, `SELECT count(*) FROM media WHERE release_id=$1`, 3, release)
	assertDatabaseCount(t, f, `SELECT count(*) FROM release_field_decisions WHERE release_id=$1 AND field_key='barcode'
		AND action='auto_apply' AND COALESCE(reason,'')=''`, 1, release)
	evidence, err := catalog.LoadCurationEvidence(t.Context(), f.database, []string{release})
	if err != nil {
		t.Fatal(err)
	}
	got := evidence[release].SearchBarcodes()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("条码显示平票时，识别输入 = %v，期望全部逐碟条码 %v", got, want)
	}
}

func TestPostgreSQLScanRootAlignsCrossDirectoryCueParent(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "cross-directory-cue")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	mediaDirectory := filepath.Join(root.Path, "media")
	sheetDirectory := filepath.Join(root.Path, "sheets")
	for _, directory := range []string{mediaDirectory, sheetDirectory} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatalf("create CUE fixture directory: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(mediaDirectory, "image.flac"), parsertest.FLACWithComments(t, []string{"TITLE=Image", "ARTIST=Artist", "ALBUM=Release"}), 0o644); err != nil {
		t.Fatalf("write CUE parent fixture: %v", err)
	}
	content := strings.Join([]string{
		`TITLE "Release"`,
		`PERFORMER "Artist"`,
		`FILE "../media/image.flac" FLAC`,
		`  TRACK 01 AUDIO`,
		`    TITLE "First"`,
		`    INDEX 01 00:00:00`,
		`  TRACK 02 AUDIO`,
		`    TITLE "Second"`,
		`    INDEX 01 00:01:00`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(sheetDirectory, "album.cue"), []byte(content), 0o644); err != nil {
		t.Fatalf("write cross-directory CUE fixture: %v", err)
	}

	if err := application.scanRoot(context.Background(), fixture.database, scanID, root); err != nil {
		t.Fatalf("scan cross-directory CUE fixture: %v", err)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid AND source_kind='cue_virtual' AND cue_parent_relative_path='media/image.flac'`, 2, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid AND relative_path='media/image.flac'`, 0, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM scan_observations WHERE scan_run_id=$1::uuid`, 0, scanID)
}

func TestPostgreSQLCueStagingAlignsParentAndPersistsVirtualIdentity(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "cue-staging")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	physical := ingest.SourceObservation{RelativePath: "image.flac", Title: "Image", Artist: "Artist", TrackNumber: 1, DiscNumber: 1, SourceKind: "physical"}
	virtual := ingest.SourceObservation{RelativePath: "album.cue#track-1@image.flac#index-0", Title: "Cue Track", Album: "Cue Album", AlbumArtist: "Cue Artist", Artist: "Cue Artist", TrackNumber: 1, DiscNumber: 1, SourceKind: "cue_virtual", CueSheetPath: "album.cue", CueParentRelativePath: "image.flac", CueReferencedFile: "image.flac", CueIndexFrames: 0, CueIndexPresent: true, CueEndFrames: 750, CueEndPresent: true, CueISRC: "TEST00000001", DurationSeconds: 10, Codec: "flac", BitDepth: 16, SampleRate: 44100, Channels: 2}
	secondVirtual := virtual
	secondVirtual.RelativePath = "album.cue#track-2@image.flac#index-750"
	secondVirtual.Title = "Cue Track 2"
	secondVirtual.TrackNumber = 2
	secondVirtual.CueIndexFrames = 750
	secondVirtual.CueEndFrames = 1500
	secondVirtual.CueISRC = "TEST00000002"
	for _, observation := range []ingest.SourceObservation{physical, virtual, secondVirtual} {
		if err := stageObservation(context.Background(), fixture.database, scanID, root.ID, observation); err != nil {
			t.Fatalf("stage observation: %v", err)
		}
	}
	if err := ingest.AlignCueStagingScopes(context.Background(), fixture.database, scanID, root.ID); err != nil {
		t.Fatalf("align CUE scope: %v", err)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(DISTINCT organization_scope) FROM scan_observations WHERE scan_run_id=$1::uuid`, 1, scanID)
	planStagedObservations(t, fixture, scanID, root)
	if err := application.persistStagedCandidates(context.Background(), fixture.database, scanID, root, &incrementalStats{}); err != nil {
		t.Fatalf("persist CUE candidate: %v", err)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid`, 2, root.ID)
	var kind, identity, sheet, parent, isrc string
	var indexFrames, endFrames, bitDepth int
	if err := fixture.database.QueryRow(`SELECT source_kind,source_identity,cue_sheet_path,cue_parent_relative_path,cue_index_frames,cue_end_frames,cue_isrc,bit_depth FROM tracks WHERE source_root_id=$1::uuid AND position=1`, root.ID).Scan(&kind, &identity, &sheet, &parent, &indexFrames, &endFrames, &isrc, &bitDepth); err != nil {
		t.Fatalf("read CUE track: %v", err)
	}
	if kind != "cue_virtual" || identity != ingest.SourceIdentityForObservation(root.ID, virtual) || sheet != "album.cue" || parent != "image.flac" || indexFrames != 0 || endFrames != 750 || isrc != "TEST00000001" || bitDepth != 16 {
		t.Fatalf("unexpected CUE facts: kind=%q identity=%q sheet=%q parent=%q index=%d end=%d isrc=%q bitDepth=%d", kind, identity, sheet, parent, indexFrames, endFrames, isrc, bitDepth)
	}
	var refs string
	if err := fixture.database.QueryRow(`SELECT source_refs::text FROM release_grouping_evidence evidence JOIN releases ON releases.id=evidence.release_id WHERE releases.source_root_id=$1::uuid`, root.ID).Scan(&refs); err != nil {
		t.Fatalf("read grouping refs: %v", err)
	}
	if !strings.Contains(refs, "image.flac") || !strings.Contains(refs, "album.cue") {
		t.Fatalf("CUE/parent evidence was not retained: %s", refs)
	}
}

func TestPostgreSQLArtworkLinkFailureRemovesNewManagedFile(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "artwork-link-failure")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	if _, err := fixture.database.Exec(`CREATE FUNCTION reject_release_artwork() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test rejection'; END $$; CREATE TRIGGER reject_release_artwork BEFORE INSERT ON release_artworks FOR EACH ROW EXECUTE FUNCTION reject_release_artwork()`); err != nil {
		t.Fatalf("install artwork rejection trigger: %v", err)
	}
	observation := ingest.SourceObservation{RelativePath: "Album/01.flac", Directory: "Album", Title: "Track", Album: "Release", Artist: "Artist", TrackNumber: 1, DiscNumber: 1, SourceKind: "flac_vorbis_comment", Artwork: minimalPNGArtwork(), ArtworkMIME: "image/png"}
	if err := persistTestObservations(context.Background(), application, fixture, scanID, root, observation); err == nil {
		t.Fatal("artwork link failure unexpectedly succeeded")
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM releases WHERE source_root_id=$1::uuid`, 1, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM tracks WHERE source_root_id=$1::uuid`, 1, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_artworks`, 0)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND kind='artwork_failure' AND relative_path='Album'`, 1, scanID)
	entries, err := os.ReadDir(filepath.Join(application.dataDirectory, "artwork"))
	if err != nil {
		t.Fatalf("read managed artwork directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("artwork link failure left %d managed files", len(entries))
	}
}

func TestPostgreSQLManagedArtworkIsRevalidatedAndCleanupErrorsPropagate(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "artwork-revalidation")
	application := scannerTestApplication(fixture)
	scanID := insertRunningScan(t, fixture)
	artwork := minimalPNGArtwork()
	observation := ingest.SourceObservation{RelativePath: "Album/01.flac", Directory: "Album", Title: "Track", Album: "Release", Artist: "Artist", TrackNumber: 1, DiscNumber: 1, SourceKind: "flac_vorbis_comment", Artwork: artwork, ArtworkMIME: "image/png"}
	if err := persistTestObservations(context.Background(), application, fixture, scanID, root, observation); err != nil {
		t.Fatalf("persist initial artwork: %v", err)
	}
	var releaseID, originalKey string
	if err := fixture.database.QueryRow(`SELECT releases.id::text,release_artworks.storage_key FROM releases JOIN release_artworks ON release_artworks.release_id=releases.id WHERE releases.source_root_id=$1::uuid`, root.ID).Scan(&releaseID, &originalKey); err != nil {
		t.Fatalf("read initial artwork link: %v", err)
	}
	originalPath := filepath.Join(application.dataDirectory, "artwork", originalKey)
	if err := os.WriteFile(originalPath, []byte("corrupt"), 0o640); err != nil {
		t.Fatalf("corrupt managed artwork: %v", err)
	}
	if err := persistTestObservations(context.Background(), application, fixture, scanID, root, observation); err != nil {
		t.Fatalf("repair managed artwork: %v", err)
	}
	repaired, err := os.ReadFile(originalPath)
	if err != nil || !bytes.Equal(repaired, artwork) {
		t.Fatalf("managed artwork was not repaired: bytes=%x err=%v", repaired, err)
	}

	if err := os.Remove(originalPath); err != nil {
		t.Fatalf("remove original artwork: %v", err)
	}
	if err := os.Mkdir(originalPath, 0o750); err != nil {
		t.Fatalf("replace original artwork with directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(originalPath, "blocker"), []byte("x"), 0o640); err != nil {
		t.Fatalf("make artwork cleanup fail: %v", err)
	}
	replacement := append(append([]byte(nil), artwork...), 0)
	observation.Artwork = replacement
	if err := persistTestObservations(context.Background(), application, fixture, scanID, root, observation); err == nil || !strings.Contains(err.Error(), "remove replaced artwork") {
		t.Fatalf("old artwork cleanup error was discarded: %v", err)
	}
}

func TestPostgreSQLOrganizationMigrationConsolidatesLegacyCurrentRows(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "legacy-consolidation")
	scanID := insertRunningScan(t, fixture)
	groupID, releaseID := uuid.New(), uuid.New()
	firstMedium, secondMedium := uuid.New(), uuid.New()
	for _, statement := range []string{"DROP INDEX media_release_position_uq", "DROP INDEX release_grouping_evidence_current_uq"} {
		if _, err := fixture.database.Exec(statement); err != nil {
			t.Fatalf("drop current index: %v", err)
		}
	}
	if _, err := fixture.database.Exec(`INSERT INTO release_groups(id) VALUES($1::uuid)`, groupID); err != nil {
		t.Fatalf("insert legacy group: %v", err)
	}
	legacyAnchor := root.ID + ":v1:loose_album::Legacy|Artist"
	if _, err := fixture.database.Exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind) VALUES($1::uuid,$2::uuid,'Legacy','Artist',$3::uuid,'',$4,'loose_album')`, releaseID, groupID, root.ID, legacyAnchor); err != nil {
		t.Fatalf("insert legacy release: %v", err)
	}
	if _, err := fixture.database.Exec(`INSERT INTO media(id,release_id,position) VALUES($1::uuid,$3::uuid,1),($2::uuid,$3::uuid,1)`, firstMedium, secondMedium, releaseID); err != nil {
		t.Fatalf("insert duplicate media: %v", err)
	}
	if _, err := fixture.database.Exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at) VALUES
		($1::uuid,$2::uuid,1,'One','Artist',1,$3::uuid,'Legacy/one.flac','present',NOW()),
		($4::uuid,$5::uuid,2,'Two','Artist',1,$3::uuid,'Legacy/two.flac','present',NOW())`, uuid.New(), firstMedium, root.ID, uuid.New(), secondMedium); err != nil {
		t.Fatalf("insert legacy tracks: %v", err)
	}
	if _, err := fixture.database.Exec(`INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs,reason,scan_run_id,observed_at) VALUES
		($1::uuid,'legacy','old','[]','old',$2::uuid,NOW()-INTERVAL '1 minute'),
		($1::uuid,'legacy','new','[]','new',$2::uuid,NOW())`, releaseID, scanID); err != nil {
		t.Fatalf("insert duplicate evidence: %v", err)
	}
	migrationSQL := embeddedMigrationSQL(t, 11)
	if _, err := fixture.database.Exec(migrationSQL); err != nil {
		t.Fatalf("reapply organization migration to legacy rows: %v", err)
	}
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM media WHERE release_id=$1::uuid AND position=1`, 1, releaseID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(DISTINCT medium_id) FROM tracks WHERE source_root_id=$1::uuid`, 1, root.ID)
	assertDatabaseCount(t, fixture, `SELECT COUNT(*) FROM release_grouping_evidence WHERE release_id=$1::uuid`, 1, releaseID)
	var migratedAnchor string
	if err := fixture.database.QueryRow(`SELECT candidate_anchor FROM releases WHERE id=$1::uuid`, releaseID).Scan(&migratedAnchor); err != nil {
		t.Fatalf("read migrated anchor: %v", err)
	}
	expectedAnchor := ingest.CandidateIdentity(root.ID, ingest.CandidateAnchor{Kind: ingest.CandidateLooseAlbum, Partition: "source:Legacy/one.flac"})
	if migratedAnchor != expectedAnchor {
		t.Fatalf("legacy anchor = %q, want %q", migratedAnchor, expectedAnchor)
	}
	var ruleID string
	if err := fixture.database.QueryRow(`SELECT rule_id FROM release_grouping_evidence WHERE release_id=$1::uuid`, releaseID).Scan(&ruleID); err != nil || ruleID != "new" {
		t.Fatalf("latest grouping evidence was not retained: rule=%q err=%v", ruleID, err)
	}
}

func TestPostgreSQLOrganizationMigrationLeavesConflictingLegacyAnchors(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "legacy-anchor-conflict")
	firstGroup, secondGroup := uuid.New(), uuid.New()
	firstRelease, secondRelease := uuid.New(), uuid.New()
	if _, err := fixture.database.Exec(`INSERT INTO release_groups(id) VALUES($1::uuid),($2::uuid)`, firstGroup, secondGroup); err != nil {
		t.Fatalf("insert legacy groups: %v", err)
	}
	firstAnchor := root.ID + ":v1:ordinary_directory:Album:First|Artist"
	secondAnchor := root.ID + ":v1:ordinary_directory:Album:Second|Artist"
	if _, err := fixture.database.Exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind) VALUES
		($1::uuid,$2::uuid,'First','Artist',$3::uuid,'Album',$4,'ordinary_directory'),
		($5::uuid,$6::uuid,'Second','Artist',$3::uuid,'Album',$7,'ordinary_directory')`, firstRelease, firstGroup, root.ID, firstAnchor, secondRelease, secondGroup, secondAnchor); err != nil {
		t.Fatalf("insert conflicting legacy releases: %v", err)
	}

	migrationSQL := embeddedMigrationSQL(t, 11)
	if _, err := fixture.database.Exec(migrationSQL); err != nil {
		t.Fatalf("reapply organization migration with conflicting legacy anchors: %v", err)
	}

	for releaseID, wantAnchor := range map[string]string{firstRelease: firstAnchor, secondRelease: secondAnchor} {
		var gotAnchor string
		if err := fixture.database.QueryRow(`SELECT candidate_anchor FROM releases WHERE id=$1::uuid`, releaseID).Scan(&gotAnchor); err != nil {
			t.Fatalf("read retained legacy anchor: %v", err)
		}
		if gotAnchor != wantAnchor {
			t.Fatalf("conflicting legacy anchor = %q, want %q", gotAnchor, wantAnchor)
		}
	}
}

func insertScannerRoot(t *testing.T, fixture *libraryFixture, name string) registeredRoot {
	t.Helper()
	root := registeredRoot{ID: uuid.New(), Path: filepath.Join(fixture.allowedRoot, name)}
	if err := os.MkdirAll(root.Path, 0o755); err != nil {
		t.Fatalf("create root: %v", err)
	}
	if _, err := fixture.database.Exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1::uuid,$2,'active',1)`, root.ID, root.Path); err != nil {
		t.Fatalf("insert root: %v", err)
	}
	return root
}

func insertRunningScan(t *testing.T, fixture *libraryFixture) string {
	t.Helper()
	id := uuid.New()
	if _, err := fixture.database.Exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1::uuid,'running',NOW())`, id); err != nil {
		t.Fatalf("insert scan: %v", err)
	}
	return id
}

func readTrackIDs(t *testing.T, fixture *libraryFixture, rootID string) []string {
	t.Helper()
	rows, err := fixture.database.Query(`SELECT id::text FROM tracks WHERE source_root_id=$1::uuid ORDER BY relative_path`, rootID)
	if err != nil {
		t.Fatalf("query track ids: %v", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan track id: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate track ids: %v", err)
	}
	return ids
}

func assertDatabaseCount(t *testing.T, fixture *libraryFixture, query string, expected int, args ...any) {
	t.Helper()
	var count int
	if err := fixture.database.QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("query count: %v", err)
	}
	if count != expected {
		t.Fatalf("count = %d, want %d for %s", count, expected, query)
	}
}

func minimalPNGArtwork() []byte {
	return []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1}
}

// embeddedMigrationSQL 读取嵌入迁移中指定版本的原始 SQL，用于在旧数据上重放某次数据升级。
func embeddedMigrationSQL(t *testing.T, version int) string {
	t.Helper()
	entries, err := fs.ReadDir(migrations.Files, ".")
	if err != nil {
		t.Fatalf("list embedded migrations: %v", err)
	}
	prefix := fmt.Sprintf("%04d_", version)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			data, err := fs.ReadFile(migrations.Files, entry.Name())
			if err != nil {
				t.Fatalf("read embedded migration %s: %v", entry.Name(), err)
			}
			return string(data)
		}
	}
	t.Fatalf("embedded migration %d not found", version)
	return ""
}

func scannerTestApplication(fixture *libraryFixture) *Service {
	service := NewService(context.Background(), fixture.database, filepath.Join(fixture.allowedRoot, "data"), slog.New(slog.NewTextHandler(io.Discard, nil))).
		WithWriteQuietPeriod(0)
	if fixture.lifecycle != nil {
		service.WithGovernance(governance.NewStore(fixture.database).WithLifecycle(fixture.lifecycle))
	}
	return service
}
