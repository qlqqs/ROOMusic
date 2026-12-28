package similar

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"testing"
)

// 逐名取出的次序必须与整表排序相同，包括大量同分和取尽之后。
func TestRankingMatchesFullSort(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for round := range 300 {
		items := make([]Ranked, rng.IntN(120))
		levels := 1 + rng.IntN(40)
		for i := range items {
			items[i] = Ranked{int32(i), float64(rng.IntN(levels)-levels/2) / 7}
		}
		want := slices.Clone(items)
		sort.Slice(want, func(i, j int) bool {
			return want[i].Score > want[j].Score || want[i].Score == want[j].Score && want[i].At < want[j].At
		})
		rng.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
		ranking := NewRanking(items)
		// 任意次序的取用不影响名次，已取过的名次可以重复读。
		for range 20 {
			i := rng.IntN(len(want) + 2)
			got, ok := ranking.At(i)
			if ok != (i < len(want)) || ok && got != want[i] {
				t.Fatalf("第 %d 轮第 %d 名为 %+v（%t），共 %d 名", round, i, got, ok, len(want))
			}
		}
		for i := range want {
			if got, _ := ranking.At(i); got != want[i] {
				t.Fatalf("第 %d 轮第 %d 名为 %+v，期望 %+v", round, i, got, want[i])
			}
		}
		if ranking.Len() != len(want) {
			t.Fatalf("候选总数 %d，期望 %d", ranking.Len(), len(want))
		}
	}
}

// indexVariants 给出同一目录的三种存放：全在进程内、全在文件、文件加增量。
func indexVariants(t *testing.T, rng *rand.Rand, library *fakeLibrary, size int) map[string]*Index {
	t.Helper()
	name := func(i int) string { return fmt.Sprintf("track-%05d", i) }
	for i := range size {
		library.put(name(i), randomTrack(rng))
	}
	mixed, _ := newFakeService(library, t.TempDir())
	refresh(t, mixed)
	// 落盘之后重写一部分、删掉一部分、再加一部分。
	for i := range size/3 + 1 {
		library.put(name(rng.IntN(size+size/4+1)), randomTrack(rng))
		if i%5 == 0 {
			id := testID(name(rng.IntN(size)))
			library.edit(func() { delete(library.tracks, id) })
		}
	}
	file, _ := newFakeService(library, t.TempDir())
	variants := map[string]*Index{"进程内": memoryIndex(t, library), "文件": refresh(t, file), "文件加增量": refresh(t, mixed)}
	if idx := variants["文件"]; idx.base.count() != idx.Len() || len(idx.delta) != 0 {
		t.Fatalf("文件 %d 首、增量 %d 首，期望全部 %d 首在文件", idx.base.count(), len(idx.delta), idx.Len())
	}
	if idx := variants["文件加增量"]; size >= 12 && (idx.base.count() != size || len(idx.delta) == 0) {
		t.Fatalf("文件 %d 首、增量 %d 首，期望两处都有", idx.base.count(), len(idx.delta))
	}
	return variants
}

func randomStart(rng *rand.Rand, ids []string) Start {
	pick := func() string { return ids[rng.IntN(len(ids))] }
	start := Start{OmitStart: rng.IntN(2) == 0}
	switch rng.IntN(4) {
	case 0:
		start.Kind, start.ID = "track", pick()
	case 1:
		start.Kind, start.ID = "album", fmt.Sprintf("album-%d", rng.IntN(27))
	case 2:
		start.Kind, start.ID = "artist", fmt.Sprintf("artist-%d", rng.IntN(13))
	case 3:
		for range 1 + rng.IntN(8) {
			start.Tracks = append(start.Tracks, WeightedTrack{pick(), float64(rng.IntN(5)) / 2})
		}
	}
	if rng.IntN(3) == 0 {
		for range rng.IntN(30) {
			start.Exclude = append(start.Exclude, pick())
		}
	}
	if rng.IntN(3) == 0 {
		start.Allow = map[string]bool{}
		for range rng.IntN(len(ids) + 1) {
			start.Allow[pick()] = rng.IntN(6) > 0
		}
	}
	return start
}

