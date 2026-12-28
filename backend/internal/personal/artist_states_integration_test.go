package personal

import (
	"testing"
	"time"
)

// 一次读出的全部状态与原来按 50 个一批的查询逐个对照：合并后的等价锚点、只有评分、只有收藏、什么都没有的艺人，
// 以及另一位用户的状态。
func TestPostgreSQLArtistStatesMatchLookup(t *testing.T) {
	f := newPersonalFixture(t)
	ctx := t.Context()
	user, other, empty := f.user(t), f.user(t), f.user(t)
	merged, target := f.artist(t, "并入"), f.artist(t, "保留")
	rated, starred, plain, private := f.artist(t, "只评分"), f.artist(t, "只收藏"), f.artist(t, "没有状态"), f.artist(t, "他人的")
	f.artistsReady(t)
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	rate := func(user, artist string, rating, hour int) {
		t.Helper()
		if _, err := f.service.SetRating(ctx, user, "artist", artist, rating); err != nil {
			t.Fatal(err)
		}
		f.exec(t, `UPDATE rating_artists SET rated_at=$3 WHERE user_id=$1 AND artist_id=$2`, user, artist, at.Add(time.Duration(hour)*time.Hour))
	}
	star := func(user, artist string, hour int) {
		t.Helper()
		if _, err := f.service.SetFavorite(ctx, user, "artist", artist, true); err != nil {
			t.Fatal(err)
		}
		f.exec(t, `UPDATE artist_favorites SET created_at=$3 WHERE user_id=$1 AND artist_id=$2`, user, artist, at.Add(time.Duration(hour)*time.Hour))
	}
	rate(user, target, 5, 0)
	rate(user, merged, 2, 1)
	rate(user, rated, 4, 2)
	star(user, target, 3)
	star(user, merged, 1)
	star(user, starred, 2)
	rate(other, target, 1, 9)
	star(other, private, 9)
	all := []string{merged, target, rated, starred, plain, private}

	check := func(name string) {
		t.Helper()
		for _, owner := range []string{user, other, empty} {
			states, err := f.service.ArtistStates(ctx, owner)
			if err != nil {
				t.Fatal(err)
			}
			ratings, favorites, err := f.service.LookupBrowseState(ctx, owner, nil, nil, all)
			if err != nil || len(ratings.Artists) != len(all) || len(favorites.Artists) != len(all) {
				t.Fatalf("%s：逐批查询 %+v %+v，%v", name, ratings, favorites, err)
			}
			known := map[string]bool{}
			for i, want := range ratings.Artists {
				favorite := favorites.Artists[i]
				if want.ResolvedArtistID == nil || favorite.ArtistID != want.ArtistID {
					t.Fatalf("%s：逐批查询的艺人对不齐 %+v %+v", name, want, favorite)
				}
				got := states[*want.ResolvedArtistID]
				if (got.Rating == nil) != (want.Rating == nil) || got.Rating != nil && *got.Rating != *want.Rating ||
					(got.FavoritedAt == nil) != (favorite.CreatedAt == nil) || got.FavoritedAt != nil && !got.FavoritedAt.Equal(*favorite.CreatedAt) {
					t.Errorf("%s：艺人 %s 得到 %+v，期望评分 %v、收藏 %v", name, want.ArtistID, got, want.Rating, favorite.CreatedAt)
				}
				if want.Rating != nil || favorite.CreatedAt != nil {
					known[*want.ResolvedArtistID] = true
				}
			}
			if len(states) != len(known) {
				t.Errorf("%s：读出 %d 位艺人的状态，期望 %d 位：%+v", name, len(states), len(known), states)
			}
		}
	}
	check("合并前")
	f.artistRoute(t, merged, target)
	check("合并后")
	states, err := f.service.ArtistStates(ctx, user)
	if state := states[target]; err != nil || state.Rating == nil || *state.Rating != 2 || state.FavoritedAt == nil || !state.FavoritedAt.Equal(at.Add(3*time.Hour)) {
		t.Fatalf("合并后应取最后一次评分和最新收藏：%+v，%v", state, err)
	}
}
