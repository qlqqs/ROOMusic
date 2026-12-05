package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type rejudgeEvidence struct {
	Of          string          `json:"of"`
	Kind        string          `json:"of_kind"`
	Prior       string          `json:"prior_verdict"`
	OperationID string          `json:"operation_id"`
	RequestedBy string          `json:"requested_by"`
	Snapshot    json.RawMessage `json:"snapshot"`
	Verdict     string          `json:"verdict"`
	Reason      string          `json:"decision_reason"`
	Model       string          `json:"model"`
}

func (w *Writer) WithReverter(r *Reverter) *Writer { w.reverter = r; return w }

func (p PendingItem) RejudgingDifferent() bool {
	var meta struct {
		Rejudge bool `json:"rejudge"`
	}
	return json.Unmarshal(p.Evidence, &meta) == nil && meta.Rejudge
}

func ValidRejudgeVerdict(item PendingItem, verdict string) bool {
	var evidence rejudgeEvidence
	if item.Kind != "rejudge" || json.Unmarshal(item.Evidence, &evidence) != nil {
		return false
	}
	switch evidence.Kind {
	case "verify_name":
		return verdict == "typo" || verdict == "keep" || verdict == "undetermined"
	case "verify_artist_credit", "verify_artist_merge":
		return verdict == "same" || verdict == "different" || verdict == "undetermined"
	case "release_merge":
		return verdict == "merge" || verdict == "keep" || verdict == "undetermined"
	default:
		return false
	}
}

// 先持久化回答，再使用影子项派生的键撤销；进程中断后可从回答接续。
func (w *Writer) SubmitRejudge(ctx context.Context, item PendingItem, verdict, reason, model string) (string, error) {
	if !ValidRejudgeVerdict(item, verdict) || strings.TrimSpace(reason) == "" {
		return "", operations.Invalid("invalid_input", i18n.T("重新判断的结论与核对项类型不匹配。", "The new decision does not match the verification item type."))
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = countModelAnswer(ctx, tx, item.ID, item.ConversationID); err != nil {
		return "", err
	}
	r, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET evidence=evidence||jsonb_build_object('verdict',$3::text,'decision_reason',$4::text,'model',$5::text),
 status='waiting_model',claimed_at=NULL,next_attempt_at=NULL,updated_at=now()
 WHERE id=$1 AND conversation_id=$2 AND kind='rejudge' AND status='in_progress' AND NOT evidence ? 'verdict'
 AND NOT EXISTS(SELECT FROM operations r WHERE r.reverts_operation_id=(evidence->>'operation_id')::uuid)`, item.ID, item.ConversationID, verdict, reason, model)
	if err = requireChanged(r, err, "item_stale", i18n.T("重判项已变更。", "The item to reassess has changed.")); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return w.CompleteRejudge(ctx, item.ID)
}

func (w *Writer) CompleteRejudge(ctx context.Context, id string) (string, error) {
	item, err := w.PendingItem(ctx, id)
	if err != nil {
		return "", err
	}
	var s rejudgeEvidence
	if item.Kind != "rejudge" {
		return "", operations.Invalid("invalid_input", i18n.T("请先选择要重新判断的待定项。", "Select a pending item to reassess first."))
	}
	if err = json.Unmarshal(item.Evidence, &s); err != nil {
		return "", err
	}
	if item.Resolution != nil {
		return *item.Resolution, nil
	}
	if !ValidRejudgeVerdict(item, s.Verdict) {
		return "", operations.Invalid("invalid_input", i18n.T("缺少有效的重判结论。", "A valid new decision is required."))
	}
	outcome := "rejudge_unchanged"
	details := map[string]any{}
	var low, high string
	if s.Verdict != s.Prior && s.Verdict != "undetermined" {
		if s.Verdict == "different" {
			var original struct {
				Evidence struct {
					VerificationCandidate
					Local    ProposalLocalCredit    `json:"local"`
					External ProposalExternalCredit `json:"external"`
				} `json:"evidence"`
			}
			if err = json.Unmarshal(s.Snapshot, &original); err != nil {
				return "", err
			}
			pair := original.Evidence
			low, high = pair.PairLow, pair.PairHigh
			if low == "" || high == "" {
				if s.Kind == "verify_artist_credit" {
					low, high = namePair(pair.Local.Name, pair.External.CreditName)
				} else {
					low, high = namePair(pair.Before, pair.After)
				}
			}
			if low == "" || high == "" {
				err = operations.Conflict("missing_pair", i18n.T("原判断缺少两位艺人的名称。", "The original decision is missing the names of the two artists."))
			}
		}
		var reverted operations.ForcedRevertResult
		if err == nil {
			if w.reverter == nil {
				return "", errors.New("重判撤销执行器未配置")
			}
			reverted, err = w.reverter.RevertForced(ctx, s.RequestedBy, DerivedKey(id, "revert"), s.OperationID)
		}
		if err != nil {
			status, code, detail := operations.Problem(err)
			if status >= 500 {
				return "", err
			}
			outcome = "rejudge_failed"
			details["outcome"] = outcome + ":" + code
			details["error_code"], details["error_detail"] = code, detail.Zh
		} else {
			switch {
			case reverted.Superseded:
				outcome = "rejudge_superseded"
			case reverted.Forced:
				outcome = "rejudge_replaced_forced"
			default:
				outcome = "rejudge_replaced"
			}
			details["revert_operation_id"] = reverted.OperationID
			if len(reverted.RemovedLinks) > 0 {
				details["removed_links"] = reverted.RemovedLinks
			}
		}
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	n, err := finishRejudge(ctx, tx, id, outcome, details)
	if err != nil {
		return "", err
	}
	// 调整原项的当前结论，下一次全部重判能再取到 keep 或 different；旧操作仍由影子项关联。
	if n != 0 && (outcome == "rejudge_replaced" || outcome == "rejudge_replaced_forced" || outcome == "rejudge_superseded") {
		resolution := "kept"
		if s.Verdict == "different" {
			resolution = "different"
			if err = recordNegativePair(ctx, tx, low, high, s.Reason, s.Model); err != nil {
				return "", err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET resolution=$3,decision_operation_id=NULL,
 evidence=evidence||jsonb_build_object('decision_reason',$4::text),conversation_id=nullif($5,'')::uuid,resolved_at=now(),updated_at=now()
 WHERE id=$1 AND status='resolved' AND decision_operation_id=$2`, s.Of, s.OperationID, resolution, s.Reason, item.ConversationID); err != nil {
			return "", err
		}
		if s.Kind == "verify_artist_credit" {
			if _, err = tx.ExecContext(ctx, `UPDATE curation_artist_credit_proposals SET status='open' WHERE id=$1 AND status='accepted'`, s.Of); err != nil {
				return "", err
			}
		}
	}
	return outcome, tx.Commit()
}

func finishRejudge(ctx context.Context, tx *sql.Tx, id, outcome string, details map[string]any) (int64, error) {
	if _, ok := details["outcome"]; !ok {
		details["outcome"] = outcome
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return 0, err
	}
	r, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution=$2,claimed_at=NULL,next_attempt_at=NULL,
 resolved_at=now(),updated_at=now(),evidence=evidence||$3::jsonb WHERE id=$1 AND kind='rejudge' AND status<>'resolved'`, id, outcome, raw)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}
