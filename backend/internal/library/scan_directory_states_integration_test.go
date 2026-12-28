package library

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// forgetDirectoryStates 清掉根的目录签名，下一轮增量扫描完整遍历，经过解析缓存与候选跳过。
// 用于直接改库模拟升版，或专门检验缓存命中、候选跳过的用例；真实升版会改变版本摘要，效果相同。
func forgetDirectoryStates(t *testing.T, f *libraryFixture, rootID string) {
	t.Helper()
	if _, err := f.database.Exec("DELETE FROM library_directory_states WHERE root_id=$1::uuid", rootID); err != nil {
		t.Fatal(err)
	}
}

// 暂存表在扫描退出前清空，用触发器记录真实写入，避免把已清空误判为从未暂存。
func auditDirectoryStaging(t *testing.T, f *libraryFixture) {
	t.Helper()
	directoryExec(t, f, `CREATE TABLE test_directory_staging (scan_id uuid, root_id uuid, path text);
		CREATE FUNCTION test_audit_directory_staging() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO test_directory_staging VALUES (NEW.scan_run_id, NEW.root_id, NEW.relative_path);
			RETURN NEW;
		END $$;
		CREATE TRIGGER test_audit_directory_staging AFTER INSERT ON scan_observations
			FOR EACH ROW EXECUTE FUNCTION test_audit_directory_staging()`)
}

func requireDirectoryPruningPaths(t *testing.T, f *libraryFixture, scanID string, root registeredRoot, want ...string) {
	t.Helper()
	rows, err := f.database.Query(`SELECT path FROM test_directory_staging
		WHERE scan_id=$1 AND root_id=$2 ORDER BY path`, scanID, root.ID)
	directoryOK(t, err)
	got, err := readScanDirectories(rows)
	directoryOK(t, err)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("扫描 %s 的根 %s 暂存路径 = %q，期望 %q", scanID, root.Path, got, want)
	}
}

func requireDirectorySignatures(t *testing.T, f *libraryFixture, root registeredRoot, scanID string, want ...string) {
	t.Helper()
	runs := directorySignatureRuns(t, f, root)
	for dir, run := range runs {
		if scanID != "" && run != scanID {
			t.Errorf("目录 %q 的签名扫描 = %s，期望 %s", dir, run, scanID)
		}
	}
	got := slices.Sorted(maps.Keys(runs))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("有效签名目录 = %q，期望 %q", got, want)
	}
}

func requireDirectorySignatureRuns(t *testing.T, f *libraryFixture, root registeredRoot, want map[string]string) {
	t.Helper()
	if got := directorySignatureRuns(t, f, root); !maps.Equal(got, want) {
		t.Fatalf("有效目录签名及扫描 = %v，期望 %v", got, want)
	}
}

func directorySignatureRuns(t *testing.T, f *libraryFixture, root registeredRoot) map[string]string {
	t.Helper()
	runs := make(map[string]string)
	// 撤下签名的行留着观察时间，编号为全零；其他没有签名的行才是扫描遗留的占位。
	rows, err := f.database.Query(`SELECT directory, signature IS NOT NULL, scan_run_id::text
		FROM library_directory_states WHERE root_id=$1
		AND NOT (signature IS NULL AND scan_run_id='00000000-0000-0000-0000-000000000000')`, root.ID)
	directoryOK(t, err)
	defer rows.Close()
	for rows.Next() {
		var dir, run string
		var complete bool
		directoryOK(t, rows.Scan(&dir, &complete, &run))
		if !complete {
			t.Errorf("目录 %q 仍为扫描 %s 的签名占位", dir, run)
		}
		runs[dir] = run
	}
	directoryOK(t, rows.Err())
	return runs
}

func scanDirectoryMode(t *testing.T, s *Service, mode string) Scan {
	t.Helper()
	return waitDirectoryScan(t, s, startDirectoryScan(t, s, StartOptions{Mode: mode}), "succeeded")
}

func directoryStateTrack(t *testing.T, root registeredRoot, dir, title string, seed byte) string {
	t.Helper()
	path := filepath.Join(dir, "01.flac")
	writeAudio(t, root, path, audioFile{seed: seed, title: title, album: dir, track: 1})
	return path
}

