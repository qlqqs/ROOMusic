// Package recommend 生成按实例本地日期固定的个人每日推荐。
package recommend

import (
	"cmp"
	"context"
	"crypto/sha256"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/similar"
)

const familiarTarget, freshTarget = 30, 20
const mixSize = familiarTarget + freshTarget

// 不足这么多首时不成一批。
const minimumMix = 10

// candidate 是有个人记录的曲目，indexed 为真时 at 是它在声音索引内的下标。
type candidate struct {
	similar.TrackIdentity
	at                    int32
	indexed               bool
	weight, daysSincePlay float64
	plays                 int
	blocked               bool
	lastMix               string
}

// 少听部分限累计计次不超过 2 且有声音向量的曲目。
func (t *candidate) fresh() bool { return t.indexed && !t.blocked && t.plays <= 2 }

type selection struct {
	familiar, fresh []similar.TrackIdentity
	artists, albums map[string]int
	titles          map[[2]string]bool
}

func newSelection() *selection {
	return &selection{artists: map[string]int{}, albums: map[string]int{}, titles: map[[2]string]bool{}}
}

func (s *selection) allowed(t similar.TrackIdentity) bool {
	return s.artists[t.Artist] < 2 && s.albums[t.Album] < 2 && !s.titles[[2]string{t.Artist, t.Title}]
}

