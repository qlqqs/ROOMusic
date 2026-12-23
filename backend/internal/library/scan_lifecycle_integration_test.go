package library

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLSaveObservationCreatesSeparateDiscMedia(t *testing.T) {
	application := newLibraryFixture(t)
	rootID := uuid.New()
	rootPath := filepath.Join(application.allowedRoot, "multi-disc")
	if err := os.MkdirAll(rootPath, 0o755); err != nil {
		t.Fatalf("create root fixture: %v", err)
	}
	if _, err := application.database.Exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1::uuid,$2,'active',1)`, rootID, rootPath); err != nil {
		t.Fatalf("insert root fixture: %v", err)
	}
	scanID := uuid.New()
	if _, err := application.database.Exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1::uuid,'running',NOW())`, scanID); err != nil {
		t.Fatalf("insert scan fixture: %v", err)
	}
	root := registeredRoot{ID: rootID, Path: rootPath}
	roomusic := NewService(context.Background(), application.database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, disc := range []int{1, 2} {
		observation := parser.AudioObservation{Album: "Two Disc", Artist: "Artist", Title: fmt.Sprintf("Track %d", disc), TrackNumber: 1, DiscNumber: disc}
		if err := saveAudioObservation(context.Background(), roomusic, application, scanID, root, fmt.Sprintf("disc%d/track.flac", disc), observation); err != nil {
			t.Fatalf("save disc %d observation: %v", disc, err)
		}
	}
	var mediaCount int
	if err := application.database.QueryRow(`SELECT COUNT(*) FROM media m JOIN releases r ON r.id=m.release_id WHERE r.source_root_id=$1::uuid`, rootID).Scan(&mediaCount); err != nil {
		t.Fatalf("count media: %v", err)
	}
	if mediaCount != 2 {
		t.Fatalf("expected two media rows, got %d", mediaCount)
	}
}

func TestPostgreSQLScanRecoverySkipsLiveHolder(t *testing.T) {
	roomusic := newLibraryFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	scanID := uuid.New()
	if _, err := roomusic.database.ExecContext(ctx, `INSERT INTO scan_runs(id,status,started_at) VALUES($1::uuid,'running',NOW())`, scanID); err != nil {
		t.Fatalf("insert running scan: %v", err)
	}
	holder, acquired, err := acquireScanExecution(ctx, roomusic.database)
	cleanupScanHolder(t, holder)
	if err != nil || !acquired {
		t.Fatalf("acquire live holder: acquired=%v err=%v", acquired, err)
	}

	if err := RecoverInterruptedScans(ctx, roomusic.database); err != nil {
		t.Fatalf("recover while holder is live: %v", err)
	}
	var status string
	if err := roomusic.database.QueryRowContext(ctx, `SELECT status FROM scan_runs WHERE id=$1::uuid`, scanID).Scan(&status); err != nil {
		t.Fatalf("query scan status: %v", err)
	}
	if status != "running" {
		t.Fatalf("live scan was recovered as %q", status)
	}

	if err := holder.close(ctx); err != nil {
		t.Fatalf("release live holder: %v", err)
	}
	if err := RecoverInterruptedScans(ctx, roomusic.database); err != nil {
		t.Fatalf("recover stale scan: %v", err)
	}
	if err := roomusic.database.QueryRowContext(ctx, `SELECT status FROM scan_runs WHERE id=$1::uuid`, scanID).Scan(&status); err != nil {
		t.Fatalf("query recovered scan status: %v", err)
	}
	if status != "incomplete" {
		t.Fatalf("stale scan status = %q, want incomplete", status)
	}
	var total, recovered int
	if err := roomusic.database.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(*) FILTER (WHERE id=$1::uuid AND status='incomplete' AND finished_at IS NOT NULL AND error_message='process_restarted') FROM scan_runs`, scanID).Scan(&total, &recovered); err != nil {
		t.Fatalf("query recovered scan rows: %v", err)
	}
	if total != 1 || recovered != 1 {
		t.Fatalf("recovery created or replaced a scan: total=%d original_recovered=%d", total, recovered)
	}
}

func TestPostgreSQLCanceledScanDoesNotReconcileMissingSources(t *testing.T) {
	application := newLibraryFixture(t)
	rootID := uuid.New()
	rootPath := filepath.Join(application.allowedRoot, "cancel-safe")
	if err := os.MkdirAll(rootPath, 0o755); err != nil {
		t.Fatalf("create root fixture: %v", err)
	}
	if _, err := application.database.Exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1::uuid,$2,'active',1)`, rootID, rootPath); err != nil {
		t.Fatalf("insert root fixture: %v", err)
	}
	scanID := uuid.New()
	if _, err := application.database.Exec(`INSERT INTO scan_runs(id,status,started_at,cancel_requested_at) VALUES($1::uuid,'running',NOW(),NOW())`, scanID); err != nil {
		t.Fatalf("insert canceled scan fixture: %v", err)
	}
	roomusic := NewService(context.Background(), application.database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	root := registeredRoot{ID: rootID, Path: rootPath}
	observation := parser.AudioObservation{Album: "Album", Artist: "Artist", Title: "Track", TrackNumber: 1, DiscNumber: 1}
	if err := saveAudioObservation(context.Background(), roomusic, application, scanID, root, "track.flac", observation); err != nil {
		t.Fatalf("save observation: %v", err)
	}
	if _, err := application.database.Exec(`UPDATE tracks SET observed_at=NOW()-INTERVAL '1 hour' WHERE source_root_id=$1::uuid`, rootID); err != nil {
		t.Fatalf("age observation: %v", err)
	}
	holder, acquired, err := acquireScanExecution(context.Background(), application.database)
	if err != nil || !acquired {
		t.Fatalf("acquire scan holder: acquired=%v err=%v", acquired, err)
	}
	defer holder.close(context.Background())
	status, err := roomusic.finalizeScan(context.Background(), holder.connection, scanID, []string{rootID}, scanOutcome{Complete: true})
	if err != nil {
		t.Fatalf("finalize canceled scan: %v", err)
	}
	if status != "canceled" {
		t.Fatalf("terminal status = %q, want canceled", status)
	}
	var sourceStatus string
	if err := application.database.QueryRow(`SELECT source_status FROM tracks WHERE source_root_id=$1::uuid`, rootID).Scan(&sourceStatus); err != nil {
		t.Fatalf("query source status: %v", err)
	}
	if sourceStatus != "present" {
		t.Fatalf("canceled scan marked source %q", sourceStatus)
	}
}

