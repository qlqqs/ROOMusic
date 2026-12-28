package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 调用方已锁定待定项，结案、更新提案和排查合并共用同一事务。
func closeSupersededCredit(ctx context.Context, tx *sql.Tx, item PendingItem, premise string, candidate VerificationCandidate) error {
	reason := i18n.T("这一项的依据已变化，已移出待处理。", "The evidence has changed. This item was removed from the inbox.")
	if premise == creditAlreadyLinked {
		reason = i18n.T("本地艺人已对应这个 MusicBrainz 艺人，已按同一身份结案。", "The local artist is already linked to this MusicBrainz artist. Closed as the same artist.")
		if item.Status == "in_progress" {
			if err := countModelAnswer(ctx, tx, item.ID, item.ConversationID); err != nil {
				return err
			}
		}
	}
	raw, err := json.Marshal(i18n.Stored(reason))
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution=$3,resolved_at=now(),updated_at=now(),
 shelved_reason=NULL,shelved_reason_en=NULL,model_stop_code=NULL,conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,
 claim_source_recovery_at=NULL,evidence=(evidence-'rejudge')||jsonb_build_object('decision_reason',$4::jsonb)
 WHERE id=$1 AND status=$2 AND (status<>'resolved' OR resolution='undetermined')`, item.ID, item.Status, premise, raw)
	if err := requireChanged(result, err, "item_stale", i18n.T("待定项状态已变更。", "The pending item status has changed.")); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE curation_model_exceptions SET status='superseded',decided_at=now(),decided_by=NULL
 WHERE pending_item_id=$1 AND status='open'`, item.ID); err != nil {
		return err
	}
	if premise == creditAlreadyLinked {
		// 提案刷新后，合并排查须使用本次采纳的名字和别名。
		err := tx.QueryRowContext(ctx, `UPDATE curation_artist_credit_proposals SET status='accepted'
 WHERE id=$1 AND status='open' RETURNING evidence`, item.ID).Scan(&item.Evidence)
		if errors.Is(err, sql.ErrNoRows) {
			return staleVerification()
		}
		if err != nil {
			return err
		}
		return queueCreditMerges(ctx, tx, item, candidate)
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_artist_credit_proposals SET status='stale' WHERE id=$1 AND status='open'`, item.ID)
	return err
}

const sweepCreditItemsSQL = `i.kind='verify_artist_credit' AND i.artist_web_generation IS NULL
 AND (i.status IN ('waiting_model','waiting_route','shelved') OR (i.status='resolved' AND i.resolution='undetermined'))`

// CloseSupersededCreditItems 先分批筛选编号，再逐项加锁复核，跳过正在领取或判定的项。
func (w *Writer) CloseSupersededCreditItems(ctx context.Context) (int, error) {
	const batchSize = 128
	closed := 0
	after := ""
	for {
		ids, err := modelStrings(w.db.QueryContext(ctx, `SELECT i.id FROM curation_pending_items i
 LEFT JOIN curation_artist_credit_proposals p ON p.id=i.id
 LEFT JOIN curation_work_states s ON s.subject='release' AND s.target_id=p.release_id
 WHERE `+sweepCreditItemsSQL+` AND ($1='' OR i.id>NULLIF($1,'')::uuid)
 AND (p.status IS DISTINCT FROM 'open' OR s.identity_digest IS DISTINCT FROM p.identity_digest
 OR i.identity_digest IS DISTINCT FROM p.identity_digest OR NOT `+proposalSourceExists+`
 OR EXISTS(SELECT FROM external_links l WHERE l.object_type='artist' AND l.object_id=i.identity_artist_a::uuid AND l.source='musicbrainz')
 OR EXISTS(SELECT FROM artist_overrides o WHERE o.artist_id=i.identity_artist_a::uuid AND o.redirect_artist_id IS NOT NULL)
 OR EXISTS(SELECT FROM curation_suppressions x WHERE x.target_type='artist' AND x.target_id=i.identity_artist_a::uuid AND x.subject='external_link'
  AND x.value->>'source'='musicbrainz' AND x.value->>'external_id'=p.evidence->'external'->>'artist_id'))
 ORDER BY i.id LIMIT $2`, after, batchSize))
		if err != nil {
			return closed, err
		}
		for _, id := range ids {
			done, err := w.sweepCreditItem(ctx, id)
			if err != nil {
				return closed, err
			}
			if done {
				closed++
			}
		}
		if len(ids) < batchSize {
			return closed, nil
		}
		after = ids[len(ids)-1]
	}
}

func (w *Writer) sweepCreditItem(ctx context.Context, id string) (bool, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	item, err := scanPending(tx.QueryRowContext(ctx, `SELECT `+pendingColumns(ctx)+` FROM curation_pending_items i
 WHERE i.id=$1 AND `+sweepCreditItemsSQL+` FOR UPDATE SKIP LOCKED`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	candidate, premise, err := creditPremise(ctx, tx, item)
	if err != nil || premise == "" {
		return false, err
	}
	if err := closeSupersededCredit(ctx, tx, item, premise, candidate); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// CloseSupersededCredit 在原会话的领取范围内复核署名，返回实际结案或重排结果。
func (w *Writer) CloseSupersededCredit(ctx context.Context, item PendingItem, conversation string) (string, error) {
	if item.Kind != "verify_artist_credit" || item.ConversationID != conversation {
		return "", staleVerification()
	}
	return w.handleStaleVerification(ctx, item, "", nil)
}
