package curation

import (
	"context"
	"time"
)

// VisitMusicBrainzReleaseSnapshots 只取指定版本仍在有效期内、适合对话读取的原始响应。
func (s *Sources) VisitMusicBrainzReleaseSnapshots(ctx context.Context, id string, since time.Time, use func(string, []byte, time.Time) bool) error {
	rows, err := s.db.QueryContext(ctx, `SELECT request,body,fetched_at FROM external_snapshots
 WHERE source='musicbrainz' AND entity_type='release' AND entity_id=$1 AND fetched_at>$2
 AND octet_length(body::text)<=2097152 ORDER BY fetched_at DESC,request`, id, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var request string
		var raw []byte
		var fetched time.Time
		if err := rows.Scan(&request, &raw, &fetched); err != nil {
			return err
		}
		if use(request, raw, fetched) {
			break
		}
	}
	return rows.Err()
}