func updateDirectoryStateTrack(t *testing.T, root registeredRoot, dir, title string, seed byte) {
	t.Helper()
	info, err := os.Stat(filepath.Join(root.Path, dir, "01.flac"))
	directoryOK(t, err)
	path := directoryStateTrack(t, root, dir, title, seed)
	setBorrowFullFileTime(t, root, path, info.ModTime().Add(time.Second))
}

func TestPostgreSQLDirectoryScanStatesFullAndUnchanged(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "stable")
	s, logs := newIncrementalTestService(t, f)
	auditDirectoryStaging(t, f)
	a := directoryStateTrack(t, root, "A", "First", 1)
	b := directoryStateTrack(t, root, "B", "Second", 2)
	directoryOK(t, os.Mkdir(filepath.Join(root.Path, "Empty"), 0o755))

	first := scanDirectoryMode(t, s, ScanModeFull)
	requireDirectorySignatures(t, f, root, first.ID, "", "A", "B", "Empty")
	requireDirectoryPruningPaths(t, f, first.ID, root, a, b)
	candidates := readIncrementalTestCandidateStates(t, f, root)
	before := presentTrackIDs(t, f, root.ID)
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE source_root_id=$1 AND NOT curation_confirmed`, 2, root.ID)
	directoryExec(t, f, `UPDATE releases SET curation_changed_at=now()-interval '60 seconds' WHERE source_root_id=$1`, root.ID)

	second, summary := runIncrementalTestScan(t, s, logs, root)
	if summary.CandidatesWritten != 0 || summary.CandidatesSkipped != 0 {
		t.Errorf("未变目录进入了候选保存阶段：%+v", summary)
	}
	requireDirectoryPruningPaths(t, f, second.ID, root)
	requireDirectorySignatures(t, f, root, first.ID, "", "A", "B", "Empty")
	if !maps.Equal(candidates, readIncrementalTestCandidateStates(t, f, root)) {
		t.Fatal("目录未变，候选保存状态却被重写")
	}
	for path, id := range before {
		requireTrackAt(t, presentTrackIDs(t, f, root.ID), path, id)
	}
	requireNoMissingTracks(t, f, root.ID)
	// 跳过的目录只在目录状态上记观察，曲目的有效观察时间仍要达到本轮，来源对账与确认都靠它。
	var observed, confirmed int
	directoryOK(t, f.database.QueryRow(`SELECT
		(SELECT count(*) FROM tracks t WHERE source_root_id=$1 AND `+ingest.TrackObservedAtSQL+` >= (SELECT started_at FROM scan_runs WHERE id=$2)),
		(SELECT count(*) FROM curation_stable_releases s JOIN releases r USING(id) WHERE r.source_root_id=$1)`,
		root.ID, second.ID).Scan(&observed, &confirmed))
	if observed != 2 {
		t.Errorf("有效观察时间达到本轮启动时间的曲目 = %d，期望 2", observed)
	}
	if confirmed != 2 {
		t.Errorf("未变目录中完成静默确认的发行 = %d，期望 2", confirmed)
	}
}

func TestPostgreSQLDirectoryScanStatesPublishSignatures(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "publish-signatures")
	service := scannerTestApplication(f)
	emptyHash := sha256.Sum256(nil)
	childHash := sha256.Sum256([]byte("dA\x00dB\x00dUnsigned\x00"))
	want := map[string]string{"": fmt.Sprintf("%x:%x", childHash, emptyHash)}
	for i, dir := range []string{"A", "B"} {
		path := directoryStateTrack(t, root, dir, dir, byte(i+1))
		modifiedAt := time.Unix(1700000000+int64(i), 0)
		info := setBorrowFullFileTime(t, root, path, modifiedAt)
		fileHash := sha256.Sum256([]byte(fmt.Sprintf("f01.flac\x00%d,%d\x00", info.Size(), modifiedAt.UnixNano())))
		want[dir] = fmt.Sprintf("%x:%x", emptyHash, fileHash)
	}
	unsigned := filepath.Join(root.Path, "Unsigned")
	directoryOK(t, os.Mkdir(unsigned, 0o755))
	// 音频链接使目录无法生成签名，正式扫描会记录失效链接并继续。
	directoryOK(t, os.Symlink("missing.flac", filepath.Join(unsigned, "broken.flac")))

	scan := scanDirectoryMode(t, service, ScanModeFull)
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1
		AND relative_path='Unsigned/broken.flac' AND kind='broken_or_escaped_link'`, 1, scan.ID)
	rows, err := f.database.QueryContext(t.Context(), `SELECT directory,signature,scan_run_id::text
		FROM library_directory_states WHERE root_id=$1`, root.ID)
	directoryOK(t, err)
	defer rows.Close()
	got := make(map[string]string)
	for rows.Next() {
		var dir, signature, runID string
		directoryOK(t, rows.Scan(&dir, &signature, &runID))
		if runID != scan.ID {
			t.Errorf("目录 %q 的签名扫描 = %s，期望 %s", dir, runID, scan.ID)
		}
		got[dir] = signature
	}
	directoryOK(t, rows.Err())
	if !maps.Equal(got, want) {
		t.Fatalf("发布的目录签名 = %v，期望 %v", got, want)
	}
}

