package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const visibleReleasesCTE = `WITH visible AS (` + catalog.VisibleReleaseIDsSQL + `)`
const shelvedFilterSQL = `p.status='shelved' AND p.artist_web_generation IS NULL AND ` + PendingReviewItemSQL

func (w *Writer) ShelvedItems(ctx context.Context, page, size int) (json.RawMessage, error) {
	var data []byte
	err := w.db.QueryRowContext(ctx, visibleReleasesCTE+`, shelved AS (
 SELECT p.id,p.target_id release_id,r.title,coalesce(nullif(r.album_artist,''),r.artist,'') artist,
 coalesce(p.model_stop_code,CASE WHEN p.shelved_reason IN ('unhandled','item_limit') THEN p.shelved_reason ELSE 'shelved' END) reason,coalesce(CASE WHEN $3='en' THEN p.shelved_reason_en END,p.shelved_reason,'') detail,p.updated_at shelved_at
 FROM curation_pending_items p JOIN release_effective r ON r.id=p.target_id WHERE `+shelvedFilterSQL+`)
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(i) ORDER BY shelved_at DESC,id)
 FROM (SELECT * FROM shelved ORDER BY shelved_at DESC,id LIMIT $2 OFFSET ($1::int-1)*$2) i),'[]'),
 'pagination',jsonb_build_object('page',$1::int,'page_size',$2::int,'total',(SELECT count(*) FROM shelved)))`, page, size, i18n.FromContext(ctx)).Scan(&data)
	return data, err
}

// 批量命令与计数收据一同提交，同一管理员重发原键时读取第一次的结果。
func (w *Writer) RetryCuration(ctx context.Context, actor, key, scope string) (int, error) {
	if scope != "musicbrainz_fields" && scope != "releases" && scope != "shelved" && !uuid.Valid(scope) {
		return 0, operations.Invalid("invalid_input", i18n.T("待定项编号无效。", "The pending item ID is invalid."))
	}
	return w.retryWithReceipt(ctx, actor, key, scope, func(tx *sql.Tx) (sql.Result, error) {
		if scope == "musicbrainz_fields" {
			return tx.ExecContext(ctx, `INSERT INTO curation_work_states AS s(subject,target_id,rule_version,input_digest,status,queue_release_id,needs_work,result)
 SELECT 'release',l.object_id,0,'','pending',l.object_id,true,
 jsonb_build_object('snapshot_fields_request',jsonb_build_object('edition',l.external_id,'key',$1::text))
 FROM external_links l JOIN curation_eligible_releases e ON e.id=l.object_id
 WHERE l.source='musicbrainz' AND l.object_type='release'
 ON CONFLICT(subject,target_id) DO UPDATE SET result=s.result||excluded.result,needs_work=true,updated_at=now(),
 patrol_revision=s.patrol_revision+1
 WHERE NOT s.result ? 'snapshot_fields_request'
 AND (s.result->>'snapshot_fields' IS DISTINCT FROM excluded.result->'snapshot_fields_request'->>'edition'
 OR s.result->'snapshot_fields_version' IS DISTINCT FROM to_jsonb($2::integer))`, key, SnapshotFieldsVersion)
		}
		if scope == "releases" {
			return tx.ExecContext(ctx, visibleReleasesCTE+" "+queueRecheckSQL)
		} else {
			return tx.ExecContext(ctx, visibleReleasesCTE+` UPDATE curation_pending_items p SET
 status=CASE WHEN route IN ('lookup','web') THEN 'waiting_route' ELSE 'waiting_model' END,
 attempts=0,empty_count=0,review_retries=0,single_request=false,model_stop_code=NULL,shelved_reason=NULL,shelved_reason_en=NULL,
 conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,updated_at=now()
 WHERE `+shelvedFilterSQL+` AND ($1='shelved' OR p.id::text=$1)`, scope)
		}
	})
}