// 三种存放方式的选曲都与整表排序的旧写法逐位一致。
func TestSelectionMatchesFullSort(t *testing.T) {
	rng := rand.New(rand.NewPCG(20, 26))
	short, full := 0, 0
	// 最后一轮超过一个读取块，由多个协程分块计算。
	for round, size := range []int{1, 2, 5, 12, 30, 60, 90, 150, 220, 300, 2*blockRecords + 300} {
		library := newFakeLibrary()
		variants := indexVariants(t, rng, library, size)
		reference := newReferenceIndex(library)
		ids := library.ids()
		for query := range 60 {
			start := randomStart(rng, ids)
			count := []int{0, 1, 2, 5, 20, 100}[rng.IntN(6)]
			draw := rng.Uint64()
			random := func() func() float64 { return rand.New(rand.NewPCG(draw, 7)).Float64 }
			wantSeed, wantOK := reference.seed(start)
			var want []string
			var matched int
			if wantOK {
				want, matched = reference.selectWithSeed(start, count, random(), wantSeed, nil)
				if len(want) < count {
					short++
				} else {
					full++
				}
			}
			for name, idx := range variants {
				seed, ok, err := idx.seed(t.Context(), start)
				if err != nil || ok != wantOK || ok && *seed != *wantSeed {
					t.Fatalf("第 %d 轮查询 %d，%s：起点向量不同（可用 %t，期望 %t），错误 %v，起点 %+v", round, query, name, ok, wantOK, err, start)
				}
				if !ok {
					continue
				}
				got, n, err := idx.selectWithSeed(t.Context(), start, count, random(), seed, nil)
				if err != nil || n != matched || !slices.Equal(got, want) {
					t.Fatalf("第 %d 轮查询 %d，%s：候选 %d、结果 %v，期望 %d、%v，错误 %v，起点 %+v", round, query, name, n, got, matched, want, err, start)
				}
			}
		}
		for range 20 {
			seeds := make([]Seed, 1+rng.IntN(4))
			for i := range seeds {
				weight := 0.25 + rng.Float64()
				start := randomStart(rng, ids)
				for start.Kind == "" {
					start = randomStart(rng, ids)
				}
				seeds[i] = Seed{Type: start.Kind, ID: start.ID, Weight: &weight}
			}
			start := randomStart(rng, ids)
			start = Start{Allow: start.Allow, Exclude: start.Exclude, OmitStart: true}
			var most float64
			for _, seed := range seeds {
				most = max(most, seed.weight())
			}
			draw := rng.Uint64()
			random := func() func() float64 { return rand.New(rand.NewPCG(draw, 7)).Float64 }
			want, matched, ok := reference.selectSeeded(seeds, Start{Allow: start.Allow, Exclude: slices.Clone(start.Exclude), OmitStart: true}, 15, random())
			for name, idx := range variants {
				got, n, err := idx.selectSeeded(t.Context(), seeds, start, most, 15, random())
				if ok != (err == nil) || n != matched || !slices.Equal(got, want) {
					t.Fatalf("第 %d 轮多种子，%s：候选 %d、结果 %v，期望 %d、%v，错误 %v", round, name, n, got, matched, want, err)
				}
			}
		}
	}
	if short < 50 || full < 50 {
		t.Fatalf("候选不足 %d 次、充足 %d 次，两种情况都应覆盖", short, full)
	}
}

// 标签查询在三种存放方式下一致，计数随索引缓存。
func TestTagQueriesMatchAcrossStorage(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	library := newFakeLibrary()
	variants := indexVariants(t, rng, library, blockRecords+200)
	quarter, half := 0.25, 0.5
	conditions := []TagCondition{{Key: tagKeys[0], Max: &half}, {Key: tagKeys[1], Max: &quarter}}
	want, err := variants["进程内"].tagMatches(t.Context(), conditions, []int{0, 1})
	if err != nil || len(want) < blockRecords/2 {
		t.Fatalf("参照命中 %d 首，错误 %v", len(want), err)
	}
	var expected [len(tagKeys)]int
	for _, f := range library.tracks {
		if f.member && f.tags != nil {
			for i, score := range f.tags {
				if score >= 0.5 {
					expected[i]++
				}
			}
		}
	}
	for name, idx := range variants {
		got, err := idx.tagMatches(t.Context(), conditions, []int{0, 1})
		if err != nil || !slices.EqualFunc(got, want, func(a, b TagMatch) bool { return a.TrackID == b.TrackID && slices.Equal(a.Scores, b.Scores) }) {
			t.Fatalf("%s 命中 %d 首，期望 %d 首，错误 %v", name, len(got), len(want), err)
		}
		for range 2 {
			if counts, err := idx.tagCounts(t.Context(), 0.5); err != nil || counts != expected {
				t.Fatalf("%s 的标签计数不符，错误 %v", name, err)
			}
		}
		if len(idx.counts) != 1 {
			t.Fatalf("%s 缓存了 %d 份计数，期望 1 份", name, len(idx.counts))
		}
	}
}
