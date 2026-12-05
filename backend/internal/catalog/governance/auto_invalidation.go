package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const (
	TypeReleaseAutoInvalidation = "release_auto_invalidation"
	TypeTrackAutoInvalidation   = "track_auto_invalidation"
)

type lockedAutoFields interface {
	storage() *fieldStorage
	Current(string) (catalog.AutoValue, bool)
	EditRevision() int64
	ScanBasis(context.Context) (map[string]json.RawMessage, error)
	replace(context.Context, map[string]*ownedAutoIntent) (operations.Outcome, error)
}

func SameScanBasis(a, b json.RawMessage) (bool, error) {
	if a == nil || b == nil {
		return a == nil && b == nil, nil
	}
	var left, right any
	if err := json.Unmarshal(a, &left); err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, &right); err != nil {
		return false, err
	}
	return reflect.DeepEqual(left, right), nil
}

// InvalidateAutoFields 在与扫描相同的目录锁内复核快照，只删除仍归原写入者的过期字段。
func InvalidateAutoFields(ctx context.Context, tx *sql.Tx, releaseID string, candidate catalog.StaleAutoFields) (operations.Outcome, error) {
	var target lockedAutoFields
	if candidate.TrackID != "" {
		t, err := LockAutoTrack(ctx, tx, candidate.TrackID)
		if err != nil {
			return operations.Outcome{}, err
		}
		if t.ReleaseID() != releaseID {
			return operations.Outcome{}, operations.Conflict("item_stale", i18n.T("曲目所属发行已变更。", "This track now belongs to a different release."))
		}
		target = t
	} else {
		r, err := LockAutoRelease(ctx, tx, releaseID)
		if err != nil {
			return operations.Outcome{}, err
		}
		target = r
	}
	scan, err := target.ScanBasis(ctx)
	if err != nil {
		return operations.Outcome{}, err
	}
	remove := map[string]*ownedAutoIntent{}
	for name, owner := range candidate.Owners {
		storage := target.storage()
		var layer, source string
		err = tx.QueryRowContext(ctx, `SELECT CASE WHEN model THEN 'model' ELSE 'external' END,source
 FROM catalog_owned_field_values WHERE coalesce(track_id,release_id)=$1 AND field=$2 AND operation_id=$3`, storage.id, fieldName(name), owner).Scan(&layer, &source)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return operations.Outcome{}, err
		}
		if err = storage.selectField(ctx, name, layer, source); err != nil {
			return operations.Outcome{}, err
		}
		storage.undo[name] = owner
		current, ok := target.Current(name)
		if !ok || current.OperationID != owner || current.ScanBasis == nil || current.SnapshotID != "" {
			continue
		}
		same, err := SameScanBasis(current.ScanBasis, scan[name])
		if err != nil {
			return operations.Outcome{}, err
		}
		if !same {
			remove[name] = nil
		}
	}
	if len(remove) == 0 {
		return operations.Outcome{}, operations.Conflict("nothing_to_apply", i18n.T("扫描依据已复核。", "The scan evidence has already been reviewed."))
	}
	out, err := target.replace(ctx, remove)
	if err == nil {
		markInvalidation(out.Before, scan)
		markInvalidation(out.After, scan)
	}
	return out, err
}

func markInvalidation(snapshot any, scan map[string]json.RawMessage) {
	var fields map[string]autoFieldState
	switch record := snapshot.(type) {
	case autoRecordState:
		fields = record.Fields
	case trackAutoRecord:
		fields = record.Fields
	}
	for name, entry := range fields {
		entry.InvalidatingScan = scan[name]
		if entry.InvalidatingScan == nil {
			entry.InvalidatingScan = json.RawMessage("null")
		}
		fields[name] = entry
	}
}

func isInvalidation(fields map[string]autoFieldState) bool {
	for _, field := range fields {
		if field.InvalidatingScan != nil {
			return true
		}
	}
	return false
}

// 旧作废快照可能省略扫描值为空的字段依据，读取时补齐前后态。
func normalizeInvalidation(before, after map[string]autoFieldState) bool {
	if !isInvalidation(before) && !isInvalidation(after) {
		return false
	}
	for _, fields := range []map[string]autoFieldState{before, after} {
		for name, field := range fields {
			if field.InvalidatingScan == nil {
				field.InvalidatingScan = json.RawMessage("null")
				fields[name] = field
			}
		}
	}
	return true
}

// 作废记录的 JSON null 恢复为 SQL NULL，以保留空扫描依据的取值语义。
func (s autoFieldState) restoredInvalidatedAuto() *ownedAutoIntent {
	restored := *s.Auto
	restored.ScanBasis = s.InvalidatingScan
	if string(restored.ScanBasis) == "null" {
		restored.ScanBasis = nil
	}
	return &restored
}

