package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 核对项和实际关联、合并或不同身份记录在一次撤销事务内恢复。
func restoreVerificationDecision(ctx context.Context, tx *sql.Tx, op string) (bool, error) {
	var prior, before, after []byte
	var id, verdict string
	var proposal sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT pending_item_id,verdict,prior,pair_before,pair_after,prior->>'proposal'
 FROM curation_verification_decisions WHERE operation_id=$1`, op).Scan(&id, &verdict, &prior, &before, &after, &proposal)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE curation_pending_items p SET status=$3::jsonb->>'status',resolution=$3::jsonb->>'resolution',
 resolved_at=($3::jsonb->>'resolved_at')::timestamptz,decision_operation_id=($3::jsonb->>'decision_operation_id')::uuid,
 shelved_reason=$3::jsonb->>'shelved_reason',shelved_reason_en=$3::jsonb->>'shelved_reason_en',model_stop_code=$3::jsonb->>'model_stop_code',updated_at=now(),
 evidence=(evidence-ARRAY['decision_reason','rejudge'])||jsonb_strip_nulls(jsonb_build_object('decision_reason',$3::jsonb->'reason','rejudge',$3::jsonb->'rejudge'))
 FROM curation_verification_decisions d WHERE p.id=$1 AND d.operation_id=$2 AND p.decision_operation_id=d.operation_id
 AND p.status='resolved' AND p.updated_at=d.decided_at`, id, op, prior)
	if err = requireChanged(res, err, "revert_conflict", i18n.T("核对项已被重新处理。", "The verification item has been processed again.")); err != nil {
		return false, err
	}
	if verdict == "same" && proposal.Valid {
		res, err = tx.ExecContext(ctx, `UPDATE curation_artist_credit_proposals SET status=$2 WHERE id=$1 AND status='accepted'`, id, proposal.String)
		if err = requireChanged(res, err, "revert_conflict", i18n.T("署名建议已重新处理。", "The credit suggestion has been processed again.")); err != nil {
			return false, err
		}
	}
	if string(before) != string(after) {
		if after != nil {
			res, err = tx.ExecContext(ctx, `DELETE FROM curation_artist_negative_pairs n WHERE name_low=$1::jsonb->>'name_low' AND name_high=$1::jsonb->>'name_high' AND to_jsonb(n)=$1::jsonb`, after)
			if err = requireChanged(res, err, "revert_conflict", i18n.T("不同身份记录已变化。", "The record that identifies these as different artists has changed.")); err != nil {
				return false, err
			}
		}
		if before != nil {
			res, err = tx.ExecContext(ctx, `INSERT INTO curation_artist_negative_pairs SELECT * FROM jsonb_populate_record(NULL::curation_artist_negative_pairs,$1) ON CONFLICT DO NOTHING`, before)
			if err = requireChanged(res, err, "revert_conflict", i18n.T("不同身份记录已变化。", "The record that identifies these as different artists has changed.")); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

type VerificationDecisionOperations struct{}

func (VerificationDecisionOperations) Type() string { return operations.TypeVerificationDecision }
func (VerificationDecisionOperations) Revert(ctx context.Context, tx *sql.Tx, _ string, r operations.Record) (operations.Outcome, error) {
	release, err := governance.LockAutoReleaseForRevert(ctx, tx, r.TargetID)
	if err != nil {
		return operations.Outcome{}, err
	}
	restored, err := restoreVerificationDecision(ctx, tx, r.ID)
	if err != nil {
		return operations.Outcome{}, err
	}
	if !restored {
		return operations.Outcome{}, operations.Conflict("revert_conflict", i18n.T("无法取得核对项的原始状态。", "The original state of the verification item could not be retrieved."))
	}
	return externalOutcome(ctx, release, r.After, r.Before)
}
func (VerificationDecisionOperations) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	ids := make([]string, 0, len(records))
	for _, r := range records {
		ids = append(ids, r.TargetID)
	}
	releases, err := governance.LoadOperationReleases(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT d.operation_id FROM curation_pending_items p JOIN curation_verification_decisions d ON d.operation_id=p.decision_operation_id
 WHERE p.target_id=ANY($1::uuid[]) AND p.status='resolved' AND p.updated_at=d.decided_at`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	active := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		active[id] = true
	}
	result := make(map[string]operations.Description, len(records))
	for _, r := range records {
		raw := r.After
		if r.Type == operations.TypeRevert {
			raw = r.Before
		}
		var change struct {
			Kind string `json:"kind"`
			VerificationDecision
		}
		if err = json.Unmarshal(raw, &change); err != nil {
			return nil, err
		}
		change.Kind = operations.TypeVerificationDecision
		d := operations.Description{Changes: change, Revertible: active[r.ID]}
		if rel, ok := releases[r.TargetID]; ok {
			d.Release = &rel
		}
		result[r.ID] = d
	}
	return result, rows.Err()
}
func (VerificationDecisionOperations) PreviewRevert(ctx context.Context, _ operations.Queryer, r operations.Record) ([]operations.PreviewChange, error) {
	return []operations.PreviewChange{{Field: i18n.T("身份核对", "Identity verification").In(i18n.FromContext(ctx)), Before: r.After, After: r.Before}}, nil
}

type verificationMergeKind struct{ operations.Kind }

func WithVerificationMergeUndo(kind operations.Kind) operations.Kind {
	if kind.Type() == operations.TypeArtistMerge {
		return verificationMergeKind{kind}
	}
	return kind
}
func (k verificationMergeKind) Revert(ctx context.Context, tx *sql.Tx, id string, r operations.Record) (operations.Outcome, error) {
	out, err := k.Kind.Revert(ctx, tx, id, r)
	if err == nil {
		_, err = restoreVerificationDecision(ctx, tx, r.ID)
	}
	return out, err
}
