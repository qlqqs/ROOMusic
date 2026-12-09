package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const relaxedMatchesSelect = visibleReleasesCTE + `, matches AS (
 SELECT m.*,r.group_id,r.title,coalesce(nullif(r.album_artist,''),r.artist,'') artist
 FROM curation_edition_matches m JOIN visible v ON v.id=m.release_id
 JOIN release_effective r ON r.id=m.release_id WHERE m.relaxed`

const relaxedRows = relaxedMatchesSelect + ")"

func (w *Writer) RelaxedMatchCounts(ctx context.Context) (map[string]int, error) {
	var total, uncertain int
	err := w.db.QueryRowContext(ctx, relaxedRows+` SELECT count(*),count(*) FILTER(WHERE version_uncertain) FROM matches`).Scan(&total, &uncertain)
	return map[string]int{"all": total, "version_uncertain": uncertain}, err
}

func validMatchScope(scope string) bool {
	return slices.Contains(apicontract.RelaxedMatchScopes(), scope)
}

func (w *Writer) RelaxedMatches(ctx context.Context, scope string, page, size int) (json.RawMessage, error) {
	return w.ReleaseRelaxedMatches(ctx, "", scope, page, size)
}

func (w *Writer) ReleaseRelaxedMatches(ctx context.Context, release, scope string, page, size int) (json.RawMessage, error) {
	if release != "" && !uuid.Valid(release) {
		return nil, operations.Invalid("invalid_input", i18n.T("发行编号无效。", "The release ID is invalid."))
	}
	if !validMatchScope(scope) {
		return nil, operations.Invalid("invalid_input", i18n.T("匹配范围无效。", "The match scope is invalid."))
	}
	matches := relaxedRows
	args := []any{scope, page, size, i18n.FromContext(ctx)}
	if release != "" {
		matches = relaxedMatchesSelect + " AND m.release_id=$5::uuid)"
		args = append(args, release)
	}
	row := w.db.QueryRowContext(ctx, matches+`, filtered AS(SELECT * FROM matches WHERE $1='all' OR version_uncertain),
 paged AS (SELECT * FROM filtered ORDER BY checked_at DESC,release_id LIMIT $3 OFFSET ($2::bigint-1)*$3)
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(m)||jsonb_build_object(
 'source','musicbrainz','method',o.after_state->'method','basis',coalesce(o.origin->'basis_i18n'->$4::text,o.origin->'basis'),'external',o.after_state->'external',
 'external_edition',CASE WHEN snap.id IS NOT NULL THEN jsonb_build_object(
   'title',snap.body->'title','artist_credit',snap.body->'artist-credit','date',snap.body->'date','country',snap.body->'country',
   'barcode',snap.body->'barcode','label_info',snap.body->'label-info',
   'media',(SELECT jsonb_agg(jsonb_build_object('position',disc->'position','format',disc->'format','track_count',disc->'track-count') ORDER BY n)
     FROM jsonb_array_elements(snap.body->'media') WITH ORDINALITY d(disc,n))) END,
 'verification',w.result->'verification','rule',w.result->'rule','local',`+localMatchEvidenceSQL+`) ORDER BY m.checked_at DESC,m.release_id)
 FROM paged m JOIN operations o ON o.id=m.operation_id
 JOIN curation_release_match_results result ON result.release_id=m.release_id AND result.source='musicbrainz' AND result.match_operation_id=m.operation_id
 LEFT JOIN external_snapshots snap ON snap.id=result.snapshot_id AND snap.source=result.source AND snap.entity_type='release' AND snap.entity_id=m.external_id
 LEFT JOIN curation_work_states w ON w.subject='release' AND w.target_id=m.release_id),'[]'),
 'pagination',jsonb_build_object('page',$2::bigint,'page_size',$3::integer,'total',(SELECT count(*) FROM filtered)))`, args...)
	return w.pageWithArtworks(ctx, row)
}

type RelaxedRevertResult struct {
	NextCursor       *string         `json:"next_cursor"`
	AffectedReleases int             `json:"affected_releases"`
	Reverted         int             `json:"reverted"`
	Skipped          []SkippedRevert `json:"skipped"`
}