// 不留自动行的字段用作废记录核对归属。列表和锁内撤销共用同一判断。
func revertibleInvalidations(ctx context.Context, q operations.Queryer, ids []string, track bool) (map[string]bool, error) {
	allowed := map[string]bool{}
	if len(ids) == 0 {
		return allowed, nil
	}
	target := `JOIN releases r ON r.id=o.target_id
	LEFT JOIN release_scan_values s ON s.release_id=r.id AND s.field=f.key
	LEFT JOIN catalog_owned_field_values a ON a.track_id IS NULL AND a.release_id=r.id AND a.field=CASE f.key WHEN 'album_type' THEN 'album_types' ELSE f.key END`
	current := `coalesce(catalog_release_scan_fields(r)->(CASE f.key WHEN 'album_type' THEN 'album_types' ELSE f.key END),s.value)`
	if track {
		target = `JOIN tracks t ON t.id=(o.after_state->>'track_id')::uuid
		JOIN media m ON m.id=t.medium_id
		LEFT JOIN catalog_owned_field_values a ON a.track_id IS NOT NULL AND a.track_id=t.id AND a.field=CASE f.key WHEN 'album_type' THEN 'album_types' ELSE f.key END`
		current = `catalog_track_scan_fields(t,m)->f.key`
	}
	target += ` AND a.source=coalesce(owner.origin->>'provider','') AND a.model=(
 catalog_model_writer((o.before_state->'fields'->f.key->'auto'->>'writer_level')::int,owner.origin))`
	rows, err := q.QueryContext(ctx, `SELECT o.id::text,bool_and(a.operation_id IS NULL
		AND coalesce(`+current+`,'null'::jsonb)=coalesce(f.value->'scan_value','null'::jsonb)
		AND NOT EXISTS (SELECT FROM operations later JOIN operations prior_owner ON prior_owner.id=(later.before_state->'fields'->f.key->'auto'->>'operation_id')::uuid WHERE later.target_id=o.target_id
 AND prior_owner.origin->>'provider' IS NOT DISTINCT FROM owner.origin->>'provider' AND
 (catalog_model_writer((later.before_state->'fields'->f.key->'auto'->>'writer_level')::int,prior_owner.origin)) = (catalog_model_writer((o.before_state->'fields'->f.key->'auto'->>'writer_level')::int,owner.origin))
		AND later.operation_type=o.operation_type AND later.result_revision>o.result_revision
		AND later.after_state->>'track_id' IS NOT DISTINCT FROM o.after_state->>'track_id'
		AND (later.after_state->'fields') ? f.key
		AND (jsonb_path_exists(later.before_state->'fields', '$.*.scan_value')
		 OR jsonb_path_exists(later.after_state->'fields', '$.*.scan_value'))
		AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=later.id)))
		FROM operations o CROSS JOIN LATERAL jsonb_each(o.after_state->'fields') f JOIN operations owner ON owner.id=(o.before_state->'fields'->f.key->'auto'->>'operation_id')::uuid `+target+`
		WHERE o.id=ANY($1::uuid[]) GROUP BY o.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var ok bool
		if err := rows.Scan(&id, &ok); err != nil {
			return nil, err
		}
		allowed[id] = ok
	}
	return allowed, rows.Err()
}

func revertInvalidation(ctx context.Context, tx *sql.Tx, target lockedAutoFields, original operations.Record, prior map[string]autoFieldState, track bool) (operations.Outcome, error) {
	allowed, err := revertibleInvalidations(ctx, tx, []string{original.ID}, track)
	if err != nil {
		return operations.Outcome{}, err
	}
	if !allowed[original.ID] {
		return operations.Outcome{}, operations.Conflict("revert_conflict", i18n.T("此信息已重新写入，或扫描依据已变化。", "This field has been set again or the scan evidence has changed."))
	}
	next := make(map[string]*ownedAutoIntent, len(prior))
	scan := make(map[string]json.RawMessage, len(prior))
	for name, field := range prior {
		storage := target.storage()
		k, err := storage.operationField(ctx, name, field.Auto)
		if err != nil {
			return operations.Outcome{}, err
		}
		if err = storage.selectField(ctx, name, k.Layer, k.Source); err != nil {
			return operations.Outcome{}, err
		}
		storage.restore = true
		next[name] = field.restoredInvalidatedAuto()
		scan[name] = field.InvalidatingScan
	}
	out, err := target.replace(ctx, next)
	if err == nil {
		markInvalidation(out.Before, scan)
		markInvalidation(out.After, scan)
		out.ResponseRevision = target.EditRevision()
	}
	return out, err
}

func describeInvalidations(ctx context.Context, q operations.Queryer, descriptions map[string]operations.Description, ids []string, track bool) (map[string]operations.Description, error) {
	allowed, err := revertibleInvalidations(ctx, q, ids, track)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		d := descriptions[id]
		d.Revertible = allowed[id]
		descriptions[id] = d
	}
	return descriptions, nil
}
