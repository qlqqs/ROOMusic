package personal

import (
	"context"
	"fmt"
	"time"
)

type ArtistState struct {
	Rating      *int
	FavoritedAt *time.Time
}

// ArtistStates 一次读出本人全部艺人的评分和收藏时间，按解析后的艺人 ID 索引，供全库艺人索引对齐。
// 等价锚点的取舍与 LookupBrowseState 相同：评分取最后一次，收藏取最新时间。
func (s *Service) ArtistStates(ctx context.Context, userID string) (map[string]ArtistState, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT resolved_artist_id::text,r.rating,f.created_at
		FROM (SELECT DISTINCT ON (resolved_artist_id) resolved_artist_id,rating FROM rating_artists
		WHERE user_id=$1::uuid ORDER BY resolved_artist_id,rated_at DESC,artist_id) r
		FULL JOIN (SELECT resolved_artist_id,MAX(created_at) AS created_at FROM artist_favorites
		WHERE user_id=$1::uuid GROUP BY resolved_artist_id) f USING (resolved_artist_id)`, userID)
	if err != nil {
		return nil, fmt.Errorf("read artist states: %w", err)
	}
	defer rows.Close()
	states := map[string]ArtistState{}
	for rows.Next() {
		var id string
		var state ArtistState
		if err := rows.Scan(&id, &state.Rating, &state.FavoritedAt); err != nil {
			return nil, err
		}
		states[id] = state
	}
	return states, rows.Err()
}