func TestPostgreSQLCancelDuringScanSQLFinalizesAndReleasesHolder(t *testing.T) {
	fixture := newLibraryFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	root := insertScannerRoot(t, fixture, "cancel-during-query")
	writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "Track", album: "Album", track: 1})
	if _, err := fixture.database.ExecContext(ctx, `CREATE FUNCTION delay_scan_observation_insert() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_sleep(2); RETURN NEW; END $$;
		CREATE TRIGGER delay_scan_observation_insert BEFORE INSERT ON scan_observations
		FOR EACH ROW EXECUTE FUNCTION delay_scan_observation_insert()`); err != nil {
		t.Fatalf("install scan SQL barrier: %v", err)
	}

	service := NewService(context.Background(), fixture.database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	started, err := service.StartScan(ctx)
	if err != nil || !started.Started {
		t.Fatalf("start scan: started=%v err=%v", started.Started, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var active bool
		if err := fixture.database.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND state='active'
			AND query LIKE 'INSERT INTO scan_observations%')`).Scan(&active); err != nil {
			t.Fatalf("observe in-flight scan SQL: %v", err)
		}
		if active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("scan observation INSERT did not enter the SQL barrier")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := service.CancelScan(ctx, started.Scan.ID, "test-admin"); err != nil {
		t.Fatalf("persist scan cancellation: %v", err)
	}
	if err := service.WaitForScans(ctx); err != nil {
		t.Fatalf("wait for canceled scan: %v", err)
	}
	var status string
	if err := fixture.database.QueryRowContext(ctx, `SELECT status FROM scan_runs WHERE id=$1::uuid`, started.Scan.ID).Scan(&status); err != nil {
		t.Fatalf("read canceled scan status: %v", err)
	}
	if status != "canceled" {
		t.Fatalf("scan status = %q, want canceled", status)
	}
	var staged int
	if err := fixture.database.QueryRowContext(ctx, `SELECT COUNT(*) FROM scan_observations WHERE scan_run_id=$1::uuid`, started.Scan.ID).Scan(&staged); err != nil {
		t.Fatalf("count canceled scan staging: %v", err)
	}
	if staged != 0 {
		t.Fatalf("canceled scan left %d staged observations", staged)
	}
	if _, err := fixture.database.ExecContext(ctx, `DROP TRIGGER delay_scan_observation_insert ON scan_observations; DROP FUNCTION delay_scan_observation_insert()`); err != nil {
		t.Fatalf("remove scan SQL barrier: %v", err)
	}

	restarted, err := service.StartScan(ctx)
	if err != nil || !restarted.Started {
		t.Fatalf("start scan after cancellation: started=%v err=%v", restarted.Started, err)
	}
	if err := service.WaitForScans(ctx); err != nil {
		t.Fatalf("wait for subsequent scan: %v", err)
	}
	if err := fixture.database.QueryRowContext(ctx, `SELECT status FROM scan_runs WHERE id=$1::uuid`, restarted.Scan.ID).Scan(&status); err != nil {
		t.Fatalf("read subsequent scan status: %v", err)
	}
	if status != "succeeded" {
		t.Fatalf("subsequent scan status = %q, want succeeded", status)
	}
}

func TestPostgreSQLScanFinalizeTimeoutPersistsIncomplete(t *testing.T) {
	fixture := newLibraryFixture(t)
	insertScannerRoot(t, fixture, "finalize-timeout")
	stagedRoot := insertScannerRoot(t, fixture, "disabled-staging-root")
	// 逐根遍历会清理活动根的暂存。把夹具放在停用根，才能验证收尾补写确实清理了两张表。
	directoryExec(t, fixture, `UPDATE library_roots SET status='disabled' WHERE id=$1`, stagedRoot.ID)
	service := scannerTestApplication(fixture)
	service.scanFinalizeTimeout = time.Second
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		directoryOK(t, service.WaitForScans(ctx))
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	gate := blockDirectoryProjection(t, fixture)
	scanID := startDirectoryScan(t, service, StartOptions{Mode: ScanModeIncremental, onCreate: func(tx *sql.Tx, scanID string) error {
		return stageScanInterruptionFixture(ctx, tx, scanID, stagedRoot.ID)
	}})
	waitDirectoryCondition(t, "扫描进入收尾并等待投影写锁", func() bool {
		var waiting bool
		err := fixture.database.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid))
		) AND EXISTS (
			SELECT 1 FROM scan_runs WHERE id=$2 AND status='running' AND phase='saving' AND progress_bp=9900
		) AND EXISTS (SELECT 1 FROM scan_observations WHERE scan_run_id=$2)
		  AND EXISTS (SELECT 1 FROM scan_held_sources WHERE scan_run_id=$2)`, gate.pid, scanID).Scan(&waiting)
		directoryOK(t, err)
		return waiting
	})

	directoryOK(t, service.WaitForScans(ctx))
	var status, reason, reportState string
	var finished bool
	var feedbackVersion int
	directoryOK(t, fixture.database.QueryRowContext(ctx, `SELECT status,COALESCE(error_message,''),finished_at IS NOT NULL,feedback_version,report_state
		FROM scan_runs WHERE id=$1`, scanID).Scan(&status, &reason, &finished, &feedbackVersion, &reportState))
	if status != "incomplete" || reason != "finalize_failed" || !finished || feedbackVersion != 1 || reportState != "unavailable" {
		t.Fatalf("收尾超时后的扫描记录为 status=%q reason=%q finished=%v feedback_version=%d report_state=%q，期望 incomplete、finalize_failed、已结束、版本 1、unavailable",
			status, reason, finished, feedbackVersion, reportState)
	}
	assertScanInterruptionStaging(t, fixture, scanID, 0)
	active, err := service.ActiveScan(ctx)
	directoryOK(t, err)
	if active != nil {
		t.Fatalf("收尾补写后仍返回活动扫描：%+v", active)
	}

	// pgx 异步关闭超时连接。旧协调锁释放后，回滚闸门事务也会释放探测取得的协调锁。
	waitDirectoryCondition(t, "收尾超时后释放扫描协调锁", func() bool {
		acquired, err := TryLockScanCoordination(ctx, gate.tx)
		directoryOK(t, err)
		return acquired
	})
	gate.release(t)
	service.scanFinalizeTimeout = 0
	nextID := startDirectoryScan(t, service, StartOptions{Mode: ScanModeIncremental})
	if nextID == scanID {
		t.Fatalf("再次启动复用了已结束的扫描 %s", scanID)
	}
	waitDirectoryScan(t, service, nextID, "succeeded")
}

