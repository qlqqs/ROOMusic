package curation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type factualClaim struct {
	Change   governance.RawCorrectionChange `json:"change"`
	Provider string                         `json:"provider"`
	Reason   string                         `json:"reason"`
}

// FinishFactualSuggestions 在识别结论的事务里记下仍无外部值的主张，不写自动层。
func FinishFactualSuggestions(ctx context.Context, tx *sql.Tx, itemID, conversation string) error {
	var target, digest string
	var data []byte
	err := tx.QueryRowContext(ctx, `SELECT target_id::text,input_digest,evidence->'unverified_facts'
 FROM curation_pending_items WHERE id=$1 AND conversation_id=$2 AND evidence ? 'unverified_facts' AND kind IN ('release_match','recording_match') FOR UPDATE`, itemID, conversation).Scan(&target, &digest, &data)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var claims map[string]factualClaim
	if err = json.Unmarshal(data, &claims); err != nil {
		return err
	}
	state, err := governance.NewStore(tx).LoadCorrectionState(ctx, target)
	if err != nil {
		return err
	}
	for _, field := range state.Fields {
		claim, ok := claims[field.Field]
		if !ok {
			continue
		}
		before, err := json.Marshal(field.EffectiveValue)
		if err != nil {
			return err
		}
		if bytes.Equal(before, claim.Change.Value) {
			continue
		}
		input, err := json.Marshal(map[string]any{"release_id": target, "expected_revision": state.Revision, "changes": map[string]any{field.Field: claim.Change}, "basis": map[string]string{"note": claim.Reason}})
		if err != nil {
			return err
		}
		preview, err := json.Marshal(map[string]any{"changes": []map[string]any{{"field": field.Field, "before": field.EffectiveValue, "after": claim.Change.Value}}})
		if err != nil {
			return err
		}
		e := ModelException{PendingItemID: itemID, Tool: "correct_release", Input: input, Preview: preview, Provider: claim.Provider, ReasonCode: "unverified_fact", Reasons: []string{claim.Reason}, ConversationID: &conversation}
		reason := i18n.T("未能从匹配的外部条目核实该字段", "The matched external entry could not verify this field.")
		if _, err = insertSuggestion(ctx, tx, e, digest, &reason); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET evidence=evidence-'unverified_facts' WHERE id=$1`, itemID)
	return err
}
