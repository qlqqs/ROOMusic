package projections

import (
	"context"
	"database/sql"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
)

// RefreshScan 的范围只含本批候选、新旧归属及腾位对象。治理和维护入口已有显式的刷新集合。
func RefreshScan(ctx context.Context, tx *sql.Tx, c Changes, releases, tracks []string) error {
	if len(releases) == 0 && len(tracks) == 0 {
		return Refresh(ctx, tx, c)
	}
	// 只补本次重建尚未覆盖的对象。尚未写入新代的曲目要先按当前字段规则取值。
	rows, err := tx.QueryContext(ctx, `WITH search AS (SELECT target_generation gen FROM catalog_projection_state
 WHERE capability='search' AND target_generation<>published_generation),
 artists AS (SELECT target_generation gen FROM catalog_projection_state WHERE capability='artists'
 AND target_generation<>published_generation), subjects AS (
 SELECT 'release' kind,id FROM unnest($1::uuid[]) id UNION ALL SELECT 'track',id FROM unnest($2::uuid[]) id)
 SELECT s.kind,s.id::text,coalesce(m.release_id,s.id)::text FROM search CROSS JOIN subjects s
 LEFT JOIN catalog_projection_subject_state p ON p.subject_kind=s.kind AND p.subject_id=s.id
 LEFT JOIN tracks t ON s.kind='track' AND t.id=s.id LEFT JOIN media m ON m.id=t.medium_id
 WHERE p.search_applied_generation IS DISTINCT FROM search.gen OR p.search_applied_input_revision<>p.input_revision
 UNION ALL SELECT 'artist',id::text,id::text FROM artists CROSS JOIN unnest($1::uuid[]) id
 WHERE NOT EXISTS(SELECT FROM artist_projection_releases p WHERE p.release_id=id AND p.applied_generation=artists.gen)`, releases, tracks)
	if err != nil {
		return err
	}
	for rows.Next() {
		var kind, id, owner string
		if err := rows.Scan(&kind, &id, &owner); err != nil {
			rows.Close()
			return err
		}
		c.Releases = append(c.Releases, owner)
		switch kind {
		case "artist":
			c.ArtistReleases = append(c.ArtistReleases, id)
		case "release":
			c.SearchReleases = append(c.SearchReleases, id)
		case "track":
			c.SearchTracks = append(c.SearchTracks, id)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	// 目录冲突、跨发行修正范围及被替代的缺失轨读取其他成员。attention 函数自身按 basis 比较并差异写入。
	rows, err = tx.QueryContext(ctx, `SELECT r.id::text FROM releases r JOIN catalog_attention_release_state a ON a.release_id=r.id AND a.ready
 WHERE r.id=ANY($1::uuid[]) AND (
 EXISTS(SELECT FROM release_grouping_evidence g WHERE g.release_id=r.id AND g.reason='same_directory_conflict')
 OR EXISTS(SELECT FROM curation_correction_scopes s WHERE s.release_ids @> ARRAY[r.id] AND cardinality(s.release_ids)>1 AND s.status='done')
 OR EXISTS(SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id AND t.source_status='missing'))`, releases)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		c.AttentionReleases = append(c.AttentionReleases, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	c = Union([]Changes{c})
	fieldContext := excluding(releases, c.Releases)
	artistContext := excluding(releases, c.ArtistReleases)
	roles, err := artistgraph.RoleDependentReleases(ctx, tx, slices.Concat(fieldContext, artistContext))
	if err != nil {
		return err
	}
	return refresh(ctx, tx, c, excluding(roles, c.Releases), excluding(roles, c.ArtistReleases), fieldContext)
}

func excluding(ids, sorted []string) []string {
	var remaining []string
	for _, id := range ids {
		if _, found := slices.BinarySearch(sorted, id); !found {
			remaining = append(remaining, id)
		}
	}
	return remaining
}