func TestPostgreSQLDirectoryScanStatesTagChangesAndThreshold(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "threshold")
	s := scannerTestApplication(f)
	auditDirectoryStaging(t, f)
	a := directoryStateTrack(t, root, "A", "Old A", 1)
	b := directoryStateTrack(t, root, "B", "Old B", 2)
	c := directoryStateTrack(t, root, "C", "Old C", 3)
	scanDirectoryMode(t, s, ScanModeFull)
	aID := presentTrackIDs(t, f, root.ID)[a]
	updateDirectoryStateTrack(t, root, "A", "New A", 1)
	single := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, single.ID, root, a)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE id=$1 AND title='New A' AND source_status='present'`, 1, aID)

	// 根目录也有签名：A、B 变更，是 4 个目录中的 2 个。
	updateDirectoryStateTrack(t, root, "A", "Again A", 1)
	updateDirectoryStateTrack(t, root, "B", "New B", 2)
	half := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, half.ID, root, a, b)
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_directory_states WHERE root_id=$1 AND scan_run_id=$2`, 2, root.ID, half.ID)

	updateDirectoryStateTrack(t, root, "A", "Final A", 1)
	updateDirectoryStateTrack(t, root, "B", "Final B", 2)
	writeFixtureFile(t, root, "notes.txt", []byte("root metadata"))
	// A、B 与根目录发生变化，达到 3/4。未变的 C 只有走整根路径才会暂存。
	over := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, over.ID, root, a, b, c)
	requireDirectorySignatures(t, f, root, over.ID, "", "A", "B", "C")
	requireNoMissingTracks(t, f, root.ID)
}

func TestPostgreSQLDirectoryScanStatesMoveAndRemove(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "move-remove")
	s := scannerTestApplication(f)
	auditDirectoryStaging(t, f)
	from := directoryStateTrack(t, root, "From", "Moving", 1)
	deleted := directoryStateTrack(t, root, "Deleted", "Removed", 2)
	keep := directoryStateTrack(t, root, "Keep", "Keep", 3)
	for _, dir := range []string{"Empty1", "Empty2", "Empty3"} {
		directoryOK(t, os.Mkdir(filepath.Join(root.Path, dir), 0o755))
	}
	scanDirectoryMode(t, s, ScanModeFull)
	before := presentTrackIDs(t, f, root.ID)
	moveFixture(t, root, "From", "To")
	directoryOK(t, os.RemoveAll(filepath.Join(root.Path, "Deleted")))

	scan := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, scan.ID, root, "To/01.flac")
	after := presentTrackIDs(t, f, root.ID)
	requireTrackAt(t, after, "To/01.flac", before[from])
	requireTrackAt(t, after, keep, before[keep])
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE id=$1 AND source_status='missing'`, 1, before[deleted])
	requireDirectorySignatures(t, f, root, "", "", "Empty1", "Empty2", "Empty3", "Keep", "To")
}

func TestPostgreSQLDirectoryScanStatesDiscAndArtworkDependencies(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "disc-artwork")
	s := scannerTestApplication(f)
	auditDirectoryStaging(t, f)
	const a, b, cover = "Album/CD1/01.flac", "Album/CD2/01.flac", "Album/Scans/cover.png"
	writeScanFixtureFile(t, root, a, taggedTrack(t, 1, 1, "Release"))
	writeScanFixtureFile(t, root, b, taggedTrack(t, 2, 2, "Release"))
	writeScanFixtureFile(t, root, cover, pngArtworkOfWidth(3))
	directoryStateTrack(t, root, "Other", "Keep", 3)
	scanDirectoryMode(t, s, ScanModeFull)
	tracks := presentTrackIDs(t, f, root.ID)
	releases := releaseIDsByTitle(t, f, root.ID)
	releaseID := releases["Release"]
	assertArtworks(t, f, root, "folder:image/png:3")

	info, err := os.Stat(filepath.Join(root.Path, b))
	directoryOK(t, err)
	writeFixtureFile(t, root, b, parsertest.FLACWithAudio(t, [16]byte{2}, []byte{2},
		"TITLE=Changed Disc", "ARTIST=Artist", "ALBUM=Release", "TRACKNUMBER=1", "DISCNUMBER=2"))
	setBorrowFullFileTime(t, root, b, info.ModTime().Add(time.Second))
	scan := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, scan.ID, root, a, b)
	for path, id := range tracks {
		requireTrackAt(t, presentTrackIDs(t, f, root.ID), path, id)
	}
	requireSameReleases(t, releases, releaseIDsByTitle(t, f, root.ID))
	assertDatabaseCount(t, f, `SELECT count(*) FROM media WHERE release_id=$1 AND position IN (1,2)`, 2, releaseID)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE t.id=$1 AND m.release_id=$2 AND m.position=2 AND t.title='Changed Disc'`, 1, tracks[b], releaseID)

	info, err = os.Stat(filepath.Join(root.Path, cover))
	directoryOK(t, err)
	writeScanFixtureFile(t, root, cover, pngArtworkOfWidth(7))
	setBorrowFullFileTime(t, root, cover, info.ModTime().Add(time.Second))
	scan = scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, scan.ID, root, a, b)
	assertArtworks(t, f, root, "folder:image/png:7")
	requireSameReleases(t, releases, releaseIDsByTitle(t, f, root.ID))
	requireNoMissingTracks(t, f, root.ID)
}