func TestPostgreSQLScanInterruptionOnlyUpdatesTarget(t *testing.T) {
	fixture := newLibraryFixture(t)
	service := scannerTestApplication(fixture)
	root := insertScannerRoot(t, fixture, "interruption-scope")
	ctx := t.Context()
	targetID := feedbackFixtureScan(t, fixture)
	otherRunningID := feedbackFixtureScan(t, fixture)
	completedID := feedbackFixtureScan(t, fixture)
	directoryExec(t, fixture, `UPDATE scan_runs SET status='succeeded',finished_at=NOW(),report_state='ready',phase='saving',progress_bp=10000 WHERE id=$1`, completedID)
	pendingID := uuid.New()
	directoryExec(t, fixture, newScanSQL, pendingID, ScanModeIncremental, ScanTriggerUpgrade, true, true)

	readRow := func(id string) string {
		t.Helper()
		var row string
		directoryOK(t, fixture.database.QueryRowContext(ctx, `SELECT to_jsonb(scan_runs)::text FROM scan_runs WHERE id=$1`, id).Scan(&row))
		return row
	}
	otherIDs := []string{otherRunningID, completedID, pendingID}
	before := make(map[string]string, len(otherIDs))
	for _, id := range otherIDs {
		before[id] = readRow(id)
		directoryOK(t, stageScanInterruptionFixture(ctx, fixture.database, id, root.ID))
	}
	directoryOK(t, stageScanInterruptionFixture(ctx, fixture.database, targetID, root.ID))

	_, err := service.persistScanInterruption(targetID, "finalize_failed", false)
	directoryOK(t, err)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_runs WHERE id=$1 AND status='incomplete' AND error_message='finalize_failed'`, 1, targetID)
	assertScanInterruptionStaging(t, fixture, targetID, 0)
	for _, id := range otherIDs {
		if after := readRow(id); after != before[id] {
			t.Fatalf("补写目标扫描时改写了扫描 %s：之前 %s，之后 %s", id, before[id], after)
		}
		assertScanInterruptionStaging(t, fixture, id, 1)
	}

	// 即使补写直接指向终态或尚未接手的升级扫描，也应保留记录和暂存。
	for _, id := range []string{completedID, pendingID} {
		_, err := service.persistScanInterruption(id, "finalize_failed", false)
		directoryOK(t, err)
		if after := readRow(id); after != before[id] {
			t.Fatalf("补写改写了受保护的目标扫描 %s：之前 %s，之后 %s", id, before[id], after)
		}
		assertScanInterruptionStaging(t, fixture, id, 1)
	}
}

func stageScanInterruptionFixture(ctx context.Context, database ingest.StagingDB, scanID, rootID string) error {
	observation := ingest.SourceObservation{RelativePath: "Album/01.flac", Directory: "Album"}
	if err := ingest.StageObservation(ctx, database, scanID, rootID, observation); err != nil {
		return err
	}
	return ingest.HoldSource(ctx, database, scanID, rootID, ingest.HeldFile, "Album/02.flac")
}

func assertScanInterruptionStaging(t *testing.T, fixture *libraryFixture, scanID string, expected int) {
	t.Helper()
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_observations WHERE scan_run_id=$1`, expected, scanID)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_held_sources WHERE scan_run_id=$1`, expected, scanID)
}

func TestPostgreSQLScanExitCleanupHonorsDeadline(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "blocked-exit-cleanup")
	writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "Track", album: "Album", track: 1})
	writeFixtureFile(t, root, "Album/broken.cue", []byte("TRACK broken AUDIO\n"))
	service := scannerTestApplication(fixture)
	service.stagingCleanupBudget = 2 * time.Second
	var logs bytes.Buffer
	service.logger = slog.New(slog.NewTextHandler(&logs, nil))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		directoryOK(t, service.WaitForScans(ctx))
	})

	// 候选保存等待投影锁时，两张暂存表已经写入。锁住后删的保留来源行，以验证先删的观察也会回滚。
	projectionGate := blockDirectoryProjection(t, fixture)
	scanID := startDirectoryScan(t, service, StartOptions{Mode: ScanModeIncremental})
	projectionGate.wait(t)
	assertScanInterruptionStaging(t, fixture, scanID, 1)
	gate := beginDirectoryGate(t, fixture)
	var heldPath string
	directoryOK(t, gate.tx.QueryRowContext(t.Context(), `SELECT relative_path FROM scan_held_sources
		WHERE scan_run_id=$1 AND root_id=$2 FOR UPDATE`, scanID, root.ID).Scan(&heldPath))
	if heldPath != "Album/broken.cue" {
		t.Fatalf("被保留的来源为 %q，期望 Album/broken.cue", heldPath)
	}
	projectionGate.release(t)
	waitDirectoryCondition(t, "退出清理删除保留来源时等待行锁", func() bool {
		var waiting bool
		directoryOK(t, fixture.database.QueryRowContext(t.Context(), `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE query LIKE 'DELETE FROM scan_held_sources%'
			AND $1=ANY(pg_blocking_pids(pid)))`, gate.pid).Scan(&waiting))
		return waiting
	})

	waitDirectoryScan(t, service, scanID, "incomplete")
	if !strings.Contains(logs.String(), "canceling statement due to statement timeout (SQLSTATE 57014)") {
		t.Fatalf("未记录 PostgreSQL 语句超时：%s", &logs)
	}
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_runs
		WHERE id=$1 AND status='incomplete' AND finished_at IS NOT NULL AND error_message='scan_incomplete'`, 1, scanID)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND kind='staging_write_failure'`, 1, scanID)
	assertScanInterruptionStaging(t, fixture, scanID, 1)

	gate.release(t)
	boundaryCompletedScan(t, service)
	assertScanInterruptionStaging(t, fixture, scanID, 0)
}

func TestPostgreSQLScanInterruptionCommitsDespiteStagingCleanupFailure(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "interruption-cleanup-failure")
	service := scannerTestApplication(fixture)
	var logs bytes.Buffer
	service.logger = slog.New(slog.NewTextHandler(&logs, nil))
	scanID := feedbackFixtureScan(t, fixture)
	directoryOK(t, stageScanInterruptionFixture(t.Context(), fixture.database, scanID, root.ID))

	// 补写清理使用固定预算。直接拒绝第二张表的删除，以验证清理事务整体回滚。
	directoryExec(t, fixture, `CREATE FUNCTION reject_interrupted_staging_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION '受控的中断扫描暂存清理失败'; END $$;
		CREATE TRIGGER reject_interrupted_staging_cleanup BEFORE DELETE ON scan_held_sources
		FOR EACH ROW EXECUTE FUNCTION reject_interrupted_staging_cleanup()`)
	interrupted, err := service.persistScanInterruption(scanID, "finalize_failed", false)
	directoryOK(t, err)
	if !interrupted {
		t.Fatal("补写未报告终态已提交")
	}
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_runs WHERE id=$1 AND status='incomplete'
		AND finished_at IS NOT NULL AND error_message='finalize_failed' AND report_state='unavailable'`, 1, scanID)
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "event=library.scan.staging_cleanup_failed") {
		t.Fatalf("未记录暂存清理告警：%s", &logs)
	}
	assertScanInterruptionStaging(t, fixture, scanID, 1)

	directoryExec(t, fixture, `DROP TRIGGER reject_interrupted_staging_cleanup ON scan_held_sources`)
	boundaryCompletedScan(t, service)
	assertScanInterruptionStaging(t, fixture, scanID, 0)
}

