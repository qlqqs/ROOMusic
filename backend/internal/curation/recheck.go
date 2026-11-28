package curation

import (
	"context"
	"database/sql"
	"encoding/json"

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
