package recommend

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/similar"
)

// freshPools 按索引下标保存少听候选的派生值，按最后推荐日期分组取用。
type freshPools struct {
	idx     *similar.Index
	centers []center
	// personal 标出有个人记录的曲目，它们按各自的日期分组；其余曲目都在空日期一组。
	personal []bool
	nearest  []nearestCenter
	genres   []string
	byDate   map[string][]*freshPool
}

type nearestCenter struct {
	center int32
	score  float64
}

// newFreshPools 有口味时算出每首少听曲目最接近的中心，没有口味时改取主流派。
func newFreshPools(ctx context.Context, idx *similar.Index, listed []*candidate, centers []center, byGenre bool) (*freshPools, error) {
	p := &freshPools{idx: idx, centers: centers, personal: make([]bool, idx.Len()), byDate: map[string][]*freshPool{}}
	excluded := make([]bool, idx.Len())
	for _, t := range listed {
		if t.indexed {
			p.personal[t.at] = true
			excluded[t.at] = !t.fresh()
		}
	}
	want := func(at int32) bool { return !excluded[at] }
	if byGenre {
		var err error
		p.genres, err = idx.MainGenres(ctx, want)
		return p, err
	}
	if len(centers) == 0 {
		return p, nil
	}
	p.nearest = make([]nearestCenter, idx.Len())
	return p, idx.EachSound(ctx, want, func(at int32, sound similar.SoundTrack) {
		best, score := nearest(sound, centers)
		p.nearest[at] = nearestCenter{int32(best), score}
	})
}

// each 按曲目 ID 次序给出一个日期组的少听候选。
func (p *freshPools) each(date string, group []*candidate, visit func(at int32)) {
	if date != "" {
		for _, t := range group {
			if t.fresh() {
				visit(t.at)
			}
		}
		return
	}
	next := 0
	for at := range int32(p.idx.Len()) {
		if !p.personal[at] {
			visit(at)
			continue
		}
		for next < len(group) && !(group[next].indexed && group[next].at >= at) {
			next++
		}
		if next < len(group) && group[next].at == at && group[next].fresh() {
			visit(at)
		}
	}
}

// ranked 返回一个日期组内各中心的候选，同一组的排名在两轮之间沿用。
func (p *freshPools) ranked(date string, group []*candidate) []*freshPool {
	if pools, ok := p.byDate[date]; ok {
		return pools
	}
	members := make([][]similar.Ranked, len(p.centers))
	if len(p.centers) > 0 {
		p.each(date, group, func(at int32) {
			n := p.nearest[at]
			members[n.center] = append(members[n.center], similar.Ranked{At: at, Score: n.score})
		})
	}
	pools := make([]*freshPool, len(p.centers))
	for i := range pools {
		pools[i] = &freshPool{ranking: similar.NewRanking(members[i]), track: p.idx.Identity}
	}
	p.byDate[date] = pools
	return pools
}

// genreBuckets 把一个日期组内满足配额的候选按主流派分桶。
func (p *freshPools) genreBuckets(date string, group []*candidate, s *selection) map[string][]int32 {
	buckets := map[string][]int32{}
	p.each(date, group, func(at int32) {
		if genre := p.genres[at]; genre != "" && s.allowed(p.idx.Identity(at)) {
			buckets[genre] = append(buckets[genre], at)
		}
	})
	return buckets
}

// freshPool 是最接近同一中心的候选，按相似度降序、同分按曲目 ID 升序逐名取用。
type freshPool struct {
	ranking *similar.Ranking
	track   func(int32) similar.TrackIdentity
	// size 是本组开始抽取时满足配额的候选数。名额总共不超过 mixSize，数到这么多即可。
	size int
}

func (p *freshPool) at(i int) (weighted, bool) {
	r, ok := p.ranking.At(i)
	if !ok {
		return weighted{}, false
	}
	return weighted{p.track(r.At), r.Score}, true
}

func (p *freshPool) measure(s *selection) {
	p.size = 0
	for i := 0; p.size < mixSize; i++ {
		w, ok := p.at(i)
		if !ok {
			return
		}
		if s.allowed(w.t) {
			p.size++
		}
	}
}

// mergePools 把各中心的候选合成一列，按相似度降序，同分的先取次序在前的中心。
func mergePools(pools []*freshPool) func() (weighted, bool) {
	taken := make([]int, len(pools))
	return func() (weighted, bool) {
		best := -1
		var top weighted
		for i, pool := range pools {
			if w, ok := pool.at(taken[i]); ok && (best < 0 || w.score > top.score) {
				best, top = i, w
			}
		}
		if best < 0 {
			return top, false
		}
		taken[best]++
		return top, true
	}
}
