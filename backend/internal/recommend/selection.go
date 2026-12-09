// Package recommend 生成按实例本地日期固定的个人每日推荐。
package recommend

import (
	"cmp"
	"crypto/sha256"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/similar"
)

const familiarTarget, freshTarget = 30, 20
const mixSize = familiarTarget + freshTarget

type candidate struct {
	similar.TrackIdentity
	sound                 similar.SoundTrack
	indexed               bool
	weight, daysSincePlay float64
	plays                 int
	blocked               bool
	lastMix               string
	center                int
	similarity            float64
}

type selection struct {
	familiar, fresh []*candidate
	artists, albums map[string]int
	titles          map[[2]string]bool
}

func (s *selection) allowed(t *candidate) bool {
	return s.artists[t.Artist] < 2 && s.albums[t.Album] < 2 && !s.titles[[2]string{t.Artist, t.Title}]
}

func (s *selection) take(t *candidate, fresh bool) {
	s.artists[t.Artist]++
	s.albums[t.Album]++
	s.titles[[2]string{t.Artist, t.Title}] = true
	if fresh {
		s.fresh = append(s.fresh, t)
	} else {
		s.familiar = append(s.familiar, t)
	}
}

func (s *selection) remaining() int { return mixSize - len(s.familiar) - len(s.fresh) }

type weighted struct {
	t     *candidate
	score float64
}

// 每首候选用指数分布的到达时间排序，等价于按权重逐次无放回抽样。
func draw(pool []weighted, n int, fresh bool, s *selection, rng *rand.Rand) {
	if n <= 0 {
		return
	}
	for i := range pool {
		pool[i].score = rng.ExpFloat64() / max(pool[i].score, 1e-9)
	}
	slices.SortStableFunc(pool, func(a, b weighted) int { return cmp.Compare(a.score, b.score) })
	for _, item := range pool {
		if n <= 0 || s.remaining() == 0 {
			break
		}
		if s.allowed(item.t) {
			s.take(item.t, fresh)
			n--
		}
	}
}

func generate(tracks []*candidate, user, date string, generation int) ([]string, []string) {
	seed := sha256.Sum256([]byte(user + "/" + date + "/" + strconv.Itoa(generation)))
	rng := rand.New(rand.NewChaCha8(seed))
	// 固定同权重及同相似度的次序，使随机序列不依赖数据库或 map 的迭代顺序。
	slices.SortFunc(tracks, func(a, b *candidate) int { return cmp.Compare(a.ID, b.ID) })
	taste := make([]*candidate, 0)
	var hasTaste bool
	for _, t := range tracks {
		if t.blocked || t.weight <= 0 {
			continue
		}
		hasTaste = true
		if t.indexed {
			taste = append(taste, t)
		}
	}
	centers := cluster(taste)
	if len(centers) > 0 {
		for _, t := range tracks {
			if t.indexed && !t.blocked && t.plays <= 2 {
				t.center, t.similarity = nearest(t.sound, centers)
			}
		}
	}
	s := selection{artists: map[string]int{}, albums: map[string]int{}, titles: map[[2]string]bool{}}
	groups := map[string][]*candidate{}
	for _, t := range tracks {
		if !t.blocked && t.lastMix != date {
			groups[t.lastMix] = append(groups[t.lastMix], t)
		}
	}
	dates := make([]string, 0, len(groups))
	for d := range groups {
		dates = append(dates, d)
	}
	slices.Sort(dates)
	// 空日期（未推荐）优先；历史推荐按日期由早到晚补。最后才允许熟悉部分使用近期播放。
	for _, allowRecent := range []bool{false, true} {
		for _, d := range dates {
			if s.remaining() == 0 {
				break
			}
			if !hasTaste {
				drawGenres(groups[d], &s, rng)
				continue
			}
			selectGroup(groups[d], centers, allowRecent, &s, rng)
		}
	}
	if s.remaining() > mixSize-10 {
		return nil, nil
	}
	return interleave(s.familiar, s.fresh)
}

func selectGroup(group []*candidate, centers []center, allowRecent bool, s *selection, rng *rand.Rand) {
	familiar := func(n int) {
		pool := make([]weighted, 0)
		for _, t := range group {
			if t.weight > 0 && (allowRecent || t.daysSincePlay >= 14) && s.allowed(t) {
				pool = append(pool, weighted{t, t.weight * (0.5 + min(t.daysSincePlay, 90)/90)})
			}
		}
		draw(pool, n, false, s, rng)
	}
	familiar(max(0, familiarTarget-len(s.familiar)))
	fresh := make([][]weighted, len(centers))
	for _, t := range group {
		if len(centers) > 0 && t.indexed && t.plays <= 2 && s.allowed(t) {
			fresh[t.center] = append(fresh[t.center], weighted{t, t.similarity})
		}
	}
	fillFresh(fresh, centers, max(0, freshTarget-len(s.fresh)), s, rng)
	if s.remaining() > 0 {
		familiar(s.remaining())
		fillFresh(fresh, centers, s.remaining(), s, rng)
	}
}