// 先在全部历史结论中找出每个问题的最新项，再判断它能否重开。
// 本地辅助按每个成员发行排位，任一成员已有更新的问题就淘汰整个旧项。
const latestJudgementsCTE = visibleReleasesCTE + `, questions AS (
 SELECT p.id,p.created_at,CASE p.kind
 WHEN 'verify_name' THEN ARRAY[p.kind,p.target_id::text,p.evidence->>'field',NULLIF(p.evidence->>'track_id','')]
 WHEN 'release_merge' THEN ARRAY[p.kind,p.candidates->0->>'release_id']
 WHEN 'local_cleanup' THEN ARRAY[p.kind,member.id]
 ELSE ARRAY['artist_pair',
 coalesce(p.evidence->>'pair_low',least(coalesce(p.evidence->>'before',p.evidence#>>'{local,name}'),coalesce(p.evidence->>'after',p.evidence#>>'{external,credit_name}'))),
 coalesce(p.evidence->>'pair_high',greatest(coalesce(p.evidence->>'before',p.evidence#>>'{local,name}'),coalesce(p.evidence->>'after',p.evidence#>>'{external,credit_name}')))] END AS question
 FROM curation_pending_items p
 LEFT JOIN LATERAL jsonb_array_elements_text(CASE WHEN p.kind='local_cleanup' THEN p.evidence->'release_ids' END) member(id) ON true
 WHERE p.kind IN ('verify_name','verify_artist_credit','verify_artist_merge','release_merge','local_cleanup') AND p.artist_web_generation IS NULL
), ranked AS (
 SELECT id,row_number() OVER (PARTITION BY question ORDER BY created_at DESC,id DESC) AS position
 FROM questions
), latest AS (
 SELECT id FROM ranked GROUP BY id HAVING bool_and(position=1)
)`

func reopenJudgementsCTE(status string) string {
	return latestJudgementsCTE + `, eligible AS (
 SELECT p.id,p.kind,p.created_at,
 CASE WHEN p.kind IN ('release_merge','local_cleanup') THEN p.target_id ELSE p.id END AS open_key
 FROM latest JOIN curation_pending_items p USING(id)
 WHERE ` + status + ` AND ` + PendingTargetVisibleSQL + `
 AND (p.kind<>'local_cleanup' OR p.rule_version=$1)
 AND (p.kind<>'verify_name' OR EXISTS (SELECT FROM curation_work_states s
 WHERE s.subject='release' AND s.target_id=p.target_id AND s.identity_digest=p.identity_digest))
 AND (p.kind NOT IN ('release_merge','local_cleanup') OR NOT EXISTS (SELECT FROM curation_pending_items peer
 WHERE peer.target_type=p.target_type AND peer.target_id=p.target_id AND peer.kind=p.kind AND peer.id<>p.id AND peer.status<>'resolved'))
), reopen AS (
 SELECT DISTINCT ON (kind,open_key) id FROM eligible ORDER BY kind,open_key,created_at DESC,id DESC
)`
}

const allJudgementStatusSQL = `(NOT EXISTS(SELECT FROM curation_model_exceptions x WHERE x.pending_item_id=p.id AND x.status='accepted')
 AND NOT EXISTS(SELECT FROM curation_verification_decisions d WHERE d.pending_item_id=p.id AND d.operation_id=p.decision_operation_id
 AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=d.operation_id))
 AND (p.status='shelved' OR (p.status='resolved' AND (p.resolution IN ('undetermined','kept')
 OR (p.resolution='different' AND p.kind IN ('verify_artist_credit','verify_artist_merge'))))))`
const unsettledJudgementStatusSQL = `(p.status='shelved' OR (p.status='resolved' AND p.resolution='undetermined'))`

func (w *Writer) CountUnsettledJudgements(ctx context.Context) (int, error) {
	var count int
	err := w.db.QueryRowContext(ctx, reopenJudgementsCTE(unsettledJudgementStatusSQL)+` SELECT count(*) FROM reopen`, LocalRuleVersion).Scan(&count)
	return count, err
}

