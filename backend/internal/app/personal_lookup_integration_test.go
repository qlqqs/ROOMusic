package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLPersonalLookupPreservesRequestedOrder(t *testing.T) {
	f := newPersonalFixture(t, 1)
	ctx, user := t.Context(), f.user.id
	track, group := f.tracks[0], f.groups[0]
	source, canonical, unrated := uuid.New(), uuid.New(), uuid.New()
	unknownTrack, unknownGroup, unknownArtist := uuid.New(), uuid.New(), uuid.New()
	mustExec(t, f.app, `INSERT INTO artists(id,initial_name) VALUES($1,'旧艺人'),($2,'目标艺人'),($3,'未收藏艺人')`, source, canonical, unrated)
	mustExec(t, f.app, `INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`, source, canonical)
	mustExec(t, f.app, `UPDATE catalog_projection_state SET status='ready',manifest_sealed=true,published_generation=target_generation,
		published_textnorm_version=textnorm_version,published_search_projection_version=search_projection_version WHERE capability='artists'`)

	service := personal.NewService(f.app.database)
	seed := func(kind, id string, rating int) (personal.FavoriteResult, *int) {
		t.Helper()
		favorite, err := service.SetFavorite(ctx, user, kind, id, true)
		if err != nil {
			t.Fatalf("收藏 %s %s：%v", kind, id, err)
		}
		if _, err := service.SetRating(ctx, user, kind, id, rating); err != nil {
			t.Fatalf("评分 %s %s：%v", kind, id, err)
		}
		return favorite, &rating
	}
	trackFavorite, trackRating := seed("track", track, 4)
	groupFavorite, groupRating := seed("album", group, 5)
	artistFavorite, artistRating := seed("artist", canonical, 3)

	tracks := []string{unknownTrack, track, strings.ToUpper(track)}
	groups := []string{group, unknownGroup, group}
	artists := []string{source, unknownArtist, canonical, strings.ToUpper(source), unrated, unknownArtist}
	wantFavorites := personal.FavoriteLookup{
		Revision: artistFavorite.Revision,
		Tracks: []personal.FavoriteTrackStatus{
			{TrackID: unknownTrack},
			{TrackID: track, Favorited: true, CreatedAt: trackFavorite.CreatedAt},
		},
		Albums: []personal.FavoriteAlbumStatus{
			{GroupID: group, Favorited: true, CreatedAt: groupFavorite.CreatedAt},
			{GroupID: unknownGroup},
		},
		Artists: []personal.FavoriteArtistStatus{
			{ArtistID: source, ResolvedArtistID: &canonical, Favorited: true, CreatedAt: artistFavorite.CreatedAt},
			{ArtistID: unknownArtist},
			{ArtistID: canonical, ResolvedArtistID: &canonical, Favorited: true, CreatedAt: artistFavorite.CreatedAt},
			{ArtistID: unrated, ResolvedArtistID: &unrated},
		},
	}
	wantRatings := personal.RatingLookup{
		Tracks: []personal.TrackRating{{TrackID: unknownTrack}, {TrackID: track, Rating: trackRating}},
		Albums: []personal.AlbumRating{{GroupID: group, Rating: groupRating}, {GroupID: unknownGroup}},
		Artists: []personal.ArtistRating{
			{ArtistID: source, ResolvedArtistID: &canonical, Rating: artistRating},
			{ArtistID: unknownArtist},
			{ArtistID: canonical, ResolvedArtistID: &canonical, Rating: artistRating},
			{ArtistID: unrated, ResolvedArtistID: &unrated},
		},
	}
	gotRatings, gotFavorites, err := service.LookupBrowseState(ctx, user, tracks, groups, artists)
	if err != nil || !reflect.DeepEqual(gotFavorites, wantFavorites) || !reflect.DeepEqual(gotRatings, wantRatings) {
		t.Fatalf("LookupBrowseState 返回收藏 %+v、评分 %+v、错误 %v，期望收藏 %+v、评分 %+v", gotFavorites, gotRatings, err, wantFavorites, wantRatings)
	}
	gotFavorites, err = service.LookupFavorites(ctx, user, tracks, groups, artists)
	if err != nil || !reflect.DeepEqual(gotFavorites, wantFavorites) {
		t.Fatalf("LookupFavorites 返回 %+v，错误 %v，期望 %+v", gotFavorites, err, wantFavorites)
	}
	gotRatings, err = service.LookupRatings(ctx, user, tracks, groups, artists)
	if err != nil || !reflect.DeepEqual(gotRatings, wantRatings) {
		t.Fatalf("LookupRatings 返回 %+v，错误 %v，期望 %+v", gotRatings, err, wantRatings)
	}
}
