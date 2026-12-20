package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type CorrectionOperations struct{ Writer *Writer }
type CorrectionWithdrawalOperations struct{}

func (CorrectionWithdrawalOperations) Type() string { return "model_correction_withdrawal" }
func (k CorrectionWithdrawalOperations) Describe(_ context.Context, _ operations.Queryer, rs []operations.Record) (map[string]operations.Description, error) {
	out := map[string]operations.Description{}
	for _, r := range rs {
		out[r.ID] = operations.Description{Changes: map[string]any{"kind": k.Type()}}
	}
	return out, nil
}
func (CorrectionWithdrawalOperations) Revert(context.Context, *sql.Tx, string, operations.Record) (operations.Outcome, error) {
	return operations.Outcome{}, operations.Conflict("not_revertible", i18n.T("此操作已撤销指定发行的修正。", "This action has already undone corrections for the specified release."))
}

func (CorrectionOperations) Type() string { return correctionMode }
func (k CorrectionOperations) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	ids := make([]string, len(records))
	for i, r := range records {
		ids[i] = r.ID
	}
	rows, err := q.QueryContext(ctx, `SELECT v.operation_id::text,count(*),curation_correction_revertible(v.operation_id)
 FROM curation_correction_values v WHERE v.operation_id=ANY($1::uuid[]) AND v.withdrawn_by IS NULL GROUP BY v.operation_id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]operations.Description{}
	for rows.Next() {
		var id string
		var n int
		var revertible bool
		if err := rows.Scan(&id, &n, &revertible); err != nil {
			return nil, err
		}
		out[id] = operations.Description{Changes: map[string]any{"kind": correctionMode, "fields": n}, Revertible: revertible}
	}
	return out, rows.Err()
}

type correctionRevertBatch struct {
	fields governance.FieldChanges
	before map[string]catalog.CurationEvidence
}

func (b *correctionRevertBatch) publish(ctx context.Context, tx *sql.Tx) error {
	if len(b.fields.Releases) == 0 {
		return nil
	}
	if err := publishCorrectionFields(ctx, tx, b.fields); err != nil {
		return err
	}
	ids := slices.Clone(b.fields.Releases)
	slices.Sort(ids)
	after, err := catalog.LoadCurationEvidence(ctx, tx, slices.Compact(ids))
	if err != nil {
		return err
	}
	return requeueCorrectionChanges(ctx, tx, b.before, after)
}

type batchCorrectionOperations struct {
	CorrectionOperations
	batch *correctionRevertBatch
}

func (k batchCorrectionOperations) Revert(ctx context.Context, tx *sql.Tx, id string, r operations.Record) (operations.Outcome, error) {
	return k.withdraw(ctx, tx, id, r, "", k.batch)
}

func (k CorrectionOperations) Revert(ctx context.Context, tx *sql.Tx, id string, r operations.Record) (operations.Outcome, error) {
	batch := new(correctionRevertBatch)
	out, err := k.withdraw(ctx, tx, id, r, "", batch)
	if err == nil {
		err = batch.publish(ctx, tx)
	}
	return out, err
}
func (k CorrectionOperations) withdraw(ctx context.Context, tx *sql.Tx, id string, record operations.Record, release string, batch *correctionRevertBatch) (operations.Outcome, error) {
	var out operations.Outcome
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT release_id::text,coalesce(track_id::text,''),field,value,coalesce(display_field,''),to_json(album_types),review_basis IS NOT NULL FROM curation_correction_values v WHERE v.operation_id=$1 AND `+correctionOwned+` AND ($2='' OR release_id=nullif($2,'')::uuid) ORDER BY id`, record.ID, release)
	if err != nil {
		return out, err
	}
	targets := map[string]bool{}
	type value struct {
		release, track, field, text string
		display                     string
		albumTypes                  []string
		hasReviewBasis              bool
	}
	var values []value
	for rows.Next() {
		var v value
		var raw []byte
		if err = rows.Scan(&v.release, &v.track, &v.field, &v.text, &v.display, &raw, &v.hasReviewBasis); err != nil {
			rows.Close()
			return out, err
		}
		if len(raw) > 0 {
			if err = json.Unmarshal(raw, &v.albumTypes); err != nil {
				rows.Close()
				return out, err
			}
		}
		targets[v.release] = true
		values = append(values, v)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(values) == 0 {
		var superseded bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_correction_values
 WHERE operation_id=$1 AND withdrawn_by IS NULL AND ($2='' OR release_id=nullif($2,'')::uuid))`, record.ID, release).Scan(&superseded)
		if err != nil {
			return out, err
		}
		if superseded {
			return out, operations.Conflict("revert_conflict", i18n.T("此范围已没有此操作的修正。", "This action has no corrections left in the selected scope."))
		}
		return out, operations.Conflict("already_reverted", i18n.T("修正值已经撤销。", "The correction has already been undone."))
	}
	changedIDs := slices.DeleteFunc(slices.Sorted(maps.Keys(targets)), func(id string) bool { _, loaded := batch.before[id]; return loaded })
	before, err := catalog.LoadCurationEvidence(ctx, tx, changedIDs)
	if err != nil {
		return out, err
	}
	suppressedRoles := map[[2]string]bool{}
	for _, v := range values {
		if IsRoleCreditField(v.field) && !v.hasReviewBasis {
			key := [2]string{v.track, v.field}
			if !suppressedRoles[key] {
				if _, err = k.Writer.SuppressCreditParts(ctx, tx, record.ID, "track", v.track, v.field, id, operations.ActorID(ctx)); err != nil {
					return out, err
				}
				suppressedRoles[key] = true
			}
			continue
		}
		kind, target := "release", v.release
		if v.track != "" {
			kind, target = "track", v.track
		}
		if v.display != "" {
			handled, err := k.Writer.SuppressCreditParts(ctx, tx, record.ID, kind, target, v.display, id, operations.ActorID(ctx))
			if err != nil {
				return out, err
			}
			if !handled {
				intent, err := correctionIntent(v.display, v.text, v.albumTypes)
				if err != nil {
					return out, err
				}
				if err = suppressField(ctx, tx, kind, target, v.display, intent, id, operations.ActorID(ctx)); err != nil {
					return out, err
				}
			}
			continue
		}
		if err = insertSuppression(ctx, tx, kind, target, "correction_"+v.field, operations.Fingerprint(v.text), v.text, id, operations.ActorID(ctx)); err != nil {
			return out, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE curation_correction_values v SET withdrawn_by=$2 WHERE v.operation_id=$1 AND `+correctionOwned+` AND ($3='' OR release_id=nullif($3,'')::uuid)`, record.ID, id, release); err != nil {
		return out, err
	}
	target := values[0].release
	lock, err := governance.LockAutoReleaseForRevert(ctx, tx, target)
	if err != nil {
		return out, err
	}
	out, err = externalOutcome(ctx, lock, record.After, record.Before)
	out.Response = map[string]string{"operation_id": id}
	if err == nil {
		if batch.before == nil {
			batch.before = map[string]catalog.CurationEvidence{}
		}
		for id, e := range before {
			if _, ok := batch.before[id]; !ok {
				batch.before[id] = e
			}
		}
		for _, v := range values {
			field := v.field
			if IsRoleCreditField(field) {
				field = "role_credits"
			}
			batch.fields.Add(v.release, v.track, field)
		}
	}
	return out, err
}

