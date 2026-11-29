package governance

import (
	"context"
	"database/sql"
	"encoding/json"
)

const identityCandidatesSQL = visibleCandidateArtistsSQL + `, candidates AS (
 SELECT x.id,x.created_at AS occurred_at,'resolve_artist_identity' AS kind,p.artist_id AS first_artist,NULL::uuid AS second_artist,
 NULL::uuid AS release_id,x.input
 FROM curation_model_exceptions x JOIN curation_pending_items p ON p.id=x.pending_item_id
 JOIN visible_artists a ON a.id=p.artist_id
 WHERE x.tool='resolve_artist_identity' AND x.status='open'
 UNION ALL
 SELECT p.id,p.updated_at,p.kind,a.id,b.id,p.target_id,
 jsonb_build_object('state',CASE WHEN p.status='shelved' THEN 'shelved' ELSE p.resolution END)
 FROM curation_pending_items p JOIN curation_eligible_releases r ON r.id=p.target_id
 CROSS JOIN LATERAL (SELECT coalesce(p.evidence->>'artist_a',p.evidence#>>'{local,artist_id}')::uuid AS first_id,
 (p.evidence->>'artist_b')::uuid AS second_id) ids
 LEFT JOIN visible_artists a ON a.id=ids.first_id LEFT JOIN visible_artists b ON b.id=ids.second_id
 WHERE p.kind IN ('verify_artist_credit','verify_artist_merge') AND (p.status='shelved' OR (p.status='resolved' AND p.resolution='undetermined'))
 AND (ids.first_id IS NULL OR a.id IS NOT NULL) AND (ids.second_id IS NULL OR b.id IS NOT NULL)
 AND (p.evidence @> '{"rejudge":true}' OR NOT EXISTS(SELECT FROM curation_artist_negative_pairs n WHERE n.name_low=p.evidence->>'pair_low' AND n.name_high=p.evidence->>'pair_high'))
)`

type identityCandidateRow struct {
	Kind     string          `json:"kind"`
	KeyPairs []ArtistKeyPair `json:"key_pairs"`
	Identity json.RawMessage `json:"identity"`
}

func readIdentityCandidates(ctx context.Context, tx *sql.Tx, page, size int) ([]identityCandidateRow, error) {
	rows, err := tx.QueryContext(ctx, identityCandidatesSQL+`, paged AS MATERIALIZED (
 SELECT * FROM candidates ORDER BY occurred_at DESC,id DESC,kind LIMIT $1 OFFSET $2)
 SELECT CASE WHEN c.kind='resolve_artist_identity' THEN jsonb_build_object(
 'kind',c.kind,'exception_id',c.id,'artist',jsonb_build_object('id',a.artist_id,'name',a.effective_display_name),
 'source',c.input->>'source','external_id',c.input->>'external_id','note',c.input#>>'{basis,note}',
 'citations',coalesce((SELECT jsonb_agg(jsonb_build_object('url',v.url,'title','') ORDER BY ord)
 FROM jsonb_array_elements_text(c.input#>'{basis,citations}') WITH ORDINALITY v(url,ord)),'[]'))
 ELSE jsonb_build_object('kind',c.kind,'pending_item_id',c.id,'state',c.input->>'state',
 'artists',(SELECT coalesce(jsonb_agg(jsonb_build_object('id',id,'name',name) ORDER BY pos),'[]')
 FROM (VALUES (1,a.artist_id,a.effective_display_name),(2,b.artist_id,b.effective_display_name)) artists(pos,id,name) WHERE id IS NOT NULL),
 'release',jsonb_build_object('id',r.id,'group_id',r.group_id,'title',r.title)) END
 FROM paged c LEFT JOIN artist_profiles a ON a.artist_id=c.first_artist LEFT JOIN artist_profiles b ON b.artist_id=c.second_artist
 LEFT JOIN release_effective r ON r.id=c.release_id ORDER BY c.occurred_at DESC,c.id DESC,c.kind`, size, (page-1)*size)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []identityCandidateRow{}
	for rows.Next() {
		row := identityCandidateRow{Kind: "identity", KeyPairs: []ArtistKeyPair{}}
		if err := rows.Scan(&row.Identity); err != nil {
			return nil, err
		}
		items = append(items, row)
	}
	return items, rows.Err()
}
