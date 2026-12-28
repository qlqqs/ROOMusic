package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
)

type failingScanFingerprinter struct {
	delegate rootFingerprinter
	path     string
}

func (f failingScanFingerprinter) Fingerprint(ctx context.Context, path string) (string, error) {
	if path == f.path {
		return "", errors.New("synthetic audio read failure")
	}
	return f.delegate.Fingerprint(ctx, path)
}

func failScanFingerprint(s *Service, path string) {
	s.fingerprinter = func(root registeredRoot) ingest.Fingerprinter {
		return failingScanFingerprinter{delegate: rootFingerprinter{root: root}, path: path}
	}
}

func TestPostgreSQLScanRetainsFatalDiagnosticsAtLimit(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "diagnostic-limit")
	for i := range 132 {
		writeFixtureFile(t, root, fmt.Sprintf("Book/%03d.wma", i), []byte("unsupported"))
	}
	const badPath = "Music/01.flac"
	writeAudio(t, root, badPath, audioFile{seed: 1, title: "Unreadable", album: "Music", track: 1, zeroMD5: true})
	failScanFingerprint(s, badPath)
	scan := runFilterLifecycleScan(t, s)
	requireFilterScan(t, scan, "incomplete", 132)
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1`, 100, scan.ID)
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND kind='fingerprint_failure' AND relative_path=$2`, 1, scan.ID, badPath)
	requireDiagnosticCount(t, f, scan.ID, "unsupported_format", 99)

	for _, kind := range []string{
		"catalog_write_failure", "staging_write_failure", "artwork_failure",
		"database_error", "root_unavailable", "root_empty",
	} {
		t.Run(kind, func(t *testing.T) {
			directoryOK(t, s.recordDiagnosticWith(t.Context(), f.database, scan.ID, kind+"/first", kind, "first failure"))
			directoryOK(t, s.recordDiagnosticWith(t.Context(), f.database, scan.ID, kind+"/second", kind, "second failure"))
			requireDiagnosticCount(t, f, scan.ID, kind, 1)
			assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND kind=$2 AND relative_path=$3`, 1, scan.ID, kind, kind+"/first")
		})
	}
	directoryOK(t, s.recordDiagnosticWith(t.Context(), f.database, scan.ID, "cover.png", "artwork_unreadable", "unreadable cover"))
	requireDiagnosticCount(t, f, scan.ID, "artwork_unreadable", 0)
	requireDiagnosticCount(t, f, scan.ID, "fingerprint_failure", 1)
	requireDiagnosticCount(t, f, scan.ID, "catalog_write_failure", 1)
	requireDiagnosticCount(t, f, scan.ID, "unsupported_format", 93)
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1`, 100, scan.ID)
}

func ageConfirmationWindows(t *testing.T, f *libraryFixture) {
	t.Helper()
	directoryExec(t, f, `UPDATE releases SET curation_changed_at=now()-interval '2 minutes' WHERE NOT curation_confirmed`)
}

func countConfirmationTestScans(t *testing.T, f *libraryFixture) int {
	t.Helper()
	var n int
	directoryOK(t, f.database.QueryRowContext(t.Context(), `SELECT count(*) FROM scan_runs`).Scan(&n))
	return n
}

func runScheduledConfirmation(t *testing.T, f *libraryFixture, s *Service, status string) Scan {
	t.Helper()
	before := countConfirmationTestScans(t, f)
	confirmationScan(t, s)
	if got := countConfirmationTestScans(t, f); got != before+1 {
		t.Fatalf("确认扫描后有 %d 次扫描，期望 %d 次", got, before+1)
	}
	id := scanBatchText(t, f, `SELECT id::text FROM scan_runs ORDER BY started_at DESC LIMIT 1`)
	scan, err := s.GetScan(t.Context(), id)
	directoryOK(t, err)
	requireScanStatus(t, testScanResult{ID: id, Status: scan.Status}, status)
	return scan
}

func assertReleaseConfirmation(t *testing.T, f *libraryFixture, album string, want bool) {
	t.Helper()
	var got bool
	directoryOK(t, f.database.QueryRowContext(t.Context(), `SELECT curation_confirmed FROM releases WHERE title=$1`, album).Scan(&got))
	if got != want {
		t.Errorf("发行 %q 的确认状态为 %t，期望 %t", album, got, want)
	}
}

func confirmationSignature(t *testing.T, f *libraryFixture, album string) []byte {
	t.Helper()
	var signature []byte
	directoryOK(t, f.database.QueryRowContext(t.Context(), `SELECT curation_member_signature FROM releases WHERE title=$1`, album).Scan(&signature))
	return signature
}

func assertTrackObservedInScan(t *testing.T, f *libraryFixture, scanID, rootID, path string) {
	t.Helper()
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks t CROSS JOIN scan_runs s WHERE s.id=$1
		AND t.source_root_id=$2 AND t.relative_path=$3 AND t.source_status='present' AND t.observed_at >= s.started_at`, 1, scanID, rootID, path)
}

func TestPostgreSQLConfirmationWithFingerprintFailure(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "local-fingerprint")
	writeAudio(t, root, "Bad/01.flac", audioFile{seed: 1, title: "Bad one", album: "Bad", track: 1})
	writeAudio(t, root, "Missing/01.flac", audioFile{seed: 2, title: "Kept", album: "Missing", track: 1})
	writeAudio(t, root, "Missing/02.flac", audioFile{seed: 3, title: "Deleted", album: "Missing", track: 2})
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	before := confirmationSignature(t, f, "Missing")
	if len(before) == 0 {
		t.Fatal("初次扫描未记录成员签名")
	}

	const badPath = "Bad/02.flac"
	writeAudio(t, root, badPath, audioFile{seed: 4, title: "Unreadable", album: "Bad", track: 2, zeroMD5: true})
	writeAudio(t, root, "Good/01.flac", audioFile{seed: 5, title: "Good one", album: "Good", track: 1})
	directoryOK(t, os.Remove(filepath.Join(root.Path, "Missing/02.flac")))
	failScanFingerprint(s, badPath)
	first := runFilterLifecycleScan(t, s)
	requireFilterScan(t, first, "incomplete", 0)
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_runs WHERE id=$1 AND error_message='scan_partial'`, 1, first.ID)
	requireDiagnosticCount(t, f, first.ID, "fingerprint_failure", 1)
	assertReleaseConfirmation(t, f, "Good", false)
	if len(confirmationSignature(t, f, "Good")) == 0 {
		t.Error("健康发行的第一次完整成员观察未留下签名")
	}
	assertReleaseConfirmation(t, f, "Missing", false)

	// 同一批确认扫描包括健康发行、指纹失败的发行和只看到部分成员的发行。
	ageConfirmationWindows(t, f)
	writeAudio(t, root, "Missing/03.flac", audioFile{seed: 6, title: "New", album: "Missing", track: 3})
	scan := runScheduledConfirmation(t, f, s, "incomplete")
	requireDiagnosticCount(t, f, scan.ID, "fingerprint_failure", 1)
	assertReleaseConfirmation(t, f, "Good", true)
	assertReleaseConfirmation(t, f, "Bad", false)
	assertReleaseConfirmation(t, f, "Missing", false)
	assertTrackObservedInScan(t, f, scan.ID, root.ID, "Missing/03.flac")
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks t CROSS JOIN scan_runs s WHERE s.id=$1 AND t.source_root_id=$2
		AND t.relative_path='Missing/02.flac' AND t.source_status='present' AND t.observed_at < s.started_at`, 1, scan.ID, root.ID)
	if after := confirmationSignature(t, f, "Missing"); !bytes.Equal(before, after) {
		t.Errorf("局部失败时未观察完整的发行签名从 %x 变为 %x", before, after)
	}
}

func TestPostgreSQLConfirmationWithCandidateWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		sqlState    string
		wantHealthy bool
	}{
		{sqlState: "P0001", wantHealthy: true},
		{sqlState: "53000", wantHealthy: false},
	} {
		t.Run(tc.sqlState, func(t *testing.T) {
			f := newLibraryFixture(t)
			s := scannerTestApplication(f)
			root := insertScannerRoot(t, f, "candidate-write")
			writeAudio(t, root, "A-good/01.flac", audioFile{seed: 1, title: "Good one", album: "Good", track: 1})
			writeAudio(t, root, "Z-bad/01.flac", audioFile{seed: 2, title: "Bad one", album: "Bad", track: 1})
			requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
			ageConfirmationWindows(t, f)
			writeAudio(t, root, "Z-bad/02.flac", audioFile{seed: 3, title: "Rejected", album: "Bad", track: 2})
			directoryExec(t, f, fmt.Sprintf(`
				CREATE FUNCTION reject_candidate_source() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION 'synthetic candidate write rejection' USING ERRCODE='%s'; END $$;
				CREATE TRIGGER reject_candidate_source BEFORE INSERT OR UPDATE ON tracks FOR EACH ROW
				WHEN (NEW.relative_path='Z-bad/02.flac') EXECUTE FUNCTION reject_candidate_source()`, tc.sqlState))
			scan := runScheduledConfirmation(t, f, s, "incomplete")
			requireDiagnosticCount(t, f, scan.ID, "catalog_write_failure", 1)
			wantMessage := "scan_incomplete"
			if tc.wantHealthy {
				wantMessage = "scan_partial"
			}
			assertDatabaseCount(t, f, `SELECT count(*) FROM scan_runs WHERE id=$1 AND error_message=$2`, 1, scan.ID, wantMessage)
			assertTrackObservedInScan(t, f, scan.ID, root.ID, "A-good/01.flac")
			assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path='Z-bad/02.flac'`, 0, root.ID)
			assertReleaseConfirmation(t, f, "Good", tc.wantHealthy)
			assertReleaseConfirmation(t, f, "Bad", false)
		})
	}
}

