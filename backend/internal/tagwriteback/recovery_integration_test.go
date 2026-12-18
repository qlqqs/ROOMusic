package tagwriteback

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
)

func (fixture *writebackFixture) startWrite(t *testing.T) *Run {
	t.Helper()
	checkWriteback(t, fixture.lib.SaveTagWriteback(t.Context(), fixture.root, true))
	run, err := NewRunner(fixture.service).Start(t.Context(), fixture.actor, uuid.New(), "ui", "write", Scope{Type: "library"})
	checkWriteback(t, err)
	if run.State != "running" || run.TotalFiles != 2 || run.RestorableFiles != 0 {
		t.Fatalf("初始状态错误 %+v", run)
	}
	return run
}

func restartWriteback(t *testing.T, db *sql.DB, data, id string) *Run {
	t.Helper()
	service := New(db, data)
	checkWriteback(t, service.Cleanup(t.Context()))
	runner := NewRunner(service)
	_, err := runner.advance(t.Context())
	checkWriteback(t, err)
	run, err := runner.Get(t.Context(), id)
	checkWriteback(t, err)
	return run
}

func TestPostgreSQLTagWritebackBackupRestart(t *testing.T) {
	ctx := t.Context()
	address := postgrestest.NewDatabase(t, "writeback_restore_")
	fixture := writebackFixtureAt(t, address)
	fixture.album(t)
	first, second := filepath.Join(fixture.dir, "01.flac"), filepath.Join(fixture.dir, "02.flac")
	unchanged := unchangedFiles(t, first, second)
	run := fixture.startWrite(t)
	service := backup.NewService(config.Backup{Directory: t.TempDir(), DatabaseURL: address, PGBinDirectory: os.Getenv("ROOMUSIC_TEST_PG_BIN_DIR"), Location: time.UTC, KeepDays: 14}, nil)
	archive, err := service.RunNow(ctx, fixture.db, backup.SourceManual)
	checkWriteback(t, err)
	canceled, err := NewRunner(fixture.service).Cancel(ctx, run.ID)
	checkWriteback(t, err)
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, false))
	if canceled.State != "canceled" || fixture.scalar(t, `SELECT tag_writeback_enabled FROM library_roots`) != "false" {
		t.Fatal("取消或撤权未生效")
	}
	checkWriteback(t, fixture.db.Close())
	session, err := service.PrepareRestore(ctx, archive.Name)
	checkWriteback(t, err)
	defer session.Close()
	_, err = session.Restore(ctx)
	checkWriteback(t, err)
	db, err := postgres.Connect(ctx, address)
	checkWriteback(t, err)
	defer db.Close()
	restored := restartWriteback(t, db, fixture.service.dataDirectory, run.ID)
	if restored.State != "canceled" || restored.Reason == nil || *restored.Reason != "backup_restored" || restored.FinishedAt == nil || restored.ProcessedFiles != 0 {
		t.Fatalf("历史写入在恢复后未被终止 %+v", restored)
	}
	unchanged()
}

func TestPostgreSQLTagWritebackCheckpointRestart(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	batch := fixture.album(t)
	run := fixture.startWrite(t)
	batch.RunID, batch.Limit = run.ID, 1
	batch.Checkpoint = func(ctx context.Context, tx *sql.Tx, result batchResult) error {
		return checkpoint(ctx, tx, run.ID, result, []byte(`{}`), []byte(`{}`))
	}
	result, err := fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	if result.Done || result.Summary.ChangedFiles != 1 {
		t.Fatalf("首批检查点错误 %+v", result)
	}
	first := filepath.Join(fixture.dir, "01.flac")
	unchanged := unchangedFiles(t, first)
	resumed := restartWriteback(t, fixture.db, fixture.service.dataDirectory, run.ID)
	if resumed.State != "succeeded" || resumed.ChangedFiles != 2 || resumed.ProcessedFiles != 2 || resumed.RestorableFiles != 2 ||
		!slices.Equal(readTags(t, filepath.Join(fixture.dir, "02.flac"))["ALBUM"], []string{"Corrected"}) {
		t.Fatalf("普通重启未从检查点续跑 %+v", resumed)
	}
	unchanged()
}

