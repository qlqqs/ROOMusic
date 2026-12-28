package httpapi

import (
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/personal"
)

// 修改时间只随本人可见的内容推进；不含个人状态的摘要按索引修订号共用，同一份索引只算一次。
func TestIndexVersionsModified(t *testing.T) {
	index := func(revision int64, names ...string) catalog.BrowseArtistIndex {
		result := catalog.BrowseArtistIndex{Revision: revision}
		for _, name := range names {
			result.Artists = append(result.Artists, catalog.BrowseArtist{ArtistSummary: catalog.ArtistSummary{ID: name, Name: name, InitialGroup: name[:1]}})
		}
		return result
	}
	var versions indexVersions
	read := func(user string, index catalog.BrowseArtistIndex, states map[string]personal.ArtistState) int64 {
		t.Helper()
		at, err := versions.modified(user, index, states)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	rating, higher, starred := 3, 4, time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	first := read("甲", index(1, "Atlas", "Beacon"), nil)
	if first <= 0 {
		t.Fatalf("首次修改时间 %d", first)
	}
	if at := read("甲", index(2, "Atlas", "Beacon"), nil); at != first {
		t.Errorf("内容未变时推进到 %d，期望 %d", at, first)
	}
	if got := versions.members["甲"].revision; got != 2 {
		t.Errorf("内容未变时记下修订号 %d，期望 2", got)
	}
	renamed := read("甲", index(3, "Atlas", "Cedar"), nil)
	if renamed <= first {
		t.Errorf("艺人变化后仍为 %d", renamed)
	}
	last := renamed
	for name, state := range map[string]personal.ArtistState{
		"评分": {Rating: &rating}, "改评分": {Rating: &higher}, "收藏": {Rating: &rating, FavoritedAt: &starred},
	} {
		at := read("甲", index(3, "Atlas", "Cedar"), map[string]personal.ArtistState{"Cedar": state})
		if at <= last {
			t.Errorf("%s后仍为 %d", name, at)
		}
		last = at
	}
	// 索引里没有的艺人，本人看不到，不推进修改时间。
	same := map[string]personal.ArtistState{"Atlas": {Rating: &rating}}
	last = read("甲", index(3, "Atlas", "Cedar"), same)
	same["Hidden"] = personal.ArtistState{Rating: &higher}
	if at := read("甲", index(3, "Atlas", "Cedar"), same); at != last {
		t.Errorf("不可见艺人的状态把修改时间推进到 %d，期望 %d", at, last)
	}
	// 另一位成员的状态独立计算。
	read("乙", index(3, "Atlas", "Cedar"), nil)
	if at := read("甲", index(3, "Atlas", "Cedar"), same); at != last {
		t.Errorf("另一位成员读取后变为 %d，期望 %d", at, last)
	}

	before, err := versions.digestCatalog(index(3))
	if err != nil {
		t.Fatal(err)
	}
	again, err := versions.digestCatalog(index(3, "Atlas", "Cedar"))
	if err != nil || again != before {
		t.Errorf("同一修订号重算了摘要，错误 %v", err)
	}
	if other, err := versions.digestCatalog(index(4, "Atlas")); err != nil || other == before {
		t.Errorf("新修订号沿用了旧摘要，错误 %v", err)
	}
}
