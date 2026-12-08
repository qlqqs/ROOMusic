package library

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
)

func TestPostgreSQLScanReclaimsStaging(t *testing.T) {
	for _, tc := range []struct {
		name, skipReason, retainSQL string
		retainedObservations        int
		retainedHeldSources         int
	}{
		{name: "多根清理后截断"},
		{name: "另一连接持有表锁", skipReason: "lock_or_timeout"},
		{name: "另一连接持有备份锁", skipReason: "backup_running"},
		{
			name: "另一扫描仍有观察",
			retainSQL: `INSERT INTO scan_observations(scan_run_id,root_id,organization_scope,relative_path,observation)
				SELECT s.id,r.id,'retained','retained/01.flac','{}' FROM scan_runs s CROSS JOIN library_roots r
				WHERE s.status='incomplete' ORDER BY r.id LIMIT 1;`,
			retainedObservations: 1,
		},
		{
			name: "另一扫描仅有保住来源",
			retainSQL: `INSERT INTO scan_held_sources(scan_run_id,root_id,kind,relative_path)
				SELECT s.id,r.id,'file','retained/01.flac' FROM scan_runs s CROSS JOIN library_roots r
				WHERE s.status='incomplete' ORDER BY r.id LIMIT 1;`,
			retainedHeldSources: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newLibraryFixture(t)
			service := scannerTestApplication(fixture)
			var logs bytes.Buffer
			service.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			first := insertScannerRoot(t, fixture, "reclaim-first")
			second := insertScannerRoot(t, fixture, "reclaim-second")
			directoryStateTrack(t, first, "First", "Song 1", 1)
			directoryStateTrack(t, second, "Second", "Song 2", 2)
			previous := insertRunningScan(t, fixture)
			directoryExec(t, fixture, `UPDATE scan_runs SET status='incomplete',finished_at=now() WHERE id=$1`, previous)
			directoryExec(t, fixture, `INSERT INTO scan_observations(scan_run_id,root_id,organization_scope,relative_path,observation)
				VALUES($1,$2,'old','old/01.flac','{}')`, previous, first.ID)
			directoryExec(t, fixture, `INSERT INTO scan_held_sources(scan_run_id,root_id,kind,relative_path)
				VALUES($1,$2,'file','old/01.flac')`, previous, second.ID)
			beforeSize, beforeNode := scanStagingHeap(t, fixture)
			if beforeSize == 0 {
				t.Fatal("夹具未在扫描前分配暂存堆")
			}
			if tc.retainSQL != "" {
				// 启动清理之后另行留下记录，使结束时的回收能看到它。
				directoryExec(t, fixture, `CREATE FUNCTION leave_other_scan_staging() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN `+tc.retainSQL+`
					RETURN NEW;
				END $$;
				CREATE TRIGGER leave_other_scan_staging AFTER UPDATE ON scan_runs
					FOR EACH ROW WHEN (OLD.status='running' AND NEW.status='succeeded')
					EXECUTE FUNCTION leave_other_scan_staging()`)
			}
			switch tc.skipReason {
			case "lock_or_timeout":
				// 共享锁允许两根正常写入和清理，但阻止收尾的排他锁。
				tx, err := fixture.database.BeginTx(t.Context(), nil)
				directoryOK(t, err)
				defer tx.Rollback()
				_, err = tx.ExecContext(t.Context(), `LOCK TABLE scan_observations IN ACCESS SHARE MODE`)
				directoryOK(t, err)
			case "backup_running":
				conn, err := fixture.database.Conn(t.Context())
				directoryOK(t, err)
				defer conn.Close()
				_, err = conn.ExecContext(t.Context(), `SELECT pg_advisory_lock($1::bigint)`, postgres.BackupAdvisoryLockKey)
				directoryOK(t, err)
				defer func() {
					_, err := conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1::bigint)`, postgres.BackupAdvisoryLockKey)
					directoryOK(t, err)
				}()
			}

			scan := scanDirectoryMode(t, service, ScanModeFull)
			assertDatabaseCount(t, fixture, `SELECT count(DISTINCT source_root_id) FROM tracks WHERE source_status='present'`, 2)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_observations`, tc.retainedObservations)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_held_sources`, tc.retainedHeldSources)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_observations WHERE scan_run_id=$1 AND relative_path='retained/01.flac'`,
				tc.retainedObservations, previous)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_held_sources WHERE scan_run_id=$1 AND relative_path='retained/01.flac'`,
				tc.retainedHeldSources, previous)
			afterSize, afterNode := scanStagingHeap(t, fixture)
			if tc.skipReason == "" && tc.retainedObservations == 0 {
				if afterSize != 0 || afterNode == beforeNode {
					t.Fatalf("截断后暂存堆大小 = %d，relfilenode = %d，扫描前 relfilenode = %d", afterSize, afterNode, beforeNode)
				}
			} else if afterSize == 0 || afterNode != beforeNode {
				t.Fatalf("应保留暂存堆，扫描后大小 = %d，relfilenode = %d，扫描前 relfilenode = %d", afterSize, afterNode, beforeNode)
			}
			if tc.skipReason != "" {
				want := "event=library.scan.staging_reclaim_skipped scan_run_id=" + scan.ID + " reason=" + tc.skipReason
				if !strings.Contains(logs.String(), want) {
					t.Fatalf("缺少回收跳过原因 %q\n%s", want, logs.String())
				}
			}
		})
	}
}

func scanStagingHeap(t *testing.T, fixture *libraryFixture) (size, node int64) {
	t.Helper()
	directoryOK(t, fixture.database.QueryRowContext(t.Context(),
		`SELECT pg_relation_size('scan_observations'), pg_relation_filenode('scan_observations')`).Scan(&size, &node))
	return size, node
}
