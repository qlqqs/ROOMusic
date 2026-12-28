package catalog

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// CatalogStats 是概览页展示的资料库规模；艺人整理尚未就绪时艺人计数为 nil。
type CatalogStats struct {
	Albums    int64  `json:"albums"`
	Tracks    int64  `json:"tracks"`
	Artists   *int64 `json:"artists"`
	Composers *int64 `json:"composers"`
}

// VisibleReleaseGroupIDsSQL 返回各个可见发行所属的组，用于集合成员判断。
const VisibleReleaseGroupIDsSQL = "SELECT releases.group_id FROM releases WHERE " + releasesql.ReleaseVisiblePredicate

// CatalogStats 从缓存取资料库规模，写入期间可能落后。可能等待后台重建，调用方不能占着数据库连接。
func (s *Store) CatalogStats(ctx context.Context) (CatalogStats, error) {
	latest, err := s.ArtistIndexRevision(ctx)
	if err != nil {
		return CatalogStats{}, fmt.Errorf("%w: catalog stats revision: %w", ErrQuery, err)
	}
	stats, _, err := s.browse.stats.Get(ctx, s.browse.lifecycle, latest, s.buildCatalogStats)
	return stats, err
}

func (s *Store) buildCatalogStats(ctx context.Context) (CatalogStats, int64, error) {
	var revision int64
	stats, err := browseRead(ctx, s, func(snapshot *Store) (CatalogStats, error) {
		var err error
		if revision, err = snapshot.ArtistIndexRevision(ctx); err != nil {
			return CatalogStats{}, err
		}
		return readCatalogStats(ctx, snapshot.database)
	})
	return stats, revision, err
}

// ReadCatalogStats 现算资料库规模，不经过缓存。
func ReadCatalogStats(ctx context.Context, database ReadTransactionBeginner) (CatalogStats, error) {
	return readWithLocalJITOff(ctx, database, func(tx *sql.Tx) (CatalogStats, error) { return readCatalogStats(ctx, tx) })
}

// readCatalogStats 在调用方的快照中按在场曲目计算专辑数、曲目数和已发布艺人的参与数。
func readCatalogStats(ctx context.Context, database Queryer) (CatalogStats, error) {
	ready, err := artistgraph.Ready(ctx, database)
	if err != nil {
		return CatalogStats{}, fmt.Errorf("%w: artist readiness: %w", ErrQuery, err)
	}
	var stats CatalogStats
	err = database.QueryRowContext(ctx, `WITH present AS MATERIALIZED (
		SELECT t.id,m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'
	), visible_releases AS MATERIALIZED (
		SELECT release_id,count(*) AS tracks FROM present GROUP BY release_id
	), library AS (
		SELECT count(DISTINCT r.group_id) AS albums,coalesce(sum(v.tracks),0) AS tracks
		FROM visible_releases v JOIN releases r ON r.id=v.release_id
	), visible_credits AS (
		SELECT e.artist_id,e.role FROM artist_effective_credits e JOIN present p ON p.id=e.track_id
		UNION ALL
		SELECT e.artist_id,e.role FROM artist_effective_credits e JOIN visible_releases v ON v.release_id=e.release_id
	), artist_counts AS (
		SELECT count(DISTINCT c.artist_id) AS artists,count(DISTINCT c.artist_id) FILTER (WHERE c.role='composer') AS composers
		FROM visible_credits c JOIN artist_profiles p ON p.artist_id=c.artist_id
		LEFT JOIN artist_overrides o ON o.artist_id=c.artist_id WHERE o.redirect_artist_id IS NULL
	)
	SELECT l.albums,l.tracks,a.artists,a.composers FROM library l
	LEFT JOIN (SELECT artists,composers FROM artist_counts WHERE $1::boolean) a ON TRUE`, ready).
		Scan(&stats.Albums, &stats.Tracks, &stats.Artists, &stats.Composers)
	if err != nil {
		return CatalogStats{}, fmt.Errorf("count catalog stats: %w", err)
	}
	return stats, nil
}

// PresentTrackCount 从缓存取在场曲目数，写入期间可能落后。可能等待后台重建，调用方不能占着数据库连接。
func (s *Store) PresentTrackCount(ctx context.Context) (int64, error) {
	latest, err := s.catalogRevision(ctx)
	if err != nil {
		return 0, fmt.Errorf("%w: catalog revision: %w", ErrQuery, err)
	}
	count, _, err := s.browse.presentTracks.Get(ctx, s.browse.lifecycle, latest, s.countPresentTracks)
	return count, err
}

// 修订号与计数在同一条语句里读出，属于同一个快照。
func (s *Store) countPresentTracks(ctx context.Context) (count, revision int64, err error) {
	err = s.database.QueryRowContext(ctx, `SELECT (SELECT catalog FROM catalog_read_versions WHERE id),count(*) FROM tracks WHERE source_status='present'`).Scan(&revision, &count)
	if err != nil {
		err = fmt.Errorf("%w: count present tracks: %w", ErrQuery, err)
	}
	return count, revision, err
}

// LibraryCounts 返回当前可见的曲目与发行数，同一张专辑的不同发行分别计数。
func (s *Store) LibraryCounts(ctx context.Context) (tracks, releases int, err error) {
	err = s.database.QueryRowContext(ctx, `SELECT
        (SELECT count(*) FROM tracks WHERE source_status='present'),
        (SELECT count(*) FROM (`+VisibleReleaseIDsSQL+`) visible)`).Scan(&tracks, &releases)
	return
}
