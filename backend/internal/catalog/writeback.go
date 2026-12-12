package catalog

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
)

type WritebackValue struct {
	ReleaseID, TrackID, Field, Kept string
	Value                           json.RawMessage
}

const writableFieldsSQL = `choices AS (
 SELECT f.release_id,f.track_id,f.field,f.layer,coalesce(g.trusted_genres,f.value) AS value,
 CASE WHEN g.trusted_genres IS NOT NULL THEN 'unverified_partial'
 WHEN NOT ` + trustedCurationField + ` OR (f.layer='external' AND (
 (f.field='artwork' AND EXISTS (SELECT FROM release_external_artworks a WHERE a.release_id=f.release_id
 AND a.storage_key=f.value->>'ref' AND a.unverified_plugin_version IS NOT NULL)) OR
 (f.field='lyrics' AND EXISTS (SELECT FROM track_external_lyrics l WHERE l.track_id=f.track_id AND l.source=f.source
 AND l.unverified_plugin_version IS NOT NULL)))) THEN 'unverified' ELSE '' END AS kept
 FROM catalog_field_layers f ` + trustedGenreJoin + `
 WHERE f.release_id=ANY($1::uuid[]) AND f.shown AND f.valid AND f.layer IN ('manual','model','external')
 AND f.field<>'artists' AND (CASE WHEN f.track_id IS NULL THEN $2::jsonb ? f.field ELSE $3::jsonb ? f.field OR f.field='role_credits' END)
 AND (f.field<>'year' OR NOT EXISTS (SELECT FROM catalog_field_layers d WHERE d.release_id=f.release_id
 AND d.track_id IS NULL AND d.field='release_date' AND d.shown))
 AND NOT (f.field='artwork' AND f.value @> '{"fallback":true}')),
 writable AS MATERIALIZED (SELECT * FROM choices f WHERE kept<>'unverified'
 AND NOT EXISTS (SELECT FROM catalog_field_layers s WHERE s.release_id=f.release_id AND s.track_id IS NOT DISTINCT FROM f.track_id
 AND s.layer='scan' AND s.field=f.field AND s.value=f.value)),
 selected AS (SELECT * FROM writable WHERE field='artist')` + artistgraph.RoutedArtistCreditsCTE + `,
 candidates AS MATERIALIZED (
 SELECT release_id,track_id,field,value FROM writable
 UNION ALL SELECT a.release_id,a.track_id,'artists',jsonb_agg(r.spelling ORDER BY r.position,r.name_id)
 FROM selected a JOIN routed r ON a.track_id=r.track_id AND r.role='track_artist'
 WHERE a.value<>'null' GROUP BY a.release_id,a.track_id
 UNION ALL SELECT release_id,track_id,'artists','null'::jsonb FROM selected WHERE value='null')`

func WritebackValues(ctx context.Context, db Queryer, ids []string, releaseKeys, trackKeys map[string]string) ([]WritebackValue, error) {
	rows, err := db.QueryContext(ctx, `WITH `+writableFieldsSQL+`
	SELECT release_id::text,coalesce(track_id::text,''),field,value,'' FROM candidates
	UNION ALL SELECT release_id::text,coalesce(track_id::text,''),field,value,kept FROM choices WHERE kept<>'' ORDER BY 1,2,3,5`, ids, releaseKeys, trackKeys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []WritebackValue
	for rows.Next() {
		var value WritebackValue
		if err := rows.Scan(&value.ReleaseID, &value.TrackID, &value.Field, &value.Value, &value.Kept); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

// 范围预估只比较有效层和扫描层；文件上的实际差异由执行批次判定。
const writebackMembersSQL = `members AS (
 SELECT m.release_id,t.id,t.source_root_id,coalesce(t.cue_parent_relative_path,t.relative_path) AS path,t.source_status,
 t.source_size,t.source_modified_at,t.content_fingerprint,t.position,m.position AS disc,
 bool_or(t.source_kind='cue_virtual' OR t.cue_parent_relative_path IS NOT NULL) OVER (PARTITION BY m.release_id) AS cue
 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=ANY($1::uuid[])),
 files AS (
 SELECT DISTINCT ON (m.release_id,m.source_root_id,m.path) m.*,r.path AS base,w.state,CASE
 WHEN m.cue THEN 'cue_release' WHEN r.status<>'active' OR NOT r.tag_writeback_enabled THEN 'root_not_authorized'
 WHEN w.state='superseded' THEN 'superseded' WHEN w.state='writing' THEN 'write_pending'
 WHEN m.source_status<>'present' THEN 'file_missing' ELSE '' END AS reason
 FROM members m JOIN library_roots r ON r.id=m.source_root_id
 LEFT JOIN tag_writeback_files w ON w.root_id=m.source_root_id AND w.relative_path=m.path `

const fileOrderSQL = ` ORDER BY m.release_id,m.source_root_id,m.path,m.source_status DESC,m.id)`

const WritebackSourcesSQL = `WITH ` + writebackMembersSQL + ` WHERE ($4::uuid IS NULL OR m.source_root_id=$4)` + fileOrderSQL + `
 SELECT release_id::text,id::text,source_root_id::text,path,base,reason,coalesce(source_size,-1),coalesce(source_modified_at,'epoch'),
 coalesce(content_fingerprint,''),coalesce(state,''),position,disc FROM files
 ORDER BY array_position($1::uuid[],release_id),source_root_id,path COLLATE "C" OFFSET $2 LIMIT NULLIF($3,0)`

const writebackEstimateMembers = `WITH ` + writableFieldsSQL + `, ` + writebackMembersSQL
const WritebackEstimatesSQL = writebackEstimateMembers + fileOrderSQL + writebackTotalsSQL
const WritebackRootEstimatesSQL = writebackEstimateMembers + ` WHERE m.source_root_id=$5 ` + fileOrderSQL + writebackTotalsSQL

const writebackTotalsSQL = `,
 properties AS (
 SELECT track_id,$3::jsonb->>field AS key FROM candidates WHERE track_id IS NOT NULL AND field<>'role_credits'
 UNION ALL SELECT c.track_id,$4::jsonb->>(credit->>'role') FROM candidates c CROSS JOIN LATERAL
 jsonb_array_elements(CASE WHEN c.field='role_credits' AND jsonb_typeof(c.value)='array' THEN c.value ELSE '[]' END) credit
 WHERE c.field='role_credits' AND $4::jsonb ? (credit->>'role')
 UNION ALL SELECT track_id,jsonb_each_text.value FROM candidates CROSS JOIN LATERAL jsonb_each_text($4::jsonb) WHERE field='role_credits' AND candidates.value IN ('null','[]')),
 changes AS MATERIALIZED (
 SELECT a.id,$2::jsonb->>c.field AS key FROM files a JOIN candidates c ON c.release_id=a.release_id
 WHERE c.track_id IS NULL AND a.reason=''
 UNION ALL SELECT a.id,p.key FROM files a JOIN properties p ON p.track_id=a.id WHERE a.reason=''),
 totals AS (SELECT count(DISTINCT release_id) AS releases,count(*) AS files FROM files)
 SELECT 'totals','',releases,files FROM totals UNION ALL
 SELECT 'changed','',count(DISTINCT id),0 FROM changes UNION ALL
 SELECT 'skip',reason,count(*),0 FROM files WHERE reason<>'' GROUP BY reason UNION ALL
 SELECT 'field',upper(key),count(DISTINCT id),0 FROM changes GROUP BY upper(key)`
