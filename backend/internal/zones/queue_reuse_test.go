package zones

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

func cachedTracks(ids ...string) map[string]catalog.TrackSummary {
	tracks := make(map[string]catalog.TrackSummary, len(ids))
	for _, id := range ids {
		tracks[id] = catalog.TrackSummary{TrackID: id, Title: "曲目 " + id}
	}
	return tracks
}

func requireTake(t *testing.T, c *summaryCache, revision int64, ids, found, missing []string) map[string]catalog.TrackSummary {
	t.Helper()
	got, gotMissing := c.take(revision, ids)
	if !maps.EqualFunc(got, cachedTracks(found...), func(a, b catalog.TrackSummary) bool { return reflect.DeepEqual(a, b) }) || !slices.Equal(gotMissing, missing) {
		t.Fatalf("修订号 %d 取 %v：命中 %v、缺 %v，期望命中 %v、缺 %v", revision, ids, slices.Sorted(maps.Keys(got)), gotMissing, found, missing)
	}
	return got
}

func TestSummaryCacheReusesOneRevision(t *testing.T) {
	var c summaryCache
	requireTake(t, &c, 7, []string{"a", "b"}, nil, []string{"a", "b"})
	c.put(7, cachedTracks("a", "b"))
	requireTake(t, &c, 7, []string{"b", "a"}, []string{"a", "b"}, nil)
	// 只有缓存里没有的 ID 需要读库，补存之后两批都能命中。
	requireTake(t, &c, 7, []string{"a", "c", "b", "d"}, []string{"a", "b"}, []string{"c", "d"})
	c.put(7, cachedTracks("c", "d"))
	requireTake(t, &c, 7, []string{"a", "b", "c", "d"}, []string{"a", "b", "c", "d"}, nil)

	requireTake(t, &c, 8, []string{"a", "c"}, nil, []string{"a", "c"})
	// 清空的内容不会随旧修订号回来。
	requireTake(t, &c, 7, []string{"a"}, nil, []string{"a"})
}

func TestSummaryCacheRejectsStalePut(t *testing.T) {
	var c summaryCache
	requireTake(t, &c, 1, []string{"a"}, nil, []string{"a"})
	// 另一个播放区先看到了新修订号，按旧修订号读到的摘要不能存进来。
	requireTake(t, &c, 2, []string{"b"}, nil, []string{"b"})
	c.put(1, cachedTracks("a"))
	requireTake(t, &c, 2, []string{"a", "b"}, nil, []string{"a", "b"})
	c.put(2, cachedTracks("b"))
	requireTake(t, &c, 2, []string{"a", "b"}, []string{"b"}, []string{"a"})
}

func TestSummaryCacheTakeReturnsOwnMap(t *testing.T) {
	var c summaryCache
	c.take(1, nil)
	c.put(1, cachedTracks("a"))
	got := requireTake(t, &c, 1, []string{"a"}, []string{"a"}, nil)
	// 命令规划会往返回的映射里补曲目。
	got["b"] = catalog.TrackSummary{TrackID: "b"}
	delete(got, "a")
	requireTake(t, &c, 1, []string{"a", "b"}, []string{"a"}, []string{"b"})
	// 存入的映射之后仍归读取方使用。
	loaded := cachedTracks("c")
	c.put(1, loaded)
	loaded["d"] = catalog.TrackSummary{TrackID: "d"}
	requireTake(t, &c, 1, []string{"c", "d"}, []string{"c"}, []string{"d"})
}

func TestSummaryCacheLimit(t *testing.T) {
	var c summaryCache
	c.take(1, nil)
	full := make(map[string]catalog.TrackSummary, summaryCacheLimit-1)
	for i := range summaryCacheLimit - 1 {
		full[fmt.Sprint(i)] = catalog.TrackSummary{}
	}
	c.put(1, full)
	c.put(1, cachedTracks("last"))
	if len(c.tracks) != summaryCacheLimit {
		t.Fatalf("恰好到上限时应全部保留，实际 %d 首", len(c.tracks))
	}
	c.put(1, cachedTracks("over"))
	if len(c.tracks) != 1 {
		t.Fatalf("超过上限后应只剩新存入的 1 首，实际 %d 首", len(c.tracks))
	}
	requireTake(t, &c, 1, []string{"0", "last", "over"}, []string{"over"}, []string{"0", "last"})
}

