package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"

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
func (k CorrectionOperations) Revert(ctx context.Context, tx *sql.Tx, id string, r operations.Record) (operations.Outcome, error) {
	return k.withdraw(ctx, tx, id, r, "")
}
func (k CorrectionOperations) withdraw(ctx context.Context, tx *sql.Tx, id string, record operations.Record, release string) (operations.Outcome, error) {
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
	changedIDs := slices.Sorted(maps.Keys(targets))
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
	if err = refreshCorrectionFieldOwners(ctx, tx, []string{record.ID}, release); err != nil {
		return out, err
	}
	after, err := catalog.LoadCurationEvidence(ctx, tx, changedIDs)
	if err != nil {
		return out, err
	}
	if err = requeueCorrectionChanges(ctx, tx, before, after); err != nil {
		return out, err
	}
	target := values[0].release
	lock, err := governance.LockAutoReleaseForRevert(ctx, tx, target)
	if err != nil {
		return out, err
	}
	out, err = externalOutcome(ctx, lock, record.After, record.Before)
	out.Response = map[string]string{"operation_id": id}
	return out, err
}

func (r *Reverter) RevertCorrections(ctx context.Context, actor, key, release, requestID string) (RevertResult, error) {
	out := RevertResult{Skipped: []SkippedRevert{}}
	key, valid := operations.NormalizeKey(key)
	if !valid || (release != "" && !uuid.Valid(release)) {
		return out, operations.Invalid("invalid_input", i18n.T("撤销范围或请求标识无效。", "The scope for undoing changes or the request ID is invalid."))
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	scope := "correction/" + release
	if _, err = tx.ExecContext(ctx, `INSERT INTO curation_match_revert_receipts(actor_id,request_key,scope) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, actor, key, scope); err != nil {
		return out, err
	}
	var saved string
	var response []byte
	if err = tx.QueryRowContext(ctx, `SELECT scope,pages->'result' FROM curation_match_revert_receipts WHERE actor_id=$1 AND request_key=$2 FOR UPDATE`, actor, key).Scan(&saved, &response); err != nil {
		return out, err
	}
	if saved != scope {
		return out, operations.Conflict("idempotency_conflict", i18n.T("此请求标识已用于其他范围。", "This request ID has already been used for a different scope."))
	}
	if response != nil {
		err = json.Unmarshal(response, &out)
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.id::text,EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=o.id AND `+correctionOwned+` AND v.release_id<>nullif($1,'')::uuid)
 FROM operations o WHERE o.operation_type='model_correction' AND EXISTS(SELECT FROM curation_correction_values v JOIN curation_eligible_releases e ON e.id=v.release_id
 WHERE v.operation_id=o.id AND `+correctionOwned+` AND ($1='' OR v.release_id=nullif($1,'')::uuid)) ORDER BY o.created_at DESC,o.id DESC`, release)
	if err != nil {
		return out, err
	}
	type candidate struct {
		id      string
		partial bool
	}
	var owners []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.partial); err != nil {
			rows.Close()
			return out, err
		}
		owners = append(owners, c)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	var after []func()
	for _, c := range owners {
		spec, execute, err := r.revertOperation(actor, key, requestID, operations.RevertCandidate{ID: c.id, Type: correctionMode})
		if err != nil {
			return out, err
		}
		if c.partial {
			spec.Type = "model_correction_withdrawal"
			spec.Fingerprint = operations.Fingerprint([]string{spec.Type, c.id, release})
			execute = func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
				record, err := operations.LoadForUpdate(ctx, tx, c.id)
				if err != nil {
					return operations.Outcome{}, err
				}
				k, ok := r.kinds[correctionMode].(CorrectionOperations)
				if !ok {
					return operations.Outcome{}, operations.Conflict("not_revertible", i18n.T("不支持此修正操作。", "This correction action is unsupported."))
				}
				return k.withdraw(ctx, tx, id, record, release)
			}
		}
		res, fn, err := revertWithSavepoint(ctx, tx, spec, execute)
		if err != nil {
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
	response, err = json.Marshal(out)
	if err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE curation_match_revert_receipts SET pages=jsonb_build_object('result',$3::jsonb) WHERE actor_id=$1 AND request_key=$2`, actor, key, response); err != nil {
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