func TestPostgreSQLConfirmationWithArtworkBindingFailure(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "artwork-binding")
	writeArtworkPriorityFLAC(t, root, "Mixed/a.flac", "Alpha", 1, 1, jpegArtworkOfWidth(4))
	writeArtworkPriorityFLAC(t, root, "Mixed/b.flac", "Beta", 1, 2, jpegArtworkOfWidth(8))
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	assertReleaseConfirmation(t, f, "Alpha", false)
	assertReleaseConfirmation(t, f, "Beta", false)

	// 等长改写标签，让本轮产生可检验的来源更新，同时保留原成员签名。
	const alphaPath = "Mixed/a.flac"
	audio, err := os.ReadFile(filepath.Join(root.Path, alphaPath))
	directoryOK(t, err)
	writeFixtureFile(t, root, alphaPath, bytes.Replace(audio, []byte("TITLE=合成曲目"), []byte("TITLE=改写曲目"), 1))
	directoryExec(t, f, `CREATE FUNCTION reject_alpha_artwork() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF EXISTS (SELECT FROM releases WHERE id=NEW.release_id AND title='Alpha') THEN
				RAISE EXCEPTION 'synthetic artwork binding rejection';
			END IF;
			RETURN NEW;
		END $$`)
	installTrigger := func() {
		t.Helper()
		directoryExec(t, f, `CREATE TRIGGER reject_alpha_artwork BEFORE INSERT OR UPDATE ON release_artworks
			FOR EACH ROW EXECUTE FUNCTION reject_alpha_artwork()`)
	}
	fullScan := func(status string) Scan {
		t.Helper()
		id := startDirectoryScan(t, s, StartOptions{Mode: ScanModeFull})
		return waitDirectoryScan(t, s, id, status)
	}
	installTrigger()
	scan := fullScan("incomplete")
	requireDiagnosticCount(t, f, scan.ID, "artwork_failure", 1)
	assertTrackObservedInScan(t, f, scan.ID, root.ID, alphaPath)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path=$2 AND title='改写曲目'`, 1, root.ID, alphaPath)
	assertReleaseConfirmation(t, f, "Alpha", false)
	assertReleaseConfirmation(t, f, "Beta", true)

	directoryExec(t, f, `DROP TRIGGER reject_alpha_artwork ON release_artworks`)
	fullScan("succeeded")
	assertReleaseConfirmation(t, f, "Alpha", true)
	installTrigger()
	scan = fullScan("incomplete")
	requireDiagnosticCount(t, f, scan.ID, "artwork_failure", 1)
	assertReleaseConfirmation(t, f, "Alpha", true)
	assertReleaseConfirmation(t, f, "Beta", true)
}

// rejectStagedTitle 让曲名为 title 的观察以指定的数据库错误存不进暂存表。
func rejectStagedTitle(t *testing.T, f *libraryFixture, title, sqlState string) {
	t.Helper()
	directoryExec(t, f, fmt.Sprintf(`
		CREATE FUNCTION reject_scan_observation() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'synthetic staging write rejection' USING ERRCODE='%s'; END $$;
		CREATE TRIGGER reject_scan_observation BEFORE INSERT ON scan_observations FOR EACH ROW
		WHEN (NEW.observation->>'title'='%s') EXECUTE FUNCTION reject_scan_observation()`, sqlState, title))
}

// 一条观察存不进去只暂缓它自己的来源：扫描完整，其余来源照常对账和确认。
func TestPostgreSQLConfirmationWithRejectedStaging(t *testing.T) {
	presentTitles := func(t *testing.T, f *libraryFixture, prefix string) string {
		t.Helper()
		return scanBatchText(t, f, `SELECT coalesce(string_agg(title,',' ORDER BY title),'') FROM tracks
			WHERE source_status='present' AND starts_with(relative_path,$1)`, prefix)
	}
	t.Run("物理音频", func(t *testing.T) {
		f := newLibraryFixture(t)
		s := scannerTestApplication(f)
		root := insertScannerRoot(t, f, "rejected-audio")
		for i, title := range []string{"One", "Two", "Three"} {
			writeAudio(t, root, fmt.Sprintf("Bad/%02d.flac", i+1), audioFile{seed: byte(i + 1), title: title, album: "Bad", track: i + 1})
		}
		writeAudio(t, root, "Good/01.flac", audioFile{seed: 9, title: "Good one", album: "Good", track: 1})
		requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
		ageConfirmationWindows(t, f)

		writeAudio(t, root, "Bad/02.flac", audioFile{seed: 2, title: "Rejected title", album: "Bad", track: 2})
		directoryOK(t, os.Remove(filepath.Join(root.Path, "Bad/03.flac")))
		rejectStagedTitle(t, f, "Rejected title", "22P05")
		scan := runScheduledConfirmation(t, f, s, "succeeded")
		requireFilterScan(t, scan, "succeeded", 1)
		requireDiagnosticCount(t, f, scan.ID, "staging_write_failure", 1)
		if got := presentTitles(t, f, "Bad/"); got != "One,Two" {
			t.Fatalf("存不进去的文件应保留原曲目，删掉的文件应标为缺失，在场曲目为 %s", got)
		}
		assertReleaseConfirmation(t, f, "Good", true)
		// 成员少了一首，等过新的窗口后，存不进去的那一首不再挡住确认。
		assertReleaseConfirmation(t, f, "Bad", false)
		ageConfirmationWindows(t, f)
		runScheduledConfirmation(t, f, s, "succeeded")
		assertReleaseConfirmation(t, f, "Bad", true)
	})
	t.Run("CUE虚拟轨", func(t *testing.T) {
		f := newLibraryFixture(t)
		s := scannerTestApplication(f)
		root := insertScannerRoot(t, f, "rejected-cue")
		writeConfirmationSheet(t, root, "Sheet", "One", "Two", "Three")
		writeAudio(t, root, "Good/01.flac", audioFile{seed: 9, title: "Good one", album: "Good", track: 1})
		requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
		ageConfirmationWindows(t, f)

		// 第一轨已经暂存，第二轨被拒：整张 sheet 撤回，库里原有的三轨不动。
		writeConfirmationSheet(t, root, "Sheet", "One changed", "Rejected title", "Three changed")
		rejectStagedTitle(t, f, "Rejected title", "22P05")
		scan := runScheduledConfirmation(t, f, s, "succeeded")
		requireFilterScan(t, scan, "succeeded", 1)
		requireDiagnosticCount(t, f, scan.ID, "staging_write_failure", 1)
		if got := presentTitles(t, f, "Sheet/"); got != "One,Three,Two" {
			t.Fatalf("sheet 被拒后应保留原有分轨，在场曲目为 %s", got)
		}
		assertDatabaseCount(t, f, `SELECT count(*) FROM releases r WHERE EXISTS (SELECT FROM curation_scan_files c WHERE c.release_id=r.id)`, 2)
		assertReleaseConfirmation(t, f, "Good", true)

		directoryExec(t, f, `DROP TRIGGER reject_scan_observation ON scan_observations`)
		requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
		if got := presentTitles(t, f, "Sheet/"); got != "One changed,Rejected title,Three changed" {
			t.Fatalf("能存进去后应更新全部分轨，在场曲目为 %s", got)
		}
	})
}

// writeConfirmationSheet 写一张整轨和引用它的 CUE；没有曲名时写一张解析不了的 CUE。
func writeConfirmationSheet(t *testing.T, root registeredRoot, album string, titles ...string) {
	t.Helper()
	writeFixtureFile(t, root, album+"/image.flac", parsertest.FLACWithAudio(t, [16]byte{77}, bytes.Repeat([]byte{77}, 64),
		"TITLE="+album+" image", "ARTIST=Artist", "ALBUM="+album, "TRACKNUMBER=1"))
	sheet := "TRACK broken AUDIO\n"
	if len(titles) > 0 {
		sheet = fmt.Sprintf("TITLE %q\nPERFORMER \"Artist\"\nFILE \"image.flac\" FLAC\n", album)
		for i, title := range titles {
			sheet += fmt.Sprintf("  TRACK %02d AUDIO\n    TITLE %q\n    INDEX 01 00:00:%02d\n", i+1, title, i*10)
		}
	}
	writeFixtureFile(t, root, album+"/album.cue", []byte(sheet))
}

func requireStableAlbums(t *testing.T, f *libraryFixture, want ...string) {
	t.Helper()
	slices.Sort(want)
	got := scanBatchText(t, f, `SELECT coalesce(string_agg(r.title,',' ORDER BY r.title COLLATE "C"),'') FROM releases r JOIN curation_stable_releases s USING(id)
		WHERE EXISTS (SELECT FROM curation_scan_files c WHERE c.release_id=r.id)`)
	if got != strings.Join(want, ",") {
		t.Fatalf("可整理的专辑为 %s，期望 %s", got, strings.Join(want, ","))
	}
}

// 读不了的来源算作成员但不挡确认；修好、删掉都要重新等过一个窗口。
func TestPostgreSQLConfirmationWithUnreadableMembers(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录与文件权限限制")
	}
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "unreadable-members")
	full := func(relative string) string { return filepath.Join(root.Path, filepath.FromSlash(relative)) }
	// 每首歌内容不同，避免跨专辑按指纹认成同一首。
	seeds := map[string]byte{}
	write := func(album, relative string, track int) {
		if seeds[relative] == 0 {
			seeds[relative] = byte(len(seeds) + 1)
		}
		writeAudio(t, root, relative, audioFile{seed: seeds[relative], title: fmt.Sprintf("Track %d", track), album: album, track: track})
	}
	third := func(album, relative string) { write(album, relative, 3) }
	kinds := []struct {
		name, relative, diagnostic string
		sameSize                   bool
		wantTracks                 int
		damage                     func(album, relative string)
		repair                     func(album, relative string)
	}{
		{name: "Parse", relative: "03.flac", diagnostic: "parse_failure", wantTracks: 3,
			damage: func(_, relative string) { writeFixtureFile(t, root, relative, []byte("fLaC")) }, repair: third},
		{name: "Format", relative: "03.flac", diagnostic: "unsupported_format", wantTracks: 3,
			damage: func(_, relative string) { writeFixtureFile(t, root, relative, []byte("not audio")) }, repair: third},
		{name: "Permission", relative: "03.flac", diagnostic: "", sameSize: true, wantTracks: 3,
			damage: func(album, relative string) {
				third(album, relative)
				directoryOK(t, os.Chmod(full(relative), 0))
			},
			repair: func(_, relative string) { directoryOK(t, os.Chmod(full(relative), 0o644)) }},
		{name: "Link", relative: "03.flac", diagnostic: "", wantTracks: 3,
			damage: func(_, relative string) { directoryOK(t, os.Symlink("missing.flac", full(relative))) },
			repair: func(album, relative string) {
				directoryOK(t, os.Remove(full(relative)))
				third(album, relative)
			}},
		{name: "Directory", relative: "Bonus", diagnostic: "", wantTracks: 3,
			damage: func(album, relative string) {
				third(album, relative+"/03.flac")
				directoryOK(t, os.Chmod(full(relative), 0))
				t.Cleanup(func() { _ = os.Chmod(full(relative), 0o755) })
			},
			repair: func(_, relative string) { directoryOK(t, os.Chmod(full(relative), 0o755)) }},
		{name: "Cue", relative: "album.cue", diagnostic: "unsupported_cue", wantTracks: 2,
			damage: func(_, relative string) { writeFixtureFile(t, root, relative, []byte("TRACK broken AUDIO\n")) },
			repair: func(_, relative string) {
				writeFixtureFile(t, root, relative, []byte("FILE \"01.flac\" WAVE\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n"))
			}},
	}
	albums := []string{"Healthy"}
	write("Healthy", "Healthy/01.flac", 1)
	for _, kind := range kinds {
		for _, action := range []string{"Repaired", "Removed"} {
			album := kind.name + action
			albums = append(albums, album)
			write(album, album+"/01.flac", 1)
			write(album, album+"/02.flac", 2)
			kind.damage(album, album+"/"+kind.relative)
		}
	}
	first := runFilterLifecycleScan(t, s)
	if first.Status != "succeeded" {
		t.Fatalf("首次扫描为 %s：%s", first.Status, scanBatchText(t, f, `SELECT string_agg(kind||' '||relative_path,'；' ORDER BY relative_path) FROM scan_diagnostics`))
	}
	for _, kind := range kinds {
		if kind.diagnostic != "" {
			assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND kind=$2 AND starts_with(relative_path,$3)`, 2, first.ID, kind.diagnostic, kind.name)
		}
	}
	requireStableAlbums(t, f)
	ageConfirmationWindows(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE title=ANY($1) AND curation_confirmed`, len(albums), albums)
	directoryExec(t, f, `UPDATE releases SET curation_changed_at=now()-interval '2 minutes'`)
	requireStableAlbums(t, f, albums...)

	// 没有变化时再扫一遍，读不了的文件不会让专辑重新等待。
	runFilterLifecycleScan(t, s)
	requireStableAlbums(t, f, albums...)

	for _, kind := range kinds {
		kind.repair(kind.name+"Repaired", kind.name+"Repaired/"+kind.relative)
		removed := full(kind.name + "Removed/" + kind.relative)
		_ = os.Chmod(removed, 0o755)
		directoryOK(t, os.RemoveAll(removed))
	}
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	// 从没读进来的子目录没有已知成员，删掉后专辑没有变化。
	requireStableAlbums(t, f, "Healthy", "DirectoryRemoved")
	for _, kind := range kinds {
		assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_status='present' AND starts_with(relative_path,$1)`, kind.wantTracks, kind.name+"Repaired/")
		assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_status='present' AND starts_with(relative_path,$1)`, 2, kind.name+"Removed/")
	}
	ageConfirmationWindows(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	directoryExec(t, f, `UPDATE releases SET curation_changed_at=now()-interval '2 minutes'`)
	requireStableAlbums(t, f, albums...)
}

// 待确认专辑的目录整个读不了时，同一次确认扫描里的其他专辑照常确认，它自己的曲目原样保留。
func TestPostgreSQLConfirmationWithUnreadableAlbumDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "unreadable-directories")
	writeAudio(t, root, "Healthy/01.flac", audioFile{seed: 1, title: "One", album: "Healthy", track: 1})
	writeAudio(t, root, "Plain/01.flac", audioFile{seed: 2, title: "One", album: "Plain", track: 1})
	writeAudio(t, root, "Discs/CD1/01.flac", audioFile{seed: 3, title: "One", album: "Discs", track: 1})
	writeAudio(t, root, "Discs/CD2/01.flac", audioFile{seed: 4, title: "One", album: "Discs", track: 1})
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	before := presentTrackIDs(t, f, root.ID)
	for _, directory := range []string{"Plain", "Discs"} {
		full := filepath.Join(root.Path, directory)
		directoryOK(t, os.Chmod(full, 0))
		t.Cleanup(func() { _ = os.Chmod(full, 0o755) })
	}
	ageConfirmationWindows(t, f)
	scan := runScheduledConfirmation(t, f, s, "succeeded")
	assertDatabaseCount(t, f, `SELECT count(DISTINCT split_part(relative_path,'/',1)) FROM scan_diagnostics WHERE scan_run_id=$1 AND kind='walk_error'`, 2, scan.ID)
	assertReleaseConfirmation(t, f, "Healthy", true)
	if after := presentTrackIDs(t, f, root.ID); len(before) != 4 || !maps.Equal(after, before) {
		t.Fatalf("目录读不了后的在场曲目为 %v，期望保留 %v", after, before)
	}
}

// 已经分轨的专辑，CUE 后来读不了时保住原有分轨并照常确认，整轨不能另成一张专辑。
func TestPostgreSQLConfirmationOfSplitAlbumWithBrokenSheet(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "sheet-broken-later")
	writeConfirmationSheet(t, root, "Sheet", "One", "Two", "Three")
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	before := presentTrackIDs(t, f, root.ID)
	writeConfirmationSheet(t, root, "Sheet")
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 1)
	ageConfirmationWindows(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	if after := presentTrackIDs(t, f, root.ID); len(before) != 3 || !maps.Equal(after, before) {
		t.Fatalf("CUE 读不了后的在场曲目为 %v，期望保留 %v", after, before)
	}
	assertReleaseConfirmation(t, f, "Sheet", true)
}

// 还会自己变的来源仍要等：刚写入的音频和 CUE、内容全零的音频，以及引用它们的 CUE。
func TestPostgreSQLConfirmationWaitsForUnfinishedMembers(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "unfinished-members")
	full := func(relative string) string { return filepath.Join(root.Path, filepath.FromSlash(relative)) }
	albums := []string{"Healthy", "YoungAudio", "YoungSheet", "SheetOfYoung", "Zero", "SheetOfZero"}
	for i, album := range albums {
		writeAudio(t, root, album+"/01.flac", audioFile{seed: byte(i + 1), title: "One", album: album, track: 1})
	}
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)

	young := func(relative string) {
		now := time.Now()
		directoryOK(t, os.Chtimes(full(relative), now, now))
	}
	second := func(relative, album string) {
		writeAudio(t, root, relative, audioFile{seed: byte(50 + slices.Index(albums, album)), title: "Two", album: album, track: 2})
	}
	sheet := func(relative string) {
		writeFixtureFile(t, root, relative, []byte("FILE \"02.flac\" WAVE\n  TRACK 02 AUDIO\n    INDEX 01 00:00:00\n"))
	}
	write := func() {
		for _, album := range albums[1:] {
			second(album+"/02.flac", album)
		}
		for _, album := range []string{"YoungSheet", "SheetOfYoung", "SheetOfZero"} {
			sheet(album + "/album.cue")
		}
	}
	write()
	for _, relative := range []string{"YoungAudio/02.flac", "YoungSheet/album.cue", "SheetOfYoung/02.flac"} {
		young(relative)
	}
	for _, album := range []string{"Zero", "SheetOfZero"} {
		writeFixtureFile(t, root, album+"/02.flac", make([]byte, 8192))
	}
	s.WithWriteQuietPeriod(time.Hour)
	// 第一遍记下新成员；第二遍成员没变、窗口也过了，只有没写完的文件挡住确认。
	for range 2 {
		ageConfirmationWindows(t, f)
		if scan := runFilterLifecycleScan(t, s); scan.Status != "succeeded" {
			t.Fatalf("有没写完的文件时扫描为 %s", scan.Status)
		}
	}
	for _, album := range albums {
		assertReleaseConfirmation(t, f, album, album == "Healthy")
	}
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_status='present' AND relative_path LIKE '%/02.flac' AND NOT starts_with(relative_path,'YoungSheet/')`, 0)

	// 全部写完后照常入库，再等过一个窗口就确认。目录的补扫约在静默期之后，这里直接整次扫描。
	write()
	s = scannerTestApplication(f)
	for range 2 {
		requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
		ageConfirmationWindows(t, f)
	}
	directoryExec(t, f, `UPDATE releases SET curation_changed_at=now()-interval '2 minutes'`)
	requireStableAlbums(t, f, albums...)
}

