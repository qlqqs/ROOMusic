package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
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
