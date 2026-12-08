package ingest

import (
	"context"
	"database/sql"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
)

// RemovedRootCatalog 提供收据计数和提交后需要检查的受管封面键。
type RemovedRootCatalog struct {
	TrackCount, ReleaseCount int64
	ArtworkKeys              []string
}

// RemoveRootCatalog 在调用方的移除事务内清理曲库及引用，调用方已取得扫描协调锁和目录行锁。
func RemoveRootCatalog(ctx context.Context, tx *sql.Tx, rootID string, clearQueueEntries func([]string) error) (RemovedRootCatalog, error) {
	var removed RemovedRootCatalog
	if err := LockProjectionWrites(ctx, tx); err != nil {
		return removed, err
	}
	if err := collectRootRemoval(ctx, tx, rootID); err != nil {
		return removed, err
	}
	// 发行/曲目的署名与封面会级联消失，先保留刷新艺人和清理受管缓存需要的键。
	artists, err := removalStrings(ctx, tx, `SELECT artist_id FROM artist_effective_credits WHERE release_id IN (SELECT id FROM removed_releases)
		UNION SELECT artist_id FROM artist_effective_credits WHERE track_id IN (SELECT id FROM removed_tracks)`)
	if err != nil {
		return removed, err
	}
	removed.ArtworkKeys, err = removalStrings(ctx, tx, `SELECT storage_key FROM release_artworks WHERE release_id IN (SELECT id FROM removed_releases)
		UNION SELECT storage_key FROM release_external_artworks WHERE release_id IN (SELECT id FROM removed_releases)
		UNION SELECT value->>'ref' FROM release_corrections WHERE field='artwork' AND value->>'ref' IS NOT NULL AND release_id IN (SELECT id FROM removed_releases)
		UNION SELECT value->>'ref' FROM track_corrections WHERE field='artwork' AND value->>'ref' IS NOT NULL AND track_id IN (SELECT id FROM removed_tracks)`)
	if err != nil {
		return removed, err
	}
	trackIDs, err := removalStrings(ctx, tx, `SELECT id FROM removed_tracks`)
	if err != nil {
		return removed, err
	}
	removed.TrackCount = int64(len(trackIDs))
	if err := clearRootReferences(ctx, tx, rootID); err != nil {
		return removed, err
	}
	if err := clearQueueEntries(trackIDs); err != nil {
		return removed, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tracks WHERE id IN (SELECT id FROM removed_tracks)`); err != nil {
		return removed, err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM releases WHERE id IN (SELECT id FROM removed_releases)`)
	if err != nil {
		return removed, err
	}
	if removed.ReleaseCount, err = result.RowsAffected(); err != nil {
		return removed, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM release_groups WHERE id IN (SELECT id FROM removed_groups)`); err != nil {
		return removed, err
	}
	survivors, err := removalStrings(ctx, tx, `SELECT r.id FROM removal_affected_releases a JOIN releases r USING(id) ORDER BY r.id`)
	if err != nil {
		return removed, err
	}
	if err := projections.Refresh(ctx, tx, projections.Changes{Releases: survivors, ArtistReleases: survivors, SearchReleases: survivors}); err != nil {
		return removed, err
	}
	return removed, artistgraph.RefreshProfiles(ctx, tx, artists)
}

func collectRootRemoval(ctx context.Context, tx *sql.Tx, rootID string) error {
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE removed_tracks ON COMMIT DROP AS
		SELECT t.id,coalesce(m.origin_release_id,m.release_id) AS owner_id
		FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_root_id=$1`, rootID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE removed_releases ON COMMIT DROP AS
		SELECT id FROM releases WHERE source_root_id=$1
		UNION SELECT DISTINCT x.owner_id FROM removed_tracks x WHERE NOT EXISTS (
			SELECT FROM media m JOIN tracks t ON t.medium_id=m.id
			WHERE coalesce(m.origin_release_id,m.release_id)=x.owner_id AND t.source_root_id IS DISTINCT FROM $1)`, rootID); err != nil {
		return err
	}
	// 展示发行可能有并入的碟。原发行才是这些碟的归属，解除合并后仍应保护它的曲目。
	var foreignTracks bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM media m JOIN tracks t ON t.medium_id=m.id
		WHERE coalesce(m.origin_release_id,m.release_id) IN (SELECT id FROM removed_releases)
		AND t.source_root_id IS DISTINCT FROM $1)`, rootID).Scan(&foreignTracks)
	if err != nil {
		return err
	}
	if foreignTracks {
		return errors.New("待移除目录的发行含其他目录的曲目")
	}
	for _, q := range []string{
		`CREATE TEMP TABLE removal_merges ON COMMIT DROP AS SELECT source_release_id,target_release_id FROM release_merges
		 WHERE source_release_id IN (SELECT id FROM removed_releases) OR target_release_id IN (SELECT id FROM removed_releases)`,
		`CREATE TEMP TABLE removal_affected_releases ON COMMIT DROP AS SELECT r.id FROM releases r WHERE r.group_id IN (
			SELECT group_id FROM releases WHERE id IN (
				SELECT id FROM removed_releases UNION SELECT owner_id FROM removed_tracks
				UNION SELECT m.release_id FROM removed_tracks x JOIN tracks t USING(id) JOIN media m ON m.id=t.medium_id
				UNION SELECT source_release_id FROM removal_merges UNION SELECT target_release_id FROM removal_merges))`,
		`SELECT id FROM releases WHERE id IN (SELECT id FROM removal_affected_releases) ORDER BY id FOR UPDATE`,
		`SELECT id FROM release_groups WHERE id IN (SELECT group_id FROM releases WHERE id IN (SELECT id FROM removal_affected_releases)) ORDER BY id FOR UPDATE`,
		`SELECT id FROM personal_playlists WHERE id IN (
			SELECT playlist_id FROM personal_playlist_items WHERE track_id IN (SELECT id FROM removed_tracks)
			UNION SELECT playlist_id FROM personal_playlist_undo WHERE track_id IN (SELECT id FROM removed_tracks)
				OR previous_track_id IN (SELECT id FROM removed_tracks)) ORDER BY id FOR UPDATE`,
		`SELECT id FROM tracks WHERE id IN (SELECT id FROM removed_tracks) ORDER BY id FOR UPDATE`,
		`CREATE TEMP TABLE removed_groups ON COMMIT DROP AS SELECT DISTINCT r.group_id AS id FROM releases r
		 WHERE r.id IN (SELECT id FROM removed_releases) AND NOT EXISTS
		 (SELECT FROM releases sibling WHERE sibling.group_id=r.group_id AND sibling.id NOT IN (SELECT id FROM removed_releases))`,
		`UPDATE media SET release_id=origin_release_id,position=origin_position,origin_release_id=NULL,origin_position=NULL
		 WHERE origin_release_id IN (SELECT source_release_id FROM removal_merges)`,
		`DELETE FROM release_merges WHERE source_release_id IN (SELECT source_release_id FROM removal_merges)`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	targets, err := removalStrings(ctx, tx, `SELECT DISTINCT target_release_id FROM removal_merges WHERE target_release_id NOT IN (SELECT id FROM removed_releases)`)
	if err != nil {
		return err
	}
	for _, target := range targets {
		if err := LayoutMergedMedia(ctx, tx, target); err != nil {
			return err
		}
	}
	peers, err := removalStrings(ctx, tx, `SELECT source_release_id FROM removal_merges UNION SELECT target_release_id FROM removal_merges`)
	if err != nil {
		return err
	}
	return InvalidateDirectoryStates(ctx, tx, DirectoryStateScope{ReleaseIDs: peers})
}

func removalStrings(ctx context.Context, tx *sql.Tx, query string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