// 整轨先按一首歌确认；CUE 修好后变成分轨专辑，重新确认。
func TestPostgreSQLConfirmationOfImageWithBrokenSheet(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "broken-sheet")
	writeConfirmationSheet(t, root, "Image")
	first := runFilterLifecycleScan(t, s)
	requireFilterScan(t, first, "succeeded", 1)
	requireDiagnosticCount(t, f, first.ID, "unsupported_cue", 1)
	ageConfirmationWindows(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	assertReleaseConfirmation(t, f, "Image", true)
	if got := scanBatchText(t, f, `SELECT string_agg(title,',') FROM tracks WHERE source_status='present'`); got != "Image image" {
		t.Fatalf("CUE 读不了时应只有整轨一首，在场曲目为 %s", got)
	}

	writeConfirmationSheet(t, root, "Image", "One", "Two", "Three")
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	if got := scanBatchText(t, f, `SELECT string_agg(title,',' ORDER BY cue_index_frames) FROM tracks WHERE source_status='present'`); got != "One,Two,Three" {
		t.Fatalf("CUE 修好后应变成分轨，在场曲目为 %s", got)
	}
	requireStableAlbums(t, f)
	ageConfirmationWindows(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases r WHERE curation_confirmed AND 3=(SELECT count(*) FROM media m JOIN tracks t ON t.medium_id=m.id
		WHERE m.release_id=r.id AND t.source_status='present')`, 1)
}

// 标签再怪也只影响那一个字段：全部入库、没有诊断，同一轮里的正常专辑照常确认。
func TestPostgreSQLScanStoresFilesWithAbnormalTags(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "abnormal-tags")
	performers := make([]string, 0, 122)
	for i := range 120 {
		performers = append(performers, fmt.Sprintf("PERFORMER=Player %03d", i+1))
	}
	cases := map[string][]string{
		"Number":     {"ARTIST=Artist", "TRACKNUMBER=99999999999", "TRACKTOTAL=99999999999", "DISCTOTAL=99999999999"},
		"NUL":        {"ARTIST=First\x00Second", "COMMENT=a\x00b", "TRACKNUMBER=1"},
		"GBK":        {"ARTIST=\xd6\xdc\xbd\xdc\xc2\xd7", "TRACKNUMBER=1"},
		"Long":       {"ARTIST=" + strings.Repeat("长", 1667), "TRACKNUMBER=1"},
		"Performers": append(performers, "ARTIST=Main artist", "TRACKNUMBER=1"),
	}
	albums := []string{"Healthy"}
	writeAudio(t, root, "Healthy/01.flac", audioFile{seed: 1, title: "One", album: "Healthy", track: 1})
	for album, tags := range cases {
		albums = append(albums, album)
		writeFixtureFile(t, root, album+"/01.flac", parsertest.FLACWithAudio(t, [16]byte{byte(len(albums))}, []byte{byte(len(albums))},
			append([]string{"TITLE=" + album + " song", "ALBUM=" + album}, tags...)...))
	}
	writeConfirmationSheet(t, root, "Sheet", "One", "Two")
	albums = append(albums, "Sheet")
	sheet := filepath.Join(root.Path, "Sheet/album.cue")
	raw, err := os.ReadFile(sheet)
	directoryOK(t, err)
	writeFixtureFile(t, root, "Sheet/album.cue", bytes.Replace(raw, []byte(`PERFORMER "Artist"`), []byte(`PERFORMER "`+strings.Repeat("长", 1667)+`"`), 1))

	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_status='present'`, len(albums)+1)
	assertDatabaseCount(t, f, `SELECT count(*) FROM artist_tag_evidence WHERE octet_length(raw_value)>4096`, 0)
	assertDatabaseCount(t, f, `SELECT count(*) FROM artist_tag_evidence e JOIN tracks t ON t.id=e.track_id
		WHERE t.relative_path='Performers/01.flac' AND e.role='track_artist' AND e.raw_value='Main artist'`, 1)
	assertDatabaseCount(t, f, `SELECT count(*) FROM artist_tag_evidence e JOIN tracks t ON t.id=e.track_id
		WHERE t.relative_path='NUL/01.flac' AND e.role='track_artist' AND e.raw_value IN ('First','Second')`, 2)
	ageConfirmationWindows(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases r WHERE curation_confirmed AND EXISTS (SELECT FROM media m JOIN tracks t ON t.medium_id=m.id
		WHERE m.release_id=r.id AND t.source_status='present')`, len(albums))
}