func TestPostgreSQLTagWritebackFailedRestoreReconciliation(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	fixture.album(t)
	write := fixture.startWrite(t)
	runner := NewRunner(fixture.service)
	_, err := runner.advance(ctx)
	checkWriteback(t, err)
	restore, err := runner.Start(ctx, fixture.actor, uuid.New(), "ui", "restore", Scope{Type: "run", RunID: write.ID})
	checkWriteback(t, err)
	fixture.exec(t, `CREATE FUNCTION interrupt_restore() RETURNS trigger LANGUAGE plpgsql AS $$
	 BEGIN RAISE EXCEPTION 'restore interrupted'; END $$;
	 CREATE TRIGGER interrupt_restore BEFORE DELETE ON tag_writeback_files FOR EACH ROW EXECUTE FUNCTION interrupt_restore()`)
	if _, err = runner.advance(ctx); err == nil {
		t.Fatal("恢复发布事务应回滚")
	}
	if scan, err := fixture.lib.StartScan(ctx, library.StartOptions{Mode: library.ScanModeFull}); !errors.Is(err, library.ErrCoordinationUnavailable) || scan.Started {
		t.Fatalf("扫描抢先处理未决恢复 %+v %v", scan, err)
	}
	failed, err := runner.Get(ctx, restore.ID)
	checkWriteback(t, err)
	if failed.State != "failed" || failed.ChangedFiles != 0 || fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files WHERE state='writing' AND original_tags#>>'{Tags,ALBUM,0}'='Original'`) != "2" {
		t.Fatalf("失败后原值或统计不正确 %+v", failed)
	}
	info, err := os.Stat(filepath.Join(fixture.dir, "01.flac"))
	checkWriteback(t, err)
	fixture.exec(t, `DROP TRIGGER interrupt_restore ON tag_writeback_files`)
	fixture.exec(t, `UPDATE tracks SET source_size=$1,source_modified_at=$2 WHERE relative_path='01.flac'`,
		info.Size(), info.ModTime().Truncate(time.Microsecond))
	finished := restartWriteback(t, fixture.db, fixture.service.dataDirectory, restore.ID)
	if finished.State != "failed" || finished.ProcessedFiles != 2 || finished.ChangedFiles != 2 || finished.UnchangedFiles != 0 ||
		finished.ChangedFields["ALBUM"] != 2 || finished.ChangedFields["GENRE"] != 2 || fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files`) != "0" {
		t.Fatalf("旧、新快照补偿未准确记在失败运行上 %+v", finished)
	}
	origin, err := runner.Get(ctx, write.ID)
	checkWriteback(t, err)
	if origin.Restorable || origin.RestorableFiles != 0 {
		t.Fatalf("补偿后原写入仍可恢复 %+v", origin)
	}
	for _, name := range []string{"01.flac", "02.flac"} {
		if !slices.Equal(readTags(t, filepath.Join(fixture.dir, name))["ALBUM"], []string{"Original"}) {
			t.Fatalf("未恢复原值 %s", name)
		}
	}
}

func prepareWritebackCopies(t *testing.T, service *Service, batch batchRequest, result *batchResult) ([]source, []*preparedFile) {
	t.Helper()
	ctx := t.Context()
	items, err := service.page(ctx, batch, false, result)
	checkWriteback(t, err)
	prior, err := service.priorFiles(ctx, items)
	checkWriteback(t, err)
	var files []*preparedFile
	for index := range items {
		item := &items[index]
		opened, reason := service.inspect(item)
		if reason != "" {
			t.Fatal(reason)
		}
		t.Cleanup(opened.close)
		file := &preparedFile{item: item, opened: opened, pending: pending{RunID: batch.RunID}}
		checkWriteback(t, service.snapshotFile(ctx, file, prior[item.key()]))
		files = append(files, file)
	}
	checkWriteback(t, service.registerFiles(ctx, files))
	for _, file := range files {
		checkWriteback(t, service.prepareCopy(ctx, file))
	}
	checkWriteback(t, service.saveCopies(ctx, files))
	return items, files
}

func TestPostgreSQLTagWritebackSyncFailure(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	batch := fixture.album(t)
	run := fixture.startWrite(t)
	batch.RunID = run.ID
	service, unlock, err := fixture.service.claim(ctx)
	checkWriteback(t, err)
	defer unlock()
	var result batchResult
	items, files := prepareWritebackCopies(t, service, batch, &result)
	checkWriteback(t, files[0].opened.dir.Close())
	batch.Checkpoint = func(context.Context, *sql.Tx, batchResult) error {
		t.Fatal("目录同步失败仍提交检查点")
		return nil
	}
	err = service.publish(ctx, items, files, batch, &result)
	if !errors.Is(err, fs.ErrClosed) || !files[0].published || !files[1].published || result.Summary.ChangedFiles != 0 {
		t.Fatalf("未命中替换后的目录同步失败：%v %+v", err, result)
	}
	if fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files WHERE state='writing' AND pending IS NOT NULL AND original_tags#>>'{Tags,ALBUM,0}'='Original'`) != "2" {
		t.Fatal("同步前删除了原值或提前完成登记")
	}
	if scan, err := fixture.lib.StartScan(ctx, library.StartOptions{Mode: library.ScanModeFull}); !errors.Is(err, library.ErrCoordinationUnavailable) || scan.Started {
		t.Fatalf("未决文件进入扫描 %+v %v", scan, err)
	}
	first := filepath.Join(fixture.dir, "01.flac")
	checkWriteback(t, taglib.WriteTags(first, tags{"ALBUM": {"External change"}}, 0))
	unchanged := unchangedFiles(t, first)
	checkWriteback(t, service.Cleanup(ctx))
	if fixture.scalar(t, `SELECT string_agg(state,',' ORDER BY relative_path) FROM tag_writeback_files WHERE pending IS NULL`) != "superseded,done" {
		t.Fatal("第三种现场阻塞对账或被当作已发布")
	}
	runner := NewRunner(service)
	_, err = runner.advance(ctx)
	checkWriteback(t, err)
	finished, err := runner.Get(ctx, run.ID)
	checkWriteback(t, err)
	if finished.State != "succeeded" || finished.ProcessedFiles != 2 || finished.ChangedFiles != 1 || finished.UnchangedFiles != 0 || finished.Skipped["superseded"] != 1 || finished.ChangedFields["ALBUM"] != 1 || finished.RestorableFiles != 1 {
		t.Fatalf("补偿统计或后续推进错误 %+v", finished)
	}
	unchanged()
	fixture.exec(t, `DELETE FROM library_parse_cache`)
	fixture.scan(t, library.ScanModeFull)
	if fixture.scalar(t, `SELECT string_agg(observation->>'Album',',' ORDER BY relative_path) FROM library_parse_cache`) != "External change,Original" {
		t.Fatal("扫描未区分外部改动与自身写入")
	}
}
