package library

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestPostgreSQLScanWaitsForYoungFilesAndRescansAffectedDirectories(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "waiting-for-write")
	clock := newDirectoryTestClock()
	s := scannerTestApplication(f).WithDirectoryWatchClock(clock).WithWriteQuietPeriod(2 * time.Minute)
	const oldPath = "Old/01.flac"
	const newPath = "New/01.flac"
	writeDirectoryTrack(t, root, oldPath, "Old", 1)
	boundaryCompletedScan(t, s)
	before := readTracks(t, f, root.ID)
	if len(before) != 1 || before[0].Path != oldPath || before[0].Status != "present" || before[0].Fingerprint == "" {
		t.Fatalf("首次扫描曲目 = %+v", before)
	}

	writeDirectoryTrack(t, root, oldPath, "Old", 2)
	writeDirectoryTrack(t, root, newPath, "New", 3)
	for path, modified := range map[string]time.Time{oldPath: clock.Now().Add(-30 * time.Second), newPath: clock.Now()} {
		directoryOK(t, os.Chtimes(filepath.Join(root.Path, path), modified, modified))
	}
	first := boundaryCompletedScan(t, s)
	if got := readTracks(t, f, root.ID); !reflect.DeepEqual(got, before) {
		t.Errorf("写入中的扫描曲目 = %+v，期望保留 %+v", got, before)
	}
	report, err := s.GetScanReport(t.Context(), first, 1, 20)
	directoryOK(t, err)
	if report.Files.WaitingForWrite != 2 || report.Tracks.Missing != 0 {
		t.Errorf("写入中的报告 = %+v，期望等待 2 个、缺失 0 首", report)
	}

	// 已稳定的无关目录晚于首次扫描出现，用来区分全根扫描与按目录补扫。
	writeDirectoryTrack(t, root, "Unrelated/01.flac", "Unrelated", 4)
	clock.advance(2*time.Minute - time.Millisecond)
	s.handleWatchedRoot(t.Context(), root.ID, clock.Now())
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM scan_runs", 2)

	clock.advance(time.Millisecond)
	s.handleWatchedRoot(t.Context(), root.ID, clock.Now())
	second := latestDirectoryScan(t, f)
	if second == first {
		t.Fatal("最年轻的文件满 2 分钟后没有启动补扫")
	}
	waitDirectoryScan(t, s, second, "succeeded")
	ids := presentTrackIDs(t, f, root.ID)
	requireTrackAt(t, ids, oldPath, before[0].ID)
	if len(ids) != 2 || ids[newPath] == "" {
		t.Errorf("补扫后在库曲目 = %v，期望只含新旧两个路径", ids)
	}
	report, err = s.GetScanReport(t.Context(), second, 1, 20)
	directoryOK(t, err)
	if report.Files.WaitingForWrite != 0 {
		t.Errorf("补扫后等待数 = %d，期望 0", report.Files.WaitingForWrite)
	}
	s.handleWatchedRoot(t.Context(), root.ID, clock.Now())
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM scan_runs", 3)
}