func TestSameTracks(t *testing.T) {
	const a, b = "aaaaaaaa-0000-4000-8000-00000000000a", "bbbbbbbb-0000-4000-8000-00000000000b"
	const upperA = "AAAAAAAA-0000-4000-8000-00000000000A"
	for _, tc := range []struct {
		name          string
		queued, saved []string
		want          bool
	}{
		{"相同", []string{a, b, a}, []string{a, b, a}, true},
		{"大小写不同", []string{a, b}, []string{upperA, b}, true},
		{"两边都空", nil, []string{}, true},
		{"保存的较短", []string{a, b}, []string{a}, false},
		{"保存的较长", []string{a}, []string{a, b}, false},
		{"次序不同", []string{a, b}, []string{b, a}, false},
		{"重复次数不同", []string{a, a, b}, []string{a, b, b}, false},
		{"原队列为空", nil, []string{a}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var entries []queue.Entry
			for i, id := range tc.queued {
				entries = append(entries, queue.Entry{EntryID: fmt.Sprint(i), TrackID: id})
			}
			if got := sameTracks(entries, tc.saved); got != tc.want {
				t.Fatalf("sameTracks(%v, %v) = %t，期望 %t", tc.queued, tc.saved, got, tc.want)
			}
		})
	}
}

func TestChangedQueueArrays(t *testing.T) {
	const history, bag = ", history=COALESCE($%d::text[]::uuid[],'{}')", ", shuffle_bag=COALESCE($%d::text[]::uuid[],'{}')"
	base := make([]any, 22)
	for i := range base {
		base[i] = i
	}
	state := func(history, bag []string) queue.State { return queue.State{History: history, Bag: bag} }
	before := state([]string{"a"}, []string{"b", "c"})
	for _, tc := range []struct {
		name          string
		before, after queue.State
		want          string
		added         []any
	}{
		{"都没变", before, state([]string{"a"}, []string{"b", "c"}), "", nil},
		{"只有其他字段变化", before, queue.State{CurrentEntryID: "x", Mode: queue.ModeShuffle, History: before.History, Bag: before.Bag}, "", nil},
		{"nil 变空切片", state(nil, nil), state([]string{}, []string{}), "", nil},
		{"空切片变 nil", state([]string{}, []string{}), state(nil, nil), "", nil},
		{"只变历史", before, state([]string{"a", "b"}, before.Bag), fmt.Sprintf(history, 23), []any{[]string{"a", "b"}}},
		{"只变随机袋", before, state(before.History, []string{"c"}), fmt.Sprintf(bag, 23), []any{[]string{"c"}}},
		{"随机袋只换次序", before, state(before.History, []string{"c", "b"}), fmt.Sprintf(bag, 23), []any{[]string{"c", "b"}}},
		{"两者都变", before, state([]string{"a", "b"}, []string{"c"}), fmt.Sprintf(history+bag, 23, 24), []any{[]string{"a", "b"}, []string{"c"}}},
		{"清空", before, state(nil, nil), fmt.Sprintf(history+bag, 23, 24), []any{[]string(nil), []string(nil)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assignments, args := changedQueueArrays(tc.before, tc.after, slices.Clone(base))
			if assignments != tc.want {
				t.Errorf("赋值 = %q，期望 %q", assignments, tc.want)
			}
			if want := append(slices.Clone(base), tc.added...); !reflect.DeepEqual(args, want) {
				t.Errorf("参数 = %v，期望 %v", args, want)
			}
		})
	}
}
