package governance

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLPendingEvidenceIdentityCandidates(t *testing.T) {
	f := newArtistFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	add := func(kind, status, resolution, releaseID, evidence string, age int) string {
		t.Helper()
		id := uuid.New()
		f.exec(`INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,evidence,
			resolution,resolved_at,shelved_reason,shelved_reason_en,updated_at)
			VALUES($1,'release',$2,$3,$4,1,'identity-candidate-test',$5::jsonb,NULLIF($6,''),
				CASE WHEN $4='resolved' THEN $7::timestamptz END,'合成理由','synthetic reason',$7)`,
			id, releaseID, kind, status, evidence, resolution, now.Add(time.Duration(age)*time.Minute))
		return id
	}
	f.exec("INSERT INTO curation_artist_negative_pairs(name_low,name_high,reason,model) VALUES('alpha','beta','合成','合成')")
	credit := add("verify_artist_credit", "shelved", "", f.first.releaseID,
		fmt.Sprintf(`{"local":{"artist_id":%q,"track_id":%q},"external":{"credit_name":"Beta"},"decision_reason":"测试","state":"undetermined"}`, f.alpha, f.trackA), -4)
	merge := add("verify_artist_merge", "shelved", "", f.first.releaseID,
		fmt.Sprintf(`{"artist_a":%q,"artist_b":%q,"pair_low":"alpha","pair_high":"beta","rejudge":true,"before":"Alpha","after":"Beta","field":"artist"}`, f.alpha, f.beta), -3)
	add("verify_artist_merge", "shelved", "", f.second.releaseID,
		fmt.Sprintf(`{"artist_a":%q,"artist_b":%q,"pair_low":"alpha","pair_high":"beta"}`, f.alpha, f.beta), -2)
	add("verify_artist_credit", "resolved", "undetermined", f.second.releaseID, `{"state":"shelved"}`, -1)
	add("verify_artist_credit", "shelved", "", f.second.releaseID, fmt.Sprintf(`{"local":{"artist_id":%q}}`, uuid.New()), -1)

	pending, exception := uuid.New(), uuid.New()
	f.exec(`INSERT INTO curation_pending_items(id,target_type,artist_id,kind,status,rule_version,input_digest,evidence)
		VALUES($1,'artist',$2,'artist_identity','waiting_model',1,'identity-candidate-test','{}')`, pending, f.alpha)
	f.exec(`INSERT INTO curation_model_exceptions(id,pending_item_id,tool,input,preview,provider,reason_code,evidence,created_at)
		VALUES($1,$2,'resolve_artist_identity','{"source":"synthetic","external_id":"123","basis":{"citations":["https://example.test"]}}',
			'{"changes":[]}','synthetic','unverified_fact','{}',$3)`, exception, pending, now)

	for _, language := range []i18n.Locale{i18n.ZhCN, i18n.En} {
		t.Run(string(language), func(t *testing.T) {
			ctx := i18n.WithLocale(t.Context(), language)
			tx, err := f.database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			for page, want := range [][]string{{exception, merge}, {credit}} {
				old, err := legacyReadIdentityCandidates(ctx, tx, page+1, 2)
				if err != nil {
					t.Fatal(err)
				}
				got, err := readIdentityCandidates(ctx, tx, page+1, 2)
				if err != nil {
					t.Fatal(err)
				}
				if len(old) != len(got) {
					t.Fatalf("第 %d 页旧列表 %d 项，新列表 %d 项", page+1, len(old), len(got))
				}
				ids := make([]string, 0, len(got))
				for i, row := range got {
					var item struct {
						PendingItemID string `json:"pending_item_id"`
						ExceptionID   string `json:"exception_id"`
					}
					if err := json.Unmarshal(row.Identity, &item); err != nil {
						t.Fatal(err)
					}
					ids = append(ids, item.PendingItemID+item.ExceptionID)
					if !bytes.Equal(old[i].Identity, row.Identity) {
						t.Errorf("第 %d 页第 %d 项，旧=%s，新=%s", page+1, i+1, old[i].Identity, row.Identity)
					}
				}
				if !slices.Equal(ids, want) {
					t.Errorf("第 %d 页返回 %v，期望 %v", page+1, ids, want)
				}
			}
		})
	}
}

// 身份候选列表的 SQL 来自提交 3a938446。
const legacyIdentityRowsSQL = visibleCandidateArtistsSQL + `, identity_rows AS (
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

const legacyIdentityCandidatesSQL = legacyIdentityRowsSQL + `, candidates AS (
 SELECT * FROM identity_rows WHERE kind='resolve_artist_identity' OR input->>'state'='shelved')`

func legacyVerificationIdentityJSON(ctx context.Context) string {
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

func legacyReadIdentityCandidates(ctx context.Context, tx *sql.Tx, page, size int, positions ...int) ([]identityCandidateRow, error) {
	window, args := candidateWindow("candidates", identityOrder, page, size, positions)
	rows, err := tx.QueryContext(ctx, legacyIdentityCandidatesSQL+`, paged AS MATERIALIZED (`+window+` )
 SELECT CASE WHEN c.kind='resolve_artist_identity' THEN jsonb_build_object(
 'kind',c.kind,'exception_id',c.id,'artist',jsonb_build_object('id',a.artist_id,'name',a.effective_display_name),
 'source',c.input->>'source','external_id',c.input->>'external_id','note',c.input#>>'{basis,note}',
 'evidence',c.input->'evidence','changes',c.input->'changes','reason_code',c.input->'reason_code','reasons',c.input->'reasons',
 'citations',coalesce((SELECT jsonb_agg(jsonb_build_object('url',v.url,'title','') ORDER BY ord)
 FROM jsonb_array_elements_text(c.input#>'{basis,citations}') WITH ORDINALITY v(url,ord)),'[]'))
 ELSE `+legacyVerificationIdentityJSON(ctx)+` END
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
