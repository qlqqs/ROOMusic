package personal

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

// FavoriteCollection 是同一快照里的本人全部收藏，各栏次序与分页列表相同。
// Ratings、Favorites 是这些条目的本人状态；Favorites 不读集合版本，Revision 恒为 0。
type FavoriteCollection struct {
	Artists   []catalog.BrowseArtist
	Albums    []catalog.BrowseAlbum
	Tracks    []catalog.BrowseTrack
	Ratings   RatingLookup
	Favorites FavoriteLookup
}

// FavoriteCollection 在一个只读快照里读出三种收藏，目录摘要每批至多一千条。
// 不可用的专辑只有保存的名称与收藏时间，已缺失的曲目只有安全摘要。
func (s *Service) FavoriteCollection(ctx context.Context, userID string) (FavoriteCollection, error) {
	tx, err := s.readTx(ctx)
	if err != nil {
		return FavoriteCollection{}, fmt.Errorf("begin favorite collection: %w", err)
	}
	defer tx.Rollback()
	var result FavoriteCollection
	artistIDs, err := s.collectFavoriteArtists(ctx, tx, userID, &result)
	if err != nil {
		return FavoriteCollection{}, err
	}
	source := s.catalogFor(tx)
	groupIDs, err := collectFavoriteAlbums(ctx, tx, source, userID, &result)
	if err != nil {
		return FavoriteCollection{}, err
	}
	trackIDs, err := collectFavoriteTracks(ctx, tx, source, userID, &result)
	if err != nil {
		return FavoriteCollection{}, err
	}
	// 收藏按解析后的艺人列出，锚点就是它自己。
	resolved := make(map[string]string, len(artistIDs))
	for _, id := range artistIDs {
		resolved[id] = id
	}
	result.Ratings, err = lookupRatings(ctx, tx, userID, trackIDs, groupIDs, artistIDs, resolved)
	if err != nil {
		return FavoriteCollection{}, fmt.Errorf("read favorite ratings: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return FavoriteCollection{}, fmt.Errorf("finish favorite collection: %w", err)
	}
	return result, nil
}

func (s *Service) collectFavoriteArtists(ctx context.Context, tx *sql.Tx, userID string, result *FavoriteCollection) ([]string, error) {
	source := s.artistCatalogFor(tx)
	// 即使收藏为空，也不能将整理中的目录伪装成空列表。
	if _, err := source.ResolveArtists(ctx, nil); err != nil {
		return nil, artistCatalogError(err, false)
	}
	refs, err := readFavoriteTrackRefs(ctx, tx, favoriteArtistRefsSQL, userID)
	if err != nil {
		return nil, err
	}
	items, err := projectFavoriteArtists(ctx, source, refs)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.Artist.ID
		result.Artists = append(result.Artists, catalog.BrowseArtist{ArtistSummary: item.Artist})
		result.Favorites.Artists = append(result.Favorites.Artists, FavoriteArtistStatus{
			ArtistID: item.Artist.ID, ResolvedArtistID: &item.Artist.ID, Favorited: true, CreatedAt: &item.CreatedAt})
	}
	return ids, nil
}

func collectFavoriteAlbums(ctx context.Context, tx *sql.Tx, source Catalog, userID string, result *FavoriteCollection) ([]string, error) {
	refs, err := readFavoriteAlbumRefs(ctx, tx, favoriteAlbumRefsSQL, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(refs))
	for i, ref := range refs {
		ids[i] = ref.id
	}
	loaded, err := source.LoadBrowseAlbums(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("project favorite albums: %w", err)
	}
	available := make(map[string]catalog.BrowseAlbum, len(loaded))
	for _, album := range loaded {
		available[album.ID] = album
	}
	for _, ref := range refs {
		created := ref.created.UTC()
		album, ok := available[ref.id]
		if !ok {
			saved, err := personalAlbum(catalog.PersonalReleaseGroupSummary{GroupID: ref.id}, ref.title, ref.artist)
			if err != nil {
				return nil, err
			}
			album = catalog.BrowseAlbum{ID: ref.id, AddedAt: created,
				Representative: catalog.ReleaseSummary{AlbumTitle: saved.Title, Title: saved.Title, Artist: saved.Artist}}
		}
		result.Albums = append(result.Albums, album)
		result.Favorites.Albums = append(result.Favorites.Albums, FavoriteAlbumStatus{GroupID: ref.id, Favorited: true, CreatedAt: &created})
	}
	return ids, nil
}

func collectFavoriteTracks(ctx context.Context, tx *sql.Tx, source Catalog, userID string, result *FavoriteCollection) ([]string, error) {
	refs, err := readFavoriteTrackRefs(ctx, tx, favoriteTrackRefsSQL, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(refs))
	for i, ref := range refs {
		ids[i] = ref.id
		created := ref.created.UTC()
		result.Favorites.Tracks = append(result.Favorites.Tracks, FavoriteTrackStatus{TrackID: ref.id, Favorited: true, CreatedAt: &created})
	}
	result.Tracks, err = LoadBrowseTracks(ctx, source, ids)
	return ids, err
}

// LoadBrowseTracks 按输入次序读取收藏与歌单引用的曲目，在同一快照内完成；已缺失的只保留安全摘要，不带文件信息。
func LoadBrowseTracks(ctx context.Context, source interface {
	LoadPersonalSyncTracks(context.Context, []string) ([]catalog.BrowseTrack, error)
}, ids []string) ([]catalog.BrowseTrack, error) {
	tracks, err := source.LoadPersonalSyncTracks(ctx, ids)
	if err != nil {
		return nil, err
	}
	if len(tracks) != len(ids) {
		return nil, catalog.ErrTrackNotFound
	}
	for i, track := range tracks {
		if !track.Present {
			tracks[i] = catalog.BrowseTrack{TrackSummary: track.TrackSummary}
		}
	}
	return tracks, nil
}
