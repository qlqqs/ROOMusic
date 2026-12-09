package personal

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type TrackPreference struct {
	TrackID  string
	Favorite bool
	Rating   int
}

func TrackPreferences(ctx context.Context, tx *sql.Tx, user string) ([]TrackPreference, error) {
	rows, err := tx.QueryContext(ctx, `SELECT track_id,f.track_id IS NOT NULL,coalesce(r.rating,0)
 FROM (SELECT track_id FROM favorite_tracks WHERE user_id=$1) f
 FULL JOIN (SELECT track_id,rating FROM rating_tracks WHERE user_id=$1) r USING(track_id)`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrackPreference
	for rows.Next() {
		var p TrackPreference
		if err := rows.Scan(&p.TrackID, &p.Favorite, &p.Rating); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ReplaceDailyMix 在生成记录的事务中维护稳定的歌单 ID 与单调递增的版本。
func ReplaceDailyMix(ctx context.Context, tx *sql.Tx, user string, ids []string) (string, error) {
	var p PlaylistState
	err := tx.QueryRowContext(ctx, `INSERT INTO personal_playlists(id,user_id,name,track_count,system_kind)
 VALUES($1,$2,'每日推荐',$3,'daily_mix') ON CONFLICT(user_id,system_kind) WHERE system_kind IS NOT NULL
 DO UPDATE SET revision=personal_playlists.revision+1,track_count=EXCLUDED.track_count,updated_at=clock_timestamp()
 RETURNING id`, uuid.New(), user, len(ids)).Scan(&p.ID)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM personal_playlist_items WHERE user_id=$1 AND playlist_id=$2`, user, p.ID); err != nil {
		return "", err
	}
	return p.ID, appendItems(ctx, tx, user, p, ids)
}
