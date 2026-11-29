package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type MatchDismissal struct {
	Source     string `json:"source"`
	SnapshotID string `json:"snapshot_id"`
	Reason     string `json:"reason"`
}

func (w *Writer) DismissMatchConflict(ctx context.Context, id, actor, key string, in MatchDismissal, requestID string) (json.RawMessage, error) {
	key, ok := operations.NormalizeKey(key)
	id, in.SnapshotID, in.Reason = strings.ToLower(id), strings.ToLower(in.SnapshotID), strings.TrimSpace(in.Reason)
	if !ok || !uuid.Valid(id) || !uuid.Valid(in.SnapshotID) || in.Source != apicontract.MusicBrainz || in.Reason == "" || utf8.RuneCountInString(in.Reason) > 1000 || strings.ContainsRune(in.Reason, 0) {
		return nil, operations.Invalid("invalid_input", "请选择当前冲突，并填写 1～1000 字的不对应理由")
	}
	spec := operations.Spec{ActorID: actor, Key: key, RequestID: requestID, Type: operations.TypeMatchDismissal, Fingerprint: operations.Fingerprint([]any{operations.TypeMatchDismissal, id, in})}
	if operations.HasReviewOrigin(ctx) {
		spec.Origin = &operations.Origin{Source: "chat"}
	}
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
 AND EXISTS (SELECT FROM curation_eligible_releases WHERE id=s.target_id) RETURNING file_digest`, id).Scan(&files)
		if errors.Is(err, sql.ErrNoRows) {
			return out, operations.Conflict("item_stale", "发行文件或整理资格已变化")
		}
		if err != nil {
			return out, err
		}
		var current bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_release_match_results WHERE release_id=$1 AND source=$2
 AND status='conflict' AND selection IS NULL AND snapshot_id=$3
 AND NOT EXISTS(SELECT FROM external_links WHERE object_id=$1 AND source=$2 AND object_type IN ('release','release_group_match'))
 AND NOT EXISTS(SELECT FROM external_links l JOIN tracks t ON l.object_type='track' AND l.object_id=t.id
 JOIN media medium ON medium.id=t.medium_id JOIN releases r ON r.id=medium.release_id
 WHERE r.id=$1 AND r.candidate_kind='loose_unknown' AND l.source=$2) FOR UPDATE)`, id, in.Source, in.SnapshotID).Scan(&current)
		if err != nil {
			return out, err
		}
		if !current {
			return out, operations.Conflict("item_stale", "冲突快照已变化")
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO curation_match_dismissals AS d(release_id,source,file_digest,snapshot_id,reason,operation_id)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT(release_id,source) DO UPDATE SET file_digest=excluded.file_digest,snapshot_id=excluded.snapshot_id,
 reason=excluded.reason,operation_id=excluded.operation_id,created_at=excluded.created_at WHERE d.file_digest<>excluded.file_digest`, id, in.Source, files, in.SnapshotID, in.Reason, op)
		if err = requireChanged(r, err, "conflict", "这项冲突已经确认不对应"); err != nil {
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
	r, err := tx.ExecContext(ctx, `DELETE FROM curation_match_dismissals WHERE operation_id=$1`, original.ID)
	if err = requireChanged(r, err, "revert_conflict", "该确认已由新的操作取代"); err != nil {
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
	rows, err := q.QueryContext(ctx, `SELECT operation_id FROM curation_match_dismissals WHERE release_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		owners[id] = true
	}
	result := make(map[string]operations.Description, len(records))
	for _, r := range records {
		raw := r.After
		if r.Type == operations.TypeRevert {
			raw = r.Before
		}
		var change struct {
			Kind string `json:"kind"`
			MatchDismissal
		}
		if err := json.Unmarshal(raw, &change); err != nil {
			return nil, err
		}
		change.Kind = operations.TypeMatchDismissal
		d := operations.Description{Changes: change, Revertible: owners[r.ID]}
		if info, ok := releases[r.TargetID]; ok {
			d.Release = &info
		}
		result[r.ID] = d
	}
	return result, rows.Err()
}

func (MatchDismissalOperations) PreviewRevert(_ context.Context, _ operations.Queryer, original operations.Record) ([]operations.PreviewChange, error) {
	var in MatchDismissal
	if err := json.Unmarshal(original.After, &in); err != nil {
		return nil, err
	}
	return []operations.PreviewChange{{Field: "确认不对应", Before: in.Reason, After: nil}}, nil
}
