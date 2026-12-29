package similar

import (
	"math"
	"sort"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

// referenceIndex 是逐首存放、整表排序的选曲写法，只用来核对现在的索引给出逐位相同的结果。
type referenceIndex struct {
	tracks []*referenceTrack
	byID   map[string]*referenceTrack
}

type referenceTrack struct {
	id, album, artist, title string
	vector
}

type referenceCandidate struct {
	t     *referenceTrack
	score float64
}

// newReferenceIndex 按曲目 ID 次序装入假目录里的全部成员。
func newReferenceIndex(library *fakeLibrary) *referenceIndex {
	idx := &referenceIndex{byID: map[string]*referenceTrack{}}
	for _, id := range library.ids() {
		f := library.tracks[id]
		if !f.member {
			continue
		}
		t := &referenceTrack{id, f.album, f.artist, TitleKey(f.title), quantize(&f.embedding)}
		idx.tracks = append(idx.tracks, t)
		idx.byID[id] = t
	}
	return idx
}

func (idx *referenceIndex) seed(start Start) (*vector, bool) {
	if start.Kind == "track" {
		t := idx.byID[start.ID]
		if t == nil {
			return nil, false
		}
		return &t.vector, true
	}
	var sum sonic.Embedding
	found := false
	add := func(t *referenceTrack, w float64) {
		found = true
		factor := w * t.invNorm
		for i, x := range t.values {
			sum[i] += float32(float64(x) * factor)
		}
	}
	if len(start.Tracks) > 0 {
		for _, s := range start.Tracks {
			if t := idx.byID[s.ID]; t != nil && s.Weight > 0 {
				add(t, s.Weight)
			}
		}
	} else {
		for _, t := range idx.tracks {
			if start.Kind == "album" && t.album == start.ID || start.Kind == "artist" && t.artist == start.ID {
				add(t, 1)
			}
		}
	}
	v := quantize(&sum)
	return &v, found
}

func (idx *referenceIndex) selectWithSeed(start Start, count int, random func() float64, seed *vector, seedAlbums map[string]bool) ([]string, int) {
	out := make([]string, 0, count)
	if count == 0 {
		return out, len(out)
	}
	excluded := make(map[string]bool, len(start.Exclude))
	for _, id := range start.Exclude {
		excluded[id] = true
	}
	titles := map[[2]string]bool{}
	albums, artists := map[string]int{}, map[string]int{}
	reserve := func(t *referenceTrack) {
		titles[[2]string{t.artist, t.title}] = true
		albums[t.album]++
		artists[t.artist]++
	}
	if start.Kind == "track" {
		t := idx.byID[start.ID]
		titles[[2]string{t.artist, t.title}] = true
		if !start.OmitStart && !excluded[t.id] && (start.Allow == nil || start.Allow[t.id]) {
			reserve(t)
			out = append(out, t.id)
		}
		excluded[t.id] = true
	}
	needed := count - len(out)
	if needed == 0 {
		return out, len(out)
	}
	ranked := make([]referenceCandidate, 0, len(idx.tracks))
	for _, t := range idx.tracks {
		if (start.Allow != nil && !start.Allow[t.id]) || excluded[t.id] || seedAlbums[t.album] || start.Kind == "album" && t.album == start.ID {
			continue
		}
		var dot int32
		for i := range seed.values {
			dot += int32(seed.values[i]) * int32(t.values[i])
		}
		ranked = append(ranked, referenceCandidate{t, float64(dot) * seed.invNorm * t.invNorm})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score == ranked[j].score {
			return ranked[i].t.id < ranked[j].t.id
		}
		return ranked[i].score > ranked[j].score
	})
	matchedCount := len(ranked) + len(out)
	var pool []referenceCandidate
	for _, c := range ranked {
		t := c.t
		limit := 4
		if start.Kind == "artist" && t.artist == start.ID {
			limit = 10
		}
		if titles[[2]string{t.artist, t.title}] || albums[t.album] >= 2 || artists[t.artist] >= limit {
			continue
		}
		reserve(t)
		pool = append(pool, c)
		if len(pool) == 3*count {
			break
		}
	}
	// 抽样规则没有改写，直接共用。
	scores := make([]Ranked, len(pool))
	for i, c := range pool {
		scores[i] = Ranked{int32(i), c.score}
	}
	for _, i := range sample(scores, needed, random) {
		out = append(out, pool[i].t.id)
	}
	return out, matchedCount
}

func (idx *referenceIndex) selectSeeded(seeds []Seed, start Start, count int, random func() float64) ([]string, int, bool) {
	seedAlbums := map[string]bool{}
	var maxWeight float64
	for _, seed := range seeds {
		maxWeight = max(maxWeight, seed.weight())
	}
	var sum [sonic.EmbeddingDim]float64
	for _, seed := range seeds {
		v, ok := idx.seed(Start{Kind: seed.Type, ID: seed.ID})
		if !ok {
			return nil, 0, false
		}
		w := seed.weight()
		for i, x := range v.values {
			sum[i] += float64(x) * v.invNorm * (w / maxWeight)
		}
		switch seed.Type {
		case "track":
			start.Exclude = append(start.Exclude, seed.ID)
		case "album":
			seedAlbums[seed.ID] = true
		}
		if len(seeds) == 1 {
			start.Kind, start.ID = seed.Type, seed.ID
		}
	}
	var peak float64
	for _, x := range sum {
		peak = max(peak, math.Abs(x))
	}
	var raw sonic.Embedding
	if peak > 0 {
		for i, x := range sum {
			raw[i] = float32(x / peak)
		}
	}
	v := quantize(&raw)
	ids, matched := idx.selectWithSeed(start, count, random, &v, seedAlbums)
	return ids, matched, true
}
