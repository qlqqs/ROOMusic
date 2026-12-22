package library

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 整理阶段的停点按语句开头匹配，触发器按语句级执行，暂存为空也会进入。
const (
	modelAlignStatement = "WITH plans AS%"
	planningStatement   = "UPDATE scan_observations o SET previous_release_id%"
	cueAlignStatement   = "UPDATE scan_observations parent%"
	// 停住的时长远大于取消期限；中断失败时用例会因超时失败，而不是等语句跑完后通过。
	organizingStall = "PERFORM pg_sleep(60)"
)

// installOrganizingBarrier 在匹配的整理语句开始时执行 action，返回移除函数。
func installOrganizingBarrier(t *testing.T, fixture *libraryFixture, statement, action string) func() {
	t.Helper()
	directoryExec(t, fixture, `CREATE FUNCTION organizing_barrier() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF current_query() LIKE '`+statement+`' THEN `+action+`; END IF; RETURN NULL; END $$;
		CREATE TRIGGER organizing_barrier BEFORE UPDATE ON scan_observations
		FOR EACH STATEMENT EXECUTE FUNCTION organizing_barrier()`)
	remove := func() {
		_, err := fixture.database.ExecContext(context.Background(), `DROP TRIGGER IF EXISTS organizing_barrier ON scan_observations;
			DROP FUNCTION IF EXISTS organizing_barrier()`)
		directoryOK(t, err)
	}
	t.Cleanup(remove)
	return remove
}

// recordScanFinalizers 记录把扫描写成终态的后端。
func recordScanFinalizers(t *testing.T, fixture *libraryFixture) {
	t.Helper()
	directoryExec(t, fixture, `CREATE TABLE organizing_finalizers(scan_run_id uuid,pid int);
		CREATE FUNCTION record_organizing_finalizer() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO organizing_finalizers VALUES(NEW.id,pg_backend_pid()); RETURN NEW; END $$;
		CREATE TRIGGER record_organizing_finalizer AFTER UPDATE ON scan_runs FOR EACH ROW
		WHEN (OLD.status='running' AND NEW.status<>'running') EXECUTE FUNCTION record_organizing_finalizer()`)
}

// waitOrganizingStall 等到匹配的语句停在 pg_sleep 中，返回执行它的后端。
func waitOrganizingStall(t *testing.T, fixture *libraryFixture, statement string) int {
	t.Helper()
	var pid int
	waitDirectoryCondition(t, "整理语句停住", func() bool {
		err := fixture.database.QueryRowContext(t.Context(), `SELECT COALESCE(max(pid),0) FROM pg_stat_activity
			WHERE datname=current_database() AND wait_event='PgSleep' AND query LIKE $1`, statement).Scan(&pid)
		directoryOK(t, err)
		return pid != 0
	})
	return pid
}

func holdsScanLock(t *testing.T, fixture *libraryFixture, pid int) bool {
	t.Helper()
	var held bool
	directoryOK(t, fixture.database.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT FROM pg_locks WHERE pid=$1 AND locktype='advisory'
		AND granted AND classid::bigint=$2 AND objsubid=2)`, pid, int64(scanAdvisoryLockClass)).Scan(&held))
	return held
}

// requireInterruptedScan 核对被中断的扫描：终态、同一 holder 收尾、暂存已清、没有数据库故障诊断、没有中断失败告警。
func requireInterruptedScan(t *testing.T, fixture *libraryFixture, logs *bytes.Buffer, scanID string, holder int, status string) {
	t.Helper()
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_runs WHERE id=$1 AND status=$2 AND finished_at IS NOT NULL`, 1, scanID, status)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM organizing_finalizers WHERE scan_run_id=$1 AND pid=$2`, 1, scanID, holder)
	assertScanInterruptionStaging(t, fixture, scanID, 0)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1
		AND kind IN ('staging_write_failure','catalog_write_failure')`, 0, scanID)
	if holdsScanLock(t, fixture, holder) {
		t.Fatalf("worker 退出后 holder %d 仍持有扫描协调锁", holder)
	}
	if strings.Contains(logs.String(), "library.scan.interrupt_failed") {
		t.Fatalf("中断请求失败：%s", logs)
	}
}

var organizingStops = []struct{ name, statement string }{
	{"方案对齐", modelAlignStatement},
	{"身份规划", planningStatement},
}

