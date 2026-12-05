package governance

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const identityRowsSQL = visibleCandidateArtistsSQL + `, identity_rows AS (
 SELECT x.id,x.created_at AS occurred_at,'resolve_artist_identity' AS kind,p.artist_id AS first_artist,NULL::uuid AS second_artist,
 NULL::uuid AS release_id,x.input || jsonb_build_object('evidence',x.evidence,'changes',x.preview->'changes','reason_code',x.reason_code,'reasons',x.reasons) AS input
 FROM curation_model_exceptions x JOIN curation_pending_items p ON p.id=x.pending_item_id
 JOIN visible_artists a ON a.id=p.artist_id
 WHERE x.tool='resolve_artist_identity' AND x.status='open'
 UNION ALL
 SELECT p.id,p.updated_at,p.kind,a.id,b.id,p.target_id,
 p.evidence || jsonb_build_object('state',CASE WHEN p.status='shelved' THEN 'shelved' ELSE p.resolution END,'shelved_reason',p.shelved_reason,'shelved_reason_en',p.shelved_reason_en)
 FROM curation_pending_items p JOIN curation_eligible_releases r ON r.id=p.target_id
 CROSS JOIN LATERAL (SELECT coalesce(p.evidence->>'artist_a',p.evidence#>>'{local,artist_id}')::uuid AS first_id,
 (p.evidence->>'artist_b')::uuid AS second_id) ids
 LEFT JOIN visible_artists a ON a.id=ids.first_id LEFT JOIN visible_artists b ON b.id=ids.second_id
 WHERE p.kind IN ('verify_artist_credit','verify_artist_merge') AND (p.status='shelved' OR (p.status='resolved' AND p.resolution='undetermined'))
 AND (ids.first_id IS NULL OR a.id IS NOT NULL) AND (ids.second_id IS NULL OR b.id IS NOT NULL)
 AND (p.evidence @> '{"rejudge":true}' OR NOT EXISTS(SELECT FROM curation_artist_negative_pairs n WHERE n.name_low=p.evidence->>'pair_low' AND n.name_high=p.evidence->>'pair_high'))
)`

const identityCandidatesSQL = identityRowsSQL + `, candidates AS (
 SELECT * FROM identity_rows WHERE kind='resolve_artist_identity' OR input->>'state'='shelved')`

func verificationIdentityJSON(ctx context.Context) string {
	reason := "c.input->'shelved_reason'"
	if i18n.FromContext(ctx) == i18n.En {
		reason = "coalesce(c.input->>'shelved_reason_en',c.input->>'shelved_reason')"
	}
	return `jsonb_build_object('kind',c.kind,'pending_item_id',c.id,'state',c.input->>'state',
 'artists',(SELECT coalesce(jsonb_agg(jsonb_build_object('id',id,'name',name) ORDER BY pos),'[]')
 FROM (VALUES (1,a.artist_id,a.effective_display_name),(2,b.artist_id,b.effective_display_name)) artists(pos,id,name) WHERE id IS NOT NULL),
 'release',jsonb_build_object('id',r.id,'group_id',r.group_id,'title',r.title)) || jsonb_strip_nulls(jsonb_build_object(
 'decision_reason',c.input->'decision_reason','shelved_reason',` + reason + `,
 'local',(c.input->'local') || jsonb_strip_nulls(jsonb_build_object('track_title',t.title)),
 'external',c.input->'external','basis',coalesce(c.input->'basis',CASE WHEN c.kind='verify_artist_merge' THEN jsonb_strip_nulls(jsonb_build_object(
 'field',c.input->'field','structure',c.input->'structure','operation_id',c.input->'operation_id','external_type',c.input->'external_type','external_value',c.input->'external_value')) END),'external_id',c.input->'external_id',
 'artist_a',c.input->'artist_a','artist_b',c.input->'artist_b','before',c.input->'before','after',c.input->'after'))`
}

type identityCandidateRow struct {
	Kind     string          `json:"kind"`
	KeyPairs []ArtistKeyPair `json:"key_pairs"`
	Identity json.RawMessage `json:"identity"`
}

const identityOrder = "occurred_at DESC,id DESC,kind"

func readIdentityCandidates(ctx context.Context, tx *sql.Tx, page, size int, positions ...int) ([]identityCandidateRow, error) {
	window, args := candidateWindow("candidates", identityOrder, page, size, positions)
	rows, err := tx.QueryContext(ctx, identityCandidatesSQL+`, paged AS MATERIALIZED (`+window+` )
 SELECT CASE WHEN c.kind='resolve_artist_identity' THEN jsonb_build_object(
 'kind',c.kind,'exception_id',c.id,'artist',jsonb_build_object('id',a.artist_id,'name',a.effective_display_name),
 'source',c.input->>'source','external_id',c.input->>'external_id','note',c.input#>>'{basis,note}',
 'evidence',c.input->'evidence','changes',c.input->'changes','reason_code',c.input->'reason_code','reasons',c.input->'reasons',
 'citations',coalesce((SELECT jsonb_agg(jsonb_build_object('url',v.url,'title','') ORDER BY ord)
 FROM jsonb_array_elements_text(c.input#>'{basis,citations}') WITH ORDINALITY v(url,ord)),'[]'))
 ELSE `+verificationIdentityJSON(ctx)+` END
 FROM paged c LEFT JOIN artist_profiles a ON a.artist_id=c.first_artist LEFT JOIN artist_profiles b ON b.artist_id=c.second_artist
 LEFT JOIN track_effective t ON t.id=(c.input#>>'{local,track_id}')::uuid
 LEFT JOIN release_effective r ON r.id=c.release_id ORDER BY c.occurred_at DESC,c.id DESC,c.kind`, args...)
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

// ReadVerificationIdentity 与候选列表共用可见性及证据投影，供独立审查按项读取。
func (s *Store) ReadVerificationIdentity(ctx context.Context, id string) (releaseID string, revision int64, evidence json.RawMessage, err error) {
	err = s.database.QueryRowContext(ctx, identityRowsSQL+` SELECT r.id,r.edit_revision,`+verificationIdentityJSON(ctx)+`
 FROM identity_rows c JOIN release_effective r ON r.id=c.release_id
 LEFT JOIN artist_profiles a ON a.artist_id=c.first_artist LEFT JOIN artist_profiles b ON b.artist_id=c.second_artist
 LEFT JOIN track_effective t ON t.id=(c.input#>>'{local,track_id}')::uuid
 WHERE c.id=$1 AND c.kind IN ('verify_artist_credit','verify_artist_merge')`, id).Scan(&releaseID, &revision, &evidence)
	return
}
