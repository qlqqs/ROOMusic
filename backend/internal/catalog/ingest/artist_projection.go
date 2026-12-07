package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

// 曲目换发行或从合并来源移出时，旧展示发行与原始发行都要刷新，即使最后一轨已经移走。
func previousTrackReleases(ctx context.Context, tx *sql.Tx, rootID string, candidate OrganizedCandidate, plans map[string]trackPlan) ([]string, error) {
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
 ) SELECT release_id::text FROM owners UNION SELECT origin_release_id::text FROM owners WHERE origin_release_id IS NOT NULL`, ids, identities)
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

func persistArtistEvidence(ctx context.Context, tx *sql.Tx, trackID string, evidence []metadata.ArtistTagEvidence) error {
	if err := metadata.ValidateArtistTagEvidence(evidence); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM artist_tag_evidence WHERE track_id=$1::uuid`, trackID); err != nil {
		return err
	}
	if len(evidence) == 0 {
		return nil
	}
	data, err := json.Marshal(evidence)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO artist_tag_evidence(track_id,role,tag_key,occurrence_index,raw_value,source_kind)
 SELECT $1::uuid,role,tag_key,occurrence_index,raw_value,source_kind FROM jsonb_to_recordset($2::jsonb)
 AS e(role text,tag_key text,occurrence_index integer,raw_value text,source_kind text)`, trackID, data)
	return err
}
func refreshMissingProjections(ctx context.Context, tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT m.release_id::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=ANY($1::uuid[])`, ids)
	if err != nil {
		return err
	}
	releases := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		releases = append(releases, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if err := projections.Refresh(ctx, tx, projections.Changes{Releases: releases, ArtistReleases: releases}); err != nil {
		return err
	}
	return searchindex.RefreshTrackVisibility(ctx, tx, ids)
}

// 已由解析器分开的明确多值保留；紧凑斜杠只有在整串不匹配已有名字时才拆开。
func splitKnownCredits(ctx context.Context, tx *sql.Tx, credits []metadata.Credit, cache map[string][]string) ([]metadata.Credit, error) {
	var expanded []metadata.Credit
	for _, credit := range credits {
		if metadata.CreditRoleOrder(strings.ToLower(metadata.NormalizeValue(credit.Role))) >= 6 {
			expanded = append(expanded, credit)
			continue
		}
		names, ok := cache[credit.Name]
		if !ok {
			names = metadata.SplitCompactCreditNames(credit.Name)
			if len(names) > 1 {
				known, err := artistgraph.KnownName(ctx, tx, credit.Name)
				if err != nil {
					return nil, err
				}
				if known {
					names = []string{credit.Name}
				}
			}
			cache[credit.Name] = names
		}
		for _, name := range names {
			credit.Name = name
			expanded = append(expanded, credit)
		}
	}
	return metadata.CanonicalCredits(expanded), nil
}
