package library

import (
	"bytes"
	"database/sql"
	"io/fs"
	"os"
	"testing"
	"testing/fstest"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLConfirmationWithWholeScanFailure(t *testing.T) {
	// 暂存失败只有连接、资源、取消一类才让整次扫描不可用。
	for _, tc := range []struct{ kind, sqlState string }{
		{"root_unavailable", ""}, {"staging_write_failure", "53000"}, {"staging_write_failure", "57014"},
	} {
		kind := tc.kind
		t.Run(kind+tc.sqlState, func(t *testing.T) {
			f := newLibraryFixture(t)
			s := scannerTestApplication(f)
			working := insertScannerRoot(t, f, "working")
			failing := insertScannerRoot(t, f, "failing")
			writeAudio(t, working, "Good/01.flac", audioFile{seed: 1, title: "Good one", album: "Good", track: 1})
			writeAudio(t, working, "Bad/01.flac", audioFile{seed: 2, title: "Bad one", album: "Bad", track: 1})
			writeAudio(t, failing, "Other/01.flac", audioFile{seed: 3, title: "Other one", album: "Other", track: 1})
			requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
			ageConfirmationWindows(t, f)
			const badPath = "Bad/02.flac"
			switch kind {
			case "root_unavailable":
				directoryOK(t, os.Rename(failing.Path, failing.Path+"-offline"))
				writeAudio(t, working, badPath, audioFile{seed: 4, title: "Unreadable", album: "Bad", track: 2, zeroMD5: true})
				failScanFingerprint(s, badPath)
			case "staging_write_failure":
				writeAudio(t, failing, "Other/02.flac", audioFile{seed: 5, title: "Staging denied", album: "Other", track: 2})
				rejectStagedTitle(t, f, "Staging denied", tc.sqlState)
			}
			scan := runScheduledConfirmation(t, f, s, "incomplete")
			assertDatabaseCount(t, f, `SELECT count(*) FROM scan_runs s WHERE s.id=$1 AND
				EXISTS (SELECT FROM scan_diagnostics WHERE scan_run_id=s.id AND kind=$2)`, 1, scan.ID, kind)
			if kind == "root_unavailable" {
				requireDiagnosticCount(t, f, scan.ID, "fingerprint_failure", 1)
			}
			assertDatabaseCount(t, f, `SELECT count(*) FROM scan_runs WHERE id=$1 AND error_message='scan_incomplete'`, 1, scan.ID)
			assertTrackObservedInScan(t, f, scan.ID, working.ID, "Good/01.flac")
			assertReleaseConfirmation(t, f, "Good", false)
			assertReleaseConfirmation(t, f, "Bad", false)
			assertReleaseConfirmation(t, f, "Other", false)
		})
	}
}

func assertConfirmationRetry(t *testing.T, f *libraryFixture, album string, wantFailures int, scanStartedAt time.Time, wantDelay time.Duration) {
	t.Helper()
	var retryAt sql.NullTime
	var failures int
	directoryOK(t, f.database.QueryRowContext(t.Context(), `SELECT curation_retry_at,curation_confirm_failures FROM releases WHERE title=$1`, album).Scan(&retryAt, &failures))
	if failures != wantFailures {
		t.Errorf("发行 %q 的领取次数为 %d，期望 %d", album, failures, wantFailures)
	}
	if wantDelay == 0 {
		if retryAt.Valid {
			t.Errorf("发行 %q 的重试时间仍为 %v", album, retryAt.Time)
		}
		return
	}
	if !retryAt.Valid {
		t.Errorf("发行 %q 在领取后缺少重试时间", album)
		return
	}
	if delay := retryAt.Time.Sub(scanStartedAt); delay < wantDelay-time.Second || delay > wantDelay+time.Second {
		t.Errorf("发行 %q 的重试间隔为 %v，期望约 %v", album, delay, wantDelay)
	}
}

func expireConfirmationRetry(t *testing.T, f *libraryFixture) {
	t.Helper()
	directoryExec(t, f, `UPDATE releases SET curation_retry_at=now()-interval '1 minute' WHERE curation_retry_at IS NOT NULL`)
}

func assertNoScheduledConfirmation(t *testing.T, f *libraryFixture, s *Service) {
	t.Helper()
	before := countConfirmationTestScans(t, f)
	confirmationScan(t, s)
	if got := countConfirmationTestScans(t, f); got != before {
		t.Errorf("未到期的确认启动了扫描，扫描数从 %d 变为 %d", before, got)
	}
}

func TestPostgreSQLConfirmationRetryAfterWholeScanFailure(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "retry")
	writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "One", album: "Album", track: 1})
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	ageConfirmationWindows(t, f)
	offline := root.Path + "-offline"
	directoryOK(t, os.Rename(root.Path, offline))

	delays := []time.Duration{
		15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 12 * time.Hour, 12 * time.Hour,
	}
	for i, delay := range delays {
		if i > 0 {
			expireConfirmationRetry(t, f)
		}
		scan := runScheduledConfirmation(t, f, s, "incomplete")
		assertReleaseConfirmation(t, f, "Album", false)
		assertConfirmationRetry(t, f, "Album", i+1, scan.StartedAt, delay)
		if i == 0 {
			assertNoScheduledConfirmation(t, f, s)
		}
	}
	directoryOK(t, os.Rename(offline, root.Path))
	expireConfirmationRetry(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	assertReleaseConfirmation(t, f, "Album", true)
	assertConfirmationRetry(t, f, "Album", 0, time.Time{}, 0)
}