func TestPostgreSQLDirectoryScanStatesNewCrossDirectoryCue(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "new-cue")
	s := scannerTestApplication(f)
	auditDirectoryStaging(t, f)
	const parent = "media/image.flac"
	writeFixtureFile(t, root, parent, parsertest.FLACWithComments(t, []string{"TITLE=Image", "ARTIST=Artist", "ALBUM=Cue Album"}))
	directoryOK(t, os.Mkdir(filepath.Join(root.Path, "sheets"), 0o755))
	keep := directoryStateTrack(t, root, "Other", "Keep", 3)
	scanDirectoryMode(t, s, ScanModeFull)
	keepID := presentTrackIDs(t, f, root.ID)[keep]

	writeFixtureFile(t, root, "sheets/album.cue", []byte(`TITLE "Cue Album"
PERFORMER "Artist"
FILE "../media/image.flac" FLAC
  TRACK 01 AUDIO
    TITLE "First"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "Second"
    INDEX 01 00:01:00
`))
	scan := scanDirectoryMode(t, s, ScanModeIncremental)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND source_status='present'
		AND cue_sheet_path='sheets/album.cue' AND cue_parent_relative_path=$2 AND source_kind='cue_virtual'
		AND ((position=1 AND title='First') OR (position=2 AND title='Second'))`, 2, root.ID, parent)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND source_status='present' AND relative_path=$2`, 0, root.ID, parent)
	assertDatabaseCount(t, f, `SELECT count(*) FROM test_directory_staging WHERE scan_id=$1 AND root_id=$2 AND path=$3`, 0, scan.ID, root.ID, keep)
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_directory_states WHERE scan_run_id=$1 AND root_id=$2
		AND directory IN ('media','sheets') AND signature IS NOT NULL`, 2, scan.ID, root.ID)
	requireTrackAt(t, presentTrackIDs(t, f, root.ID), keep, keepID)
}

func TestPostgreSQLDirectoryScanStatesQuietPeriod(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "quiet")
	s := scannerTestApplication(f).WithWriteQuietPeriod(time.Hour)
	auditDirectoryStaging(t, f)
	path := directoryStateTrack(t, root, "A", "Before", 1)
	now := time.Now()
	setBorrowFullFileTime(t, root, path, now.Add(-2*time.Hour))
	scanDirectoryMode(t, s, ScanModeFull)
	id := presentTrackIDs(t, f, root.ID)[path]
	directoryStateTrack(t, root, "A", "After", 1)
	setBorrowFullFileTime(t, root, path, now)
	waiting := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, waiting.ID, root)
	requireDirectorySignatures(t, f, root, "", "")
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE id=$1 AND title='Before' AND source_status='present'`, 1, id)
	if report := incrementalTestReport(t, s, waiting.ID); report.Files.WaitingForWrite != 1 {
		t.Fatalf("静默期报告 = %+v", report.Files)
	}

	// 不改文件的大小与修改时间，排除持续变化触发重扫的可能。
	s.WithWriteQuietPeriod(0)
	ready := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, ready.ID, root, path)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE id=$1 AND title='After' AND source_status='present'`, 1, id)
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_directory_states WHERE root_id=$1 AND directory='A'
		AND scan_run_id=$2 AND signature IS NOT NULL`, 1, root.ID, ready.ID)
}