// QueueUnsettledJudgements 也供全库重扫在阶段切换的事务中调用。
func QueueUnsettledJudgements(ctx context.Context, tx *sql.Tx, runID string) (sql.Result, error) {
	return queueReopenedJudgements(ctx, tx, runID, unsettledJudgementStatusSQL)
}
func queueReopenedJudgements(ctx context.Context, tx *sql.Tx, runID, status string) (sql.Result, error) {
	return tx.ExecContext(ctx, reopenJudgementsCTE(status)+` UPDATE curation_pending_items p SET
 evidence=(p.evidence-'rejudge')||CASE WHEN p.resolution='different' OR p.status='shelved' AND p.evidence @> '{"rejudge":true}' THEN '{"rejudge":true}'::jsonb ELSE '{}'::jsonb END||jsonb_build_object('redo',jsonb_build_object('run',$2::uuid,'prior_status',p.status,
 'prior_resolution',p.resolution,'prior_resolved_at',p.resolved_at,'prior_conversation_id',p.conversation_id,
 'prior_shelved_reason',p.shelved_reason,'prior_shelved_reason_en',p.shelved_reason_en,'prior_model_stop_code',p.model_stop_code)),
 status=CASE WHEN route IN ('lookup','web') THEN 'waiting_route' ELSE 'waiting_model' END,
 resolution=NULL,resolved_at=NULL,attempts=0,empty_count=0,review_retries=0,single_request=false,
 model_stop_code=NULL,shelved_reason=NULL,shelved_reason_en=NULL,conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,
 reset_item_usage_on_claim=true,claim_source_recovery_at=NULL,updated_at=now()
 FROM reopen WHERE p.id=reopen.id AND `+status, LocalRuleVersion, runID)
}

func (w *Writer) RedoJudgements(ctx context.Context, actor, key, mode string) (apicontract.JudgementRedoResult, error) {
	if mode == apicontract.JudgementAll {
		return w.redoAllJudgements(ctx, actor, key)
	}
	if mode != apicontract.JudgementUnsettled {
		return apicontract.JudgementRedoResult{}, operations.Invalid("invalid_input", i18n.T("重判方式无效。", "The reassessment mode is invalid."))
	}
	count, err := w.retryWithReceipt(ctx, actor, key, "judge/"+mode, func(tx *sql.Tx) (sql.Result, error) {
		return QueueUnsettledJudgements(ctx, tx, strings.TrimSpace(key))
	})
	return apicontract.JudgementRedoResult{Count: count, Reopened: count}, err
}

func (w *Writer) retryWithReceipt(ctx context.Context, actor, key, scope string, retry func(*sql.Tx) (sql.Result, error)) (int, error) {
	key, ok := operations.NormalizeKey(key)
	if !ok {
		return 0, operations.Invalid("invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key header with a UUID."))
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	fresh, count, err := reserveRecheckReceipt(ctx, tx, actor, key, scope)
	if err != nil {
		return 0, err
	}
	if !fresh {
		return count, tx.Commit()
	}
	switch scope {
	case "correction/all", "releases/all", "judge/unsettled":
		if err := guardStandaloneRedo(ctx, tx); err != nil {
			return 0, err
		}
	}
	r, err := retry(tx)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 0, err
	}
	count = int(n)
	_, err = tx.ExecContext(ctx, `UPDATE curation_recheck_receipts SET count=$3 WHERE actor_id=$1 AND request_key=$2`, actor, key, count)
	if err != nil {
		return 0, err
	}
	return count, tx.Commit()
}

