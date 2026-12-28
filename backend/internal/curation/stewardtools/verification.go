package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func (a adapter) verificationTool(allowed availability) tool.Definition {
	return tool.Definition{Name: "submit_verification", Description: "判断当前署名、艺人身份或真实名字差异。相同身份选 same，确切错字选 typo，亦可提交不同、写法差异、译名差异或无法判断。", Scope: tool.ScopeShared, MinRole: tool.RoleAdmin, Available: allowed, Revertible: true,
		Input: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"item_id":` + idSchema + `,"verdict":{"type":"string","enum":["same","different","typo","keep","undetermined"]},"reason":` + noteSchema + `},"required":["item_id","verdict","reason"]}`), Output: json.RawMessage(`{"type":"object"}`), Preview: a.previewVerification, Handler: a.submitVerification}
}

type verificationSubmission struct {
	run        *curation.ModelRun
	item       curation.PendingItem
	in         curation.VerificationInput
	plan       curation.VerificationPlan
	preview    tool.Preview
	route      bool
	superseded bool
	stale      bool
	blocked    bool
}

func (a adapter) prepareVerification(ctx context.Context, c tool.Caller, raw json.RawMessage) (v verificationSubmission, err error) {
	if err = json.Unmarshal(raw, &v.in); err != nil || strings.TrimSpace(v.in.Reason) == "" {
		return v, invalid()
	}
	var rows []curation.PendingItem
	v.run, rows, err = a.claimed(ctx, c)
	if err != nil {
		return v, err
	}
	v.item, err = selectItem(rows, v.in.ItemID, false)
	if err != nil {
		return v, err
	}
	if v.run.PendingItemID != "" && v.run.PendingItemID != v.item.ID {
		return v, outOfBatch()
	}
	identity := v.item.Kind == "verify_artist_merge" || v.item.Kind == "verify_artist_credit"
	if !identity && v.item.Kind != "verify_name" {
		return v, invalid()
	}
	positive := v.in.Verdict == "typo" && !identity || v.in.Verdict == "same" && identity
	if !positive && !(v.in.Verdict == "different" && identity || !identity && v.in.Verdict == "keep" || v.in.Verdict == "undetermined") {
		return v, invalid()
	}
	if v.item.Kind != "verify_artist_credit" && v.item.RejudgingDifferent() && (v.in.Verdict == "different" || v.in.Verdict == "undetermined") {
		v.preview = tool.Preview{Summary: i18n.T("保留不同身份的原判断", "Keep the existing decision that these are different identities").In(i18n.FromContext(ctx)), BackgroundDirect: true}
		return v, nil
	}
	v.plan, err = a.matcher.VerificationPlan(ctx, v.item)
	var failure *operations.Failure
	if errors.As(err, &failure) {
		switch failure.Code {
		case "no_evidence":
			v.route = positive || v.in.Verdict == "undetermined"
			err = nil
		case "no_strong_evidence", "manual_structure", "nothing_to_apply":
			v.blocked = true
			v.in.Reason = v.in.Reason + "（" + failure.Message.Zh + "）"
			err = nil
		case "already_linked":
			v.superseded = true
			err = nil
		case "item_stale":
			v.stale = true
			err = nil
		}
	}
	if err != nil {
		return v, toolError(err)
	}
	var facts any = v.plan
	if v.plan.NameMatch != nil {
		facts = struct {
			Source string                    `json:"source"`
			Data   curation.VerificationPlan `json:"data"`
		}{"backend_verified_musicbrainz", v.plan}
	}
	proof, err := json.Marshal(facts)
	if err != nil {
		return v, err
	}
	candidate := v.plan.Candidate
	v.preview = tool.Preview{Summary: i18n.T("核对名字与身份", "Review name and identity").In(i18n.FromContext(ctx)), Target: candidate.Before, BackgroundDirect: true, Verification: proof}
	if candidate.Field != "" {
		v.preview.Changes = []tool.Change{{Field: candidate.Field, Before: candidate.Before, After: candidate.After}}
	}
	return v, nil
}
func (a adapter) previewVerification(ctx context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
	v, err := a.prepareVerification(ctx, c, raw)
	return v.preview, err
}
func (a adapter) submitVerification(ctx context.Context, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
	v, err := a.prepareVerification(ctx, c, raw)
	if err != nil {
		return nil, err
	}
	ctx = bindItem(ctx, v.run, c, v.item)
	if v.superseded || v.stale {
		return a.retryStaleVerification(ctx, v)
	}
	if v.in.Verdict == "different" && !v.blocked {
		err = a.writer.FinishIdentityNegative(ctx, v.item, v.in.Reason, v.run.Model)
		if v.item.Kind == "verify_artist_credit" && verificationChanged(err) {
			return a.retryStaleVerification(ctx, v)
		}
		return json.RawMessage(`{"status":"different"}`), toolError(err)
	}
	if v.in.Verdict == "keep" && !v.blocked {
		err = a.writer.FinishKept(ctx, v.item, v.run.ConversationID, v.in.Reason)
		return json.RawMessage(`{"status":"kept"}`), toolError(err)
	}
	if v.route || v.blocked || v.in.Verdict == "undetermined" {
		status, err := a.writer.ResolveUndetermined(ctx, v.item, v.run.ConversationID, v.in.Reason)
		if err != nil {
			return nil, toolError(err)
		}
		return json.Marshal(map[string]string{"status": status})
	}
	batch, err := v.run.Batch(ctx)
	if err != nil {
		return nil, toolError(err)
	}
	id, err := a.writer.ApplyVerification(ctx, v.item, v.plan, batch, c.IdempotencyKey, v.run.Model)
	if verificationChanged(err) {
		return a.retryStaleVerification(ctx, v)
	}
	// 写入时才发现没有可写的内容（如撤销过的更正），与预检一样按拿不准结案，不算模型没有给出结果。
	if failure := (*operations.Failure)(nil); errors.As(err, &failure) && failure.Code == "nothing_to_apply" {
		status, err := a.writer.ResolveUndetermined(ctx, v.item, v.run.ConversationID, v.in.Reason+"（"+failure.Message.Zh+"）")
		if err != nil {
			return nil, toolError(err)
		}
		return json.Marshal(map[string]string{"status": status})
	}
	if err != nil {
		return nil, toolError(err)
	}
	return json.Marshal(map[string]string{"operation_id": id})
}

// 对应已被忽略（撤销过）与依据失效同样处理。
func verificationChanged(err error) bool {
	var failure *operations.Failure
	return errors.As(err, &failure) && (failure.Code == "already_linked" || failure.Code == "item_stale" || failure.Code == "suppressed")
}

func (a adapter) retryStaleVerification(ctx context.Context, v verificationSubmission) (json.RawMessage, error) {
	if v.item.Kind == "verify_artist_credit" {
		status, err := a.writer.CloseSupersededCredit(ctx, v.item, v.run.ConversationID)
		if err != nil {
			return nil, toolError(err)
		}
		return json.Marshal(map[string]string{"status": status})
	}
	requeued, err := a.matcher.RetryStaleVerification(ctx, v.item)
	if err != nil {
		return nil, toolError(err)
	}
	if requeued {
		return json.RawMessage(`{"status":"requeued"}`), nil
	}
	return json.RawMessage(`{"status":"stale"}`), nil
}
