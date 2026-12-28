package program

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"
)

// maxTouched 是一个科目暂存的受影响对象上限。只有长时间不领取的科目会攒到这么多，那时整科目重查更省。
const maxTouched = 100 * pageSize

// candidateQueue 是一个科目排在最前的候选。items 取出后按序消费，其间的变化先记在 touched，
// 投影有变化时置 merge，下次领取前只重查 touched 涉及的项并按序并入，结果与整科目重查的前段相同。
type candidateQueue struct {
	items []queueCandidate
	// unrecovered 是取候选时还没恢复的来源。它变了会影响整个科目的可领取项，不能局部并入。
	unrecovered []string
	touched     map[string]bool // 发行或艺人编号
	merge       bool
}

// queueCandidate 保存一项候选和它的排序键。为空的键值与数据库里的空值相同。
type queueCandidate struct {
	id, release string
	rank        int
	gap         []int32
	unlinked    *bool
	added       *time.Time
}

const candidateOrderSQL = ` ORDER BY rank,CASE WHEN rank=3 THEN queue_gap END DESC,
 CASE WHEN rank=4 THEN queue_artist_unlinked END DESC NULLS LAST,queue_added_at DESC NULLS LAST,target_id`

// compareCandidates 与 candidateOrderSQL 的次序一致，改动时两处一起改。
func compareCandidates(a, b queueCandidate) int {
	if c := cmp.Compare(a.rank, b.rank); c != 0 {
		return c
	}
	switch a.rank {
	case 3:
		// 缺口没有写明空值位置，降序时空值在前。
		if (a.gap == nil) != (b.gap == nil) {
			if a.gap == nil {
				return -1
			}
			return 1
		}
		if c := slices.Compare(b.gap, a.gap); c != 0 {
			return c
		}
	case 4:
		if c := descNullsLast(a.unlinked, b.unlinked, compareBool); c != 0 {
			return c
		}
	}
	if c := descNullsLast(a.added, b.added, time.Time.Compare); c != 0 {
		return c
	}
	return cmp.Compare(a.id, b.id)
}

func descNullsLast[T any](a, b *T, compare func(T, T) int) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return compare(*b, *a)
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// loadCandidates 整科目重查，没有可领取的项时返回 false。
func (w *Worker) loadCandidates(ctx context.Context, subject string) (bool, error) {
	if subject == "artist_media" {
		if err := w.refreshPendingArtists(ctx); err != nil {
			return false, err
		}
	}
	unrecovered, _ := w.policy.Unrecovered()
	items, err := w.queryCandidates(ctx, subject, nil)
	if err != nil || len(items) == 0 {
		return false, err
	}
	q := &candidateQueue{items: items, unrecovered: unrecovered, touched: make(map[string]bool)}
	w.candidates[subject] = q
	// 有没有艺人对应只决定第 4 级内的先后，本页用得到时才刷新并重排。
	first := slices.IndexFunc(items, func(c queueCandidate) bool { return c.rank == 4 })
	if len(w.pendingArtists) > 0 && first >= 0 && (first < len(items)-1 || len(items) == pageSize) {
		return true, w.mergeCandidates(ctx, subject, q)
	}
	return true, nil
}

// mergeCandidates 用受影响对象的当前候选替换它们的旧项。缓存末项之后还有哪些候选并不知道，
// 所以只并入不晚于末项的；不足一页也不补，用完后照常整科目重查。
func (w *Worker) mergeCandidates(ctx context.Context, subject string, q *candidateQueue) error {
	if err := w.refreshPendingArtists(ctx); err != nil {
		return err
	}
	if unrecovered, _ := w.policy.Unrecovered(); !slices.Equal(unrecovered, q.unrecovered) {
		q.items = nil
	}
	if len(q.items) > 0 && len(q.touched) > 0 {
		targets, err := w.candidateTargets(ctx, subject, q.touched)
		if err != nil {
			return err
		}
		fresh, err := w.queryCandidates(ctx, subject, targets)
		if err != nil {
			return err
		}
		stale := make(map[string]bool, len(targets))
		for _, id := range targets {
			stale[id] = true
		}
		last := q.items[len(q.items)-1]
		items := slices.DeleteFunc(q.items, func(c queueCandidate) bool { return q.touched[c.release] || stale[c.id] })
		for _, c := range fresh {
			if compareCandidates(c, last) <= 0 {
				items = append(items, c)
			}
		}
		slices.SortFunc(items, compareCandidates)
		q.items = items[:min(len(items), pageSize)]
	}
	clear(q.touched)
	q.merge = false
	return nil
}

// candidateTargets 列出这些发行和艺人在一个科目里的工作项编号，限定后的候选查询按主键读取。
func (w *Worker) candidateTargets(ctx context.Context, subject string, touched map[string]bool) ([]string, error) {
	ids := make([]string, 0, len(touched))
	for id := range touched {
		ids = append(ids, id)
	}
	switch subject {
	case "lyrics", "fingerprint":
		return queueIDs(w.db.QueryContext(ctx, `SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=ANY($1::uuid[])`, ids))
	case "artist_media":
		// 艺人按所属发行排序，那张发行总在它的署名里。
		artists, err := w.creditedTargets(ctx, "release_id", ids)
		return append(ids, artists...), err
	}
	return ids, nil
}

// queryCandidates 按领取次序取一页候选，targets 不为空时只看这些工作项。
func (w *Worker) queryCandidates(ctx context.Context, subject string, targets []string) ([]queueCandidate, error) {
	scope := "work.subject=$1"
	args := append(w.candidateArgs(subject, w.opts.Now(), nil), pageSize)
	if targets != nil {
		scope += " AND work.target_id=ANY($6::uuid[])"
		args = append(args, targets)
	}
	rows, err := w.db.QueryContext(ctx, queueCandidates(scope)+`SELECT target_id,coalesce(queue_release_id::text,''),
 rank,to_jsonb(queue_gap),queue_artist_unlinked,queue_added_at FROM candidates
 WHERE stable AND due AND dependencies_ready`+candidateOrderSQL+` LIMIT $5`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []queueCandidate
	for rows.Next() {
		var c queueCandidate
		var gap []byte
		if err := rows.Scan(&c.id, &c.release, &c.rank, &gap, &c.unlinked, &c.added); err != nil {
			return nil, err
		}
		if gap != nil {
			if err := json.Unmarshal(gap, &c.gap); err != nil {
				return nil, err
			}
		}
		items = append(items, c)
	}
	return items, rows.Err()
}

// touchCandidates 记下工作项可能变了的发行和艺人，等下一次并入时重查。
func (w *Worker) touchCandidates(ids ...string) {
	for subject, q := range w.candidates {
		if q == nil {
			continue
		}
		for _, id := range ids {
			if id != "" {
				q.touched[id] = true
			}
		}
		if len(q.touched) > maxTouched {
			delete(w.candidates, subject)
		}
	}
}

// requeueCandidates 在投影或手动请求有变化时调用：有候选的科目下次领取前并入变化，查过为空的重新查。
func (w *Worker) requeueCandidates() {
	w.forgetEmptyQueues(subjects...)
	for _, q := range w.candidates {
		q.merge = true
	}
}

// releaseBackfills 清空补写延后，这些发行随即可以领取。
func (w *Worker) releaseBackfills() {
	w.touchCandidates(w.heldBackfills()...)
	w.forgetBackfills()
}
