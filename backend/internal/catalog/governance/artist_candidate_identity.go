package governance

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const identityRowsSQL = visibleCandidateArtistsSQL + `, identity_rows AS (
 SELECT x.id,x.created_at AS occurred_at,'resolve_artist_identity' AS kind,p.artist_id AS first_artist,NULL::uuid AS second_artist,
 NULL::uuid AS release_id,x.status
 FROM curation_model_exceptions x JOIN curation_pending_items p ON p.id=x.pending_item_id
 JOIN visible_artists a ON a.id=p.artist_id
 WHERE x.tool='resolve_artist_identity' AND x.status='open'
 UNION ALL
 SELECT p.id,p.updated_at,p.kind,a.id,b.id,p.target_id,p.status
 FROM curation_pending_items p JOIN curation_eligible_releases r ON r.id=p.target_id
 LEFT JOIN visible_artists a ON a.id=p.identity_artist_a::uuid LEFT JOIN visible_artists b ON b.id=p.identity_artist_b::uuid
 WHERE p.kind IN ('verify_artist_credit','verify_artist_merge') AND (p.status='shelved' OR (p.status='resolved' AND p.resolution='undetermined'))
 AND (p.identity_artist_a IS NULL OR a.id IS NOT NULL) AND (p.identity_artist_b IS NULL OR b.id IS NOT NULL)
 AND (p.rejudge_requested OR NOT EXISTS(SELECT FROM curation_artist_negative_pairs n WHERE n.name_low=p.pair_low AND n.name_high=p.pair_high))
)`

const identityCandidatesSQL = identityRowsSQL + `, candidates AS (
 SELECT * FROM identity_rows WHERE kind='resolve_artist_identity' OR status='shelved')`

func verificationIdentityJSON(ctx context.Context) string {
	reason := "p.shelved_reason"
	if i18n.FromContext(ctx) == i18n.En {
		reason = "coalesce(p.shelved_reason_en,p.shelved_reason)"
	}
	return `jsonb_build_object('kind',c.kind,'pending_item_id',c.id,'state',CASE WHEN p.status='shelved' THEN 'shelved' ELSE p.resolution END,
 'artists',(SELECT coalesce(jsonb_agg(jsonb_build_object('id',id,'name',name) ORDER BY pos),'[]')
 FROM (VALUES (1,a.artist_id,a.effective_display_name),(2,b.artist_id,b.effective_display_name)) artists(pos,id,name) WHERE id IS NOT NULL),
 'release',jsonb_build_object('id',r.id,'group_id',r.group_id,'title',r.title)) || jsonb_strip_nulls(jsonb_build_object(
 'decision_reason',ev.decision_reason,'shelved_reason',` + reason + `,
 'local',(p.evidence->'local') || jsonb_strip_nulls(jsonb_build_object('track_title',t.title)),
 'external',ev.external,'basis',coalesce(p.evidence->'basis',CASE WHEN c.kind='verify_artist_merge' THEN jsonb_strip_nulls(jsonb_build_object(
 'field',ev.field,'structure',ev.structure,'operation_id',ev.operation_id,'external_type',ev.external_type,'external_value',ev.external_value)) END),'external_id',ev.external_id,
 'artist_a',ev.artist_a,'artist_b',ev.artist_b,'before',ev.before,'after',ev.after))`
}

const identityProfileJoinsSQL = `
 LEFT JOIN artist_profiles a ON a.artist_id=c.first_artist LEFT JOIN artist_profiles b ON b.artist_id=c.second_artist
 LEFT JOIN LATERAL jsonb_to_record(p.evidence) AS ev(local jsonb,external jsonb,decision_reason jsonb,
 field jsonb,structure jsonb,operation_id jsonb,external_type jsonb,external_value jsonb,external_id jsonb,
 artist_a jsonb,artist_b jsonb,before jsonb,after jsonb) ON true
 LEFT JOIN track_effective t ON t.id=(ev.local->>'track_id')::uuid`

type identityCandidateRow struct {
	Kind     string          `json:"kind"`
	KeyPairs []ArtistKeyPair `json:"key_pairs"`
	Identity json.RawMessage `json:"identity"`
}

const identityOrder = "occurred_at DESC,id DESC,kind"

// identityKeySQL 是候选 c 在收件箱里的键。
const identityKeySQL = `CASE WHEN c.kind='resolve_artist_identity' THEN 'exception:' ELSE 'pending:' END||c.id`

func readIdentityCandidates(ctx context.Context, tx *sql.Tx, page, size int) ([]identityCandidateRow, error) {
	window, args := candidateWindow("candidates", identityOrder, page, size)
	items, _, err := loadIdentityCandidates(ctx, tx, window, args...)
	return items, err
}

// loadIdentityCandidates 读取 window 从 candidates 中选出的候选。
func loadIdentityCandidates(ctx context.Context, tx *sql.Tx, window string, args ...any) ([]identityCandidateRow, []candidatePlace, error) {
	rows, err := tx.QueryContext(ctx, identityCandidatesSQL+`, picked AS MATERIALIZED (`+window+`)
 SELECT `+identityKeySQL+`,to_jsonb(c.occurred_at),CASE WHEN c.kind='resolve_artist_identity' THEN jsonb_build_object(
 'kind',c.kind,'exception_id',c.id,'artist',jsonb_build_object('id',a.artist_id,'name',a.effective_display_name),
 'source',x.input->>'source','external_id',x.input->>'external_id','note',x.input#>>'{basis,note}',
 'evidence',x.evidence,'changes',x.preview->'changes','reason_code',x.reason_code,'reasons',x.reasons,
 'citations',coalesce((SELECT jsonb_agg(jsonb_build_object('url',v.url,'title','') ORDER BY ord)
 FROM jsonb_array_elements_text(x.input#>'{basis,citations}') WITH ORDINALITY v(url,ord)),'[]'))
 ELSE `+verificationIdentityJSON(ctx)+` END
 FROM picked c LEFT JOIN curation_model_exceptions x ON c.kind='resolve_artist_identity' AND x.id=c.id
 LEFT JOIN curation_pending_items p ON c.kind<>'resolve_artist_identity' AND p.id=c.id`+identityProfileJoinsSQL+`
 LEFT JOIN release_effective r ON r.id=c.release_id ORDER BY c.occurred_at DESC,c.id DESC,c.kind`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items, places := []identityCandidateRow{}, []candidatePlace{}
	for rows.Next() {
		var place candidatePlace
		row := identityCandidateRow{Kind: "identity", KeyPairs: []ArtistKeyPair{}}
		if err := rows.Scan(&place.key, &place.at, &row.Identity); err != nil {
			return nil, nil, err
		}
		items, places = append(items, row), append(places, place)
	}
	return items, places, rows.Err()
}

// ReadVerificationIdentity 与候选列表共用可见性及证据投影，供独立审查按项读取。
func (s *Store) ReadVerificationIdentity(ctx context.Context, id string) (releaseID string, revision int64, evidence json.RawMessage, err error) {
	err = s.database.QueryRowContext(ctx, identityRowsSQL+` SELECT r.id,r.edit_revision,`+verificationIdentityJSON(ctx)+`
 FROM identity_rows c JOIN curation_pending_items p ON p.id=c.id JOIN release_effective r ON r.id=c.release_id`+identityProfileJoinsSQL+`
 WHERE c.id=$1 AND c.kind IN ('verify_artist_credit','verify_artist_merge')`, id).Scan(&releaseID, &revision, &evidence)
	return
}