func TestPostgreSQLCancelDuringOrganizingStatementInterrupts(t *testing.T) {
	for _, stop := range organizingStops {
		t.Run(stop.name, func(t *testing.T) {
			fixture := newLibraryFixture(t)
			root := insertScannerRoot(t, fixture, "organizing-cancel")
			writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "Track", album: "Album", track: 1})
			service := scannerTestApplication(fixture)
			var logs bytes.Buffer
			service.logger = slog.New(slog.NewTextHandler(&logs, nil))
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
				defer cancel()
				directoryOK(t, service.WaitForScans(ctx))
			})
			recordScanFinalizers(t, fixture)
			remove := installOrganizingBarrier(t, fixture, stop.statement, organizingStall)

			scanID := startDirectoryScan(t, service, StartOptions{Mode: ScanModeIncremental})
			holder := waitOrganizingStall(t, fixture, stop.statement)
			if !holdsScanLock(t, fixture, holder) {
				t.Fatalf("停住的语句不在持锁的 holder %d 上执行", holder)
			}
			canceledAt := time.Now()
			result, err := service.CancelScan(t.Context(), scanID, "test-admin")
			if err != nil || !result.Requested {
				t.Fatalf("持久化扫描取消请求：requested=%v err=%v", result.Requested, err)
			}
			var status string
			for {
				// 先看锁再看状态：状态仍为 running 时锁必须还在同一后端。
				held := holdsScanLock(t, fixture, holder)
				directoryOK(t, fixture.database.QueryRowContext(t.Context(), `SELECT status FROM scan_runs WHERE id=$1`, scanID).Scan(&status))
				if status != "running" {
					break
				}
				if !held {
					t.Fatalf("扫描仍在运行时 holder %d 失去了扫描协调锁", holder)
				}
				if time.Since(canceledAt) > 5*time.Second {
					t.Fatal("取消 5 秒后扫描仍在运行")
				}
				time.Sleep(10 * time.Millisecond)
			}
			elapsed := time.Since(canceledAt)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			directoryOK(t, service.WaitForScans(ctx))
			t.Logf("取消到终态 %s", elapsed)
			requireInterruptedScan(t, fixture, &logs, scanID, holder, "canceled")

			remove()
			boundaryCompletedScan(t, service)
		})
	}
}

func TestPostgreSQLShutdownDuringOrganizingStatementExits(t *testing.T) {
	for _, stop := range organizingStops {
		t.Run(stop.name, func(t *testing.T) {
			fixture := newLibraryFixture(t)
			root := insertScannerRoot(t, fixture, "organizing-shutdown")
			writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "Track", album: "Album", track: 1})
			var logs bytes.Buffer
			scanContext, shutdown := context.WithCancel(context.Background())
			defer shutdown()
			service := NewService(scanContext, fixture.database, filepath.Join(fixture.allowedRoot, "data"), slog.New(slog.NewTextHandler(&logs, nil))).
				WithWriteQuietPeriod(0)
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
				defer cancel()
				directoryOK(t, service.WaitForScans(ctx))
			})
			recordScanFinalizers(t, fixture)
			remove := installOrganizingBarrier(t, fixture, stop.statement, organizingStall)

			scanID := startDirectoryScan(t, service, StartOptions{Mode: ScanModeIncremental})
			holder := waitOrganizingStall(t, fixture, stop.statement)
			stoppedAt := time.Now()
			shutdown()
			// 与应用停机相同的等待期限。
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if err := service.WaitForScans(ctx); err != nil {
				t.Fatalf("停机 %s 后 worker 仍未退出：%v", time.Since(stoppedAt), err)
			}
			t.Logf("停机到 worker 退出 %s", time.Since(stoppedAt))
			// 停机只表示扫描未完成；没有持久化取消请求时不写 canceled。
			requireInterruptedScan(t, fixture, &logs, scanID, holder, "incomplete")
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_runs WHERE id=$1 AND error_message='scan_incomplete'`, 1, scanID)

			remove()
			boundaryCompletedScan(t, scannerTestApplication(fixture))
		})
	}
}

func TestPostgreSQLOrganizingStatementFailureRecordsDiagnostic(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "organizing-failure")
	writeAudio(t, root, "Album/01.flac", audioFile{seed: 1, title: "Track", album: "Album", track: 1})
	service := scannerTestApplication(fixture)
	installOrganizingBarrier(t, fixture, cueAlignStatement, `RAISE EXCEPTION '受控的整理语句失败'`)

	scanID := startDirectoryScan(t, service, StartOptions{Mode: ScanModeIncremental})
	waitDirectoryScan(t, service, scanID, "incomplete")
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1
		AND kind='staging_write_failure' AND message='无法对齐 CUE 父来源'`, 1, scanID)
}

