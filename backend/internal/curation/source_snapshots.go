package curation

import (
	"context"
	"encoding/json"
	"fmt"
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

// LoadMusicBrainzReleaseSnapshots 批量读取每个发行已保存的最新快照。
func (s *Sources) LoadMusicBrainzReleaseSnapshots(ctx context.Context, mbids []string) (map[string]json.RawMessage, error) {
	result := make(map[string]json.RawMessage, len(mbids))
	if len(mbids) == 0 {
		return result, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT wanted.mbid,s.body
 FROM unnest($1::text[]) AS wanted(mbid)
 CROSS JOIN LATERAL (
   SELECT body FROM external_snapshots
   WHERE source='musicbrainz' AND entity_type='release' AND entity_id=wanted.mbid
   ORDER BY fetched_at DESC,request LIMIT 1
 ) s`, mbids)
	if err != nil {
		return nil, fmt.Errorf("load MusicBrainz release snapshots: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var mbid string
		var body []byte
		if err := rows.Scan(&mbid, &body); err != nil {
			return nil, fmt.Errorf("load MusicBrainz release snapshots: %w", err)
		}
		result[mbid] = body
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load MusicBrainz release snapshots: %w", err)
	}
	return result, nil
}