func TestPostgreSQLClearTerminalStagingPreservesRunningScan(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "terminal-staging-scope")
	ctx := t.Context()
	runningID := insertRunningScan(t, fixture)
	observationOnlyID := insertRunningScan(t, fixture)
	heldOnlyID := insertRunningScan(t, fixture)
	directoryExec(t, fixture, `UPDATE scan_runs SET status='incomplete',finished_at=NOW() WHERE id IN ($1,$2)`, observationOnlyID, heldOnlyID)
	directoryOK(t, stageScanInterruptionFixture(ctx, fixture.database, runningID, root.ID))
	directoryOK(t, ingest.StageObservation(ctx, fixture.database, observationOnlyID, root.ID, ingest.SourceObservation{
		RelativePath: "Album/01.flac", Directory: "Album",
	}))
	directoryOK(t, ingest.HoldSource(ctx, fixture.database, heldOnlyID, root.ID, ingest.HeldFile, "Album/02.flac"))

	// 启动扫描会先恢复孤立的 running 记录，直接执行回收以验证仍在运行的记录受到保护。
	directoryOK(t, withStagingCleanup(fixture.database, 0, clearTerminalStaging))
	assertScanInterruptionStaging(t, fixture, observationOnlyID, 0)
	assertScanInterruptionStaging(t, fixture, heldOnlyID, 0)
	assertScanInterruptionStaging(t, fixture, runningID, 1)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_runs WHERE id=$1 AND status='running'`, 1, runningID)
}

const candidateReleaseInsert = "INSERT INTO releases("

type scanCancellationTrace struct {
	poll      chan context.Context
	candidate chan context.Context
}

func (trace scanCancellationTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	var observed chan context.Context
	switch {
	case strings.HasPrefix(data.SQL, "SELECT cancel_requested_at IS NOT NULL FROM scan_runs"):
		observed = trace.poll
	case strings.HasPrefix(data.SQL, candidateReleaseInsert):
		observed = trace.candidate
	}
	select {
	case observed <- ctx:
	default:
	}
	return ctx
}

func (scanCancellationTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestPostgreSQLCancelDuringCandidateTransactionFinalizesAndReleasesHolder(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "cancel-during-candidate")
	auditDirectoryStaging(t, fixture)
	const removed = "Old/01.flac"
	writeAudio(t, root, removed, audioFile{seed: 1, title: "Old Track", album: "Old Album", track: 1})
	boundaryCompletedScan(t, scannerTestApplication(fixture))
	oldTrackID := presentTrackIDs(t, fixture, root.ID)[removed]
	if oldTrackID == "" {
		t.Fatal("预备扫描未写入旧曲目")
	}
	directoryOK(t, os.Remove(filepath.Join(root.Path, removed)))
	writeAudio(t, root, "New/01.flac", audioFile{seed: 2, title: "New Track", album: "New Album", track: 1})

	trace := scanCancellationTrace{poll: make(chan context.Context, 1), candidate: make(chan context.Context, 1)}
	config, err := pgx.ParseConfig(fixture.databaseURL)
	directoryOK(t, err)
	config.Tracer = trace
	database := stdlib.OpenDB(*config)
	t.Cleanup(func() { directoryOK(t, database.Close()) })
	service := NewService(t.Context(), database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil))).WithWriteQuietPeriod(0)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := service.WaitForScans(ctx); err != nil {
			t.Errorf("清理时等待扫描工作者退出：%v", err)
		}
	})

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	gate := beginDirectoryGate(t, fixture)
	_, err = gate.tx.ExecContext(ctx, `LOCK TABLE releases IN SHARE MODE`)
	directoryOK(t, err)
	started, err := service.StartScan(ctx, StartOptions{Mode: ScanModeFull})
	if err != nil || !started.Started {
		t.Fatalf("启动全量扫描：started=%v err=%v", started.Started, err)
	}
	blocked := func() bool {
		var waiting bool
		err := fixture.database.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND state='active'
			AND query LIKE $2 AND $1=ANY(pg_blocking_pids(pid)))`, gate.pid, candidateReleaseInsert+"%").Scan(&waiting)
		directoryOK(t, err)
		return waiting
	}
	waitDirectoryCondition(t, "候选事务的发行 INSERT 等待表锁", blocked)
	candidateContext := <-trace.candidate

	result, err := service.CancelScan(ctx, started.Scan.ID, "test-admin")
	if err != nil || !result.Requested {
		t.Fatalf("持久化扫描取消请求：requested=%v err=%v", result.Requested, err)
	}
	select {
	case pollContext := <-trace.poll:
		select {
		case <-pollContext.Done():
		case <-ctx.Done():
			t.Fatal("取消轮询未触发扫描取消")
		}
	case <-ctx.Done():
		t.Fatal("未观察到扫描取消轮询")
	}
	// 若 SQL 仍继承扫描的取消信号，等 PostgreSQL 结束该语句，避免放闸与驱动取消竞争。
	if candidateContext.Err() != nil {
		waitDirectoryCondition(t, "被取消的发行 INSERT 退出锁等待", func() bool { return !blocked() })
	}
	gate.release(t)

	directoryOK(t, service.WaitForScans(ctx))
	var status string
	var finished bool
	directoryOK(t, fixture.database.QueryRowContext(ctx, `SELECT status, finished_at IS NOT NULL FROM scan_runs WHERE id=$1`, started.Scan.ID).Scan(&status, &finished))
	if status != "canceled" || !finished {
		t.Fatalf("取消扫描终态：status=%q finished=%v，期望 canceled 且 finished_at 非空", status, finished)
	}
	requireTrackAt(t, presentTrackIDs(t, fixture, root.ID), removed, oldTrackID)

	assertDatabaseCount(t, fixture, `SELECT count(*) FROM library_directory_states WHERE root_id=$1
		AND scan_run_id=$2 AND signature IS NOT NULL`, 0, root.ID, started.Scan.ID)
	retry := boundaryCompletedScan(t, service)
	requireDirectoryPruningPaths(t, fixture, retry, root, "New/01.flac")
	requireDirectorySignatures(t, fixture, root, retry, "", "New", "Old")
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks WHERE id=$1 AND source_status='missing'`, 1, oldTrackID)
}
