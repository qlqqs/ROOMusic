package ingest

import (
	"context"
	"database/sql"
)

// 保存前收集沿用轨和来源身份持有者的旧展示发行、原始发行，以及规划发行和它的合并目标。
// 即使最后一轨移出，这些发行仍参与批末快照比较。
func previousTrackReleases(ctx context.Context, tx *sql.Tx, rootID string, candidate OrganizedCandidate, plans map[string]trackPlan, plannedReleaseID string) ([]string, error) {
	var ids, identities []string
	for _, p := range plans {
		if p.TrackID != "" {
			ids = append(ids, p.TrackID)
		}
	}
	for _, tracks := range candidate.Mediums {
		for _, track := range tracks {
			identities = append(identities, SourceIdentityForObservation(rootID, track.Observation))
		}
	}
	rows, err := tx.QueryContext(ctx, `WITH owners AS (
 SELECT m.release_id,m.origin_release_id FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE t.id=ANY($1::uuid[]) OR t.source_identity=ANY($2::text[])
 ) SELECT release_id::text FROM owners UNION SELECT origin_release_id::text FROM owners WHERE origin_release_id IS NOT NULL
 UNION SELECT id::text FROM releases WHERE id=$3::uuid
 UNION SELECT target_release_id::text FROM release_merges WHERE source_release_id=$3::uuid`, ids, identities, nullableString(plannedReleaseID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var releases []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		releases = append(releases, id)
	}
	return releases, rows.Err()
}