func TestPostgreSQLDirectoryScanStatesMixedRootsAndRecovery(t *testing.T) {
	f := newLibraryFixture(t)
	auditDirectoryStaging(t, f)
	full := insertScannerRoot(t, f, "a-full")
	partial := insertScannerRoot(t, f, "b-partial")
	s := scannerTestApplication(f)
	a := directoryStateTrack(t, full, "A", "Full A", 1)
	b := directoryStateTrack(t, full, "B", "Full B", 2)
	gone := directoryStateTrack(t, full, "Gone", "Gone", 5)
	c := directoryStateTrack(t, partial, "C", "Scoped C", 3)
	d := directoryStateTrack(t, partial, "D", "Scoped D", 4)
	scanDirectoryMode(t, s, ScanModeFull)
	fullIDs, scopedIDs := presentTrackIDs(t, f, full.ID), presentTrackIDs(t, f, partial.ID)
	updateDirectoryStateTrack(t, full, "A", "Changed A", 1)
	directoryOK(t, os.RemoveAll(filepath.Join(full.Path, "Gone")))
	directoryExec(t, f, `UPDATE library_directory_states SET versions_digest='old version' WHERE root_id=$1`, full.ID)
	updateDirectoryStateTrack(t, partial, "C", "Changed C", 3)
	mixed := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, mixed.ID, full, a, b)
	requireDirectoryPruningPaths(t, f, mixed.ID, partial, c)
	requireDirectorySignatures(t, f, full, mixed.ID, "", "A", "B")
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_directory_states WHERE root_id=$1 AND scan_run_id=$2 AND directory='C'`, 1, partial.ID, mixed.ID)
	requireTrackAt(t, presentTrackIDs(t, f, partial.ID), d, scopedIDs[d])

	// 在最终发布签名时报错，确认失败的事务没有留下可供下轮复用的签名。
	updateDirectoryStateTrack(t, full, "A", "Recovered A", 1)
	directoryExec(t, f, `CREATE FUNCTION test_interrupt_directory_publish() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'intentionally interrupted directory publish'; END $$;
		CREATE TRIGGER test_interrupt_directory_publish BEFORE UPDATE ON library_directory_states
			FOR EACH ROW WHEN (NEW.signature IS NOT NULL) EXECUTE FUNCTION test_interrupt_directory_publish()`)
	failedID := startDirectoryScan(t, s, StartOptions{Mode: ScanModeIncremental})
	waitDirectoryScan(t, s, failedID, "incomplete")
	requireDirectoryPruningPaths(t, f, failedID, full, a)
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_directory_states WHERE scan_run_id=$1 AND signature IS NOT NULL`, 0, failedID)
	directoryExec(t, f, `DROP TRIGGER test_interrupt_directory_publish ON library_directory_states`)

	retry := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, retry.ID, full, a)
	requireDirectoryPruningPaths(t, f, retry.ID, partial)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE id=$1 AND title='Recovered A' AND source_status='present'`, 1, fullIDs[a])
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE id=$1 AND source_status='missing'`, 1, fullIDs[gone])
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND source_status='present'`, 2, full.ID)
	requireNoMissingTracks(t, f, partial.ID)
}

func TestPostgreSQLDirectoryScanStatesExclusions(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "exclusions")
	other := insertScannerRoot(t, f, "unaffected")
	s := scannerTestApplication(f)
	auditDirectoryStaging(t, f)
	a := directoryStateTrack(t, root, "Include", "Include", 1)
	b := directoryStateTrack(t, root, "Exclude", "Exclude", 2)
	directoryStateTrack(t, other, "Other", "Other", 3)
	for _, dir := range []string{"Empty1", "Empty2"} {
		directoryOK(t, os.Mkdir(filepath.Join(root.Path, dir), 0o755))
	}
	first := scanDirectoryMode(t, s, ScanModeFull)
	actor := uuid.New()
	directoryExec(t, f, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'scan-admin','synthetic','admin')`, actor)
	change := func() RootOperation {
		return RootOperation{ActorID: actor, IdempotencyKey: uuid.New(), RequestID: "directory-state-exclusion"}
	}
	_, err := s.AddExclusion(t.Context(), change(), root.ID, filepath.Join(root.Path, "Exclude"), nil)
	directoryOK(t, err)
	requireDirectorySignatures(t, f, root, first.ID, "", "Empty1", "Empty2", "Exclude", "Include")
	requireDirectorySignatures(t, f, other, first.ID, "", "Other")
	// 忽略变化只影响根的子目录摘要和 Exclude，低于整根重扫阈值。
	// 未变化的 Include 也进入暂存，证明忽略设置的版本摘要触发了整根重扫。
	included := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, included.ID, root, a)
	requireDirectoryPruningPaths(t, f, included.ID, other)
	requireDirectorySignatures(t, f, root, included.ID, "", "Empty1", "Empty2", "Include")

	_, err = s.RemoveExclusion(t.Context(), change(), root.ID, "Exclude")
	directoryOK(t, err)
	requireDirectorySignatures(t, f, root, included.ID, "", "Empty1", "Empty2", "Include")
	unexcluded := scanDirectoryMode(t, s, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f, unexcluded.ID, root, a, b)
	requireDirectoryPruningPaths(t, f, unexcluded.ID, other)
	requireDirectorySignatures(t, f, root, unexcluded.ID, "", "Empty1", "Empty2", "Exclude", "Include")
	requireDirectorySignatures(t, f, other, first.ID, "", "Other")
}