func fillFresh(groups [][]weighted, centers []center, n int, s *selection, rng *rand.Rand) {
	if n <= 0 || len(centers) == 0 {
		return
	}
	quotas := make([]int, len(centers))
	// 逐个分配席位，并把容量不足的中心的名额分给其余中心。
	for range n {
		winner := -1
		best := -1.0
		for i, c := range centers {
			if len(groups[i]) <= quotas[i] {
				continue
			}
			priority := c.weight / float64(quotas[i]+1)
			if priority > best {
				winner, best = i, priority
			}
		}
		if winner < 0 {
			break
		}
		quotas[winner]++
	}
	var reserves []weighted
	for i, pool := range groups {
		slices.SortStableFunc(pool, func(a, b weighted) int { return cmp.Compare(b.score, a.score) })
		eligible := make([]weighted, 0, len(pool))
		for _, w := range pool {
			if s.allowed(w.t) {
				eligible = append(eligible, w)
			}
		}
		size := min(len(eligible), 3*quotas[i])
		// 负余弦时平移抽样权重，仍优先接近中心的歌。
		if size > 0 {
			top := slices.Clone(eligible[:size])
			offset := min(0, top[size-1].score)
			for j := range top {
				top[j].score -= offset
			}
			before := len(s.fresh)
			draw(top, quotas[i], true, s, rng)
			n -= len(s.fresh) - before
		}
		reserves = append(reserves, eligible...)
	}
	if n > 0 && s.remaining() > 0 {
		slices.SortStableFunc(reserves, func(a, b weighted) int { return cmp.Compare(b.score, a.score) })
		for len(reserves) > 0 && n > 0 && s.remaining() > 0 {
			pool := make([]weighted, 0, 3*n)
			for len(reserves) > 0 && len(pool) < 3*n {
				w := reserves[0]
				reserves = reserves[1:]
				if s.allowed(w.t) {
					pool = append(pool, w)
				}
			}
			if len(pool) == 0 {
				break
			}
			offset := min(0, pool[len(pool)-1].score)
			for i := range pool {
				pool[i].score -= offset
			}
			before := len(s.fresh)
			draw(pool, n, true, s, rng)
			n -= len(s.fresh) - before
		}
	}
}

func drawGenres(tracks []*candidate, s *selection, rng *rand.Rand) {
	buckets := map[string][]*candidate{}
	for _, t := range tracks {
		if !t.indexed || t.plays > 2 || !s.allowed(t) {
			continue
		}
		if genre := t.sound.MainGenre(); genre != "" {
			buckets[genre] = append(buckets[genre], t)
		}
	}
	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	for _, k := range keys {
		b := buckets[k]
		rng.Shuffle(len(b), func(i, j int) { b[i], b[j] = b[j], b[i] })
	}
	for len(keys) > 0 && s.remaining() > 0 {
		active := keys[:0]
		for _, k := range keys {
			b := buckets[k]
			for len(b) > 0 && !s.allowed(b[0]) {
				b = b[1:]
			}
			if len(b) > 0 && s.remaining() > 0 {
				s.take(b[0], true)
				buckets[k] = b[1:]
				if len(b) > 1 {
					active = append(active, k)
				}
			}
		}
		keys = active
	}
}

func interleave(familiar, fresh []*candidate) ([]string, []string) {
	freshIDs := make([]string, 0, len(fresh))
	for _, t := range fresh {
		freshIDs = append(freshIDs, t.ID)
	}
	pools := [2][]*candidate{familiar, fresh}
	var ordered []*candidate
	prev := ""
	for len(pools[0])+len(pools[1]) > 0 {
		prefer := 0
		// 按已选择的比例取下一首，避免把多出的熟悉曲目全部堆在末尾。
		if len(pools[1])*len(familiar) > len(pools[0])*len(fresh) {
			prefer = 1
		}
		var pick *candidate
		for _, part := range []int{prefer, 1 - prefer} {
			pool := pools[part]
			i := slices.IndexFunc(pool, func(t *candidate) bool { return t.Artist != prev })
			if i >= 0 {
				pick = pool[i]
				pools[part] = slices.Delete(pool, i, i+1)
				break
			}
		}
		if pick == nil {
			// 只剩与末首相同的艺人时，插到此前两侧艺人都不同的位置。
			part := 0
			if len(pools[0]) == 0 {
				part = 1
			}
			pick = pools[part][0]
			pools[part] = pools[part][1:]
			i := 0
			for i < len(ordered) && (ordered[i].Artist == pick.Artist || (i > 0 && ordered[i-1].Artist == pick.Artist)) {
				i++
			}
			ordered = slices.Insert(ordered, i, pick)
		} else {
			ordered = append(ordered, pick)
		}
		prev = ordered[len(ordered)-1].Artist
	}
	ids := make([]string, len(ordered))
	for i, t := range ordered {
		ids[i] = t.ID
	}
	return ids, freshIDs
}
