package catalog

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

type BrowsePage struct{ Limit, Offset int }

type BrowseAlbumParams struct {
	BrowsePage
	Sort             BrowseAlbumSort
	Genre            string
	FromYear, ToYear *int
	Seed             int64
}

type BrowseAlbumSort string

const (
	BrowseAlbumSortTitle  BrowseAlbumSort = "title"
	BrowseAlbumSortNewest BrowseAlbumSort = "added_at_desc"
	BrowseAlbumSortRandom BrowseAlbumSort = "random"
	BrowseAlbumSortYear   BrowseAlbumSort = "year"
	BrowseAlbumSortGenre  BrowseAlbumSort = "genre"
	BrowseAlbumSortArtist BrowseAlbumSort = "artist"
)

type BrowseAlbum struct {
	ID             string
	AddedAt        time.Time
	Representative ReleaseSummary
	Genres         []string
	Duration       float64
	MusicBrainzID  string
}

// 默认版本的筛选先于年份、流派和分页，避免其它版本的标签改变一张专辑的归属。
const browseReleases = browseRepresentativeSelect + browseRepresentativeOrder
const artistBrowseReleases = browseRepresentativeSelect + ` AND releases.group_id IN (SELECT group_id FROM artist_participation WHERE present)` + browseRepresentativeOrder
const browseRepresentativeSelect = `representatives AS (
 SELECT DISTINCT ON (releases.group_id) releases.id,releases.group_id,` + releasesql.AlbumTitleProjection + ` AS title,
 COALESCE(NULLIF(releases.album_artist,''),releases.artist) AS artist,releases.genres,NULLIF(releases.year,0) AS year,
 min(releases.created_at) OVER (PARTITION BY releases.group_id) AS added_at
 FROM ` + releasesql.ReleaseSource + ` WHERE ` + releasesql.ReleaseVisiblePredicate
const browseRepresentativeOrder = ` ORDER BY releases.group_id,` + releasesql.ReleaseGroupMemberOrder + `)`

func browseRead[T any](ctx context.Context, s *Store, read func(*Store) (T, error)) (T, error) {
	return ReadSnapshot(ctx, s, func(q Queryer) (T, error) {
		snapshot := NewStore(q)
		snapshot.browseCache = s.browseCache
		return read(snapshot)
	})
}

func (s *Store) ListBrowseAlbums(ctx context.Context, p BrowseAlbumParams) ([]BrowseAlbum, error) {
	return browseRead(ctx, s, func(snapshot *Store) ([]BrowseAlbum, error) {
		ids, err := snapshot.browseAlbumIDs(ctx, p)
		if err != nil {
			return nil, err
		}
		return snapshot.browseAlbums(ctx, ids)
	})
}

func (s *Store) browseAlbumIDs(ctx context.Context, p BrowseAlbumParams) ([]string, error) {
	library, err := s.browseLibrary(ctx)
	if err != nil {
		return nil, err
	}
	return library.albumPage(p)
}

// LoadBrowseAlbums 依输入顺序批量返回可见专辑；同一快照内补齐时长、流派和外部标识。
func (s *Store) LoadBrowseAlbums(ctx context.Context, ids []string) ([]BrowseAlbum, error) {
	return browseRead(ctx, s, func(snapshot *Store) ([]BrowseAlbum, error) { return snapshot.browseAlbums(ctx, ids) })
}

func (s *Store) browseAlbums(ctx context.Context, ids []string) ([]BrowseAlbum, error) {
	result := make([]BrowseAlbum, 0, len(ids))
	for len(ids) > 0 {
		n := min(len(ids), maxPersonalGroupIDs)
		items, err := s.browseAlbumBatch(ctx, ids[:n])
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
		ids = ids[n:]
	}
	return result, nil
}

func (s *Store) browseAlbumBatch(ctx context.Context, ids []string) ([]BrowseAlbum, error) {
	groups, err := s.LoadReleaseGroupSummaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	releases := make([]string, 0, len(groups))
	for _, g := range groups {
		if g.Available {
			releases = append(releases, g.Representative.ID)
		}
	}
	rows, err := s.database.QueryContext(ctx, `SELECT r.group_id::text,to_json(r.genres),
 (SELECT min(releases.created_at) FROM releases WHERE releases.group_id=r.group_id AND `+releasesql.ReleaseVisiblePredicate+`),
 COALESCE((SELECT sum(d.duration_seconds) FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN track_display_durations d ON d.track_id=t.id WHERE m.release_id=r.id AND t.source_status='present'),0),
 COALESCE(release_link.external_id,group_link.external_id,'')
 FROM release_effective r LEFT JOIN external_links release_link ON release_link.source='musicbrainz'
 AND release_link.object_type='release' AND release_link.object_id=r.id
 LEFT JOIN external_links group_link ON group_link.source='musicbrainz' AND group_link.object_type='release_group' AND group_link.object_id=r.group_id
 WHERE r.id=ANY($1::uuid[])`, releases)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	albums := make(map[string]BrowseAlbum, len(groups))
	for rows.Next() {
		var a BrowseAlbum
		var genres []byte
		if err := rows.Scan(&a.ID, &genres, &a.AddedAt, &a.Duration, &a.MusicBrainzID); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(genres, &a.Genres); err != nil {
			return nil, err
		}
		a.Representative = *groups[a.ID].Representative
		albums[a.ID] = a
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result := make([]BrowseAlbum, 0, len(ids))
	for _, id := range ids {
		if a, ok := albums[strings.ToLower(id)]; ok {
			result = append(result, a)
		}
	}
	return result, nil
}

type GenreCount struct {
	Name                  string
	AlbumCount, SongCount int64
}

func (s *Store) ListGenres(ctx context.Context) ([]GenreCount, error) {
	return browseRead(ctx, s, func(snapshot *Store) ([]GenreCount, error) {
		library, err := snapshot.browseLibrary(ctx)
		if err != nil {
			return nil, err
		}
		return slices.Clone(library.genres), nil
	})
}

// AlbumNotes 依次按语言、代表版本顺序和介绍等级选取。
func (s *Store) AlbumNotes(ctx context.Context, groupID string) (string, error) {
	var notes string
	err := s.database.QueryRowContext(ctx, `SELECT COALESCE((SELECT m.text FROM `+releasesql.ReleaseSource+`
 JOIN (`+ReleaseDescriptionRowsSQL+`) m ON m.release_id=releases.id
 WHERE releases.group_id=$1 AND `+releasesql.ReleaseVisiblePredicate+`
 ORDER BY (m.lang=$2) DESC,`+releasesql.ReleaseGroupMemberOrder+`,`+MediaRankSQL+` DESC LIMIT 1),'')`, groupID, descriptionLanguage(ctx)).Scan(&notes)
	return notes, err
}
