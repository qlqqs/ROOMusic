package library

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

// observedInScan 返回本轮看到的曲目数，按有效观察时间算。
func observedInScan(t *testing.T, f *libraryFixture, root registeredRoot, scanID string) int {
	t.Helper()
	var count int
	directoryOK(t, f.database.QueryRowContext(context.WithoutCancel(t.Context()), `SELECT count(*) FROM tracks t WHERE source_root_id=$1
		AND `+ingest.TrackObservedAtSQL+`>=(SELECT started_at FROM scan_runs WHERE id=$2)`, root.ID, scanID).Scan(&count))
	return count
}

// 未变的发行攒成一批写入观察时间；其中一张写不进去时，其余照常算看到。
func TestPostgreSQLScanTouchesUnchangedCandidatesInBatches(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "touch-batch")
	s, logs := newIncrementalTestService(t, f)
	for i := 1; i <= 5; i++ {
		directoryStateTrack(t, root, fmt.Sprintf("A%d", i), fmt.Sprintf("Track %d", i), byte(i))
	}
	scanDirectoryMode(t, s, ScanModeFull)
	// 语句级触发器记下每条更新改了多少行；影响 0 行的更新不算。
	directoryExec(t, f, `CREATE TABLE touch_log(affected bigint);
		CREATE FUNCTION log_touch() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO touch_log SELECT count(*) FROM new_rows HAVING count(*)>0; RETURN NULL; END $$;
		CREATE TRIGGER log_touch AFTER UPDATE ON tracks REFERENCING NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION log_touch()`)

	forgetDirectoryStates(t, f, root.ID)
	succeeded, summary := runIncrementalTestScan(t, s, logs, root)
	if summary.CandidatesSkipped != 5 || summary.CandidatesWritten != 0 {
		t.Fatalf("五张发行应全部跳过写入：%+v", summary)
	}
	if got := scanBatchText(t, f, `SELECT coalesce(string_agg(affected::text,','),'') FROM touch_log`); got != "5" {
		t.Errorf("观察时间的更新依次改了 %s 行，期望一条语句改 5 行", got)
	}
	if got := observedInScan(t, f, root, succeeded.ID); got != 5 {
		t.Errorf("本轮看到 %d 首，期望 5 首", got)
	}

	directoryExec(t, f, `CREATE FUNCTION reject_touch() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.relative_path LIKE 'A3/%' THEN RAISE EXCEPTION 'synthetic touch failure'; END IF; RETURN NEW; END $$;
		CREATE TRIGGER reject_touch BEFORE UPDATE OF observed_at ON tracks FOR EACH ROW EXECUTE FUNCTION reject_touch()`)
	forgetDirectoryStates(t, f, root.ID)
	failed := waitDirectoryScan(t, s, startDirectoryScan(t, s, StartOptions{Mode: ScanModeIncremental}), "incomplete")
	if skipped := logs.summary(t, failed.ID, root.ID).CandidatesSkipped; skipped != 4 {
		t.Errorf("一张写不进去时跳过 %d 张，期望 4 张", skipped)
	}
	if got := observedInScan(t, f, root, failed.ID); got != 4 {
		t.Errorf("一张写不进去时本轮看到 %d 首，期望 4 首", got)
	}
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_runs WHERE id=$1 AND error_message=$2`, 1, failed.ID, ingest.ScanPartialMessage)
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1`, 1, failed.ID)
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND kind='catalog_write_failure' AND relative_path='A3'`, 1, failed.ID)
	requireNoMissingTracks(t, f, root.ID)
}

// 取消扫描时，已经判定未变、还攒着没写的发行仍要记下观察时间。
func TestPostgreSQLScanTouchesUnchangedCandidatesWhenCanceled(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "touch-cancel")
	for i := 1; i <= 3; i++ {
		directoryStateTrack(t, root, fmt.Sprintf("A%d", i), fmt.Sprintf("Track %d", i), byte(i))
	}
	scanDirectoryMode(t, scannerTestApplication(f), ScanModeFull)
	forgetDirectoryStates(t, f, root.ID)
	directoryStateTrack(t, root, "New", "New Track", 9)

	trace := scanCancellationTrace{poll: make(chan context.Context, 1), candidate: make(chan context.Context, 1)}
	config, err := pgx.ParseConfig(f.databaseURL)
	directoryOK(t, err)
	config.Tracer = trace
	database := stdlib.OpenDB(*config)
	t.Cleanup(func() { directoryOK(t, database.Close()) })
	s := NewService(t.Context(), database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil))).WithWriteQuietPeriod(0)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		directoryOK(t, s.WaitForScans(ctx))
	})

	// 新发行的写入停在表锁上，此时三张未变的发行已经判定完，还没有写入。
	gate := beginDirectoryGate(t, f)
	_, err = gate.tx.ExecContext(t.Context(), `LOCK TABLE releases IN SHARE MODE`)
	directoryOK(t, err)
	id := startDirectoryScan(t, s, StartOptions{Mode: ScanModeIncremental})
	gate.wait(t)
	select {
	case <-trace.candidate:
	case <-time.After(10 * time.Second):
		t.Fatal("停住的语句不是新发行的写入")
	}
	if got := observedInScan(t, f, root, id); got != 0 {
		t.Fatalf("保存结束前已写入 %d 首的观察时间，期望仍攒着", got)
	}
	result, err := s.CancelScan(t.Context(), id, "test-admin")
	if err != nil || !result.Requested {
		t.Fatalf("取消扫描：requested=%v err=%v", result.Requested, err)
	}
	select {
	case poll := <-trace.poll:
		select {
		case <-poll.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("取消轮询没有中断扫描")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("没有取消轮询")
	}
	gate.release(t)
	waitDirectoryScan(t, s, id, "canceled")
	if got := observedInScan(t, f, root, id); got < 3 {
		t.Errorf("取消后只有 %d 首记下了观察时间，期望三张未变的发行都记下", got)
	}
	requireNoMissingTracks(t, f, root.ID)
}
