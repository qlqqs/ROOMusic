package library

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
)

func TestPostgreSQLScanIncompleteAudioDefersDirectoriesUntilComplete(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "incomplete-audio")
	service := scannerTestApplication(fixture)

	const existingPath = "Existing/02.flac"
	const newPath = "New/02.flac"
	completedFiles := []struct {
		path string
		data []byte
	}{
		{existingPath, parsertest.FLACWithAudio(t, [16]byte{21}, make([]byte, 8192),
			"TITLE=Second", "ARTIST=Artist", "ALBUM=Existing", "TRACKNUMBER=2")},
		{newPath, parsertest.FLACWithAudio(t, [16]byte{22}, make([]byte, 8192),
			"TITLE=Second", "ARTIST=Artist", "ALBUM=New", "TRACKNUMBER=2")},
	}
	writeAudio(t, root, "Existing/01.flac", audioFile{seed: 1, title: "First", album: "Existing", track: 1})
	writeFixtureFile(t, root, existingPath, completedFiles[0].data)
	boundaryCompletedScan(t, service)
	before := visibleReleases(t, fixture, root.ID)
	if len(before) != 1 || before[0].Title != "Existing" || before[0].Tracks != 2 {
		t.Fatalf("首次扫描的专辑 = %+v，期望 Existing 有 2 首", before)
	}
	beforeTracks := readIncrementalTestTracks(t, fixture, root)

	writeAudio(t, root, "Existing/03.flac", audioFile{seed: 3, title: "Third", album: "Existing", track: 3})
	writeAudio(t, root, "New/01.flac", audioFile{seed: 4, title: "First", album: "New", track: 1})
	modified := time.Now().Add(-2 * time.Hour).Truncate(time.Microsecond)
	for _, file := range completedFiles {
		writeFixtureFile(t, root, file.path, make([]byte, len(file.data)))
		if err := os.Chtimes(filepath.Join(root.Path, file.path), modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	waitingScan := boundaryCompletedScan(t, service)
	if got := visibleReleases(t, fixture, root.ID); !slices.Equal(got, before) {
		t.Errorf("暂缓时的专辑 = %+v，期望保留 %+v", got, before)
	}
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM releases WHERE source_root_id=$1 AND title='New'`, 0, root.ID)
	if got := readIncrementalTestTracks(t, fixture, root); !maps.Equal(got, beforeTracks) {
		t.Errorf("暂缓时的曲目 = %+v，期望保留 %+v", got, beforeTracks)
	}
	requireNoMissingTracks(t, fixture, root.ID)

	diagnostics, err := service.Diagnostics(t.Context(), waitingScan)
	if err != nil {
		t.Fatal(err)
	}
	if len(diagnostics.Items) != len(completedFiles) {
		t.Fatalf("暂缓时的诊断 = %+v，期望每个不完整文件一条", diagnostics.Items)
	}
	cache := readIncrementalTestCache(t, fixture, root)
	for i, file := range completedFiles {
		item := diagnostics.Items[i]
		if item.Path == nil || *item.Path != file.path || item.Kind != "incomplete_file" || item.Message != "文件不完整，可能还在下载" {
			t.Errorf("%s 的诊断 = %+v，期望路径、incomplete_file 和不完整提示", file.path, item)
		}
		if entry, exists := cache[file.path]; exists {
			t.Errorf("不完整文件 %s 写入了解析缓存 %q", file.path, entry.ParserVersion)
		}
	}
	if report := incrementalTestReport(t, service, waitingScan); report.Files.WaitingForWrite != 2 || report.Tracks.Missing != 0 {
		t.Errorf("暂缓时报告等待 %d 个文件、缺失 %d 首，期望 2 和 0", report.Files.WaitingForWrite, report.Tracks.Missing)
	}

	// 补齐内容后保留预分配文件的大小和修改时间，验证下一轮会重新读取。
	for _, file := range completedFiles {
		writeFixtureFile(t, root, file.path, file.data)
		if err := os.Chtimes(filepath.Join(root.Path, file.path), modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	completedScan := boundaryCompletedScan(t, service)
	if report := incrementalTestReport(t, service, completedScan); report.Files.WaitingForWrite != 0 || report.Issues.Recorded != 0 {
		t.Errorf("补齐后报告等待 %d 个文件、记录 %d 条诊断，期望均为 0", report.Files.WaitingForWrite, report.Issues.Recorded)
	}
	after := visibleReleases(t, fixture, root.ID)
	if len(after) != 2 || after[0].ID != before[0].ID || after[0].Tracks != 3 || after[1].Title != "New" || after[1].Tracks != 2 {
		t.Fatalf("补齐后的专辑 = %+v，期望原 Existing 有 3 首、新建 New 有 2 首", after)
	}
	afterTracks := presentTrackIDs(t, fixture, root.ID)
	for path, track := range beforeTracks {
		requireTrackAt(t, afterTracks, path, track.ID)
	}
	if afterTracks[newPath] == "" || afterTracks["Existing/03.flac"] == "" {
		t.Errorf("补齐后的曲目 = %v，期望收入补齐的新专辑曲目和原专辑新增曲目", afterTracks)
	}
	cache = readIncrementalTestCache(t, fixture, root)
	for _, file := range completedFiles {
		if got, want := cache[file.path].ParserVersion, parser.CacheVersion(".flac"); got != want {
			t.Errorf("补齐后 %s 的解析缓存版本 = %q，期望 %q", file.path, got, want)
		}
	}
}
