package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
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

// joinMatchDismissal 给结论 m 逐行查生效的忽略记录，列表用。规划器把忽略记录估成几行，直接连接会让每条结论都与全部忽略比一遍；
// OFFSET 0 固定成按发行走索引，文件摘要也只为有忽略记录的发行计算。
const joinMatchDismissal = `LEFT JOIN LATERAL (SELECT * FROM ` + activeDismissals + ` active
 WHERE active.release_id=m.release_id AND active.source=m.source OFFSET 0) d ON true`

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
	// QueryErrors 是确认时查询出错的来源。Filled 是其中原来没有结论、由这次确认补成未匹配的。
	QueryErrors []string `json:"query_errors,omitempty"`
	Filled      []string `json:"filled,omitempty"`
}

// reasonQueryError 标记查询出错时由“确认都不匹配”补上的结论，撤销时按它删除。
const reasonQueryError = "query_error"

// openMatches 是一张发行现在可以确认不匹配的内容。
type openMatches struct {
	results      []string // 有未处理冲突或未匹配结论的来源
	failed       []string // 查询出错的来源，可能同时留有旧结论
	unidentified bool     // 有未核对的“无法识别”问题
}

func (o openMatches) any() bool {
	return len(o.results) > 0 || len(o.failed) > 0 || o.unidentified
}

