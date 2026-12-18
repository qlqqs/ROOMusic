package app

import (
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestPostgreSQLTrackSourceCreatedAtSurvivesTagEdits(t *testing.T) {
	application := newIntegrationTestApplication(t, withPausedScanTimers)
	admin := application.createUser(t, "admin")
	folder := createLibraryDirectory(t, application, "建立时间")
	root := createRoot(t, application, admin, folder, "source-created-at")
	const relativePath = "Album/01.flac"
	path := filepath.Join(folder, relativePath)
	writeSyntheticTrack(t, path, 32, "ALBUM=Album", "TITLE=Original", "ARTIST=Artist", "TRACKNUMBER=1")
	modified := time.Now().Add(-time.Hour)
	requireCurationOK(t, os.Chtimes(path, modified, modified))
	originalFile, err := os.Stat(path)
	requireCurationOK(t, err)

	var stat unix.Statx_t
	want := originalFile.ModTime()
	if err := unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_BTIME, &stat); err == nil && stat.Mask&unix.STATX_BTIME != 0 {
		want = time.Unix(stat.Btime.Sec, int64(stat.Btime.Nsec))
	}
	want = want.UTC().Truncate(time.Microsecond)

	readTrack := func() (id, title string, createdAt time.Time) {
		t.Helper()
		var stored sql.NullTime
		err := application.database.QueryRowContext(t.Context(), `SELECT id::text,title,source_created_at FROM tracks
			WHERE source_root_id=$1::uuid AND relative_path=$2 AND source_status='present'`, root, relativePath).Scan(&id, &title, &stored)
		requireCurationOK(t, err)
		if !stored.Valid {
			t.Fatal("在场曲目的文件建立时间为 NULL")
		}
		return id, title, stored.Time
	}
	rescan := func() {
		t.Helper()
		started := application.request(t, http.MethodPost, "/api/v1/scans", map[string]string{"mode": "full"}, &admin, nil)
		if started.Code != http.StatusAccepted {
			t.Fatalf("启动完整重扫返回 HTTP %d：%s", started.Code, started.Body)
		}
		if status := waitForScanToFinish(t, application, decodeJSONMap(t, started)["id"].(string)); status != "succeeded" {
			t.Fatalf("完整重扫终态为 %s", status)
		}
	}
	runScan(t, application, &admin)
	id, _, createdAt := readTrack()
	if !createdAt.Equal(want) {
		t.Fatalf("首次扫描记录的文件建立时间为 %v，文件时间为 %v", createdAt, want)
	}

	replacement := filepath.Join(filepath.Dir(path), ".replacement.flac")
	writeSyntheticTrack(t, replacement, 32, "ALBUM=Album", "TITLE=Edited externally", "ARTIST=Artist", "TRACKNUMBER=1")
	requireCurationOK(t, os.Rename(replacement, path))
	externalFile, err := os.Stat(path)
	requireCurationOK(t, err)
	if os.SameFile(originalFile, externalFile) {
		t.Fatal("外部改标签应替换原文件的 inode")
	}
	rescan()
	if gotID, title, got := readTrack(); gotID != id || title != "Edited externally" || !got.Equal(createdAt) {
		t.Fatalf("外部改标签后重扫得到曲目 %s、标题 %q、文件建立时间 %v，期望 %s、%q、%v", gotID, title, got, id, "Edited externally", createdAt)
	}

	mustExec(t, application, `UPDATE library_roots SET tag_writeback_enabled=true WHERE id=$1`, root)
	mustExec(t, application, `UPDATE catalog_field_layers SET shown=false WHERE field='title' AND track_id IS NULL`)
	mustExec(t, application, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
	 SELECT id,'title','manual','',1,'"Edited by ROOMusic"',true,true FROM releases`)
	finishTagWritebackRun(t, application, &admin, "write", map[string]string{"type": "library"})
	writtenFile, err := os.Stat(path)
	requireCurationOK(t, err)
	if !os.SameFile(externalFile, writtenFile) {
		t.Fatal("标签回写应原地写回，保留文件的 inode")
	}
	rescan()
	if gotID, _, got := readTrack(); gotID != id || !got.Equal(createdAt) {
		t.Errorf("标签回写后重扫得到曲目 %s、文件建立时间 %v，期望 %s、%v", gotID, got, id, createdAt)
	}
}
