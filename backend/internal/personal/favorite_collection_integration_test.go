package personal

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

// 艺人投影重建中，整份读取与分页列表返回同一个错误，即使没有收藏艺人。
func TestPostgreSQLFavoriteCollectionReportsPreparingArtists(t *testing.T) {
	f := newPersonalFixture(t)
	ctx := t.Context()
	user := f.user(t)
	_, pageErr := f.service.FavoriteArtists(ctx, user, Page{Number: 1, Size: 100})
	_, err := f.service.FavoriteCollection(ctx, user)
	if !errors.Is(pageErr, ErrArtistCatalogPreparing) || !errors.Is(err, ErrArtistCatalogPreparing) || err.Error() != pageErr.Error() {
		t.Fatalf("整份读取返回 %v，分页列表返回 %v", err, pageErr)
	}
	f.artistsReady(t)
	empty, err := f.service.FavoriteCollection(ctx, user)
	if err != nil || len(empty.Artists)+len(empty.Albums)+len(empty.Tracks) != 0 {
		t.Fatalf("空收藏：%+v，%v", empty, err)
	}
}

type mutatingCatalog struct {
	Catalog
	afterAlbums func()
}

func (c mutatingCatalog) LoadBrowseAlbums(ctx context.Context, ids []string) ([]catalog.BrowseAlbum, error) {
	albums, err := c.Catalog.LoadBrowseAlbums(ctx, ids)
	c.afterAlbums()
	return albums, err
}

// 读完专辑后别的连接改了收藏和曲目状态，后读的曲目仍属于同一个快照。
func TestPostgreSQLFavoriteCollectionKeepsOneSnapshot(t *testing.T) {
	f := newPersonalFixture(t)
	f.artistsReady(t)
	ctx := t.Context()
	user := f.user(t)
	release := f.release(t, "快照")
	kept, removed := f.track(t, release, "保留", 10), f.track(t, release, "移除", 20)
	for i, id := range []string{kept, removed} {
		f.exec(t, `INSERT INTO favorite_tracks(user_id,track_id,created_at) VALUES($1,$2,$3)`, user, id, time.Date(2026, 11, 2-i, 0, 0, 0, 0, time.UTC))
	}
	service := NewService(f.database)
	service.catalogFor = func(tx *sql.Tx) Catalog {
		return mutatingCatalog{catalog.NewStore(tx), func() {
			f.exec(t, `DELETE FROM favorite_tracks WHERE user_id=$1 AND track_id=$2`, user, removed)
			f.setStatus(t, kept, "missing")
		}}
	}
	got, err := service.FavoriteCollection(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, track := range got.Tracks {
		if !track.Present {
			t.Errorf("读到了快照之后的曲目状态：%+v", track)
		}
		ids = append(ids, track.TrackID)
	}
	if !reflect.DeepEqual(ids, []string{kept, removed}) || len(got.Favorites.Tracks) != 2 {
		t.Fatalf("收藏曲目为 %v，期望 %v", ids, []string{kept, removed})
	}
}
