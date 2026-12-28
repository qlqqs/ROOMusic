package curation

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

const noMatchedSourceSQL = `NOT EXISTS (SELECT FROM curation_release_match_results x WHERE x.release_id=m.release_id AND x.status='matched')
   AND NOT EXISTS (SELECT FROM curation_work_states mb WHERE mb.subject='release' AND mb.target_id=m.release_id AND mb.status='matched')`
const installedMatchSourceSQL = `(m.source='musicbrainz' OR EXISTS (SELECT FROM source_plugins p WHERE 'plugin:'||p.id=m.source))`
const unmatchedCurrentSQL = `(m.source LIKE 'plugin:%' OR s.status='unmatched' AND coalesce(s.match_rule_version,s.rule_version)=$1)`
const sourceWorkPredicate = `s.subject=CASE WHEN m.source LIKE 'plugin:%' THEN 'plugin_release' ELSE 'release' END AND s.target_id=m.release_id`
const sourceWorkJoinSQL = "JOIN curation_work_states s ON " + sourceWorkPredicate

// UnmatchedReleases 先只用键、排序列和忽略记录筛选、计数与分页，候选、查询经过等大列只为当前页读取。
func (w *Writer) UnmatchedReleases(ctx context.Context, ruleVersion int16, page, size int, states []string) (json.RawMessage, error) {
	state, err := matchListState(states)
	if err != nil {
		return nil, err
	}
	row := w.db.QueryRowContext(ctx, `WITH visible AS (`+catalog.VisibleReleaseIDsSQL+`),
 unmatched AS (
   SELECT m.release_id,m.source,m.checked_at,d.operation_id,d.reason,d.created_at
   FROM curation_release_match_results m JOIN visible v ON v.id=m.release_id
   JOIN curation_eligible_releases e ON e.id=v.id
   `+sourceWorkJoinSQL+`
   `+joinMatchDismissal+`
   WHERE m.status='unmatched' AND `+installedMatchSourceSQL+` AND `+unmatchedCurrentSQL+`
   AND `+noMatchedSourceSQL+`
 ), filtered AS (SELECT * FROM unmatched WHERE (operation_id IS NOT NULL)=($4='dismissed')),
 page AS (SELECT * FROM filtered ORDER BY checked_at DESC NULLS LAST,release_id,source LIMIT $3 OFFSET ($2::bigint-1)*$3),
 items AS (
   SELECT m.release_id,m.source,m.status,m.reason,m.conflicts,m.candidates,m.checked_at,m.snapshot_id,s.file_digest,
     s.result#>'{match_snapshot,pages}' AS search_pages,s.result->'blocked' AS blocked,s.result->'skipped_sources' AS skipped_sources,
     s.result->>'method' AS method,s.result->>'mode' AS mode,s.result->>'fingerprint' AS fingerprint,
     `+activeMatchDismissalSQL+` AS dismissal,r.group_id,r.title,coalesce(nullif(r.album_artist,''),r.artist,'') AS artist,
     coalesce(r.relative_directory,'') AS directory,
     local.fields->>'barcode' AS barcode,local.fields->>'catalog_number' AS catalog_number,
     EXISTS(SELECT FROM media m JOIN tracks t ON t.medium_id=m.id JOIN track_identifiers i ON i.track_id=t.id
       WHERE m.release_id=d.release_id AND t.source_status='present' AND i.kind='mb_disc' AND i.value<>'') AS has_disc_id,
     media.track_count,media.disc_count,media.discs
   FROM page d JOIN curation_release_match_results m ON m.release_id=d.release_id AND m.source=d.source
   `+sourceWorkJoinSQL+`
   JOIN release_effective r ON r.id=d.release_id
   CROSS JOIN LATERAL (
     SELECT jsonb_object_agg(field,value) AS fields FROM (
       SELECT DISTINCT ON (field) field,value FROM catalog_field_layers
       WHERE release_id=d.release_id AND track_id IS NULL AND field IN ('barcode','catalog_number')
         AND valid AND layer IN ('manual','model','scan') ORDER BY field,rank,source
     ) values_by_field
   ) local
   CROSS JOIN LATERAL (
     SELECT coalesce(sum(track_count),0) AS track_count,count(*) AS disc_count,
       coalesce(jsonb_agg(to_jsonb(disc) ORDER BY position),'[]') AS discs FROM (
       SELECT m.position,count(t.id) AS track_count FROM media m
       LEFT JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
       WHERE m.release_id=d.release_id GROUP BY m.id,m.position
     ) disc
   ) media
 )
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(m)||jsonb_build_object('local',`+localMatchEvidenceSQL+`,'candidates',`+matchCandidatesSQL+`) ORDER BY checked_at DESC NULLS LAST,release_id,source) FROM items m),'[]'),
   'pagination',jsonb_build_object('page',$2::bigint,'page_size',$3::int,'total',(SELECT count(*) FROM filtered)),
   'summary',jsonb_build_object('total',(SELECT count(DISTINCT release_id) FROM unmatched WHERE operation_id IS NULL),
                                'dismissed',(SELECT count(DISTINCT release_id) FROM unmatched WHERE operation_id IS NOT NULL)))`,
		ruleVersion, page, size, state)
	return w.pageWithArtworks(ctx, row)
}