func (s *selection) take(t similar.TrackIdentity, fresh bool) {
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
	t     similar.TrackIdentity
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

// generate 从个人记录 listed 与声音索引的全部曲目中选出一批推荐。
func generate(ctx context.Context, idx *similar.Index, listed []*candidate, user, date string, generation int) ([]string, []string, error) {
	seed := sha256.Sum256([]byte(user + "/" + date + "/" + strconv.Itoa(generation)))
	rng := rand.New(rand.NewChaCha8(seed))
	// 固定同权重及同相似度的次序，使随机序列不依赖数据库或 map 的迭代顺序。索引下标也按曲目 ID 升序。
	slices.SortFunc(listed, func(a, b *candidate) int { return cmp.Compare(a.ID, b.ID) })
	var liked []*candidate
	var hasTaste bool
	for _, t := range listed {
		if t.blocked || t.weight <= 0 {
			continue
		}
		hasTaste = true
		if t.indexed {
			liked = append(liked, t)
		}
	}
	taste, err := tasteSounds(ctx, idx, liked)
	if err != nil {
		return nil, nil, err
	}
	pools, err := newFreshPools(ctx, idx, listed, cluster(taste), !hasTaste)
	if err != nil {
		return nil, nil, err
	}
	// 没有个人记录的曲目都在空日期一组。
	groups := map[string][]*candidate{"": nil}
	for _, t := range listed {
		if !t.blocked && t.lastMix != date {
			groups[t.lastMix] = append(groups[t.lastMix], t)
		}
	}
	dates := slices.Sorted(maps.Keys(groups))
	s := newSelection()
	// 空日期（未推荐）优先；历史推荐按日期由早到晚补。最后才允许熟悉部分使用近期播放。
	for _, allowRecent := range []bool{false, true} {
		for _, d := range dates {
			if s.remaining() == 0 {
				break
			}
			if !hasTaste {
				drawGenres(idx, pools.genreBuckets(d, groups[d], s), s, rng)
				continue
			}
			selectGroup(groups[d], pools.ranked(d, groups[d]), pools.centers, allowRecent, s, rng)
		}
	}
	if s.remaining() > mixSize-minimumMix {
		return nil, nil, nil
	}
	ids, fresh := interleave(s.familiar, s.fresh)
	return ids, fresh, nil
}

func selectGroup(group []*candidate, fresh []*freshPool, centers []center, allowRecent bool, s *selection, rng *rand.Rand) {
	familiar := func(n int) {
		pool := make([]weighted, 0)
		for _, t := range group {
			if t.weight > 0 && (allowRecent || t.daysSincePlay >= 14) && s.allowed(t.TrackIdentity) {
				pool = append(pool, weighted{t.TrackIdentity, t.weight * (0.5 + min(t.daysSincePlay, 90)/90)})
			}
		}
		draw(pool, n, false, s, rng)
	}
	familiar(max(0, familiarTarget-len(s.familiar)))
	for _, pool := range fresh {
		pool.measure(s)
	}
	fillFresh(fresh, centers, max(0, freshTarget-len(s.fresh)), s, rng)
	if s.remaining() > 0 {
		familiar(s.remaining())
		fillFresh(fresh, centers, s.remaining(), s, rng)
	}
}

func fillFresh(pools []*freshPool, centers []center, n int, s *selection, rng *rand.Rand) {
	if n <= 0 || len(centers) == 0 {
		return
	}
	quotas := make([]int, len(centers))
	// 逐个分配席位，并把容量不足的中心的名额分给其余中心。
	for range n {
		winner := -1
		best := -1.0
		for i, c := range centers {
			if pools[i].size <= quotas[i] {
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
	for i, pool := range pools {
		// 负余弦时平移抽样权重，仍优先接近中心的歌。
		at := 0
		top := takeAllowed(3*quotas[i], s, func() (weighted, bool) {
			at++
			return pool.at(at - 1)
		})
		before := len(s.fresh)
		drawShifted(top, quotas[i], s, rng)
		n -= len(s.fresh) - before
	}
	if n <= 0 || s.remaining() == 0 {
		return
	}
	next := mergePools(pools)
	for n > 0 && s.remaining() > 0 {
		pool := takeAllowed(3*n, s, next)
		if len(pool) == 0 {
			break
		}
		before := len(s.fresh)
		drawShifted(pool, n, s, rng)
		n -= len(s.fresh) - before
	}
}

// takeAllowed 从 next 依次取出仍满足配额的候选，至多 n 首。
func takeAllowed(n int, s *selection, next func() (weighted, bool)) []weighted {
	out := make([]weighted, 0, n)
	for len(out) < n {
		w, ok := next()
		if !ok {
			break
		}
		if s.allowed(w.t) {
			out = append(out, w)
		}
	}
	return out
}

// drawShifted 按相似度抽取少听曲目，pool 按相似度降序，最低分为负时整体平移。
func drawShifted(pool []weighted, n int, s *selection, rng *rand.Rand) {
	if len(pool) == 0 {
		return
	}
	offset := min(0, pool[len(pool)-1].score)
	for i := range pool {
		pool[i].score -= offset
	}
	draw(pool, n, true, s, rng)
}

func drawGenres(idx *similar.Index, buckets map[string][]int32, s *selection, rng *rand.Rand) {
	keys := slices.Sorted(maps.Keys(buckets))
	rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	for _, k := range keys {
		b := buckets[k]
		rng.Shuffle(len(b), func(i, j int) { b[i], b[j] = b[j], b[i] })
	}
	for len(keys) > 0 && s.remaining() > 0 {
		active := keys[:0]
		for _, k := range keys {
			b := buckets[k]
			for len(b) > 0 && !s.allowed(idx.Identity(b[0])) {
				b = b[1:]
			}
			if len(b) > 0 && s.remaining() > 0 {
				s.take(idx.Identity(b[0]), true)
				buckets[k] = b[1:]
				if len(b) > 1 {
					active = append(active, k)
				}
			}
		}
		keys = active
	}
}

func interleave(familiar, fresh []similar.TrackIdentity) ([]string, []string) {
	freshIDs := make([]string, 0, len(fresh))
	for _, t := range fresh {
		freshIDs = append(freshIDs, t.ID)
	}
	pools := [2][]similar.TrackIdentity{familiar, fresh}
	var ordered []similar.TrackIdentity
	prev := ""
	for len(pools[0])+len(pools[1]) > 0 {
		prefer := 0
		// 按已选择的比例取下一首，避免把多出的熟悉曲目全部堆在末尾。
		if len(pools[1])*len(familiar) > len(pools[0])*len(fresh) {
			prefer = 1
		}
		var pick similar.TrackIdentity
		picked := false
		for _, part := range []int{prefer, 1 - prefer} {
			pool := pools[part]
			i := slices.IndexFunc(pool, func(t similar.TrackIdentity) bool { return t.Artist != prev })
			if i >= 0 {
				pick, picked = pool[i], true
				pools[part] = slices.Delete(pool, i, i+1)
				break
			}
		}
		if !picked {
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
