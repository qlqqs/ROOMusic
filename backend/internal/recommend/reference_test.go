package recommend

import (
	"cmp"
	"crypto/sha256"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/similar"
)

// referenceTrack 为每首候选各存一份派生值。referenceGenerate 把全部曲目整池排序后抽取，
// 只用来核对按索引下标处理的 generate 给出相同的结果。
type referenceTrack struct {
	candidate
	sound      similar.SoundTrack
	genre      string
	center     int
	similarity float64
}

type referenceWeighted struct {
	t     *referenceTrack
	score float64
}

type referenceSelection struct {
	familiar, fresh []*referenceTrack
	artists, albums map[string]int
	titles          map[[2]string]bool
}

func (s *referenceSelection) allowed(t *referenceTrack) bool {
	return s.artists[t.Artist] < 2 && s.albums[t.Album] < 2 && !s.titles[[2]string{t.Artist, t.Title}]
}

func (s *referenceSelection) take(t *referenceTrack, fresh bool) {
	s.artists[t.Artist]++
	s.albums[t.Album]++
	s.titles[[2]string{t.Artist, t.Title}] = true
	if fresh {
		s.fresh = append(s.fresh, t)
	} else {
		s.familiar = append(s.familiar, t)
	}
}

func (s *referenceSelection) remaining() int { return mixSize - len(s.familiar) - len(s.fresh) }

func referenceDraw(pool []referenceWeighted, n int, fresh bool, s *referenceSelection, rng *rand.Rand) {
	if n <= 0 {
		return
	}
	for i := range pool {
		pool[i].score = rng.ExpFloat64() / max(pool[i].score, 1e-9)
	}
	slices.SortStableFunc(pool, func(a, b referenceWeighted) int { return cmp.Compare(a.score, b.score) })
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

func referenceGenerate(tracks []*referenceTrack, user, date string, generation int) ([]string, []string) {
	seed := sha256.Sum256([]byte(user + "/" + date + "/" + strconv.Itoa(generation)))
	rng := rand.New(rand.NewChaCha8(seed))
	slices.SortFunc(tracks, func(a, b *referenceTrack) int { return cmp.Compare(a.ID, b.ID) })
	var liked []*referenceTrack
	var hasTaste bool
	for _, t := range tracks {
		if t.blocked || t.weight <= 0 {
			continue
		}
		hasTaste = true
		if t.indexed {
			liked = append(liked, t)
		}
	}
	slices.SortStableFunc(liked, func(a, b *referenceTrack) int { return cmp.Compare(b.weight, a.weight) })
	var taste []tasteTrack
	for _, t := range liked[:min(len(liked), 200)] {
		taste = append(taste, tasteTrack{t.sound, t.weight})
	}
	// 聚类的算法没有改写，直接共用。
	centers := cluster(taste)
	if len(centers) > 0 {
		for _, t := range tracks {
			if t.indexed && !t.blocked && t.plays <= 2 {
				t.center, t.similarity = nearest(t.sound, centers)
			}
		}
	}
	s := referenceSelection{artists: map[string]int{}, albums: map[string]int{}, titles: map[[2]string]bool{}}
	groups := map[string][]*referenceTrack{}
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
	for _, allowRecent := range []bool{false, true} {
		for _, d := range dates {
			if s.remaining() == 0 {
				break
			}
			if !hasTaste {
				referenceGenres(groups[d], &s, rng)
				continue
			}
			referenceGroup(groups[d], centers, allowRecent, &s, rng)
		}
	}
	if s.remaining() > mixSize-10 {
		return nil, nil
	}
	identities := func(tracks []*referenceTrack) []similar.TrackIdentity {
		out := make([]similar.TrackIdentity, len(tracks))
		for i, t := range tracks {
			out[i] = t.TrackIdentity
		}
		return out
	}
	return interleave(identities(s.familiar), identities(s.fresh))
}

func referenceGroup(group []*referenceTrack, centers []center, allowRecent bool, s *referenceSelection, rng *rand.Rand) {
	familiar := func(n int) {
		pool := make([]referenceWeighted, 0)
		for _, t := range group {
			if t.weight > 0 && (allowRecent || t.daysSincePlay >= 14) && s.allowed(t) {
				pool = append(pool, referenceWeighted{t, t.weight * (0.5 + min(t.daysSincePlay, 90)/90)})
			}
		}
		referenceDraw(pool, n, false, s, rng)
	}
	familiar(max(0, familiarTarget-len(s.familiar)))
	fresh := make([][]referenceWeighted, len(centers))
	for _, t := range group {
		if len(centers) > 0 && t.indexed && t.plays <= 2 && s.allowed(t) {
			fresh[t.center] = append(fresh[t.center], referenceWeighted{t, t.similarity})
		}
	}
	referenceFresh(fresh, centers, max(0, freshTarget-len(s.fresh)), s, rng)
	if s.remaining() > 0 {
		familiar(s.remaining())
		referenceFresh(fresh, centers, s.remaining(), s, rng)
	}
}

func referenceFresh(groups [][]referenceWeighted, centers []center, n int, s *referenceSelection, rng *rand.Rand) {
	if n <= 0 || len(centers) == 0 {
		return
	}
	quotas := make([]int, len(centers))
	for range n {
		winner, best := -1, -1.0
		for i, c := range centers {
			if len(groups[i]) <= quotas[i] {
				continue
			}
			if priority := c.weight / float64(quotas[i]+1); priority > best {
				winner, best = i, priority
			}
		}
		if winner < 0 {
			break
		}
		quotas[winner]++
	}
	descending := func(a, b referenceWeighted) int { return cmp.Compare(b.score, a.score) }
	shifted := func(pool []referenceWeighted, n int) int {
		offset := min(0, pool[len(pool)-1].score)
		for i := range pool {
			pool[i].score -= offset
		}
		before := len(s.fresh)
		referenceDraw(pool, n, true, s, rng)
		return len(s.fresh) - before
	}
	var reserves []referenceWeighted
	for i, pool := range groups {
		slices.SortStableFunc(pool, descending)
		eligible := make([]referenceWeighted, 0, len(pool))
		for _, w := range pool {
			if s.allowed(w.t) {
				eligible = append(eligible, w)
			}
		}
		if size := min(len(eligible), 3*quotas[i]); size > 0 {
			n -= shifted(slices.Clone(eligible[:size]), quotas[i])
		}
		reserves = append(reserves, eligible...)
	}
	slices.SortStableFunc(reserves, descending)
	for len(reserves) > 0 && n > 0 && s.remaining() > 0 {
		pool := make([]referenceWeighted, 0, 3*n)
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
		n -= shifted(pool, n)
	}
}

func referenceGenres(tracks []*referenceTrack, s *referenceSelection, rng *rand.Rand) {
	buckets := map[string][]*referenceTrack{}
	for _, t := range tracks {
		if t.indexed && t.plays <= 2 && t.genre != "" && s.allowed(t) {
			buckets[t.genre] = append(buckets[t.genre], t)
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
