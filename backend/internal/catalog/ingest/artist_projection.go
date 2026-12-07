package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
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
	return readReleaseIDs(rows)
}

// 既有有效署名给出改名前的身份，已发布的名字索引覆盖本次写入的新署名。
func sharedArtistReleases(ctx context.Context, tx *sql.Tx, releases, names []string) ([]string, error) {
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, err
	}
	keys := map[string]struct{}{}
	for _, raw := range names {
		for _, name := range metadata.CanonicalArtistNames(raw) {
			keys[textnorm.Text(name)] = struct{}{}
		}
	}
	rows, err := tx.QueryContext(ctx, `WITH artists AS (
 SELECT artist_id FROM artist_effective_credits WHERE release_id=ANY($1::uuid[])
 UNION SELECT c.artist_id FROM tracks t JOIN media m ON m.id=t.medium_id
 JOIN artist_effective_credits c ON c.track_id=t.id WHERE m.release_id=ANY($1::uuid[])
 UNION SELECT artist_id FROM artist_search_names n JOIN unnest($2::text[]) k(name)
 ON md5(n.normalized_value)=md5(k.name) AND n.normalized_value=k.name
 WHERE n.manual_alias_id IS NULL AND n.normalization_version=$3
 ) SELECT DISTINCT COALESCE(c.release_id,m.release_id)::text FROM artists a
 JOIN artist_effective_credits c ON c.artist_id=a.artist_id
 LEFT JOIN tracks t ON t.id=c.track_id LEFT JOIN media m ON m.id=t.medium_id`, releases, slices.Collect(maps.Keys(keys)), textnorm.Version)
	if err != nil {
		return nil, err
	}
	return readReleaseIDs(rows)
}

func readReleaseIDs(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func persistArtistEvidence(ctx context.Context, tx *sql.Tx, trackID string, evidence []metadata.ArtistTagEvidence) error {
	if err := metadata.ValidateArtistTagEvidence(evidence); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM artist_tag_evidence WHERE track_id=$1::uuid`, trackID); err != nil {
		return err
	}
	if evidence == nil {
		evidence = []metadata.ArtistTagEvidence{}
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
