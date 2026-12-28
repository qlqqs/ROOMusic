package recommend

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/similar"
)

func familiarCandidates(n int) []*candidate {
	tracks := make([]*candidate, n)
	for i := range tracks {
		id := fmt.Sprintf("%03d", i)
		tracks[i] = &candidate{TrackIdentity: similar.TrackIdentity{ID: id, Title: id, Artist: "artist-" + id, Album: "album-" + id}, weight: 1, plays: 3, daysSincePlay: 14}
	}
	return tracks
}

// 这些用例的曲目都没有声音向量，使用空索引。
func generateFamiliar(t *testing.T, tracks []*candidate, user, date string, generation int) ([]string, []string) {
	t.Helper()
	ids, fresh, err := generate(t.Context(), new(similar.Index), tracks, user, date, generation)
	if err != nil {
		t.Fatal(err)
	}
	return ids, fresh
}

func TestDailyMixSelection(t *testing.T) {
	const date = "2026-12-09"
	for _, size := range []int{9, 10, 50, 87} {
		tracks := familiarCandidates(size)
		ids, fresh := generateFamiliar(t, tracks, "user", date, 1)
		want := min(size, 50)
		if size < 10 {
			want = 0
		}
		if len(ids) != want || len(fresh) != 0 {
			t.Fatalf("%d 首无向量熟歌：%d / %d", size, len(ids), len(fresh))
		}
		slices.Reverse(tracks)
		again, _ := generateFamiliar(t, tracks, "user", date, 1)
		if !slices.Equal(ids, again) {
			t.Fatal("输入顺序影响固定种子")
		}
		if size >= 50 {
			for _, key := range []struct {
				user, date string
				generation int
			}{{"other", date, 1}, {"user", "2026-12-10", 1}, {"user", date, 2}} {
				other, _ := generateFamiliar(t, tracks, key.user, key.date, key.generation)
				if slices.Equal(ids, other) {
					t.Errorf("种子 %v 未改变顺序", key)
				}
			}
		}
	}
	tracks := familiarCandidates(55)
	tracks[50].lastMix = "2026-12-03"
	tracks[51].lastMix = "2026-12-08"
	tracks[52].daysSincePlay = 13.99
	tracks[53].lastMix = date
	tracks[54].blocked = true
	for n := 0; n <= 3; n++ {
		ids, _ := generateFamiliar(t, tracks[n:], "user", date, 2)
		if len(ids) != 50 {
			t.Fatalf("放宽后仅 %d 首", len(ids))
		}
		for i := 50; i < 55; i++ {
			if got, want := slices.Contains(ids, tracks[i].ID), i < 50+n; got != want {
				t.Errorf("移除 %d 首时，补入 %s = %v", n, tracks[i].ID, got)
			}
		}
	}
}

func TestDailyMixDiversity(t *testing.T) {
	tracks := familiarCandidates(22)
	for i := range tracks {
		tracks[i].Artist = fmt.Sprint(i / 3)
		tracks[i].Album = fmt.Sprint(i % 5)
	}
	tracks[1].Title = tracks[0].Title
	ids, _ := generateFamiliar(t, tracks, "u", "2026-12-09", 1)
	if len(ids) != 10 {
		t.Fatalf("专辑配额下应有 10 首，得到 %v", ids)
	}
	artists, albums, titles := map[string]int{}, map[string]int{}, map[[2]string]bool{}
	previous := ""
	for _, id := range ids {
		at := slices.IndexFunc(tracks, func(c *candidate) bool { return c.ID == id })
		c := tracks[at]
		artists[c.Artist]++
		albums[c.Album]++
		key := [2]string{c.Artist, c.Title}
		if artists[c.Artist] > 2 || albums[c.Album] > 2 || titles[key] || c.Artist == previous {
			t.Fatalf("艺人、专辑、同名或邻接冲突：%v", ids)
		}
		titles[key] = true
		previous = c.Artist
	}
}

func TestFreshCenterQuotas(t *testing.T) {
	tracks := familiarCandidates(100)
	ranked := make([][]similar.Ranked, 2)
	for i := range tracks {
		ranked[i/50] = append(ranked[i/50], similar.Ranked{At: int32(i), Score: float64(51 - i%50)})
	}
	s := newSelection()
	pools := make([]*freshPool, len(ranked))
	for i := range pools {
		pools[i] = &freshPool{ranking: similar.NewRanking(ranked[i]), track: func(at int32) similar.TrackIdentity { return tracks[at].TrackIdentity }}
		pools[i].measure(s)
	}
	fillFresh(pools, []center{{weight: 3}, {weight: 1}}, 20, s, rand.New(rand.NewPCG(1, 2)))
	counts := [2]int{}
	for _, c := range s.fresh {
		i := slices.IndexFunc(tracks, func(t *candidate) bool { return t.ID == c.ID })
		counts[i/50]++
		if i < 50 && i >= 45 || i >= 65 {
			t.Errorf("抽到了名额三倍之外的曲目 %d", i)
		}
	}
	if counts != [2]int{15, 5} {
		t.Fatalf("中心 3:1 的分配为 %v", counts)
	}
}
