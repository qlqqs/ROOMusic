package similar

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

func fillLibrary(rng *rand.Rand, library *fakeLibrary, prefix string, size int) {
	for i := range size {
		library.put(fmt.Sprintf("%s-%05d", prefix, i), randomTrack(rng))
	}
}

func cacheFiles(t *testing.T, data string) []string {
	t.Helper()
	entries, err := os.ReadDir(cacheDirectory(data))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestVectorFileReusedAfterRestart(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	library, data := newFakeLibrary(), t.TempDir()
	// 超过一批数据库读取，写入时跨批。
	const size = fetchBatch + 700
	fillLibrary(rng, library, "track", size)
	if err := os.MkdirAll(cacheDirectory(data), 0o750); err != nil {
		t.Fatal(err)
	}
	// 旧格式的文件和中断的写入在打开时清理。
	for _, name := range []string{"v0-old.idx", "123.tmp"} {
		if err := os.WriteFile(filepath.Join(cacheDirectory(data), name), []byte("旧"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first, _ := newFakeService(library, data)
	written := refresh(t, first)
	if len(library.vectors) != size || written.base.count() != size || len(written.delta) != 0 {
		t.Fatalf("首次装入读了 %d 首，文件 %d 首，进程内 %d 首", len(library.vectors), written.base.count(), len(written.delta))
	}
	if names := cacheFiles(t, data); !slices.Equal(names, []string{filepath.Base(indexFile(data))}) {
		t.Fatalf("缓存目录内有 %v", names)
	}
	want := memoryIndex(t, library)
	sameIndex(t, written, want)

	library.reset()
	second, log := newFakeService(library, data)
	reused := refresh(t, second)
	if len(library.vectors) != 0 || library.fullReads != 1 || log.count("similar.index.cache_invalid") != 0 {
		t.Fatalf("重启后读了 %d 首向量、%d 次全量元数据", len(library.vectors), library.fullReads)
	}
	sameIndex(t, reused, want)

	// 停机期间的变化只补读对应的曲目。
	changed := library.put("track-00100", randomTrack(rng))
	added := library.put("track-00100b", randomTrack(rng))
	library.edit(func() { delete(library.tracks, testID("track-00200")) })
	library.reset()
	third, _ := newFakeService(library, data)
	partial := refresh(t, third)
	if !slices.Equal(library.vectors, []string{changed, added}) || len(partial.delta) != 2 {
		t.Fatalf("变化后读了 %v，进程内 %d 首", library.vectors, len(partial.delta))
	}
	sameIndex(t, partial, memoryIndex(t, library))
}

// rewriteHeader 改动头部字段并重算校验和，模拟由别的格式写出的完整文件。
func rewriteHeader(t *testing.T, path string, change func(*fileHeader)) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var h fileHeader
	if err := binary.Read(file, binary.LittleEndian, &h); err != nil {
		t.Fatal(err)
	}
	change(&h)
	h.HeaderChecksum = h.checksum()
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := binary.Write(file, binary.LittleEndian, h); err != nil {
		t.Fatal(err)
	}
}

func flipByte(t *testing.T, path string, offset int64) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	b := make([]byte, 1)
	if _, err := file.ReadAt(b, offset); err != nil {
		t.Fatal(err)
	}
	b[0] ^= 0x10
	if _, err := file.WriteAt(b, offset); err != nil {
		t.Fatal(err)
	}
}

func TestVectorFileRejectedAndRebuilt(t *testing.T) {
	const size = 300
	truncate := func(length int64) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if err := os.Truncate(path, length); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name   string
		damage func(*testing.T, string)
	}{
		{"头部校验和", func(t *testing.T, path string) { flipByte(t, path, headerSize-1) }},
		{"头部内容", func(t *testing.T, path string) { flipByte(t, path, headerSize-16) }},
		{"格式版本", func(t *testing.T, path string) { rewriteHeader(t, path, func(h *fileHeader) { h.Format++ }) }},
		{"模型", func(t *testing.T, path string) {
			rewriteHeader(t, path, func(h *fileHeader) { h.Model = [64]byte{}; copy(h.Model[:], "other-model") })
		}},
		{"维度", func(t *testing.T, path string) { rewriteHeader(t, path, func(h *fileHeader) { h.Dim-- }) }},
		{"标签版本", func(t *testing.T, path string) { rewriteHeader(t, path, func(h *fileHeader) { h.TagsVersion++ }) }},
		{"空文件", truncate(0)},
		{"截断在头部", truncate(headerSize / 2)},
		{"截断在键段", truncate(headerSize + 10*keySize)},
		{"截断在标签段", truncate(fileSize(size) - 1)},
		// 键里的逆范数坏一位，曲目标识与版本仍对得上，只有校验和能发现。
		{"键段校验和", func(t *testing.T, path string) { flipByte(t, path, headerSize+7*keySize+keySize-2) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			library, data := newFakeLibrary(), t.TempDir()
			fillLibrary(rand.New(rand.NewPCG(7, 8)), library, "track", size)
			first, _ := newFakeService(library, data)
			refresh(t, first)
			want := memoryIndex(t, library)
			tc.damage(t, indexFile(data))

			library.reset()
			second, _ := newFakeService(library, data)
			rebuilt := refresh(t, second)
			if len(library.vectors) != size {
				t.Fatalf("损坏后从数据库读了 %d 首，期望 %d 首", len(library.vectors), size)
			}
			sameIndex(t, rebuilt, want)

			library.reset()
			third, _ := newFakeService(library, data)
			sameIndex(t, refresh(t, third), want)
			if len(library.vectors) != 0 {
				t.Fatalf("重建的文件没有被复用，又读了 %d 首", len(library.vectors))
			}
		})
	}
}

// 运行中文件被截断：本次查询重建后给出相同结果，重建不了时报错，下一次查询恢复。
func TestVectorFileTruncatedWhileServing(t *testing.T) {
	const size = 300
	for _, failing := range []bool{false, true} {
		t.Run(fmt.Sprintf("重建失败=%t", failing), func(t *testing.T) {
			library, data := newFakeLibrary(), t.TempDir()
			fillLibrary(rand.New(rand.NewPCG(9, 10)), library, "track", size)
			service, _ := newFakeService(library, data)
			start := Start{Kind: "track", ID: testID("track-00003")}
			want, err := service.Query(t.Context(), start, 20)
			if err != nil || len(want) != 20 {
				t.Fatalf("截断前结果 %v，错误 %v", want, err)
			}
			if err := os.Truncate(indexFile(data), headerSize+size*keySize+5*sonic.EmbeddingDim); err != nil {
				t.Fatal(err)
			}
			library.reset()
			if failing {
				library.before = func(ctx context.Context) error { return errFakeDatabase }
				if got, err := service.Query(t.Context(), start, 20); err == nil {
					t.Fatalf("文件截断且数据库不可用时返回 %v", got)
				}
				library.before = nil
			}
			got, err := service.Query(t.Context(), start, 20)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("重建后结果 %v，错误 %v，期望 %v", got, err, want)
			}
			if len(library.vectors) != size {
				t.Fatalf("重建读了 %d 首，期望 %d 首", len(library.vectors), size)
			}
			sameIndex(t, service.index.Load(), memoryIndex(t, library))
		})
	}
}

