package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const visibleReleasesCTE = `WITH visible AS (` + catalog.VisibleReleaseIDsSQL + `)`
const shelvedFilterSQL = `p.status='shelved' AND p.artist_web_generation IS NULL AND ` + PendingTargetVisibleSQL

func (w *Writer) ShelvedItems(ctx context.Context, page, size int) (json.RawMessage, error) {
	var data []byte
	err := w.db.QueryRowContext(ctx, visibleReleasesCTE+`, shelved AS (
 SELECT p.id,p.target_id release_id,r.title,coalesce(nullif(r.album_artist,''),r.artist,'') artist,
 coalesce(p.model_stop_code,CASE WHEN p.shelved_reason IN ('unhandled','item_limit') THEN p.shelved_reason ELSE 'shelved' END) reason,coalesce(p.shelved_reason,'') detail,p.updated_at shelved_at
 FROM curation_pending_items p JOIN release_effective r ON r.id=p.target_id WHERE `+shelvedFilterSQL+`)
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(i) ORDER BY shelved_at DESC,id)
 FROM (SELECT * FROM shelved ORDER BY shelved_at DESC,id LIMIT $2 OFFSET ($1::int-1)*$2) i),'[]'),
 'pagination',jsonb_build_object('page',$1::int,'page_size',$2::int,'total',(SELECT count(*) FROM shelved)))`, page, size).Scan(&data)
	return data, err
}