func reserveRecheckReceipt(ctx context.Context, tx *sql.Tx, actor, key, scope string) (bool, int, error) {
	r, err := tx.ExecContext(ctx, `INSERT INTO curation_recheck_receipts(actor_id,request_key,scope) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, actor, key, scope)
	if err != nil {
		return false, 0, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return false, 0, err
	}
	var count int
	if n == 0 {
		var saved string
		err = tx.QueryRowContext(ctx, `SELECT scope,count FROM curation_recheck_receipts WHERE actor_id=$1 AND request_key=$2`, actor, key).Scan(&saved, &count)
		if err != nil {
			return false, 0, err
		}
		if saved != scope {
			return false, 0, operations.Conflict("idempotency_conflict", i18n.T("此请求标识已用于其他操作。", "This request ID has already been used for another action."))
		}
		return false, count, nil
	}
	return true, 0, nil
}

// 原地重开按问题去重。影子逐项关联已执行的决定，同名艺人的后续题目仍可能属于另一条操作。
const shadowJudgementsSQL = `shadow AS (
 SELECT p.id,p.kind,p.target_id,p.rule_version,p.input_digest,p.evidence,p.candidates,p.conflicts,
 p.decision_operation_id,o.before_state,o.after_state
 FROM curation_pending_items p LEFT JOIN operations o ON o.id=p.decision_operation_id
 WHERE p.artist_web_generation IS NULL AND p.status='resolved' AND ((p.kind IN ('verify_name','verify_artist_credit','verify_artist_merge') AND p.resolution='model_verified')
 OR (p.kind='release_merge' AND p.resolution='model_merged'))
 AND NOT EXISTS(SELECT FROM curation_model_exceptions x WHERE x.pending_item_id=p.id AND x.status='accepted')
 AND NOT EXISTS(SELECT FROM curation_pending_items s WHERE s.kind='rejudge' AND s.status NOT IN ('resolved','shelved') AND s.evidence->>'of'=p.id::text)
 AND (p.decision_operation_id IS NULL OR (
 o.origin->>'provider_kind'='model' AND NOT o.origin ? 'confirmed_by' AND (o.origin->>'review_decision') IS DISTINCT FROM 'human'
 AND (p.kind<>'release_merge' OR (o.operation_type='release_auto_merge' AND o.origin->>'conversation_id'=p.conversation_id::text))
 AND NOT EXISTS(SELECT FROM operations r WHERE r.reverts_operation_id=o.id)))
 )`

type AllJudgementCounts struct {
	All         int            `json:"all"`
	Untraceable int            `json:"untraceable"`
	ByKind      map[string]int `json:"by_kind"`
}

func (w *Writer) CountAllJudgements(ctx context.Context) (AllJudgementCounts, error) {
	result := AllJudgementCounts{ByKind: map[string]int{}}
	rows, err := w.db.QueryContext(ctx, reopenJudgementsCTE(allJudgementStatusSQL)+", "+shadowJudgementsSQL+`
 SELECT kind,count(*) FILTER (WHERE traceable),count(*) FILTER (WHERE NOT traceable) FROM (
 SELECT p.kind,true traceable FROM reopen JOIN curation_pending_items p USING(id)
 UNION ALL SELECT kind,decision_operation_id IS NOT NULL FROM shadow) q GROUP BY kind`, LocalRuleVersion)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var n, skipped int
		if err := rows.Scan(&kind, &n, &skipped); err != nil {
			return result, err
		}
		result.ByKind[kind] = n
		result.All += n
		result.Untraceable += skipped
	}
	return result, rows.Err()
}

func (w *Writer) QueueAllJudgements(ctx context.Context, tx *sql.Tx, actor, runID string) (apicontract.JudgementRedoResult, error) {
	var result apicontract.JudgementRedoResult
	reopened, err := queueReopenedJudgements(ctx, tx, runID, allJudgementStatusSQL)
	if err != nil {
		return result, err
	}
	n, err := reopened.RowsAffected()
	if err != nil {
		return result, err
	}
	result.Reopened = int(n)
	rows, err := tx.QueryContext(ctx, "WITH "+shadowJudgementsSQL+`
 INSERT INTO curation_pending_items AS existing(target_type,target_id,kind,status,rule_version,input_digest,evidence)
 SELECT 'release',target_id,'rejudge','waiting_model',rule_version,input_digest,jsonb_build_object(
 'of',id,'of_kind',kind,'prior_verdict',CASE kind WHEN 'release_merge' THEN 'merge' WHEN 'verify_name' THEN 'typo' ELSE 'same' END,
 'operation_id',decision_operation_id,'requested_by',$1::uuid,'redo_run',$2::uuid,
 'snapshot',coalesce(evidence->'decision_snapshot',CASE WHEN kind<>'release_merge' THEN
 jsonb_build_object('kind',kind,'release_id',target_id,'evidence',evidence,'candidates',candidates,'conflicts',conflicts,'before',before_state,'after',after_state) END))
 FROM shadow WHERE decision_operation_id IS NOT NULL ORDER BY id
 ON CONFLICT ((evidence->>'of')) WHERE kind='rejudge' AND status<>'resolved' DO UPDATE
 SET evidence=excluded.evidence,status='waiting_model',conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,
 attempts=0,empty_count=0,review_retries=0,single_request=false,model_stop_code=NULL,shelved_reason=NULL,shelved_reason_en=NULL,
 reset_item_usage_on_claim=true,updated_at=now() WHERE existing.status='shelved'
 RETURNING id,evidence->>'operation_id',evidence->>'snapshot' IS NULL`, actor, runID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	type missingSnapshot struct{ id, op string }
	var historical []missingSnapshot
	for rows.Next() {
		var m missingSnapshot
		var missing bool
		if err := rows.Scan(&m.id, &m.op, &missing); err != nil {
			return result, err
		}
		if missing {
			historical = append(historical, m)
		}
		result.Rejudged++
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	rows.Close()
	for _, m := range historical {
		pair, err := w.readMergedReleaseEvidence(ctx, tx, m.op)
		if err != nil {
			var f *operations.Failure
			if !errors.As(err, &f) {
				return result, err
			}
			if _, err = finishRejudge(ctx, tx, m.id, "rejudge_failed", map[string]any{"outcome": "rejudge_failed:" + f.Code, "error_code": f.Code, "error_detail": f.Message.Zh}); err != nil {
				return result, err
			}
			continue
		}
		raw, err := json.Marshal(pair)
		if err != nil {
			return result, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET evidence=jsonb_set(evidence,'{snapshot}',jsonb_build_object('kind','release_merge','evidence',$2::jsonb)) WHERE id=$1`, m.id, raw); err != nil {
			return result, err
		}
	}
	result.Count = result.Reopened + result.Rejudged
	return result, nil
}