func TestVectorFileUnwritableDirectoryStaysInMemory(t *testing.T) {
	const size = 120
	for _, tc := range []struct {
		name string
		// prepare 返回仍可复用的曲目数。
		prepare func(t *testing.T, library *fakeLibrary, data string) int
	}{
		{"目录建不出来", func(t *testing.T, _ *fakeLibrary, data string) int {
			if err := os.WriteFile(filepath.Join(data, "cache"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return 0
		}},
		{"目录只读", func(t *testing.T, _ *fakeLibrary, data string) int {
			readOnlyDirectory(t, cacheDirectory(data))
			return 0
		}},
		{"目录只读但已有文件", func(t *testing.T, library *fakeLibrary, data string) int {
			service, _ := newFakeService(library, data)
			refresh(t, service)
			readOnlyDirectory(t, cacheDirectory(data))
			return size
		}},
		{"写完后替换不了", func(t *testing.T, _ *fakeLibrary, data string) int {
			// 同名的非空目录使最后的改名失败，此时向量已经全部读过一遍。
			if err := os.MkdirAll(filepath.Join(indexFile(data), "occupied"), 0o750); err != nil {
				t.Fatal(err)
			}
			return 0
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			library, data := newFakeLibrary(), t.TempDir()
			rng := rand.New(rand.NewPCG(11, 12))
			fillLibrary(rng, library, "track", size)
			reused := tc.prepare(t, library, data)
			service, log := newFakeService(library, data)
			service.cache.rewriteMinimum = 5
			idx := refresh(t, service)
			if idx.base.count() != reused || len(idx.delta) != size-reused {
				t.Fatalf("文件 %d 首、进程内 %d 首", idx.base.count(), len(idx.delta))
			}
			sameIndex(t, idx, memoryIndex(t, library))
			for round := range 3 {
				fillLibrary(rng, library, fmt.Sprintf("more-%d", round), 40)
				library.reset()
				idx = refresh(t, service)
				if len(library.vectors) != 40 {
					t.Fatalf("第 %d 次刷新读了 %d 首，期望只读新增的 40 首", round, len(library.vectors))
				}
				sameIndex(t, idx, memoryIndex(t, library))
			}
			if n := log.count("similar.index.cache_unwritable"); n != 1 {
				t.Fatalf("告警 %d 次，期望 1 次", n)
			}
			if entries, err := os.ReadDir(cacheDirectory(data)); err == nil {
				for _, entry := range entries {
					if strings.HasSuffix(entry.Name(), ".tmp") {
						t.Errorf("留下临时文件 %s", entry.Name())
					}
				}
			}
		})
	}
}

func readOnlyDirectory(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	if err := os.MkdirAll(path, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o750) })
}

