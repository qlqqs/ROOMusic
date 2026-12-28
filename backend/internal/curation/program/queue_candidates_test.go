package program

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// 各档的先后与为空的位置。列表已按期望次序写好，打乱后排序应还原。
func TestCompareCandidatesOrder(t *testing.T) {
	early, late := time.Unix(100, 0), time.Unix(200, 0)
	yes, no := true, false
	want := []queueCandidate{
		{id: "a", rank: 0, added: &late},
		{id: "b", rank: 0, added: &early},
		{id: "c", rank: 0},
		{id: "d", rank: 1, added: &late, gap: []int32{0, 0}, unlinked: &no}, // 第 1 档不看缺口和艺人对应
		{id: "e", rank: 1, added: &early, gap: []int32{9, 9}, unlinked: &yes},
		{id: "f", rank: 3, added: &early}, // 缺口降序，空值在前
		{id: "g", rank: 3, added: &early, gap: []int32{1, 0, 0}},
		{id: "h", rank: 3, added: &early, gap: []int32{1, 0}}, // 前缀相同时较长的更大
		{id: "i", rank: 3, added: &late, gap: []int32{0, 4}},
		{id: "j", rank: 3, added: &early, gap: []int32{0, 4}},
		{id: "k", rank: 3, gap: []int32{0, 4}},
		{id: "l", rank: 4, added: &early, unlinked: &yes},
		{id: "m", rank: 4, added: &late, unlinked: &no},
		{id: "n", rank: 4, added: &early, unlinked: &no}, // 并列时按编号
		{id: "o", rank: 4, added: &early, unlinked: &no},
		{id: "p", rank: 4, added: &late}, // 没有标记的在最后
		{id: "q", rank: 5},
	}
	order := func(items []queueCandidate) (ids []string) {
		for _, c := range items {
			ids = append(ids, c.id)
		}
		return ids
	}
	for range 50 {
		got := slices.Clone(want)
		rand.Shuffle(len(got), func(i, j int) { got[i], got[j] = got[j], got[i] })
		slices.SortFunc(got, compareCandidates)
		if !slices.Equal(order(got), order(want)) {
			t.Fatalf("次序 %v，期望 %v", order(got), order(want))
		}
	}
}

// 积压超过上限的科目丢掉缓存，其他科目和查过为空的科目不受影响。
func TestTouchCandidatesDropsOverflow(t *testing.T) {
	w := &Worker{candidates: map[string]*candidateQueue{
		"lyrics":  {touched: map[string]bool{}},
		"artwork": nil,
	}}
	ids := make([]string, maxTouched)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	w.touchCandidates(ids...)
	w.touchCandidates(ids[0], "") // 重复和空编号不计
	if q := w.candidates["lyrics"]; q == nil || len(q.touched) != maxTouched {
		t.Fatalf("正好到上限时应保留缓存，实际 %+v", q)
	}
	w.candidates["release"] = &candidateQueue{touched: map[string]bool{}}
	w.touchCandidates("再多一个")
	if _, ok := w.candidates["lyrics"]; ok {
		t.Error("超过上限的科目应丢掉缓存，下次整科目重查")
	}
	if q := w.candidates["release"]; q == nil || len(q.touched) != 1 {
		t.Errorf("没到上限的科目应保留，实际 %+v", q)
	}
	if q, ok := w.candidates["artwork"]; !ok || q != nil {
		t.Error("查过为空的记录不应改变")
	}
}
