package library

import (
	"context"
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
	roomusic := NewService(nil, application.database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	roomusic := NewService(nil, application.database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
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

func TestPostgreSQLScanExitCleanupHonorsDeadline(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "blocked-exit-cleanup")
	writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "Track", album: "Album", track: 1})
	service := scannerTestApplication(fixture)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		directoryOK(t, service.WaitForScans(ctx))
	})

	// 入口清理时暂存表为空，行级触发器只会拦住退出清理。
	_, err := fixture.database.ExecContext(t.Context(), `CREATE FUNCTION block_staging_delete() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock(TG_RELID::int, 1); RETURN OLD; END $$;
		CREATE TRIGGER block_staging_delete BEFORE DELETE ON scan_observations
		FOR EACH ROW EXECUTE FUNCTION block_staging_delete()`)
	directoryOK(t, err)
	gate := beginDirectoryGate(t, fixture)
	_, err = gate.tx.ExecContext(t.Context(), `SELECT pg_advisory_xact_lock('scan_observations'::regclass::int, 1)`)
	directoryOK(t, err)
	started, err := service.StartScan(t.Context())
	if err != nil || !started.Started {
		t.Fatalf("启动扫描：started=%v err=%v", started.Started, err)
	}
	gate.wait(t)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := service.WaitForScans(ctx); err != nil {
		t.Fatalf("退出清理被锁住后，扫描工作者未在期限内退出：%v", err)
	}
	// pgx 异步关闭超时连接，等数据库确认协调锁已释放再启动下一轮。
	waitDirectoryCondition(t, "退出清理超时后释放扫描协调锁", func() bool {
		acquired, err := TryLockScanCoordination(t.Context(), gate.tx)
		directoryOK(t, err)
		return acquired
	})
	gate.release(t)
	boundaryCompletedScan(t, service)
	scan, err := service.GetScan(t.Context(), started.Scan.ID)
	directoryOK(t, err)
	if scan.Status != "incomplete" {
		t.Fatalf("清理超时的扫描状态为 %q，期望 incomplete", scan.Status)
	}
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_observations WHERE scan_run_id=$1`, 0, started.Scan.ID)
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

	boundaryCompletedScan(t, service)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks WHERE id=$1 AND source_status='missing'`, 1, oldTrackID)
}
