package curation

import (
	"context"
	"database/sql"
)

// 发行级署名也展开到曲目，介质恢复到原发行后仍可按同一首曲目的署名位置找到接收身份。
const redoTrackCredits = `SELECT e.track_id,e.role,e.position,e.artist_id FROM artist_effective_credits e WHERE e.track_id IS NOT NULL
 UNION ALL SELECT t.id,e.role,e.position,e.artist_id FROM artist_effective_credits e
 JOIN media m ON m.release_id=e.release_id JOIN tracks t ON t.medium_id=m.id`

// 每个有结构改动的批次独立保存前态，以便提交或取消后个人数据立即跟随当前结构。
func snapshotRedoPersonal(ctx context.Context, tx *sql.Tx) error {
	for _, query := range []string{
		`SELECT user_id FROM personal_favorite_state ORDER BY user_id FOR UPDATE`,
		`CREATE TEMP TABLE redo_album_members ON COMMIT DROP AS
 SELECT r.group_id prior,t.id track_id FROM releases r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id
 WHERE r.group_id IN (SELECT group_id FROM favorite_albums UNION SELECT group_id FROM rating_albums)`,
		`CREATE TEMP TABLE redo_artist_members ON COMMIT DROP AS SELECT c.* FROM (` + redoTrackCredits + `) c
 WHERE c.artist_id IN (SELECT resolved_artist_id FROM artist_favorites UNION SELECT resolved_artist_id FROM rating_artists)`,
		`CREATE TEMP TABLE redo_album_favorites ON COMMIT DROP AS SELECT f.* FROM favorite_albums f WHERE EXISTS(SELECT FROM redo_album_members m WHERE m.prior=f.group_id)`,
		`CREATE TEMP TABLE redo_album_ratings ON COMMIT DROP AS SELECT r.* FROM rating_albums r WHERE EXISTS(SELECT FROM redo_album_members m WHERE m.prior=r.group_id)`,
		`CREATE TEMP TABLE redo_artist_favorites ON COMMIT DROP AS SELECT f.* FROM artist_favorites f WHERE EXISTS(SELECT FROM redo_artist_members m WHERE m.artist_id=f.resolved_artist_id)`,
		`CREATE TEMP TABLE redo_artist_ratings ON COMMIT DROP AS SELECT r.* FROM rating_artists r WHERE EXISTS(SELECT FROM redo_artist_members m WHERE m.artist_id=r.resolved_artist_id)`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

func restoreRedoPersonal(ctx context.Context, tx *sql.Tx) error {
	for _, query := range []string{
		`CREATE TEMP TABLE redo_album_dest ON COMMIT DROP AS SELECT DISTINCT a.prior,r.group_id dest FROM redo_album_members a
 JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id`,
		`CREATE TEMP TABLE redo_artist_dest ON COMMIT DROP AS SELECT DISTINCT a.artist_id prior,c.artist_id dest FROM redo_artist_members a
 JOIN (` + redoTrackCredits + `) c USING(track_id,role,position)`,
		`WITH copied AS (
 INSERT INTO favorite_albums(user_id,group_id,created_at,saved_title,saved_artist)
 SELECT DISTINCT ON(f.user_id,d.dest) f.user_id,d.dest,f.created_at,f.saved_title,f.saved_artist
 FROM redo_album_favorites f JOIN redo_album_dest d ON d.prior=f.group_id ORDER BY f.user_id,d.dest,f.created_at,f.group_id
 ON CONFLICT DO NOTHING RETURNING user_id), moved AS (
 DELETE FROM favorite_albums f USING redo_album_favorites old WHERE (f.user_id,f.group_id)=(old.user_id,old.group_id)
 AND EXISTS(SELECT FROM redo_album_dest d WHERE d.prior=f.group_id)
 AND NOT EXISTS(SELECT FROM redo_album_dest d WHERE d.dest=f.group_id) RETURNING f.user_id)
 UPDATE personal_favorite_state SET revision=revision+1 WHERE user_id IN (SELECT user_id FROM copied UNION SELECT user_id FROM moved)`,
		`INSERT INTO rating_albums(user_id,group_id,rating,rated_at,saved_title,saved_artist)
 SELECT DISTINCT ON(r.user_id,d.dest) r.user_id,d.dest,r.rating,r.rated_at,r.saved_title,r.saved_artist
 FROM redo_album_ratings r JOIN redo_album_dest d ON d.prior=r.group_id ORDER BY r.user_id,d.dest,r.rated_at DESC,r.group_id
 ON CONFLICT DO NOTHING`,
		`DELETE FROM rating_albums r USING redo_album_ratings old WHERE (r.user_id,r.group_id)=(old.user_id,old.group_id)
 AND EXISTS(SELECT FROM redo_album_dest d WHERE d.prior=r.group_id) AND NOT EXISTS(SELECT FROM redo_album_dest d WHERE d.dest=r.group_id)`,
		`WITH copied AS (
 INSERT INTO artist_favorites(user_id,artist_id,resolved_artist_id,created_at)
 SELECT DISTINCT ON(f.user_id,d.dest) f.user_id,d.dest,d.dest,f.created_at FROM redo_artist_favorites f
 JOIN redo_artist_dest d ON d.prior=f.resolved_artist_id
 WHERE EXISTS(SELECT FROM redo_artist_dest x WHERE x.prior=d.prior AND x.dest<>x.prior)
 ORDER BY f.user_id,d.dest,f.created_at,f.artist_id
 ON CONFLICT(user_id,artist_id) DO UPDATE SET resolved_artist_id=excluded.resolved_artist_id
 WHERE artist_favorites.resolved_artist_id<>excluded.resolved_artist_id RETURNING user_id), moved AS (
 DELETE FROM artist_favorites f USING redo_artist_favorites old WHERE (f.user_id,f.artist_id)=(old.user_id,old.artist_id)
 AND EXISTS(SELECT FROM redo_artist_dest d WHERE d.prior=old.resolved_artist_id AND d.dest<>d.prior)
 AND NOT EXISTS(SELECT FROM redo_artist_dest d WHERE d.dest=f.artist_id) RETURNING f.user_id)
 UPDATE personal_favorite_state SET revision=revision+1 WHERE user_id IN (SELECT user_id FROM copied UNION SELECT user_id FROM moved)`,
		`INSERT INTO rating_artists(user_id,artist_id,resolved_artist_id,rating,rated_at)
 SELECT DISTINCT ON(r.user_id,d.dest) r.user_id,d.dest,d.dest,r.rating,r.rated_at FROM redo_artist_ratings r
 JOIN redo_artist_dest d ON d.prior=r.resolved_artist_id
 WHERE EXISTS(SELECT FROM redo_artist_dest x WHERE x.prior=d.prior AND x.dest<>x.prior)
 ORDER BY r.user_id,d.dest,r.rated_at DESC,r.artist_id
 ON CONFLICT(user_id,artist_id) DO UPDATE SET resolved_artist_id=excluded.resolved_artist_id
 WHERE rating_artists.resolved_artist_id<>excluded.resolved_artist_id`,
		`DELETE FROM rating_artists r USING redo_artist_ratings old WHERE (r.user_id,r.artist_id)=(old.user_id,old.artist_id)
 AND EXISTS(SELECT FROM redo_artist_dest d WHERE d.prior=old.resolved_artist_id AND d.dest<>d.prior)
 AND NOT EXISTS(SELECT FROM redo_artist_dest d WHERE d.dest=r.artist_id)`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}
