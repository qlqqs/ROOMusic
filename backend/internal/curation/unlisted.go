package curation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const recheckEligibleSQL = `s.subject='release' AND EXISTS(SELECT FROM visible JOIN curation_eligible_releases USING(id) WHERE id=s.target_id)
 AND (EXISTS(SELECT FROM curation_active_match_dismissals d WHERE d.release_id=s.target_id)
 OR EXISTS(SELECT FROM curation_edition_matches m WHERE m.release_id=s.target_id AND (m.level='release_group' OR m.version_uncertain))
 OR s.status<>'matched' AND (s.status IN ('unmatched','conflict') OR EXISTS(SELECT FROM curation_pending_items p
 WHERE p.target_id=s.target_id AND p.status='shelved' AND p.artist_web_generation IS NULL AND ` + PendingTargetVisibleSQL + `)))`

const queueRecheckSQL = `UPDATE curation_work_states s SET needs_work=true,
 manual_requested_at=COALESCE(s.manual_requested_at,clock_timestamp()),next_attempt_at=LEAST(COALESCE(s.next_attempt_at,now()),now()),updated_at=now()
 WHERE ` + recheckEligibleSQL

// RecheckUnlisted 安排可见发行重查，包含未匹配、冲突、搁置以及可以精确换版的对应。
func (w *Writer) RecheckUnlisted(ctx context.Context, releaseID string) error {
	if !uuid.Valid(releaseID) {
		return operations.Invalid("invalid_input", "发行编号无效")
	}
	var visible, queued bool
	err := w.db.QueryRowContext(ctx, `WITH visible AS (`+catalog.VisibleReleaseIDsSQL+`), queued AS (
 `+queueRecheckSQL+` AND target_id=$1
 RETURNING target_id)
 SELECT EXISTS(SELECT FROM visible WHERE id=$1), EXISTS(SELECT FROM queued)`, releaseID).Scan(&visible, &queued)
	if err != nil {
		return err
	}
	if !visible {
		return operations.NotFound("not_found", "发行不存在")
	}
	if !queued {
		return operations.Conflict("not_unlisted", "当前发行没有可重新查询的匹配")
	}
	return nil
}

// FinishUnlisted 在同一事务校验模型领取的项、关闭它并登记一次程序重查。
func (w *Writer) FinishUnlisted(ctx context.Context, itemID, expectedIdentity, conversation, reason string) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var releaseID string
	err = tx.QueryRowContext(ctx, `SELECT target_id::text FROM curation_pending_items
 WHERE id=$1 AND kind IN ('release_match','recording_match') AND identity_digest=$2 AND status='in_progress' AND route IN ('lookup','web')
 AND conversation_id=NULLIF($3,'')::uuid FOR UPDATE`, itemID, expectedIdentity, conversation).Scan(&releaseID)
	if errors.Is(err, sql.ErrNoRows) {
		return operations.Conflict("item_stale", "待定项已变更")
	}
	if err != nil {
		return err
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{releaseID}, w.ArtworkExists)
	if err != nil {
		return err
	}
	if e, ok := entries[releaseID]; !ok || ReleaseIdentityDigest(e) != expectedIdentity {
		return operations.Conflict("item_stale", "发行识别依据已变化")
	}
	r, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET result=result-'route',updated_at=now()
 WHERE subject='release' AND target_id=$1 AND identity_digest=$2 AND status IN ('conflict','unmatched')`, releaseID, expectedIdentity)
	if err = requireChanged(r, err, "item_stale", "发行识别依据已变化"); err != nil {
		return err
	}
	if err = FinishFactualSuggestions(ctx, tx, itemID, conversation); err != nil {
		return err
	}
	if err = ResolvePendingItem(ctx, tx, itemID, conversation, "unlisted"); err != nil {
		return err
	}
	return tx.Commit()
}
