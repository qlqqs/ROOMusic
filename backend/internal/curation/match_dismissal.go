package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type MatchDismissal struct {
	Scope      string `json:"scope,omitempty"`
	Source     string `json:"source"`
	SnapshotID string `json:"snapshot_id"`
	Reason     string `json:"reason"`
	FileDigest string `json:"file_digest,omitempty"`
}

func (w *Writer) DismissMatchConflict(ctx context.Context, id, actor, key string, in MatchDismissal, requestID string) (json.RawMessage, error) {
	key, ok := operations.NormalizeKey(key)
	id, in.SnapshotID, in.Reason = strings.ToLower(id), strings.ToLower(in.SnapshotID), strings.TrimSpace(in.Reason)
	if in.Scope == apicontract.DismissRelease {
		if !ok || !uuid.Valid(id) || in.Source != "" || in.FileDigest != "" || in.SnapshotID != "" || in.Reason == "" || utf8.RuneCountInString(in.Reason) > 1000 || strings.ContainsRune(in.Reason, 0) {
			return nil, operations.Invalid("invalid_input", i18n.T("请选择发行，并填写 1 至 1,000 字的不匹配原因。", "Select a release and explain why it does not match in 1 to 1,000 characters."))
		}
		return w.dismissRelease(ctx, id, actor, key, in, requestID)
	}
	if in.Scope != "" {
		return nil, operations.Invalid("invalid_input", i18n.T("忽略范围无效。", "The scope to ignore is invalid."))
	}
	if in.SnapshotID == "" && in.FileDigest == "" || in.SnapshotID != "" && !uuid.Valid(in.SnapshotID) {
		return nil, operations.Invalid("invalid_input", i18n.T("请提供当前匹配结果的编号，或未匹配发行的文件摘要。", "Provide the current match ID or the file summary for an unmatched release."))
	}
	if !ok || !uuid.Valid(id) || in.Source != apicontract.MusicBrainz || in.Reason == "" || utf8.RuneCountInString(in.Reason) > 1000 || strings.ContainsRune(in.Reason, 0) {
		return nil, operations.Invalid("invalid_input", i18n.T("请选择当前发行，并填写 1 至 1,000 字的不匹配原因。", "Select the current release and explain why it does not match in 1 to 1,000 characters."))
	}
	spec := operations.Spec{ActorID: actor, Key: key, RequestID: requestID, Type: operations.TypeMatchDismissal, Fingerprint: operations.Fingerprint([]any{operations.TypeMatchDismissal, id, in})}
	spec.Origin = operations.EntryOrigin(ctx)
	res, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
		var out operations.Outcome
		release, err := governance.LockAutoRelease(ctx, tx, id)
		if err != nil {
			return out, err
		}
		// 与后台结案按同一顺序锁定待定项、工作状态、来源结论，失效时整笔回滚。
		if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='superseded',resolved_at=now(),updated_at=now()
 WHERE target_id=$1 AND kind IN ('release_match','recording_match') AND status<>'resolved'`, id); err != nil {
			return out, err
		}
		var files string
		err = tx.QueryRowContext(ctx, `UPDATE curation_work_states s SET generation=generation+1,patrol_revision=patrol_revision+1,
 needs_work=manual_requested_at IS NOT NULL,requery_match_version=NULL,result=result-'judge',updated_at=now()
 WHERE subject='release' AND target_id=$1 AND file_digest=curation_release_file_digest(target_id)
 AND ($2='' OR s.status='unmatched' AND file_digest=$2)
 AND EXISTS (SELECT FROM curation_eligible_releases WHERE id=s.target_id) RETURNING file_digest`, id, in.FileDigest).Scan(&files)
		if errors.Is(err, sql.ErrNoRows) {
			return out, operations.Conflict("item_stale", i18n.T("发行的文件或整理条件已变化。", "The release files or curation eligibility have changed."))
		}
		if err != nil {
			return out, err
		}
		var current bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_release_match_results WHERE release_id=$1 AND source=$2
 AND ((status='conflict' AND $4='') OR (status='unmatched' AND $4<>''))
 AND selection IS NULL AND snapshot_id IS NOT DISTINCT FROM nullif($3,'')::uuid
 AND NOT EXISTS(SELECT FROM external_links WHERE object_id=$1 AND source=$2 AND object_type IN ('release','release_group_match'))
 AND NOT EXISTS(SELECT FROM external_links l JOIN tracks t ON l.object_type='track' AND l.object_id=t.id
 JOIN media medium ON medium.id=t.medium_id JOIN releases r ON r.id=medium.release_id
 WHERE r.id=$1 AND r.candidate_kind='loose_unknown' AND l.source=$2) FOR UPDATE)`, id, in.Source, in.SnapshotID, in.FileDigest).Scan(&current)
		if err != nil {
			return out, err
		}
		if !current {
			return out, operations.Conflict("item_stale", i18n.T("匹配结论已变化。", "The match decision has changed."))
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO curation_match_dismissals AS d(release_id,source,file_digest,snapshot_id,reason,operation_id)
 VALUES ($1,$2,$3,nullif($4,'')::uuid,$5,$6) ON CONFLICT(release_id,source) DO UPDATE SET file_digest=excluded.file_digest,snapshot_id=excluded.snapshot_id,
 reason=excluded.reason,operation_id=excluded.operation_id,created_at=excluded.created_at WHERE d.file_digest<>excluded.file_digest`, id, in.Source, files, in.SnapshotID, in.Reason, op)
		if err = requireChanged(r, err, "conflict", i18n.T("此发行已确认不匹配。", "This release has already been confirmed as having no match.")); err != nil {
			return out, err
		}
		out, err = externalOutcome(ctx, release, struct{}{}, in)
		out.Response = map[string]string{"operation_id": op}
		return out, err
	})
	return res.Response, err
}

type MatchDismissalOperations struct{}

func (MatchDismissalOperations) Type() string { return operations.TypeMatchDismissal }

func (MatchDismissalOperations) Revert(ctx context.Context, tx *sql.Tx, _ string, original operations.Record) (operations.Outcome, error) {
	release, err := governance.LockAutoReleaseForRevert(ctx, tx, original.TargetID)
	if err != nil {
		return operations.Outcome{}, err
	}
	var group releaseDismissal
	if err := json.Unmarshal(original.After, &group); err != nil {
		return operations.Outcome{}, err
	}
	if group.Scope == apicontract.DismissRelease {
		return revertReleaseDismissal(ctx, tx, release, original, group)
	}
	r, err := tx.ExecContext(ctx, `DELETE FROM curation_match_dismissals WHERE operation_id=$1`, original.ID)
	if err = requireChanged(r, err, "revert_conflict", i18n.T("该确认已由新的操作取代。", "A newer action has replaced this confirmation.")); err != nil {
		return operations.Outcome{}, err
	}
	out, err := externalOutcome(ctx, release, original.After, original.Before)
	out.ResponseRevision = release.EditRevision()
	return out, err
}

func (MatchDismissalOperations) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	ids := make([]string, 0, len(records))
	for _, r := range records {
		ids = append(ids, r.TargetID)
	}
	releases, err := governance.LoadOperationReleases(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT operation_id,'match' FROM curation_match_dismissals WHERE release_id=ANY($1::uuid[]) UNION ALL SELECT operation_id,'review' FROM release_issue_reviews WHERE issue='unidentified' AND release_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := map[string]bool{}
	reviews := map[string]bool{}
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, err
		}
		if kind == "review" {
			reviews[id] = true
		} else {
			owners[id] = true
		}
	}
	result := make(map[string]operations.Description, len(records))
	for _, r := range records {
		raw := r.After
		if r.Type == operations.TypeRevert {
			raw = r.Before
		}
		var change struct {
			Kind string `json:"kind"`
			releaseDismissal
		}
		if err := json.Unmarshal(raw, &change); err != nil {
			return nil, err
		}
		change.Kind = operations.TypeMatchDismissal
		revertible := owners[r.ID]
		if change.Scope == apicontract.DismissRelease {
			revertible = (!slices.Contains(change.Sources, "musicbrainz") || owners[r.ID]) && (!change.Reviewed || reviews[r.ID])
		}
		d := operations.Description{Changes: change, Revertible: revertible}
		if info, ok := releases[r.TargetID]; ok {
			d.Release = &info
		}
		result[r.ID] = d
	}
	return result, rows.Err()
}

func (MatchDismissalOperations) PreviewRevert(ctx context.Context, _ operations.Queryer, original operations.Record) ([]operations.PreviewChange, error) {
	var in MatchDismissal
	if err := json.Unmarshal(original.After, &in); err != nil {
		return nil, err
	}
	return []operations.PreviewChange{{Field: i18n.T("确认不对应", "Confirmed mismatch").In(i18n.FromContext(ctx)), Before: in.Reason, After: nil}}, nil
}
