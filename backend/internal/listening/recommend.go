package listening

import (
	"context"
	"database/sql"
	"time"
)

type ListeningWeight struct {
	TrackID    string
	Plays      int
	LastPlayed *time.Time
	Weight     float64
	Paused     bool
}

// RecommendationWeights 保留累计次数；近一年内的播放才参与口味计算。
func RecommendationWeights(ctx context.Context, tx *sql.Tx, user string, now time.Time) ([]ListeningWeight, error) {
	rows, err := tx.QueryContext(ctx, `WITH plays AS (
 SELECT track_id,count(*) AS plays,max(played_at) AS last_played,
 sum(power(0.5,extract(epoch FROM ($2::timestamptz-played_at))/2592000)) FILTER
 (WHERE played_at >= $2::timestamptz - interval '365 days') AS weight
 FROM play_history WHERE user_id=$1 AND played_at <= $2 GROUP BY track_id
 ), skip_windows AS (
 SELECT track_id, skipped_at, count(*) OVER (
   PARTITION BY track_id ORDER BY skipped_at RANGE BETWEEN interval '30 days' PRECEDING AND CURRENT ROW
 ) AS skip_count
 FROM play_skips WHERE user_id=$1 AND skipped_at BETWEEN $2::timestamptz-interval '60 days' AND $2
 ), skipped AS (
 SELECT DISTINCT track_id FROM skip_windows
 WHERE skip_count >= 3 AND skipped_at > $2::timestamptz-interval '30 days'
 )
 SELECT track_id,coalesce(plays,0),last_played,coalesce(weight,0),
 skipped.track_id IS NOT NULL AND (last_played IS NULL OR last_played < $2::timestamptz-interval '30 days')
 FROM plays FULL JOIN skipped USING(track_id)`, user, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ListeningWeight
	for rows.Next() {
		var w ListeningWeight
		if err := rows.Scan(&w.TrackID, &w.Plays, &w.LastPlayed, &w.Weight, &w.Paused); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