// 批量命令与计数收据一同提交，同一管理员重发原键时读取第一次的结果。
func (w *Writer) RetryCuration(ctx context.Context, actor, key, scope string) (int, error) {
	if scope != "musicbrainz_fields" && scope != "releases" && scope != "shelved" && !uuid.Valid(scope) {
		return 0, operations.Invalid("invalid_input", "待定项编号无效")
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
 attempts=0,empty_count=0,review_retries=0,single_request=false,model_stop_code=NULL,shelved_reason=NULL,
 conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,updated_at=now()
 WHERE `+shelvedFilterSQL+` AND ($1='shelved' OR p.id::text=$1)`, scope)
		}
	})
}

// 先在全部历史结论中找出每个问题的最新项，再判断它能否重开。
// 本地辅助按每个成员发行排位，任一成员已有更新的问题就淘汰整个旧项。
const unsettledJudgementsCTE = visibleReleasesCTE + `, questions AS (
 SELECT p.id,p.created_at,CASE p.kind
 WHEN 'verify_name' THEN ARRAY[p.kind,p.target_id::text,p.evidence->>'field',NULLIF(p.evidence->>'track_id','')]
 WHEN 'release_merge' THEN ARRAY[p.kind,p.candidates->0->>'release_id']
 WHEN 'local_cleanup' THEN ARRAY[p.kind,member.id]
 ELSE ARRAY['artist_pair',p.evidence->>'pair_low',p.evidence->>'pair_high'] END AS question
 FROM curation_pending_items p
 LEFT JOIN LATERAL jsonb_array_elements_text(CASE WHEN p.kind='local_cleanup' THEN p.evidence->'release_ids' END) member(id) ON true
 WHERE p.kind IN ('verify_name','verify_artist_credit','verify_artist_merge','release_merge','local_cleanup') AND p.artist_web_generation IS NULL
), ranked AS (
 SELECT id,row_number() OVER (PARTITION BY question ORDER BY created_at DESC,id DESC) AS position
 FROM questions
), latest AS (
 SELECT id FROM ranked GROUP BY id HAVING bool_and(position=1)
), eligible AS (
 SELECT p.id,p.kind,p.created_at,
 CASE WHEN p.kind IN ('release_merge','local_cleanup') THEN p.target_id ELSE p.id END AS open_key
 FROM latest JOIN curation_pending_items p USING(id)
 WHERE ` + unsettledJudgementStatusSQL + ` AND ` + PendingTargetVisibleSQL + `
 AND (p.kind<>'local_cleanup' OR p.rule_version=$1)
 AND (p.kind<>'verify_name' OR EXISTS (SELECT FROM curation_work_states s
 WHERE s.subject='release' AND s.target_id=p.target_id AND s.identity_digest=p.identity_digest))
 AND (p.kind NOT IN ('release_merge','local_cleanup') OR NOT EXISTS (SELECT FROM curation_pending_items peer
 WHERE peer.target_type=p.target_type AND peer.target_id=p.target_id AND peer.kind=p.kind AND peer.id<>p.id AND peer.status<>'resolved'))
), reopen AS (
 SELECT DISTINCT ON (kind,open_key) id FROM eligible ORDER BY kind,open_key,created_at DESC,id DESC
)`

const unsettledJudgementStatusSQL = `(p.status='shelved' OR (p.status='resolved' AND p.resolution='undetermined'))`

func (w *Writer) CountUnsettledJudgements(ctx context.Context) (int, error) {
	var count int
	err := w.db.QueryRowContext(ctx, unsettledJudgementsCTE+` SELECT count(*) FROM reopen`, LocalRuleVersion).Scan(&count)
	return count, err
}

// QueueUnsettledJudgements 也供全库重扫在阶段切换的事务中调用。
func QueueUnsettledJudgements(ctx context.Context, tx *sql.Tx, runID string) (sql.Result, error) {
	return tx.ExecContext(ctx, unsettledJudgementsCTE+` UPDATE curation_pending_items p SET
 evidence=p.evidence||jsonb_build_object('redo',jsonb_build_object('run',$2::uuid,'prior_status',p.status,
 'prior_resolution',p.resolution,'prior_resolved_at',p.resolved_at,'prior_conversation_id',p.conversation_id,
 'prior_shelved_reason',p.shelved_reason,'prior_model_stop_code',p.model_stop_code)),
 status=CASE WHEN route IN ('lookup','web') THEN 'waiting_route' ELSE 'waiting_model' END,
 resolution=NULL,resolved_at=NULL,attempts=0,empty_count=0,review_retries=0,single_request=false,
 model_stop_code=NULL,shelved_reason=NULL,conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,
 reset_item_usage_on_claim=true,claim_source_recovery_at=NULL,updated_at=now()
 FROM reopen WHERE p.id=reopen.id AND `+unsettledJudgementStatusSQL, LocalRuleVersion, runID)
}

func (w *Writer) RedoJudgements(ctx context.Context, actor, key, mode string) (apicontract.JudgementRedoResult, error) {
	if mode != apicontract.JudgementUnsettled {
		return apicontract.JudgementRedoResult{}, operations.Invalid("invalid_input", "重判方式无效")
	}
	count, err := w.retryWithReceipt(ctx, actor, key, "judge/"+mode, func(tx *sql.Tx) (sql.Result, error) {
		return QueueUnsettledJudgements(ctx, tx, strings.TrimSpace(key))
	})
	return apicontract.JudgementRedoResult{Count: count, Reopened: count}, err
}

func (w *Writer) retryWithReceipt(ctx context.Context, actor, key, scope string, retry func(*sql.Tx) (sql.Result, error)) (int, error) {
	key, ok := operations.NormalizeKey(key)
	if !ok {
		return 0, operations.Invalid("invalid_input", "请求需要 Idempotency-Key（UUID）")
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, `INSERT INTO curation_recheck_receipts(actor_id,request_key,scope) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, actor, key, scope)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 0, err
	}
	var count int
	if n == 0 {
		var saved string
		err = tx.QueryRowContext(ctx, `SELECT scope,count FROM curation_recheck_receipts WHERE actor_id=$1 AND request_key=$2`, actor, key).Scan(&saved, &count)
		if err != nil {
			return 0, err
		}
		if saved != scope {
			return 0, operations.Conflict("idempotency_conflict", "幂等键已用于其他请求")
		}
		return count, tx.Commit()
	}
	r, err = retry(tx)
	if err != nil {
		return 0, err
	}
	n, err = r.RowsAffected()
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
