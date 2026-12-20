package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/workpool"
)

// TestScanWorkerReadsWritebackBaselineCopy 确认 worker 只读 prepare 时按值复制的写回基线，不再读同目录共享的 map。
// apply 协程会删除这个 map 里的条目；worker 若还读它，就会和删除并发，触发 concurrent map read and map write。
// 这里在 prepare 之后、worker 运行之前删掉基线：worker 读的若是 map，就会把刚写回的文件判为外部新写入、推迟解析。
func TestScanWorkerReadsWritebackBaselineCopy(t *testing.T) {
	root := t.TempDir()
	const relative = "Album/01.flac"
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	shared := &writebackDirectory{files: map[string]writebackBaseline{
		relative: {size: info.Size(), ns: info.ModTime().UnixNano(), modified: info.ModTime(), done: true},
	}}
	var applied []scanSlot
	pipeline := &scanPipeline{ctx: t.Context(), service: &Service{writeQuietPeriod: time.Hour},
		root:  registeredRoot{Path: root, writebacks: &writebackCache{directories: map[string]*writebackDirectory{"Album": shared}}},
		cache: &parseCache{mode: ScanModeFull}, changed: map[string]error{}, pending: map[string]bool{}}
	pipeline.pool = workpool.NewOrdered(t.Context(), 1, 2, func(slot scanSlot) error {
		applied = append(applied, slot)
		return nil
	})
	t.Cleanup(pipeline.pool.Close)

	audio, err := pipeline.prepareAudio(path, relative, info)
	if err != nil {
		t.Fatal(err)
	}
	if !audio.prepared || !audio.waitUntil.IsZero() {
		t.Fatalf("prepare treated the written-back file as young: prepared=%v waitUntil=%v", audio.prepared, audio.waitUntil)
	}
	delete(shared.files, relative)
	if err := pipeline.submit(scanSlot{relative: relative, audio: []scanAudio{audio}}); err != nil {
		t.Fatal(err)
	}
	if err := pipeline.pool.Flush(); err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || len(applied[0].audio) != 1 {
		t.Fatalf("applied slots = %+v", applied)
	}
	if got := applied[0].audio[0]; !got.waitUntil.IsZero() {
		t.Fatalf("worker read the shared baseline map: waitUntil=%v", got.waitUntil)
	}
}