func TestPostgreSQLConfirmationRetryStopsAfterParseFailureDecision(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "parse-failure")
	writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "One", album: "Album", track: 1})
	writeAudio(t, root, "Album/02.flac", audioFile{seed: 2, title: "Two", album: "Album", track: 2})
	const brokenPath = "Album/03.flac"
	writeFixtureFile(t, root, brokenPath, []byte("fLaC"))
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 1)
	ageConfirmationWindows(t, f)
	scan := runScheduledConfirmation(t, f, s, "succeeded")
	requireDiagnosticCount(t, f, scan.ID, "parse_failure", 1)
	assertReleaseConfirmation(t, f, "Album", true)
	assertConfirmationRetry(t, f, "Album", 0, time.Time{}, 0)
	expireConfirmationRetry(t, f)
	assertNoScheduledConfirmation(t, f, s)

	before := confirmationSignature(t, f, "Album")
	writeAudio(t, root, brokenPath, audioFile{seed: 3, title: "Three", album: "Album", track: 3})
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	if after := confirmationSignature(t, f, "Album"); bytes.Equal(before, after) {
		t.Fatal("文件修好后未开始新的确认窗口")
	}
	assertReleaseConfirmation(t, f, "Album", false)
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE title='Album'
		AND curation_changed_at > curation_attempted_change_at`, 1)
	ageConfirmationWindows(t, f)
	offline := root.Path + "-offline"
	directoryOK(t, os.Rename(root.Path, offline))
	scan = runScheduledConfirmation(t, f, s, "incomplete")
	assertConfirmationRetry(t, f, "Album", 1, scan.StartedAt, 15*time.Minute)
}

func TestPostgreSQLConfirmationResumesMigratedWindow(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "used-window")
	writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "One", album: "Album", track: 1})
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	assertReleaseConfirmation(t, f, "Album", false)

	// 留下已经生成的成员签名，按 0194 的字段造一个用过确认窗口的存量发行。
	names, err := fs.Glob(migrations.Files, "*.sql")
	directoryOK(t, err)
	previous := fstest.MapFS{}
	for _, name := range names {
		if name >= "0195_" {
			break
		}
		content, err := migrations.Files.ReadFile(name)
		directoryOK(t, err)
		previous[name] = &fstest.MapFile{Data: content}
	}
	oldDB, err := postgres.Open(t.Context(), f.databaseURL, postgres.WithMigrationFS(previous))
	directoryOK(t, err)
	usedAt := time.Now().UTC().Add(-2 * time.Minute)
	_, err = oldDB.ExecContext(t.Context(), `UPDATE releases SET curation_changed_at=$1, curation_attempted_change_at=$1 WHERE title='Album'`, usedAt)
	directoryOK(t, err)
	directoryOK(t, oldDB.Close())

	upgraded, err := postgres.Open(t.Context(), f.databaseURL)
	directoryOK(t, err)
	t.Cleanup(func() { _ = upgraded.Close() })
	reopened := &libraryFixture{database: upgraded, allowedRoot: f.allowedRoot}
	runScheduledConfirmation(t, reopened, scannerTestApplication(reopened), "succeeded")
	assertReleaseConfirmation(t, reopened, "Album", true)
	assertConfirmationRetry(t, reopened, "Album", 0, time.Time{}, 0)
}

// 只读了专辑一部分目录的扫描没有给出结论，不能动重试安排。
func TestPostgreSQLConfirmationRetryKeptByPartialCoverage(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	root := insertScannerRoot(t, f, "partial-coverage")
	root.revision = 1
	// 同一套多碟会一起扫描，这里用两张分开的专辑合并成一张。
	writeAudio(t, root, "First/01.flac", audioFile{seed: 1, title: "One", album: "Album", track: 1})
	writeAudio(t, root, "Second/01.flac", audioFile{seed: 2, title: "Two", album: "Bonus", track: 1})
	requireFilterScan(t, runFilterLifecycleScan(t, s), "succeeded", 0)
	directoryExec(t, f, `UPDATE media m SET release_id=(SELECT id FROM releases WHERE title='Album'),position=2
		FROM releases r WHERE r.id=m.release_id AND r.title='Bonus'`)
	runFilterLifecycleScan(t, s)
	ageConfirmationWindows(t, f)
	directoryExec(t, f, `UPDATE releases SET curation_retry_at=now()+interval '30 minutes',curation_confirm_failures=2`)
	retry := func() string {
		return scanBatchText(t, f, `SELECT curation_retry_at::text||' '||curation_confirm_failures FROM releases WHERE title='Album'`)
	}
	want := retry()
	waitDirectoryScan(t, s, startDirectoryScan(t, s, scopedDirectoryOptions(root, []string{"First"}, nil)), "succeeded")
	if got := retry(); got != want {
		t.Errorf("只扫描一个目录后重试安排变为 %s，期望仍为 %s", got, want)
	}
	assertReleaseConfirmation(t, f, "Album", false)

	// 覆盖全部目录的扫描才下结论。
	runFilterLifecycleScan(t, s)
	assertReleaseConfirmation(t, f, "Album", true)
	assertConfirmationRetry(t, f, "Album", 0, time.Time{}, 0)
}
