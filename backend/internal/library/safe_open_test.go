package library

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
)

// 以下用例模拟“检查之后、打开之前文件被换掉”：调用方的 Lstat 或 Stat 已经通过，读取步骤拿到的却是
// FIFO 或符号链接。读取步骤必须自己拒绝它们，不能跟随，也不能在 FIFO 上阻塞。

func mkfifo(t *testing.T, path string) string {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("create FIFO: %v", err)
	}
	return path
}

func symlinkTo(t *testing.T, target, path string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(target, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// withinDeadline 在单独协程里执行读取；在 FIFO 上阻塞时用例失败而不是卡住整个测试进程。
func withinDeadline(t *testing.T, name string, read func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		read()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s blocked on a non-regular file", name)
	}
}

func TestReadRegularFileRejectsSymlinkFIFOAndOversize(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "regular.lrc")
	if err := os.WriteFile(regular, []byte("1234"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := readRegularFile(regular, 4); err != nil || string(data) != "1234" {
		t.Fatalf("regular file at limit = %q, %v", data, err)
	}
	if data, err := readRegularFile(regular, 3); err == nil {
		t.Fatalf("oversize file returned %q", data)
	}
	link := symlinkTo(t, filepath.Join(t.TempDir(), "outside.lrc"), filepath.Join(dir, "link.lrc"), []byte("outside"))
	if data, err := readRegularFile(link, 1024); err == nil {
		t.Fatalf("symlink followed: %q", data)
	}
	fifo := mkfifo(t, filepath.Join(dir, "fifo.lrc"))
	withinDeadline(t, "readRegularFile", func() {
		if data, err := readRegularFile(fifo, 1024); err == nil {
			t.Errorf("FIFO read: %q", data)
		}
	})
}

func TestSidecarLyricsIgnoresSymlinkAndFIFO(t *testing.T) {
	root := t.TempDir()
	symlinkTo(t, filepath.Join(t.TempDir(), "outside.lrc"), filepath.Join(root, "Linked.lrc"), []byte("[00:01.00]outside"))
	mkfifo(t, filepath.Join(root, "Piped.lrc"))
	if err := os.WriteFile(filepath.Join(root, "Plain.lrc"), []byte("[00:01.00]plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	var index sidecarLyricsIndex
	withinDeadline(t, "sidecar lyrics", func() {
		if got := index.read(root, filepath.Join(root, "Linked.flac"), scanFilter{}); got != "" {
			t.Errorf("symlinked lyrics read: %q", got)
		}
		if got := index.read(root, filepath.Join(root, "Piped.flac"), scanFilter{}); got != "" {
			t.Errorf("FIFO lyrics read: %q", got)
		}
		if got := index.read(root, filepath.Join(root, "Plain.flac"), scanFilter{}); got == "" {
			t.Error("regular lyrics not read")
		}
	})
}

func TestFolderArtworkReaderRejectsFIFOAndSymlink(t *testing.T) {
	dir := t.TempDir()
	fifo := mkfifo(t, filepath.Join(dir, "cover.jpg"))
	link := symlinkTo(t, filepath.Join(t.TempDir(), "outside.png"), filepath.Join(dir, "cover.png"), minimalPNGArtwork())
	withinDeadline(t, "folder artwork", func() {
		if data, err := readFolderArtwork(fifo); err == nil {
			t.Errorf("FIFO artwork read: %d bytes", len(data))
		}
	})
	if data, err := readFolderArtwork(link); err == nil {
		t.Fatalf("symlinked artwork read: %d bytes", len(data))
	}
	oversize := filepath.Join(dir, "folder.png")
	if err := os.WriteFile(oversize, append(minimalPNGArtwork(), make([]byte, maxFolderArtworkBytes)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := readFolderArtwork(oversize); err == nil {
		t.Fatalf("oversize artwork read: %d bytes", len(data))
	}
}

func TestRipLogSignatureRejectsSwappedFIFOAndSymlink(t *testing.T) {
	dir := t.TempDir()
	fifo := mkfifo(t, filepath.Join(dir, "fifo.log"))
	link := symlinkTo(t, filepath.Join(t.TempDir(), "outside.log"), filepath.Join(dir, "link.log"), []byte("Exact Audio Copy V1.6\nEAC extraction logfile"))
	withinDeadline(t, "rip log", func() {
		if matched, err := hasExplicitRipLogSignature(fifo); err == nil || matched {
			t.Errorf("FIFO rip log = %v, %v", matched, err)
		}
	})
	if matched, err := hasExplicitRipLogSignature(link); err == nil || matched {
		t.Fatalf("symlinked rip log = %v, %v", matched, err)
	}
}

func TestAttachmentReadRejectsSwappedFIFOAndSymlink(t *testing.T) {
	root := t.TempDir()
	mkfifo(t, filepath.Join(root, "booklet.jpg"))
	symlinkTo(t, filepath.Join(t.TempDir(), "outside.png"), filepath.Join(root, "scan.png"), minimalPNGArtwork())
	registered := registeredRoot{Path: root}
	withinDeadline(t, "attachment", func() {
		if attachments, err := (attachmentDirectory{files: []attachmentFile{{path: "booklet.jpg"}}}).read(registered); err == nil {
			t.Errorf("FIFO attachment read: %+v", attachments)
		}
	})
	if attachments, err := (attachmentDirectory{files: []attachmentFile{{path: "scan.png"}}}).read(registered); err == nil {
		t.Fatalf("symlinked attachment read: %+v", attachments)
	}
}

// 媒体文件按规范跟随符号链接，只防 Stat 之后被换成 FIFO。
func TestParseAudioRejectsSwappedFIFOAndFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	pipeline := &scanPipeline{root: registeredRoot{Path: dir}, cache: &parseCache{}}
	fifo := mkfifo(t, filepath.Join(dir, "swapped.flac"))
	withinDeadline(t, "parseAudio", func() {
		if _, err := pipeline.parseAudio(&scanAudio{path: fifo, relative: "swapped.flac"}); err == nil {
			t.Error("FIFO audio parsed")
		}
	})
	link := symlinkTo(t, filepath.Join(t.TempDir(), "target.flac"), filepath.Join(dir, "linked.flac"), parsertest.FLACWithComments(t, []string{"TITLE=链接"}))
	observation, err := pipeline.parseAudio(&scanAudio{path: link, relative: "linked.flac"})
	if err != nil || observation.Title != "链接" {
		t.Fatalf("symlinked audio = %q, %v", observation.Title, err)
	}
}

func TestParseCueSheetRejectsSwappedFIFO(t *testing.T) {
	fifo := mkfifo(t, filepath.Join(t.TempDir(), "album.cue"))
	withinDeadline(t, "ParseCueSheet", func() {
		if _, err := parser.ParseCueSheet(fifo); err == nil {
			t.Error("FIFO CUE parsed")
		}
	})
}
