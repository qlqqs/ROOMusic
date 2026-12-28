package similar

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

type fakeTrack struct {
	album, artist, title string
	embedding            sonic.Embedding
	tags                 *sonic.Tags
	analyzedAt           time.Time
	row                  uint32
	// member 为假时有向量却不是索引成员，例如非代表版或根目录已停用。
	member bool
}

// fakeLibrary 在内存里充当数据库，并记下每种读取的次数。
type fakeLibrary struct {
	mu       sync.Mutex
	tracks   map[string]*fakeTrack
	revision catalog.SimilarRevision
	roots    string
	rows     uint32

	snapshots, fullReads int
	limited, vectors     []string
	// before 在每次快照开始时执行，beforeVectors 在每批向量读取前执行，返回错误时读取失败。
	before, beforeVectors func(context.Context) error
}

func newFakeLibrary() *fakeLibrary {
	return &fakeLibrary{tracks: map[string]*fakeTrack{}, revision: catalog.SimilarRevision{Catalog: 1, Sonic: 1}, roots: "root"}
}

func (l *fakeLibrary) ids() []string { return slices.Sorted(maps.Keys(l.tracks)) }

// put 写入一条分析结果，行版本随每次写入变化。向量按数据库的半精度存放。
func (l *fakeLibrary) put(name string, t fakeTrack) string {
	data, err := sonic.EncodeEmbedding(t.embedding)
	if err == nil {
		t.embedding, err = sonic.DecodeEmbedding(data)
	}
	if err != nil {
		panic(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	id := testID(name)
	l.rows++
	t.row, t.analyzedAt = l.rows, time.UnixMicro(1_800_000_000_000_000)
	l.tracks[id] = &t
	l.revision.Sonic++
	return id
}

func (l *fakeLibrary) edit(change func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change()
}

// reset 清零计数。
func (l *fakeLibrary) reset() {
	l.edit(func() { l.snapshots, l.fullReads, l.limited, l.vectors = 0, 0, nil, nil })
}

func (l *fakeLibrary) snapshot(ctx context.Context, read func(reader) error) error {
	l.mu.Lock()
	l.snapshots++
	before := l.before
	l.mu.Unlock()
	if before != nil {
		if err := before(ctx); err != nil {
			return err
		}
	}
	return read(l)
}

func (l *fakeLibrary) SimilarRevision(context.Context) (catalog.SimilarRevision, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision, nil
}

func (l *fakeLibrary) SimilarActiveRoots(context.Context) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.roots, nil
}

func (l *fakeLibrary) SimilarTracks(_ context.Context, model string, ids []string, visit func(catalog.SimilarTrack) error) error {
	if model != sonic.Model {
		return fmt.Errorf("模型 %q", model)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if ids == nil {
		l.fullReads++
	} else {
		l.limited = append(l.limited, ids...)
	}
	for _, id := range l.ids() {
		t := l.tracks[id]
		if !t.member || ids != nil && !slices.Contains(ids, id) {
			continue
		}
		if err := visit(catalog.SimilarTrack{ID: id, Album: t.album, Artist: t.artist, Title: t.title, AnalyzedAt: t.analyzedAt, RowVersion: t.row}); err != nil {
			return err
		}
	}
	return nil
}

func (l *fakeLibrary) SimilarVectorVersions(_ context.Context, _ string, visit func(string, time.Time, uint32) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range l.ids() {
		if err := visit(id, l.tracks[id].analyzedAt, l.tracks[id].row); err != nil {
			return err
		}
	}
	return nil
}

func (l *fakeLibrary) ReadSimilarVectors(ctx context.Context, ids []string, tagsVersion int16, visit func(string, []byte, []byte) error) error {
	l.mu.Lock()
	before := l.beforeVectors
	l.mu.Unlock()
	if before != nil {
		if err := before(ctx); err != nil {
			return err
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.vectors = append(l.vectors, ids...)
	// 数据库不保证返回次序。
	for _, id := range slices.Backward(ids) {
		t := l.tracks[id]
		data, err := sonic.EncodeEmbedding(t.embedding)
		if err != nil {
			return err
		}
		var tags []byte
		if t.tags != nil {
			if tags, err = sonic.EncodeTags(*t.tags); err != nil {
				return err
			}
		}
		if err := visit(id, data, tags); err != nil {
			return err
		}
	}
	return nil
}

// eventLog 收集日志，供用例数事件。
type eventLog struct {
	mu  sync.Mutex
	out bytes.Buffer
}

func (l *eventLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.out.Write(p)
}

func (l *eventLog) count(event string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.out.String(), `"event":"`+event+`"`)
}

// newFakeService 使用假目录和固定的随机数。directory 为空时不用索引文件。
func newFakeService(library *fakeLibrary, directory string) (*Service, *eventLog) {
	log := &eventLog{}
	service := New(nil, func() bool { return true }, func(...string) {}, func() float64 { return 0 })
	service.snapshot = library.snapshot
	service.logger = slog.New(slog.NewJSONHandler(log, nil))
	if directory != "" {
		service.WithBackground(context.Background(), directory, service.logger)
	}
	return service, log
}

func cacheDirectory(data string) string { return filepath.Join(data, "cache", "similar") }

func indexFile(data string) string {
	return (&fileCache{directory: cacheDirectory(data)}).path()
}

func refresh(t *testing.T, service *Service) *Index {
	t.Helper()
	if err := service.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return service.index.Load()
}

// randomTrack 从少量专辑、艺人、标题和方向中取值，使同名、配额与同分经常出现。
func randomTrack(rng *rand.Rand) fakeTrack {
	t := fakeTrack{
		album:  fmt.Sprintf("album-%d", rng.IntN(25)),
		artist: fmt.Sprintf("artist-%d", rng.IntN(12)),
		title:  fmt.Sprintf("Song %d", rng.IntN(40)),
		member: true,
	}
	switch rng.IntN(8) {
	case 0: // 零向量与任何起点的余弦都是零。
	case 1, 2, 3: // 几个重复的方向产生同分。
		t.embedding[rng.IntN(3)] = float32(1 - 2*rng.IntN(2))
	default:
		for i := range t.embedding {
			t.embedding[i] = float32(rng.NormFloat64())
		}
	}
	if rng.IntN(4) > 0 {
		t.tags = new(sonic.Tags)
		for range 6 {
			t.tags[rng.IntN(sonic.TagCount)] = float32(rng.IntN(5)) / 4
		}
	}
	return t
}

// sameIndex 核对两个索引的全部元数据、向量与标签一致，不论存放在文件还是进程内。
func sameIndex(t *testing.T, got, want *Index) {
	t.Helper()
	if !slices.Equal(got.ids, want.ids) || !slices.Equal(got.versions, want.versions) ||
		!slices.Equal(got.titles, want.titles) || !slices.Equal(got.invNorms, want.invNorms) || !slices.Equal(got.tagged, want.tagged) {
		t.Fatalf("索引元数据不一致：%d 首与 %d 首", got.Len(), want.Len())
	}
	members := make([]int32, want.Len())
	for i := range members {
		members[i] = int32(i)
		if got.Identity(int32(i)) != want.Identity(int32(i)) {
			t.Fatalf("第 %d 首的身份 %+v，期望 %+v", i, got.Identity(int32(i)), want.Identity(int32(i)))
		}
	}
	for _, s := range []section{vectorSection, tagSection} {
		contents := [2][]byte{}
		for i, idx := range []*Index{got, want} {
			if err := idx.load(t.Context(), s, members, func(_ int, data []byte) { contents[i] = append(contents[i], data...) }); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(contents[0], contents[1]) {
			t.Fatalf("第 %d 段数据不一致", s)
		}
	}
}

// memoryIndex 从假目录直接装入只在进程内的索引，作为正确内容的参照。
func memoryIndex(t *testing.T, library *fakeLibrary) *Index {
	t.Helper()
	service, _ := newFakeService(library, "")
	idx := refresh(t, service)
	if idx.base != nil {
		t.Fatal("参照索引不应使用文件")
	}
	return idx
}
