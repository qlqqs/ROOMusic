package similar

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

// seed 给出起点向量，专辑、艺人与加权起点由各曲目的单位方向合成；没有可用向量时返回 false。
func (idx *Index) seed(ctx context.Context, start Start) (*vector, bool, error) {
	var members []int32
	var weights []float64
	switch {
	case start.Kind == "track":
		at, ok := idx.Find(start.ID)
		if !ok {
			return nil, false, nil
		}
		v := vector{invNorm: idx.invNorms[at]}
		err := idx.load(ctx, vectorSection, []int32{at}, func(_ int, values []byte) {
			for i, x := range values {
				v.values[i] = int8(x)
			}
		})
		return &v, true, err
	case len(start.Tracks) > 0:
		for _, s := range start.Tracks {
			if at, ok := idx.Find(s.ID); ok && s.Weight > 0 {
				members, weights = append(members, at), append(weights, s.Weight)
			}
		}
	default:
		column, code := idx.albums, idx.albumKeys.find(start.ID)
		if start.Kind == "artist" {
			column, code = idx.artists, idx.artistKeys.find(start.ID)
		}
		for at, c := range column {
			if c == code {
				members, weights = append(members, int32(at)), append(weights, 1)
			}
		}
	}
	// 按成员次序累加，结果不依赖向量存放的位置。
	var sum sonic.Embedding
	err := idx.load(ctx, vectorSection, members, func(i int, values []byte) {
		factor := weights[i] * idx.invNorms[members[i]]
		for d, x := range values {
			sum[d] += float32(float64(int8(x)) * factor)
		}
	})
	v := quantize(&sum)
	return &v, len(members) > 0, err
}

// Select 从满足去重和配额的前 3×count 首里按相似度无放回抽样。返回值标明起点有可用向量。
func (idx *Index) Select(ctx context.Context, start Start, count int, random func() float64) ([]string, bool, error) {
	seed, ok, err := idx.seed(ctx, start)
	if !ok || err != nil {
		return nil, false, err
	}
	ids, _, err := idx.selectWithSeed(ctx, start, count, random, seed, nil)
	return ids, err == nil, err
}

// selectWithSeed 同时计数抽样前允许的候选；混合种子专辑沿用单专辑起点的排除规则。
func (idx *Index) selectWithSeed(ctx context.Context, start Start, count int, random func() float64, seed *vector, seedAlbums map[string]bool) ([]string, int, error) {
	out := make([]string, 0, count)
	if count == 0 {
		return out, len(out), nil
	}
	skipped := idx.skipped(start, seedAlbums)
	type song struct {
		artist int32
		title  string
	}
	songs, albums, artists := map[song]bool{}, map[int32]int{}, map[int32]int{}
	reserve := func(at int32) {
		songs[song{idx.artists[at], idx.titles[at]}] = true
		albums[idx.albums[at]]++
		artists[idx.artists[at]]++
	}
	if start.Kind == "track" {
		at, _ := idx.Find(start.ID)
		// 即使协议省略起点，也排除它的同名版本。
		songs[song{idx.artists[at], idx.titles[at]}] = true
		if !start.OmitStart && !skipped[at] {
			reserve(at)
			out = append(out, idx.ids[at].String())
		}
		skipped[at] = true
	}
	needed := count - len(out)
	if needed == 0 {
		return out, len(out), nil
	}
	ranking, err := idx.rank(ctx, seed, skipped)
	if err != nil {
		return nil, 0, err
	}
	matchedCount := ranking.Len() + len(out)
	startArtist := int32(-1)
	if start.Kind == "artist" {
		startArtist = idx.artistKeys.find(start.ID)
	}
	pool := make([]Ranked, 0, 3*count)
	for i := 0; len(pool) < 3*count; i++ {
		c, ok := ranking.At(i)
		if !ok {
			break
		}
		artist, limit := idx.artists[c.At], 4
		if artist == startArtist {
			limit = 10
		}
		if songs[song{artist, idx.titles[c.At]}] || albums[idx.albums[c.At]] >= 2 || artists[artist] >= limit {
			continue
		}
		reserve(c.At)
		pool = append(pool, c)
	}
	for _, i := range sample(pool, needed, random) {
		out = append(out, idx.ids[pool[i].At].String())
	}
	return out, matchedCount, nil
}

// skipped 标出不在允许集合内、被排除或属于起点专辑的曲目。
func (idx *Index) skipped(start Start, seedAlbums map[string]bool) []bool {
	skipped := make([]bool, idx.Len())
	if start.Allow != nil {
		for at := range skipped {
			skipped[at] = true
		}
		for id, allowed := range start.Allow {
			if at, ok := idx.Find(id); ok && allowed {
				skipped[at] = false
			}
		}
	}
	for _, id := range start.Exclude {
		if at, ok := idx.Find(id); ok {
			skipped[at] = true
		}
	}
	left := make(map[int32]bool, len(seedAlbums)+1)
	for id := range seedAlbums {
		left[idx.albumKeys.find(id)] = true
	}
	if start.Kind == "album" {
		left[idx.albumKeys.find(start.ID)] = true
	}
	if len(left) > 0 {
		for at, album := range idx.albums {
			skipped[at] = skipped[at] || left[album]
		}
	}
	return skipped
}

// rank 计算未跳过的曲目与起点的余弦。
func (idx *Index) rank(ctx context.Context, seed *vector, skipped []bool) (*Ranking, error) {
	ranked := make([]Ranked, idx.Len())
	score := func(at int32, values []byte) {
		var dot int32
		values = values[:len(seed.values)]
		for i, x := range seed.values {
			dot += int32(x) * int32(int8(values[i]))
		}
		ranked[at] = Ranked{at, float64(dot) * seed.invNorm * idx.invNorms[at]}
	}
	err := idx.scan(ctx, vectorSection, func(at int32) bool { return !skipped[at] }, func() func(int32, []byte) { return score })
	if err != nil {
		return nil, err
	}
	kept := ranked[:0]
	for at, skip := range skipped {
		if !skip {
			kept = append(kept, ranked[at])
		}
	}
	return NewRanking(kept), nil
}
