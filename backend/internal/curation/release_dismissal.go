package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 单来源表只存 MusicBrainz。插件决定从同一次操作保存的来源集合投影，撤销记录使整组插件决定失效。
const activeDismissals = `(SELECT release_id,source,file_digest,reason,operation_id,created_at FROM curation_active_match_dismissals
 UNION ALL SELECT o.target_id,m.source,o.after_state->>'file_digest',o.after_state->>'reason',o.id,o.created_at
 FROM operations o JOIN curation_release_match_results m ON m.release_id=o.target_id AND m.source LIKE 'plugin:%'
 AND m.status IN ('conflict','unmatched') AND o.after_state->'sources' ? m.source
 WHERE o.operation_type='curation_match_dismissal' AND o.after_state->>'scope'='release'
 AND o.after_state->>'file_digest'=curation_release_file_digest(o.target_id)
 AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id))`

func IgnoredPluginSources(ctx context.Context, q operations.Queryer, id string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT source FROM `+activeDismissals+` d WHERE release_id=$1 AND source LIKE 'plugin:%'`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var source string
		if err := rows.Scan(&source); err != nil {
			return nil, err
		}
		ids[source] = true
	}
	return ids, rows.Err()
}

type releaseDismissal struct {
	MatchDismissal
	Sources  []string `json:"sources,omitempty"`
	Reviewed bool     `json:"reviewed,omitempty"`
}

type dismissalBefore struct {
	Review json.RawMessage `json:"review"`
	MB     json.RawMessage `json:"mb"`
}

func (w *Writer) dismissRelease(ctx context.Context, id, actor, key string, in MatchDismissal, requestID string) (json.RawMessage, error) {
	spec := operations.Spec{ActorID: actor, Key: key, RequestID: requestID, Type: operations.TypeMatchDismissal, Fingerprint: operations.Fingerprint([]any{operations.TypeMatchDismissal, id, in}), Origin: operations.EntryOrigin(ctx)}
	res, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
		var out operations.Outcome
		release, err := governance.LockAutoRelease(ctx, tx, id)
		if err != nil {
			return out, err
		}
		var before dismissalBefore
		after := releaseDismissal{MatchDismissal: in}
		err = tx.QueryRowContext(ctx, `SELECT curation_release_file_digest($1),
  (SELECT to_jsonb(d) FROM curation_match_dismissals d WHERE release_id=$1 AND source='musicbrainz')`, id).Scan(&after.FileDigest, (*[]byte)(&before.MB))
		if err != nil {
			return out, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT m.source FROM curation_release_match_results m JOIN curation_eligible_releases e ON e.id=m.release_id
  WHERE m.release_id=$1 AND m.status IN ('conflict','unmatched') AND m.selection IS NULL AND `+installedMatchSourceSQL+` AND `+noMatchedSourceSQL+`
  AND NOT EXISTS (SELECT FROM `+activeDismissals+` d WHERE d.release_id=m.release_id AND d.source=m.source)
  ORDER BY m.source FOR UPDATE OF m`, id)
		if err != nil {
			return out, err
		}
		after.Sources = []string{}
		for rows.Next() {
			var source string
			if err := rows.Scan(&source); err != nil {
				rows.Close()
				return out, err
			}
			after.Sources = append(after.Sources, source)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		before.Review, after.Reviewed, err = governance.ReviewOpenUnidentified(ctx, tx, id, op)
		if err != nil {
			return out, err
		}
		if len(after.Sources) == 0 && !after.Reviewed {
			return out, operations.Conflict("item_stale", i18n.T("此发行没有待确认的匹配。", "This release has no matches to confirm."))
		}
		if slices.Contains(after.Sources, "musicbrainz") {
			_, err = tx.ExecContext(ctx, `INSERT INTO curation_match_dismissals(release_id,source,file_digest,snapshot_id,reason,operation_id)
   SELECT release_id,source,$2,snapshot_id,$3,$4 FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz'
   ON CONFLICT(release_id,source) DO UPDATE SET file_digest=excluded.file_digest,snapshot_id=excluded.snapshot_id,
   reason=excluded.reason,operation_id=excluded.operation_id,created_at=now()`, id, after.FileDigest, in.Reason, op)
			if err != nil {
				return out, err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE curation_work_states SET generation=generation+1,patrol_revision=patrol_revision+1,updated_at=now()
   WHERE subject IN ('release','plugin_release') AND target_id=$1`, id); err != nil {
			return out, err
		}
		out, err = externalOutcome(ctx, release, before, after)
		out.Response = map[string]string{"operation_id": op}
		return out, err
	})
	return res.Response, err
}

func revertReleaseDismissal(ctx context.Context, tx *sql.Tx, r *governance.LockedAutoRelease, original operations.Record, group releaseDismissal) (operations.Outcome, error) {
	var out operations.Outcome
	var before dismissalBefore
	if err := json.Unmarshal(original.Before, &before); err != nil {
		return out, err
	}
	if group.Reviewed {
		if err := governance.RestoreUnidentifiedReview(ctx, tx, r.ID(), original.ID, before.Review); err != nil {
			return out, err
		}
	}
	if slices.Contains(group.Sources, "musicbrainz") {
		res, err := tx.ExecContext(ctx, `DELETE FROM curation_match_dismissals WHERE operation_id=$1`, original.ID)
		if err = requireChanged(res, err, "revert_conflict", i18n.T("此发行的忽略记录已变化。", "The ignored records for this release have changed.")); err != nil {
			return out, err
		}
		if len(before.MB) > 0 && string(before.MB) != "null" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO curation_match_dismissals SELECT * FROM jsonb_populate_record(NULL::curation_match_dismissals,$1)`, before.MB); err != nil {
				return out, err
			}
		}
	}
	if slices.ContainsFunc(group.Sources, func(s string) bool { return s != "musicbrainz" }) {
		_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='pending',needs_work=true,generation=generation+1,updated_at=now()
  WHERE subject='plugin_release' AND target_id=$1 AND status='done'`, r.ID())
		if err != nil {
			return out, err
		}
	}
	out, err := externalOutcome(ctx, r, original.After, original.Before)
	out.ResponseRevision = r.EditRevision()
	if group.Reviewed {
		out.ResponseRevision++
	}
	return out, err
}