func (r *Reverter) RevertCorrections(ctx context.Context, actor, key, release, cursor, requestID string) (RevertResult, error) {
	out := RevertResult{Skipped: []SkippedRevert{}}
	key, valid := operations.NormalizeKey(key)
	if !valid || (release != "" && !uuid.Valid(release)) {
		return out, operations.Invalid("invalid_input", i18n.T("撤销范围或请求标识无效。", "The scope for undoing changes or the request ID is invalid."))
	}
	pageKey := "0"
	offset := 0
	invalidCursor := operations.Invalid("invalid_input", i18n.T("撤销记录的分页参数无效。", "The pagination parameters for the undo history are invalid."))
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if release != "" || err != nil || n <= 0 || strconv.Itoa(n) != cursor {
			return out, invalidCursor
		}
		offset = n
		pageKey = cursor
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	scope := "correction/" + release
	insert, err := tx.ExecContext(ctx, `INSERT INTO curation_match_revert_receipts(actor_id,request_key,scope) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, actor, key, scope)
	if err != nil {
		return out, err
	}
	var saved string
	var response []byte
	var processed int
	if err = tx.QueryRowContext(ctx, `SELECT scope,processed,coalesce(pages->$3::text,CASE WHEN $3='0' THEN pages->'result' END) FROM curation_match_revert_receipts WHERE actor_id=$1 AND request_key=$2 FOR UPDATE`, actor, key, pageKey).Scan(&saved, &processed, &response); err != nil {
		return out, err
	}
	if saved != scope {
		return out, operations.Conflict("idempotency_conflict", i18n.T("此请求标识已用于其他范围。", "This request ID has already been used for a different scope."))
	}
	if response != nil {
		err = json.Unmarshal(response, &out)
		return out, err
	}
	if processed != offset {
		return out, invalidCursor
	}
	inserted, err := insert.RowsAffected()
	if err != nil {
		return out, err
	}
	if inserted > 0 {
		_, err = tx.ExecContext(ctx, `UPDATE curation_match_revert_receipts SET match_ids=ARRAY(
 SELECT o.id FROM operations o WHERE o.operation_type='model_correction' AND EXISTS(SELECT FROM curation_correction_values v JOIN curation_eligible_releases e ON e.id=v.release_id
 WHERE v.operation_id=o.id AND `+correctionOwned+` AND ($3='' OR v.release_id=nullif($3,'')::uuid)) ORDER BY o.created_at DESC,o.id DESC)
 WHERE actor_id=$1 AND request_key=$2`, actor, key, release)
		if err != nil {
			return out, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT coalesce(owner::text,''),EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=owner AND `+correctionOwned+` AND v.release_id<>nullif($4,'')::uuid), cardinality(match_ids)
 FROM curation_match_revert_receipts CROSS JOIN LATERAL unnest(match_ids[$3::int+1:CASE WHEN $4='' THEN $3::int+50 ELSE cardinality(match_ids) END]) WITH ORDINALITY p(owner,pos)
 WHERE actor_id=$1 AND request_key=$2 ORDER BY pos`, actor, key, offset, release)
	if err != nil {
		return out, err
	}
	var total int
	type candidate struct {
		id      string
		partial bool
	}
	var owners []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.partial, &total); err != nil {
			rows.Close()
			return out, err
		}
		processed++
		if c.id != "" {
			owners = append(owners, c)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	if offset > 0 && processed == offset {
		return out, invalidCursor
	}
	batch := new(correctionRevertBatch)
	var after []func()
	for _, c := range owners {
		spec, _, err := r.revertOperation(actor, key, requestID, operations.RevertCandidate{ID: c.id, Type: correctionMode})
		if err != nil {
			return out, err
		}
		k, ok := r.kinds[correctionMode].(CorrectionOperations)
		if !ok {
			return out, operations.Conflict("not_revertible", i18n.T("不支持此修正操作。", "This correction action is unsupported."))
		}
		// 逐条撤销共用一批字段刷新，执行器换成带批次的版本。
		execute := operations.RevertExecutor(batchCorrectionOperations{k, batch}, c.id)
		if c.partial {
			spec.Type = "model_correction_withdrawal"
			spec.Fingerprint = operations.Fingerprint([]string{spec.Type, c.id, release})
			execute = func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
				record, err := operations.LoadForUpdate(ctx, tx, c.id)
				if err != nil {
					return operations.Outcome{}, err
				}
				return k.withdraw(ctx, tx, id, record, release, batch)
			}
		}
		previousFields := batch.fields
		res, fn, err := revertWithSavepoint(ctx, tx, spec, execute)
		if err != nil {
			batch.fields = previousFields
			var failure *operations.Failure
			if !errors.As(err, &failure) {
				return out, err
			}
			out.Skipped = append(out.Skipped, SkippedRevert{c.id, failure.Code})
			continue
		}
		if !res.Replayed {
			out.Reverted++
		}
		if fn != nil {
			after = append(after, fn)
		}
	}
	if err = batch.publish(ctx, tx); err != nil {
		return out, err
	}
	if processed < total {
		next := strconv.Itoa(processed)
		out.NextCursor = &next
	}
	response, err = json.Marshal(out)
	if err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE curation_match_revert_receipts SET pages=pages||jsonb_build_object($4::text,$3::jsonb),processed=$5 WHERE actor_id=$1 AND request_key=$2`, actor, key, response, pageKey, processed); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	for _, fn := range after {
		fn()
	}
	return out, nil
}
