package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type VerificationDecision struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
}

type VerificationDecisionResult struct {
	OperationID   string `json:"operation_id,omitempty"`
	PendingItemID string `json:"pending_item_id"`
	Resolution    string `json:"resolution"`
}

// DecideVerification 先锁定幂等键，再读取项和证据；同键重放不依赖已结案的提案。
func (w *Writer) DecideVerification(ctx context.Context, id, actor, key string, in VerificationDecision, requestID string) (VerificationDecisionResult, error) {
	var out VerificationDecisionResult
	key, ok := operations.NormalizeKey(key)
	id = strings.ToLower(id)
	in.Reason = strings.TrimSpace(in.Reason)
	if !ok || !uuid.Valid(id) || in.Reason == "" || utf8.RuneCountInString(in.Reason) > 1000 || strings.ContainsRune(in.Reason, 0) {
		return out, operations.Invalid("invalid_input", i18n.T("核对项编号和请求标识须有效，理由须为 1 至 1,000 字。", "Provide valid verification item and request IDs and a reason of 1 to 1,000 characters."))
	}
	resolution := in.Verdict
	switch in.Verdict {
	case "same", "different":
	case "keep":
		resolution = "kept"
	default:
		return out, operations.Invalid("invalid_input", i18n.T("请选择同一艺人、不同艺人或保留现状。", "Choose whether the credits refer to the same artist or different artists, or keep them as they are."))
	}
	spec := operations.Spec{Type: operations.TypeVerificationDecision, ActorID: actor, Key: key, RequestID: requestID, Fingerprint: operations.Fingerprint([]any{operations.TypeVerificationDecision, id, in})}
	origin := operations.Origin{Source: "web", ConfirmedBy: actor, DecisionReason: in.Reason}
	if operations.HasReviewOrigin(ctx) {
		origin.Source = "chat"
	}
	ctx = WithManualSourceActor(ctx, actor)
	err := w.MatchWrite(ctx, origin, requestID, func(tx *sql.Tx, scoped *Writer) error {
		result, err := operations.ReplayInTx(ctx, tx, spec)
		if err != nil {
			return err
		}
		out = VerificationDecisionResult{PendingItemID: id, Resolution: resolution, OperationID: result.OperationID}
		if result.Replayed {
			return nil
		}
		if err = governance.LockCatalogWrites(ctx, tx); err != nil {
			return err
		}
		item, err := scanPending(tx.QueryRowContext(ctx, `SELECT `+pendingColumns(ctx)+` FROM curation_pending_items WHERE id=$1 FOR UPDATE`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return operations.NotFound("not_found", i18n.T("核对项不存在。", "Verification item not found."))
		}
		if err != nil {
			return err
		}
		if item.Kind != "verify_artist_credit" && item.Kind != "verify_artist_merge" {
			return operations.Invalid("invalid_input", i18n.T("该项不属于艺人身份核对。", "This item is outside artist identity verification."))
		}
		if item.Kind == "verify_artist_credit" && item.Status == "resolved" && item.Resolution != nil &&
			(*item.Resolution == creditAlreadyLinked || *item.Resolution == creditStale) {
			out.Resolution = *item.Resolution
			return nil
		}
		if item.Status != "shelved" && !(item.Status == "resolved" && item.Resolution != nil && *item.Resolution == "undetermined") {
			return operations.Conflict("item_stale", i18n.T("此核对项的状态已变化。", "The verification item status has changed."))
		}
		release, err := governance.LockAutoRelease(ctx, tx, item.TargetID)
		if err != nil {
			return err
		}
		if item.Kind == "verify_artist_credit" {
			candidate, premise, err := creditPremise(ctx, tx, item)
			if err != nil {
				return err
			}
			if premise != "" {
				out.Resolution = premise
				return closeSupersededCredit(ctx, tx, item, premise, candidate)
			}
		}
		var prior json.RawMessage
		err = tx.QueryRowContext(ctx, `SELECT jsonb_build_object('status',status,'resolution',resolution,'resolved_at',resolved_at,
    'reason',evidence->'decision_reason','rejudge',evidence->'rejudge','decision_operation_id',decision_operation_id,
    'shelved_reason',shelved_reason,'shelved_reason_en',shelved_reason_en,'model_stop_code',model_stop_code,'proposal',(SELECT status FROM curation_artist_credit_proposals WHERE id=p.id))
    FROM curation_pending_items p WHERE p.id=$1 AND EXISTS(SELECT FROM curation_eligible_releases WHERE id=p.target_id)`, id).Scan(&prior)
		if errors.Is(err, sql.ErrNoRows) {
			return staleVerification()
		}
		if err != nil {
			return err
		}
		var low, high string
		var oldPair, newPair json.RawMessage
		if in.Verdict == "different" || item.RejudgingDifferent() {
			low, high, err = negativeVerificationPair(ctx, tx, item, true)
			if err != nil {
				return err
			}
			oldPair, err = readDecisionPair(ctx, tx, low, high)
			if err != nil {
				return err
			}
		}
		if in.Verdict == "same" {
			plan, err := verificationPlan(ctx, tx, item, nil, "", true, nil)
			if err != nil {
				return err
			}
			write := verificationWrite{item: item, plan: plan, actor: actor, key: key, decisionFingerprint: spec.Fingerprint}
			out.OperationID, err = scoped.applyVerification(ctx, write, "", "manual_confirmation")
			if err != nil {
				return err
			}
		} else {
			result, err := scoped.runMatchOperation(ctx, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
				if in.Verdict == "different" {
					if oldPair != nil && !item.RejudgingDifferent() {
						return operations.Outcome{}, staleVerification()
					}
					if oldPair == nil {
						res, insertErr := tx.ExecContext(ctx, `INSERT INTO curation_artist_negative_pairs(name_low,name_high,reason,model) VALUES($1,$2,$3,'manual') ON CONFLICT DO NOTHING`, low, high, in.Reason)
						err = requireChanged(res, insertErr, "item_stale", i18n.T("此艺人组合已有其他核对结论。", "Another verification decision already exists for this artist pair."))
					}
				} else if item.RejudgingDifferent() {
					_, err = tx.ExecContext(ctx, `DELETE FROM curation_artist_negative_pairs WHERE name_low=$1 AND name_high=$2`, low, high)
				}
				if err != nil {
					return operations.Outcome{}, err
				}
				state, err := externalOutcome(ctx, release, map[string]any{"status": item.Status, "resolution": item.Resolution}, in)
				state.Response = VerificationDecisionResult{OperationID: op, PendingItemID: id, Resolution: resolution}
				return state, err
			})
			if err != nil {
				return err
			}
			out.OperationID = result.OperationID
		}
		if low != "" {
			newPair, err = readDecisionPair(ctx, tx, low, high)
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution=$2,resolved_at=now(),updated_at=now(),
   decision_operation_id=$3,shelved_reason=NULL,shelved_reason_en=NULL,model_stop_code=NULL,evidence=(evidence-'rejudge')||jsonb_build_object('decision_reason',$4::text)
   WHERE id=$1`, id, resolution, out.OperationID, in.Reason)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO curation_verification_decisions(operation_id,pending_item_id,verdict,reason,prior,pair_before,pair_after)
    VALUES($1,$2,$3,$4,$5,$6,$7)`, out.OperationID, id, in.Verdict, in.Reason, prior, oldPair, newPair)
		return err
	})
	return out, err
}

func readDecisionPair(ctx context.Context, tx *sql.Tx, low, high string) (json.RawMessage, error) {
	var pair json.RawMessage
	err := tx.QueryRowContext(ctx, `SELECT to_jsonb(n) FROM curation_artist_negative_pairs n WHERE name_low=$1 AND name_high=$2 FOR UPDATE`, low, high).Scan(&pair)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return pair, err
}
