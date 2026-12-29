package artwork

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// cached 是缩略图缓存目录下的路径。
func (s *Store) cached(elements ...string) string {
	return filepath.Join(append([]string{s.thumbnails}, elements...)...)
}

func TestSweepRemovesOnlyOrphansStaleTempFilesAndFlatFiles(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	store.putOriginal(t, "ab01.png", "image/png", nil)
	store.putOriginal(t, "a_b-c-512.png", "image/png", nil)
	kept := []string{
		store.cached("ab", "ab01.png-64.png"),
		store.cached("ab", "ab01.png-1024.jpg"),
		store.cached("a_", "a_b-c-512.png-128.png"),
		store.cached("ab", thumbnailTempPrefix+"fresh"),
	}
	removed := []string{
		store.cached("ab", "ab02.png-64.png"),
		store.cached("cd", "cd03.jpeg-512.jpg"),
		store.cached("ab", thumbnailTempPrefix+"stale"),
		// 分目录之前的平铺文件，原图还在也删：新路径不会再读它。
		store.cached("ab01.png-128.png"),
		store.cached("cd03.jpeg-128.jpg"),
		store.cached(thumbnailTempPrefix + "flat"),
	}
	for _, path := range append(append([]string{}, kept...), removed...) {
		writeTestFile(t, path, []byte("synthetic"))
	}
	for name, age := range map[string]time.Duration{"fresh": 59 * time.Minute, "stale": 61 * time.Minute} {
		if err := os.Chtimes(store.cached("ab", thumbnailTempPrefix+name), now, now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}

	count, err := store.SweepThumbnails(t.Context(), now)
	if err != nil || count != len(removed) {
		t.Fatalf("清扫删除 %d 个（%v），期望 %d 个", count, err, len(removed))
	}
	for _, path := range kept {
		if !fileExists(t, path) {
			t.Errorf("误删 %s", path)
		}
	}
	for _, path := range removed {
		if fileExists(t, path) {
			t.Errorf("没有删除 %s", path)
		}
	}
	for _, original := range []string{"ab01.png", "a_b-c-512.png"} {
		if !fileExists(t, filepath.Join(store.directory, original)) {
			t.Errorf("清扫删掉了原图 %s", original)
		}
	}
	marker, err := os.Stat(store.cached(sweepMarker))
	if err != nil || marker.ModTime().Unix() != now.Unix() {
		t.Fatalf("没有记下清扫时间：%v", err)
	}
}

func TestSweepRunsOncePerWeekAcrossRestarts(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	orphan := store.cached("ab", "ab02.png-64.png")
	writeTestFile(t, orphan, nil)
	if count, err := store.SweepThumbnails(t.Context(), now); err != nil || count != 1 {
		t.Fatalf("首次清扫删除 %d 个：%v", count, err)
	}
	writeTestFile(t, orphan, nil)
	// 重启后是新的实例，只能靠目录里的标记知道上次何时清扫。
	restarted := &Store{directory: store.directory, thumbnails: store.thumbnails}
	if count, err := restarted.SweepThumbnails(t.Context(), now.Add(sweepInterval-time.Minute)); err != nil || count != 0 || !fileExists(t, orphan) {
		t.Fatalf("不满一周又清扫了一次：删除 %d 个，%v", count, err)
	}
	if count, err := restarted.SweepThumbnails(t.Context(), now.Add(sweepInterval+time.Minute)); err != nil || count != 1 {
		t.Fatalf("满一周后删除 %d 个：%v", count, err)
	}
}

func TestSweepWithoutACacheDirectoryDoesNothing(t *testing.T) {
	store := newTestStore(t)
	if count, err := store.SweepThumbnails(t.Context(), time.Now()); err != nil || count != 0 || fileExists(t, store.thumbnails) {
		t.Fatalf("还没有缓存时清扫：删除 %d 个，%v", count, err)
	}
}

func TestSweepStopsWhenCanceled(t *testing.T) {
	store := newTestStore(t)
	orphan := store.cached("ab", "ab02.png-64.png")
	writeTestFile(t, orphan, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if count, err := store.SweepThumbnails(ctx, time.Now()); !errors.Is(err, context.Canceled) || count != 0 {
		t.Fatalf("取消的清扫删除 %d 个，错误 %v", count, err)
	}
	if !fileExists(t, orphan) || fileExists(t, store.cached(sweepMarker)) {
		t.Fatal("取消的清扫仍删了文件，或记成了已完成")
	}

	// 清扫到一半取消：停在当前文件，不把目录走完。
	for _, name := range []string{"ab03.png-64.png", "ab04.png-64.png"} {
		writeTestFile(t, store.cached("ab", name), nil)
	}
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	visited := 0
	err := eachEntry(ctx, store.cached("ab"), func(fs.DirEntry) error {
		visited++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || visited != 1 {
		t.Fatalf("取消后又处理了文件：共 %d 个，错误 %v", visited, err)
	}
}

func TestSweepStopsOnReadErrorsWithoutDeleting(t *testing.T) {
	directory := t.TempDir()
	store := NewStore(directory)
	// 封面目录的位置是一个普通文件：查原图得到的是“不是目录”，不能当成原图已不存在。
	writeTestFile(t, store.directory, nil)
	thumbnail := store.cached("ab", "ab01.png-64.png")
	writeTestFile(t, thumbnail, nil)
	if count, err := store.SweepThumbnails(t.Context(), time.Now()); !errors.Is(err, syscall.ENOTDIR) || count != 0 {
		t.Fatalf("读错误时删除 %d 个，错误 %v", count, err)
	}
	if !fileExists(t, thumbnail) || fileExists(t, store.cached(sweepMarker)) {
		t.Fatal("读错误时误删了缩略图，或记成了已完成")
	}
}

func TestRunThumbnailSweepChecksDailyAndStopsWithTheApplication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newTestStore(t)
		orphan := store.cached("ab", "ab02.png-64.png")
		writeTestFile(t, orphan, nil)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			store.RunThumbnailSweep(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)))
		}()
		synctest.Wait()
		if fileExists(t, orphan) {
			t.Error("启动时没有清扫")
		}
		writeTestFile(t, orphan, nil)
		time.Sleep(6*24*time.Hour + time.Hour)
		synctest.Wait()
		if !fileExists(t, orphan) {
			t.Error("不满一周就清扫了第二次")
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if fileExists(t, orphan) {
			t.Error("满一周后没有再清扫")
		}
		cancel()
		<-done
	})
}