// startInterruptHolder 返回固定连接上的可中断执行器；pid 为 0 时用连接自己的后端。
func startInterruptHolder(t *testing.T, fixture *libraryFixture, pid int32, logs *bytes.Buffer) (interruptibleScanExecutor, int32) {
	t.Helper()
	connection, err := fixture.database.Conn(t.Context())
	directoryOK(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	var own int32
	directoryOK(t, connection.QueryRowContext(t.Context(), `SELECT pg_backend_pid()`).Scan(&own))
	if pid == 0 {
		pid = own
	}
	return interruptibleScanExecutor{holder: uncancelableScanExecutor{connection}, control: fixture.database,
		logger: slog.New(slog.NewTextHandler(logs, nil)), scanID: "interrupt-test", backendPID: pid}, own
}

// runCanceledStatement 在执行器上运行语句，语句开始后取消上下文，返回耗时与错误。
func runCanceledStatement(t *testing.T, fixture *libraryFixture, executor interruptibleScanExecutor, own int32, statement string) (time.Duration, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type outcome struct {
		err     error
		elapsed time.Duration
	}
	done := make(chan outcome, 1)
	go func() {
		start := time.Now()
		_, err := executor.ExecContext(ctx, statement)
		done <- outcome{err, time.Since(start)}
	}()
	waitDirectoryCondition(t, "语句开始执行", func() bool {
		var active bool
		directoryOK(t, fixture.database.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT FROM pg_stat_activity
			WHERE pid=$1 AND state='active' AND wait_event='PgSleep')`, own).Scan(&active))
		return active
	})
	cancel()
	result := <-done
	return result.elapsed, result.err
}

func TestPostgreSQLScanInterruptFailureLetsStatementFinish(t *testing.T) {
	fixture := newLibraryFixture(t)
	var logs bytes.Buffer
	// pid -1 不是任何后端，pg_cancel_backend 返回 false，中断请求每次都失败。
	executor, own := startInterruptHolder(t, fixture, -1, &logs)
	elapsed, err := runCanceledStatement(t, fixture, executor, own, `SELECT pg_sleep(2.5)`)
	if err != nil {
		t.Fatalf("中断失败时语句应照旧完成，得到 %v", err)
	}
	if elapsed < 2500*time.Millisecond {
		t.Fatalf("语句只运行了 %s，未跑完", elapsed)
	}
	if warnings := strings.Count(logs.String(), "event=library.scan.interrupt_failed"); warnings != 1 || !strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("中断失败告警 %d 条，期望 1 条 WARN：%s", warnings, &logs)
	}
	var pid int32
	directoryOK(t, executor.holder.QueryRowContext(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid))
	if pid != own {
		t.Fatalf("holder 后端从 %d 变成 %d", own, pid)
	}
}

func TestPostgreSQLScanInterruptKeepsHolderUsable(t *testing.T) {
	fixture := newLibraryFixture(t)
	var logs bytes.Buffer
	executor, own := startInterruptHolder(t, fixture, 0, &logs)
	elapsed, err := runCanceledStatement(t, fixture, executor, own, `SELECT pg_sleep(60)`)
	if !errors.Is(err, context.Canceled) || elapsed > 5*time.Second {
		t.Fatalf("被中断的语句返回 %v，耗时 %s；期望 context.Canceled 且 5 秒内返回", err, elapsed)
	}
	// 跨过一次重发间隔，迟到的取消信号不能打断 holder 的下一条语句，连接也不能被换掉。
	var pid int32
	directoryOK(t, executor.holder.QueryRowContext(context.Background(), `SELECT pg_backend_pid() FROM pg_sleep(1.5)`).Scan(&pid))
	if pid != own {
		t.Fatalf("holder 后端从 %d 变成 %d", own, pid)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := executor.ExecContext(canceled, `SELECT 1`); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消时开始新语句返回 %v，期望 context.Canceled", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("中断成功时不应有日志：%s", &logs)
	}
}
