package similar

// Ranked 是索引内一首曲目的得分。
type Ranked struct {
	At    int32
	Score float64
}

func (a Ranked) before(b Ranked) bool {
	return a.Score > b.Score || a.Score == b.Score && a.At < b.At
}

// Ranking 按分数降序、同分按下标（即曲目 ID）升序逐名给出候选。只为实际取到的名次付排序代价，
// 次序与整表排序相同，因此可以边取边做去重和配额，取多少名都不必事先决定。
type Ranking struct {
	// items[:heap] 是以最前名次为根的堆，已取出的名次从尾部向前存放。
	items []Ranked
	heap  int
}

// NewRanking 接管 items 并就地重排。
func NewRanking(items []Ranked) *Ranking {
	r := &Ranking{items: items, heap: len(items)}
	for i := len(items)/2 - 1; i >= 0; i-- {
		r.sink(i)
	}
	return r
}

func (r *Ranking) Len() int { return len(r.items) }

// At 返回从 0 起的第 i 名，候选不足时返回 false。
func (r *Ranking) At(i int) (Ranked, bool) {
	if i >= len(r.items) {
		return Ranked{}, false
	}
	for len(r.items)-r.heap <= i {
		r.heap--
		r.items[0], r.items[r.heap] = r.items[r.heap], r.items[0]
		r.sink(0)
	}
	return r.items[len(r.items)-1-i], true
}

func (r *Ranking) sink(i int) {
	for {
		child := 2*i + 1
		if child >= r.heap {
			return
		}
		if child+1 < r.heap && r.items[child+1].before(r.items[child]) {
			child++
		}
		if !r.items[child].before(r.items[i]) {
			return
		}
		r.items[i], r.items[child] = r.items[child], r.items[i]
		i = child
	}
}