func (w *Writer) redoAllJudgements(ctx context.Context, actor, key string) (apicontract.JudgementRedoResult, error) {
	var result apicontract.JudgementRedoResult
	key, ok := operations.NormalizeKey(key)
	if !ok {
		return result, operations.Invalid("invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key header with a UUID."))
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	const scope = "judge/all"
	fresh, _, err := reserveRecheckReceipt(ctx, tx, actor, key, scope)
	if err != nil {
		return result, err
	}
	if fresh {
		if err := guardStandaloneRedo(ctx, tx); err != nil {
			return result, err
		}
		result, err = w.QueueAllJudgements(ctx, tx, actor, key)
		if err != nil {
			return result, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE curation_recheck_receipts SET count=$3 WHERE actor_id=$1 AND request_key=$2`, actor, key, result.Count); err != nil {
			return result, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO curation_match_revert_receipts(actor_id,request_key,scope,pages)
       VALUES($1,$2,$3,jsonb_build_object('reopened',$4::int,'rejudged',$5::int))
       ON CONFLICT DO NOTHING`, actor, key, scope, result.Reopened, result.Rejudged)
		if err != nil {
			return result, err
		}
	}
	var saved string
	err = tx.QueryRowContext(ctx, `SELECT scope,coalesce((pages->>'reopened')::int,0),coalesce((pages->>'rejudged')::int,0)
 FROM curation_match_revert_receipts WHERE actor_id=$1 AND request_key=$2`, actor, key).Scan(&saved, &result.Reopened, &result.Rejudged)
	if err != nil {
		return result, err
	}
	if saved != scope {
		return result, operations.Conflict("idempotency_conflict", i18n.T("此请求标识已用于其他操作。", "This request ID has already been used for another action."))
	}
	result.Count = result.Reopened + result.Rejudged
	return result, tx.Commit()
}