// loadOpenMatches 是“有没有可以确认的来源”的唯一判断，忽略入口和 match-results 的 dismissible 共用。
// 正在选定版本的来源不能确认。
func loadOpenMatches(ctx context.Context, q operations.Queryer, id string) (openMatches, error) {
	var open openMatches
	var results, failed []byte
	err := q.QueryRowContext(ctx, `SELECT to_jsonb(ARRAY(SELECT m.source FROM curation_release_match_results m JOIN curation_eligible_releases e ON e.id=m.release_id
  WHERE m.release_id=$1 AND m.status IN ('conflict','unmatched') AND m.selection IS NULL AND `+installedMatchSourceSQL+` AND `+noMatchedSourceSQL+`
  AND NOT EXISTS (SELECT FROM `+activeDismissals+` d WHERE d.release_id=m.release_id AND d.source=m.source) ORDER BY m.source)),
 to_jsonb(ARRAY(SELECT f.source FROM (`+openQueryErrorsSQL+`) f JOIN curation_eligible_releases e ON e.id=f.release_id
  WHERE f.release_id=$1 AND NOT EXISTS (SELECT FROM curation_release_match_results r WHERE r.release_id=f.release_id AND r.source=f.source AND r.selection IS NOT NULL)
  ORDER BY f.source))`, id).Scan(&results, &failed)
	if err != nil {
		return open, err
	}
	if err := errors.Join(json.Unmarshal(results, &open.results), json.Unmarshal(failed, &open.failed)); err != nil {
		return open, err
	}
	_, open.unidentified, err = governance.OpenUnidentified(ctx, q, id)
	return open, err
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
		// 与后台结案按同一顺序锁定工作行和来源结论，判断期间两者都不会变。
		for _, lock := range []string{
			`SELECT 1 FROM curation_work_states WHERE target_id=$1 AND subject IN ('release','plugin_release') ORDER BY subject FOR UPDATE`,
			`SELECT 1 FROM curation_release_match_results WHERE release_id=$1 ORDER BY source FOR UPDATE`,
		} {
			if _, err := tx.ExecContext(ctx, lock, id); err != nil {
				return out, err
			}
		}
		open, err := loadOpenMatches(ctx, tx, id)
		if err != nil {
			return out, err
		}
		if !open.any() {
			return out, operations.Conflict("item_stale", i18n.T("此发行没有待确认的匹配。", "This release has no matches to confirm."))
		}
		before.QueryErrors = open.failed
		if before.Filled, err = settleQueryErrors(ctx, tx, id, open.failed); err != nil {
			return out, err
		}
		after.Sources = append(append([]string{}, open.results...), open.failed...)
		slices.Sort(after.Sources)
		after.Sources = slices.Compact(after.Sources)
		before.Review, after.Reviewed, err = governance.ReviewOpenUnidentified(ctx, tx, id, op)
		if err != nil {
			return out, err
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
		// 换一代，正在途中的查询回来后不会把结论或“查询出错”写回去。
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

// settleQueryErrors 让查询出错的来源停止自动重试，没有结论的补成未匹配，忽略记录才有结论可以依附。
// 返回补了结论的来源。管理员已要求重查、还没轮到的发行仍会再查这一次。
func settleQueryErrors(ctx context.Context, tx *sql.Tx, id string, failed []string) ([]string, error) {
	if len(failed) == 0 {
		return nil, nil
	}
	var missing []byte
	err := tx.QueryRowContext(ctx, `SELECT to_jsonb(ARRAY(SELECT f.source FROM unnest($2::text[]) f(source)
  WHERE NOT EXISTS (SELECT FROM curation_release_match_results m WHERE m.release_id=$1 AND m.source=f.source) ORDER BY f.source))`, id, failed).Scan(&missing)
	if err != nil {
		return nil, err
	}
	var filled []string
	if err := json.Unmarshal(missing, &filled); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for _, source := range filled {
		if err := SaveReleaseMatchResult(ctx, tx, id, ReleaseMatchResult{Source: source, Status: "unmatched", CheckedAt: &now, Reason: reasonQueryError}); err != nil {
			return nil, err
		}
	}
	if slices.Contains(failed, apicontract.MusicBrainz) {
		_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='unmatched',result=result-'retry',retry_count=0,next_attempt_at=NULL,
  needs_work=needs_work AND manual_requested_at IS NOT NULL,manual_requested_at=CASE WHEN needs_work THEN manual_requested_at END
  WHERE subject='release' AND target_id=$1`, id)
		if err != nil {
			return nil, err
		}
	}
	// 整行还在等别的插件重试时，只改出错的游标。
	_, err = tx.ExecContext(ctx, `UPDATE curation_work_states SET status=CASE WHEN status='query_error' THEN 'unmatched' ELSE status END,
  next_attempt_at=CASE WHEN status IN ('query_error','conflict') THEN NULL ELSE next_attempt_at END,
  result=jsonb_set(result,'{plugins}',(SELECT jsonb_object_agg(c.key,CASE WHEN c.key=ANY($2::text[])
   THEN (c.value-ARRAY['retry','recheck_at','failures']) || '{"status":"unmatched"}' ELSE c.value END) FROM jsonb_each(result->'plugins') c))
  WHERE subject='plugin_release' AND target_id=$1 AND result->'plugins' ?| $2::text[]`, id, failed)
	return filled, err
}

// reopenQueryErrors 撤销 settleQueryErrors：删掉补的结论，出错的来源立即重新排队。
// 按管理员要求的重查登记，插件不会用更早的查询快照代替这次查询。
func reopenQueryErrors(ctx context.Context, tx *sql.Tx, id string, before dismissalBefore) error {
	if len(before.QueryErrors) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM curation_release_match_results WHERE release_id=$1 AND source=ANY($2::text[]) AND status='unmatched' AND reason=$3`,
		id, before.Filled, reasonQueryError); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='pending',needs_work=true,generation=generation+1,retry_count=0,next_attempt_at=NULL,
  manual_requested_at=coalesce(manual_requested_at,clock_timestamp()),updated_at=now(),
  result=CASE WHEN subject='plugin_release' AND result ? 'plugins' THEN jsonb_set(result,'{plugins}',(result->'plugins')-$2::text[]) ELSE result END
  WHERE target_id=$1 AND status<>'matched' AND (subject='release' AND '`+apicontract.MusicBrainz+`'=ANY($2::text[])
  OR subject='plugin_release' AND EXISTS (SELECT FROM unnest($2::text[]) f(source) WHERE f.source LIKE 'plugin:%'))`, id, before.QueryErrors)
	return err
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
	if err := reopenQueryErrors(ctx, tx, r.ID(), before); err != nil {
		return out, err
	}
	out, err := externalOutcome(ctx, r, original.After, original.Before)
	out.ResponseRevision = r.EditRevision()
	if group.Reviewed {
		out.ResponseRevision++
	}
	return out, err
}
