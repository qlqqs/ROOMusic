package tagwriteback

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
)

func unchangedFiles(t *testing.T, names ...string) func() {
	t.Helper()
	contents := map[string][]byte{}
	modified := map[string]time.Time{}
	for _, name := range names {
		contents[name] = readAudio(t, name)
		info, err := os.Stat(name)
		checkWriteback(t, err)
		modified[name] = info.ModTime()
	}
	return func() {
		t.Helper()
		for _, name := range names {
			info, err := os.Stat(name)
			checkWriteback(t, err)
			if !info.ModTime().Equal(modified[name]) || !bytes.Equal(readAudio(t, name), contents[name]) {
				t.Errorf("跳过项被修改 %s", filepath.Base(name))
			}
		}
	}
}

func (fixture *writebackFixture) skip(t *testing.T, batch batchRequest, reason string, count int) {
	t.Helper()
	preview, err := fixture.service.PreviewRelease(t.Context(), batch.ReleaseIDs[0])
	checkWriteback(t, err)
	result, err := fixture.service.writeBatch(t.Context(), batch)
	checkWriteback(t, err)
	if preview.Summary.Skipped[reason] != count || result.Summary.Skipped[reason] != count || result.Summary.ChangedFiles != 0 {
		t.Fatalf("期望跳过 %s %d 项，预览 %+v，执行 %+v", reason, count, preview.Summary, result.Summary)
	}
}

func TestPostgreSQLTagWritebackRootAndGuards(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	batch := fixture.album(t)
	first, second := filepath.Join(fixture.dir, "01.flac"), filepath.Join(fixture.dir, "02.flac")
	assertBoth := unchangedFiles(t, first, second)
	fixture.skip(t, batch, "root_not_authorized", 2)
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	checkWriteback(t, os.Chmod(fixture.dir, 0555))
	if ok, _, _ := library.ProbeTarget(fixture.dir); ok {
		fixture.exec(t, `UPDATE library_roots SET path=path||'/unwritable'`)
	}
	fixture.skip(t, batch, "root_unwritable", 2)
	checkWriteback(t, os.Chmod(fixture.dir, 0700))
	fixture.exec(t, `UPDATE library_roots SET path=$1`, fixture.dir)
	for _, guard := range []string{"scan", "backup", "redo"} {
		t.Run(guard, func(t *testing.T) {
			tx, err := fixture.db.BeginTx(ctx, nil)
			checkWriteback(t, err)
			defer tx.Rollback()
			switch guard {
			case "scan":
				locked, err := library.TryLockScanCoordination(ctx, tx)
				checkWriteback(t, err)
				if !locked {
					t.Fatal("未获得扫描锁")
				}
			case "backup":
				_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, postgres.BackupAdvisoryLockKey)
				checkWriteback(t, err)
			case "redo":
				fixture.exec(t, `INSERT INTO curation_redo_runs(id,mode,state,stage,requested_by,request_key) VALUES(gen_random_uuid(),'redo_settled','running','scan',$1,gen_random_uuid())`, fixture.actor)
				defer fixture.exec(t, `DELETE FROM curation_redo_runs`)
			}
			if _, err := fixture.service.writeBatch(ctx, batch); !errors.Is(err, ErrBusy) {
				t.Errorf("未返回可重试忙 %v", err)
			}
		})
	}
	assertBoth()
	if fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files`) != "0" {
		t.Fatal("跳过时产生登记")
	}
	batch.Limit = 1
	assertSecond := unchangedFiles(t, second)
	result, err := fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	if result.Done || result.Summary.ChangedFiles != 1 || result.Files[0].RelativePath != "01.flac" {
		t.Fatalf("首批 %+v", result)
	}
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, false))
	batch.Cursor = result.Next
	result, err = fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	if !result.Done || result.Summary.Skipped["root_not_authorized"] != 1 {
		t.Fatalf("撤销后仍写入 %+v", result)
	}
	assertFirst := unchangedFiles(t, first)
	batch.Cursor = 0
	result, err = fixture.service.restoreBatch(ctx, batch)
	checkWriteback(t, err)
	if result.Summary.Skipped["root_not_authorized"] != 1 {
		t.Fatalf("撤销后仍恢复 %+v", result)
	}
	assertFirst()
	assertSecond()
}

func TestPostgreSQLTagWritebackSkippedFiles(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	batch := fixture.album(t)
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	first, second := filepath.Join(fixture.dir, "01.flac"), filepath.Join(fixture.dir, "02.flac")
	assertBoth := unchangedFiles(t, first, second)
	fixture.exec(t, `UPDATE tracks SET source_kind='cue_virtual',cue_parent_relative_path=relative_path WHERE relative_path='01.flac'`)
	fixture.skip(t, batch, "cue_release", 2)
	summary, err := fixture.service.Summary(ctx, Scope{Type: "releases", ReleaseIDs: batch.ReleaseIDs})
	checkWriteback(t, err)
	if summary.Skipped["cue_release"] != 2 {
		t.Fatalf("CUE 未整张跳过 %+v", summary)
	}
	fixture.exec(t, `UPDATE tracks SET source_kind='physical',cue_parent_relative_path=NULL,content_fingerprint='wrong'`)
	result, err := fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	if result.Summary.Skipped["write_failed"] != 2 {
		t.Fatalf("未拒绝错误指纹 %+v", result)
	}
	assertBoth()
	entries, err := os.ReadDir(fixture.dir)
	checkWriteback(t, err)
	if len(entries) != 2 || fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files WHERE state IN ('writing','done')`) != "0" {
		t.Fatalf("错误指纹后残留副本或登记 %v", entries)
	}
	unsupported := filepath.Join(fixture.dir, "01.au")
	writeTone(t, unsupported, 1, "-c:a", "pcm_s16be")
	info, err := os.Stat(unsupported)
	checkWriteback(t, err)
	fixture.exec(t, `UPDATE tracks SET relative_path='01.au',source_size=$1,source_modified_at=$2,content_fingerprint=NULL WHERE relative_path='01.flac'`, info.Size(), info.ModTime().Truncate(time.Microsecond))
	assertUnsupported := unchangedFiles(t, unsupported)
	batch.Limit = 1
	fixture.skip(t, batch, "unsupported_format", 1)
	assertUnsupported()
}
