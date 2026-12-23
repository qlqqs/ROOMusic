package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type LocalText struct {
	Target string `json:"target_id"`
	Field  string `json:"field"`
	Value  string `json:"value"`
}
type LocalEncoding struct {
	Release  string `json:"release_id"`
	Encoding string `json:"encoding"`
}
type LocalSplit struct {
	Target string   `json:"target_id"`
	Role   string   `json:"role"`
	Ref    string   `json:"source_ref"`
	Parts  []string `json:"parts"`
	Joins  []string `json:"joins"`
}

func (v LocalSplit) raw() string {
	var b strings.Builder
	for i, part := range v.Parts {
		if i > 0 {
			b.WriteString(v.Joins[i-1])
		}
		b.WriteString(part)
	}
	return b.String()
}
func (v LocalSplit) splitKey() string { return operations.Fingerprint([]any{v.Parts, v.Joins}) }

type LocalPosition struct {
	TrackID string `json:"track_id,omitempty"`
	Disc    int    `json:"disc"`
	Track   int    `json:"track"`
}
type LocalGroupFile struct {
	FileID string `json:"file_id"`
	LocalPosition
	Tracks []LocalPosition `json:"tracks,omitempty"`
}
type LocalGroup struct {
	Albums []struct {
		Files []LocalGroupFile `json:"files"`
	} `json:"albums"`
}
type LocalInput struct {
	ItemID    string          `json:"item_id"`
	Decision  string          `json:"decision"`
	Reason    string          `json:"reason,omitempty"`
	Texts     []LocalText     `json:"texts,omitempty"`
	Encodings []LocalEncoding `json:"encodings,omitempty"`
	Splits    []LocalSplit    `json:"splits,omitempty"`
	Grouping  *LocalGroup     `json:"grouping,omitempty"`
}
type localTarget struct {
	Release string                              `json:"release_id"`
	Track   string                              `json:"track,omitempty"`
	Fields  map[string]catalog.CorrectionIntent `json:"fields"`
	Splits  []LocalSplit                        `json:"splits,omitempty"`
}
type localPlan struct {
	Provider string           `json:"provider"`
	Targets  []localTarget    `json:"targets"`
	Grouping []groupPlacement `json:"grouping,omitempty"`
}
type localSubmission struct{ item PendingItem }

func (s localSubmission) read(ctx context.Context, tx *sql.Tx) (localAlbum, error) {
	scopes, err := localScopes(ctx, tx, []string{s.item.TargetID}, nil)
	if err != nil {
		return localAlbum{}, err
	}
	for _, a := range scopes {
		if operations.Fingerprint(a) != s.item.InputDigest {
			continue
		}
		var ready bool
		err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM scan_runs WHERE status='running') AND `+allMembersStableSQL, a.ReleaseIDs).Scan(&ready)
		if err != nil {
			return localAlbum{}, err
		}
		if ready {
			return a, nil
		}
	}
	return localAlbum{}, operations.Conflict("item_stale", i18n.T("本地内容、署名或分组已变化", "The local content, credits, or grouping has changed"))
}

func (w *Writer) SubmitLocal(ctx context.Context, in LocalInput) error {
	run, ok := ModelRunFrom(ctx)
	if !ok || !uuid.Valid(in.ItemID) || run.TaskKind != "local" {
		return operations.Conflict("out_of_batch", i18n.T("缺少本地整理运行", "A local curation run is required"))
	}
	digest, owned := run.ClaimDigests[in.ItemID]
	if !owned || run.PendingItemID != "" && run.PendingItemID != in.ItemID {
		return operations.Conflict("out_of_batch", i18n.T("待定项不属于本次运行", "This pending item is outside the current run"))
	}
	item, err := w.PendingItem(ctx, in.ItemID)
	if err != nil {
		return err
	}
	if item.RuleVersion != LocalRuleVersion || item.Kind != "local_cleanup" || item.Status != "in_progress" || item.ConversationID != run.ConversationID || digest != item.ModelClaimDigest() {
		return operations.Conflict("item_stale", i18n.T("本地整理项已变化", "The local curation item has changed"))
	}
	targetRun := *run
	targetRun.PendingItemID = item.ID
	ctx = WithModelRun(ctx, &targetRun)
	submission := localSubmission{item}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	a, err := submission.read(ctx, tx)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if in.Decision == "undetermined" && strings.TrimSpace(in.Reason) != "" && len(in.Texts)+len(in.Encodings)+len(in.Splits) == 0 && in.Grouping == nil {
		return w.FinishUndetermined(ctx, item, run.ConversationID, in.Reason)
	}
	if in.Decision != "apply" {
		return operations.Invalid("invalid_input", i18n.T("请选择提交或说明无法判断的原因", "Submit a decision or explain why you could not reach one"))
	}
	plan := localPlan{Provider: NormalizeProvider(run.Model), Grouping: a.checkGrouping(in.Grouping)}
	if len(plan.Grouping) == 0 || len(in.Texts)+len(in.Encodings)+len(in.Splits) > 0 {
		return operations.Invalid("invalid_input", i18n.T("请提交可核对的归组与曲序", "Submit a grouping and track order that can be verified"))
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	err = w.db.QueryRowContext(ctx, `UPDATE curation_pending_items SET evidence=jsonb_set(evidence,'{local_submission}',COALESCE(evidence->'local_submission',$4::jsonb))
 WHERE id=$1 AND status='in_progress' AND conversation_id=$2 AND input_digest=$3
 RETURNING evidence->'local_submission'`, item.ID, run.ConversationID, item.InputDigest, raw).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return operations.Conflict("item_stale", i18n.T("本地整理项已变化", "The local curation item has changed"))
	}
	if err != nil {
		return err
	}
	var saved localPlan
	if err = json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	batch, err := run.Batch(ctx)
	if err != nil {
		return err
	}
	return w.writeLocalGrouping(ctx, submission, a, saved, batch, run.ConversationID)
}