func TestPostgreSQLDirectoryScanStatesReleaseMerge(t *testing.T) {
	f := newMergeScanFixture(t, 2, 2)
	auditDirectoryStaging(t, f.libraryFixture)
	dirs := []string{"", "A", "A/CD1", "B", "B/CD1"}
	paths := []string{"A/CD1/01.flac", "A/CD1/02.flac", "B/CD1/01.flac", "B/CD1/02.flac"}
	requireDirectorySignatures(t, f.libraryFixture, f.root, "", dirs...)
	initialRun := directorySignatureRuns(t, f.libraryFixture, f.root)[""]
	f.merge()
	requireDirectorySignatures(t, f.libraryFixture, f.root, initialRun, "", "A", "B")
	merged := scanDirectoryMode(t, f.service, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f.libraryFixture, merged.ID, f.root, paths...)
	requireDirectorySignatureRuns(t, f.libraryFixture, f.root, map[string]string{
		"": initialRun, "A": merged.ID, "A/CD1": merged.ID, "B": merged.ID, "B/CD1": merged.ID,
	})
	f.checkMerged(4, 2)

	f.revert()
	requireDirectorySignatureRuns(t, f.libraryFixture, f.root, map[string]string{"": initialRun, "A": merged.ID, "B": merged.ID})
	reverted := scanDirectoryMode(t, f.service, ScanModeIncremental)
	requireDirectoryPruningPaths(t, f.libraryFixture, reverted.ID, f.root, paths...)
	requireDirectorySignatureRuns(t, f.libraryFixture, f.root, map[string]string{
		"": initialRun, "A": reverted.ID, "A/CD1": reverted.ID, "B": reverted.ID, "B/CD1": reverted.ID,
	})
	assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM releases r JOIN media m ON m.release_id=r.id
		JOIN tracks t ON t.medium_id=m.id WHERE r.id=$1 AND t.source_status='present'`, 2, f.source)
}

func TestPostgreSQLDirectoryScanStatesManualGroupChangeAndRevert(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "manual-group-change")
	s := scannerTestApplication(f)
	auditDirectoryStaging(t, f)
	moved := directoryStateTrack(t, root, "Moved", "Moved Track", 1)
	partner := directoryStateTrack(t, root, "ModelPartner", "Model Partner Track", 2)
	directoryStateTrack(t, root, "JoinTarget", "Join Target Track", 3)
	directoryStateTrack(t, root, "Unrelated", "Unrelated Track", 4)
	initial := scanDirectoryMode(t, s, ScanModeFull)
	requireDirectorySignatures(t, f, root, initial.ID, "", "Moved", "ModelPartner", "JoinTarget", "Unrelated")
	ids := releaseIDsByTitle(t, f, root.ID)
	movedID, targetID := ids["Moved"], ids["JoinTarget"]
	var originalGroup, targetGroup string
	var revision int64
	directoryOK(t, f.database.QueryRow(`SELECT group_id,edit_revision FROM releases WHERE id=$1`, movedID).Scan(&originalGroup, &revision))
	directoryOK(t, f.database.QueryRow(`SELECT group_id FROM releases WHERE id=$1`, targetID).Scan(&targetGroup))

	actor, plan := uuid.New(), uuid.New()
	directoryExec(t, f, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'scan-admin','synthetic','admin')`, actor)
	// 保留完整扫描的签名，写入一份基于实际源指纹的待消费归组方案。
	// ModelPartner 属于另一发行，其签名只能通过方案关联失效。
	directoryExec(t, f, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		VALUES($1,$2,'local_model_grouping','release',$3,$4,'synthetic-plan',1,2,'{}','{}','{}','directory-group-change')`,
		plan, actor, movedID, uuid.New())
	directoryExec(t, f, `INSERT INTO local_model_groupings(root_id,directory_key,operation_id,source_digest,directories,assignments,other_paths)
		SELECT $1,'synthetic-model',$2,'synthetic-sources',ARRAY['Moved','ModelPartner'],
			jsonb_agg(jsonb_build_object('path',relative_path,'file',relative_path,'album','model-album',
				'disc',CASE WHEN relative_path=$3 THEN 1 ELSE 2 END,'track',1,
				'size',source_size,'modified',(extract(epoch FROM source_modified_at)*1000000)::bigint,'root_id',source_root_id)),
			'{}'
		FROM tracks WHERE source_root_id=$1 AND relative_path IN ($3,$4)`, root.ID, plan, moved, partner)
	const memberReleases = `SELECT count(DISTINCT m.release_id) FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE t.source_root_id=$1 AND t.relative_path IN ($2,$3) AND t.source_status='present'`
	assertDatabaseCount(t, f, memberReleases, 2, root.ID, moved, partner)

	change := governance.GroupChangeRequest{ReleaseID: movedID, ExpectedRevision: revision, Action: governance.GroupJoin, GroupID: targetGroup}
	op, err := operations.Run(t.Context(), f.database, operations.Spec{
		ActorID: actor, Type: operations.TypeReleaseGroupChange, Key: uuid.New(), Fingerprint: change.Fingerprint(), RequestID: "directory-group-change",
	}, governance.GroupChangeExecutor(change))
	directoryOK(t, err)
	checkRescan := func() {
		t.Helper()
		requireDirectorySignatures(t, f, root, initial.ID, "", "JoinTarget", "Unrelated")
		scan := scanDirectoryMode(t, s, ScanModeIncremental)
		requireDirectoryPruningPaths(t, f, scan.ID, root, moved, partner)
		requireDirectorySignatureRuns(t, f, root, map[string]string{
			"": initial.ID, "JoinTarget": initial.ID, "Unrelated": initial.ID, "Moved": scan.ID, "ModelPartner": scan.ID,
		})
	}
	checkRescan()
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE id=$1 AND group_id=$2`, 1, movedID, targetGroup)
	assertDatabaseCount(t, f, memberReleases, 2, root.ID, moved, partner)

	kind := governance.GroupChangeOperations(curation.NewWriter(f.database, "", nil))
	_, err = operations.Run(t.Context(), f.database, operations.Spec{
		ActorID: actor, Type: operations.TypeRevert, Key: uuid.New(), Fingerprint: op.OperationID, RequestID: "directory-group-change-revert",
	}, operations.RevertExecutor(kind, op.OperationID))
	directoryOK(t, err)
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE id=$1 AND group_id=$2`, 1, movedID, originalGroup)
	checkRescan()
	// 撤销解除人工决定对模型归组的阻断，未变化的源文件可重新使用该方案。
	assertDatabaseCount(t, f, memberReleases, 1, root.ID, moved, partner)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE t.source_root_id=$1 AND t.relative_path=$2 AND t.source_status='present' AND m.position=2`, 1, root.ID, partner)
}