// 在撤掉对应前固定候选。只按对应的操作编号追溯派生写入，批次里的其他发行互不影响。
func (r *Reverter) RevertRelaxedMatches(ctx context.Context, actor, key, scope, cursor, requestID string) (RelaxedRevertResult, error) {
	var out RelaxedRevertResult
	key, ok := operations.NormalizeKey(key)
	if !ok || !validMatchScope(scope) {
		return out, operations.Invalid("invalid_input", i18n.T("请求标识或匹配范围无效。", "The request ID or match scope is invalid."))
	}
	offset := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n <= 0 || strconv.Itoa(n) != cursor {
			return out, operations.Invalid("invalid_input", i18n.T("撤销记录的分页参数无效。", "The pagination parameters for the undo history are invalid."))
		}
		offset = n
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	insert, err := tx.ExecContext(ctx, `INSERT INTO curation_match_revert_receipts(actor_id,request_key,scope) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, actor, key, scope)
	if err != nil {
		return out, err
	}
	var saved string
	var processed int
	var response []byte
	pageKey := strconv.Itoa(offset)
	err = tx.QueryRowContext(ctx, `SELECT scope,processed,pages->$3::text FROM curation_match_revert_receipts WHERE actor_id=$1 AND request_key=$2 FOR UPDATE`, actor, key, pageKey).Scan(&saved, &processed, &response)
	if err != nil {
		return out, err
	}
	if saved != scope {
		return out, operations.Conflict("idempotency_conflict", i18n.T("此请求标识已用于其他范围。", "This request ID has already been used for a different scope."))
	}
	if response != nil {
		err = json.Unmarshal(response, &out)
		return out, err
	}
	if offset != processed {
		return out, operations.Invalid("invalid_input", i18n.T("撤销记录的分页参数无效。", "The pagination parameters for the undo history are invalid."))
	}
	inserted, err := insert.RowsAffected()
	if err != nil {
		return out, err
	}
	if inserted > 0 {
		_, err = tx.ExecContext(ctx, relaxedRows+` UPDATE curation_match_revert_receipts SET match_ids=ARRAY(
    SELECT operation_id FROM matches WHERE $3='all' OR version_uncertain ORDER BY release_id)
    WHERE actor_id=$1 AND request_key=$2`, actor, key, scope)
		if err != nil {
			return out, err
		}
	}
	const pageSize = 100
	// 全库清扫会置空已删除的编号，保留分页偏移。SQL 的 ANY 会跳过空位。
	var owners []*string
	var total int
	err = tx.QueryRowContext(ctx, `SELECT to_json(match_ids[$3::int+1:$3::int+$4::int])::text,cardinality(match_ids) FROM curation_match_revert_receipts WHERE actor_id=$1 AND request_key=$2`, actor, key, offset, pageSize).Scan(&response, &total)
	if err != nil {
		return out, err
	}
	if offset > 0 && offset >= total {
		return out, operations.Invalid("invalid_input", i18n.T("撤销记录的分页参数无效。", "The pagination parameters for the undo history are invalid."))
	}
	if err = json.Unmarshal(response, &owners); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, relaxedRows+` SELECT m.release_id,o.id,o.operation_type FROM matches m
 CROSS JOIN LATERAL (SELECT m.operation_id UNION ALL SELECT d.operation_id FROM operations_match_writes d WHERE d.match_operation_id=m.operation_id) d
 JOIN operations o ON o.id=d.operation_id
 WHERE m.operation_id=ANY($1::uuid[]) AND ($2='all' OR m.version_uncertain) AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)
 ORDER BY m.release_id,(o.id=m.operation_id),o.created_at DESC,o.result_revision DESC,o.id DESC`, owners, scope)
	if err != nil {
		return out, err
	}
	var items []operations.RevertCandidate
	releases := map[string]string{}
	for rows.Next() {
		var release string
		var item operations.RevertCandidate
		if err := rows.Scan(&release, &item.ID, &item.Type); err != nil {
			rows.Close()
			return out, err
		}
		releases[item.ID] = release
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	out.Skipped = []SkippedRevert{}
	var afterCommit []func()
	affected := map[string]bool{}
	for _, op := range items {
		spec, execute, err := r.revertOperation(actor, key, requestID, op)
		if err == nil {
			var run operations.Result
			var after func()
			run, after, err = revertWithSavepoint(ctx, tx, spec, execute)
			if err == nil && !run.Replayed {
				out.Reverted++
				affected[releases[op.ID]] = true
				if after != nil {
					afterCommit = append(afterCommit, after)
				}
			}
		}
		if err != nil {
			status, code, _ := operations.Problem(err)
			if status >= 500 {
				return out, err
			}
			out.Skipped = append(out.Skipped, SkippedRevert{op.ID, code})
		}
	}
	out.AffectedReleases = len(affected)
	processed += len(owners)
	if processed < total {
		next := strconv.Itoa(processed)
		out.NextCursor = &next
	}
	response, err = json.Marshal(out)
	if err != nil {
		return out, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_match_revert_receipts SET pages=pages || jsonb_build_object($3::text,$4::jsonb),processed=$5 WHERE actor_id=$1 AND request_key=$2`, actor, key, pageKey, response, processed)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	for _, after := range afterCommit {
		after()
	}
	return out, nil
}

// 每项的业务冲突只回滚本项，成功操作和整批收据在同一事务内生效。
func revertWithSavepoint(ctx context.Context, tx *sql.Tx, spec operations.Spec, execute operations.Executor) (operations.Result, func(), error) {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT revert_match_operation"); err != nil {
		return operations.Result{}, nil, err
	}
	run, after, err := operations.RunInTx(ctx, tx, spec, execute)
	if err != nil {
		if _, rollbackErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT revert_match_operation"); rollbackErr != nil {
			return run, nil, rollbackErr
		}
	}
	if _, releaseErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT revert_match_operation"); releaseErr != nil {
		return run, nil, releaseErr
	}
	return run, after, err
}