// 进程内的曲目超过 max(下限, 文件的十分之一) 才重写。
func TestVectorFileRewriteThreshold(t *testing.T) {
	for _, tc := range []struct{ stored, minimum, keep int }{{200, 50, 50}, {800, 50, 80}} {
		t.Run(fmt.Sprintf("文件 %d 首", tc.stored), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(13, 14))
			library := newFakeLibrary()
			fillLibrary(rng, library, "track", tc.stored)
			service, _ := newFakeService(library, t.TempDir())
			service.cache.rewriteMinimum = tc.minimum
			first := refresh(t, service)
			fillLibrary(rng, library, "extra", tc.keep)
			kept := refresh(t, service)
			if kept.base != first.base || len(kept.delta) != tc.keep {
				t.Fatalf("增量 %d 首时文件 %d 首、进程内 %d 首", tc.keep, kept.base.count(), len(kept.delta))
			}
			library.reset()
			library.put("one-more", randomTrack(rng))
			rewritten := refresh(t, service)
			if rewritten.base.count() != tc.stored+tc.keep+1 || len(rewritten.delta) != 0 || len(library.vectors) != 1 {
				t.Fatalf("超过阈值后文件 %d 首、进程内 %d 首、读了 %d 首向量", rewritten.base.count(), len(rewritten.delta), len(library.vectors))
			}
			sameIndex(t, rewritten, memoryIndex(t, library))
		})
	}
}

// 重写期间查询照常使用旧索引，换上新文件后旧文件连同句柄释放。
func TestVectorFileRewriteKeepsServing(t *testing.T) {
	rng := rand.New(rand.NewPCG(15, 16))
	library, data := newFakeLibrary(), t.TempDir()
	fillLibrary(rng, library, "track", 1500)
	service, _ := newFakeService(library, data)
	service.cache.rewriteMinimum = 100
	start := Start{Kind: "track", ID: testID("track-00003")}
	query := func() []string {
		ids, err := service.Query(t.Context(), start, 30)
		if err != nil {
			t.Error(err)
		}
		return ids
	}
	before := query()
	// 新曲目与起点同向，一定改变结果，能分清用的是哪一版。
	embedding := library.tracks[start.ID].embedding
	for i := range 200 {
		library.put(fmt.Sprintf("near-%05d", i), fakeTrack{album: fmt.Sprint("near", i), artist: fmt.Sprint("near", i), title: "Near", embedding: embedding, member: true})
	}
	expected, _ := newFakeService(library, "")
	after, err := expected.Query(t.Context(), start, 30)
	if err != nil || slices.Equal(after, before) {
		t.Fatalf("新曲目没有改变结果，错误 %v", err)
	}

	writing, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	library.edit(func() {
		library.beforeVectors = func(context.Context) error {
			once.Do(func() { close(writing) })
			<-release
			return nil
		}
	})
	refreshed := make(chan error, 1)
	go func() { refreshed <- service.Refresh(t.Context()) }()
	<-writing
	for range 5 {
		if got := query(); !slices.Equal(got, before) {
			t.Fatalf("重写期间结果 %v，期望仍为 %v", got, before)
		}
	}
	if names := cacheFiles(t, data); len(names) != 2 {
		t.Fatalf("重写期间应有旧文件与临时文件，实际 %v", names)
	}
	stop := make(chan struct{})
	var queries sync.WaitGroup
	for range 4 {
		queries.Go(func() {
			for {
				if got := query(); !slices.Equal(got, before) && !slices.Equal(got, after) {
					t.Errorf("替换前后出现第三种结果 %v", got)
					return
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		})
	}
	close(release)
	if err := <-refreshed; err != nil {
		t.Fatal(err)
	}
	if got := query(); !slices.Equal(got, after) {
		t.Fatalf("重写后结果 %v，期望 %v", got, after)
	}
	close(stop)
	queries.Wait()
	if idx := service.index.Load(); idx.base.count() != 1700 || len(idx.delta) != 0 {
		t.Fatalf("重写后文件 %d 首、进程内 %d 首", idx.base.count(), len(idx.delta))
	}
	if names := cacheFiles(t, data); !slices.Equal(names, []string{filepath.Base(indexFile(data))}) {
		t.Fatalf("重写后缓存目录内有 %v", names)
	}
	// 已删除的旧文件由运行时回收句柄后才释放磁盘。
	deadline := time.Now().Add(10 * time.Second)
	for deletedHandles(t, data) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("旧文件的句柄没有关闭")
		}
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
	runtime.KeepAlive(service)
}

// deletedHandles 数出本进程仍打开着的、缓存目录内已删除的文件。
func deletedHandles(t *testing.T, data string) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("没有 /proc：%v", err)
	}
	count := 0
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err == nil && strings.HasPrefix(target, cacheDirectory(data)) && strings.HasSuffix(target, "(deleted)") {
			count++
		}
	}
	return count
}
