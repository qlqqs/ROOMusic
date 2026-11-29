package governance

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

type TrackAutoSuppressionWriter interface {
	SuppressTrackValue(context.Context, *sql.Tx, string, string, catalog.CorrectionIntent, string, string) error
}

type trackAutoCorrectionKind struct{ suppressions TrackAutoSuppressionWriter }

func TrackAutoCorrectionOperations(w TrackAutoSuppressionWriter) operations.Kind {
	if w == nil {
		panic("注册曲目自动整理操作需要提供不再提出标记的写入器")
	}
	return trackAutoCorrectionKind{w}
}

func (trackAutoCorrectionKind) Type() string { return TypeTrackAutoCorrection }

func readTrackAutoStates(record operations.Record) (before, after trackAutoRecord, invalidation bool, err error) {
	if err = json.Unmarshal(record.Before, &before); err != nil {
		return before, after, false, err
	}
	if err = json.Unmarshal(record.After, &after); err != nil {
		return before, after, false, err
	}
	return before, after, normalizeInvalidation(before.Fields, after.Fields), nil
}

func (k trackAutoCorrectionKind) Revert(ctx context.Context, tx *sql.Tx, id string, original operations.Record) (operations.Outcome, error) {
	prior, after, invalidation, err := readTrackAutoStates(original)
	if err != nil {
		return operations.Outcome{}, err
	}
	locked, err := LockAutoTrackForRevert(ctx, tx, prior.TrackID)
	if err != nil {
		return operations.Outcome{}, err
	}
	if invalidation {
		return revertInvalidation(ctx, tx, locked, original, prior.Fields, true)
	}
	return revertAutoFields(ctx, tx, original, id, locked, prior.Fields, after.Fields, catalog.TrackCorrectableFields, k.suppressions, k.suppressions.SuppressTrackValue)
}

func (trackAutoCorrectionKind) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	infos, err := loadReleaseInfos(ctx, q, records)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(records))
	for _, r := range records {
		ids = append(ids, r.ID)
	}
	rows, err := q.QueryContext(ctx, `SELECT operation_id::text,track_id::text,field FROM catalog_owned_field_values WHERE track_id IS NOT NULL AND operation_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := map[[3]string]bool{}
	for rows.Next() {
		var key [3]string
		if err := rows.Scan(&key[0], &key[1], &key[2]); err != nil {
			return nil, err
		}
		owners[key] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var invalidations []string
	descriptions := make(map[string]operations.Description, len(records))
	for _, record := range records {
		d := infos.describe(record)
		before, after, invalidation, err := readTrackAutoStates(record)
		if err != nil {
			return nil, err
		}
		d.Revertible = record.Type != operations.TypeRevert && record.RevertedByID == "" && len(after.Fields) > 0
		var changes []map[string]any
		for _, name := range OrderedAutoNames(catalog.TrackCorrectableFields, after.Fields) {
			state := after.Fields[name]
			changes = append(changes, map[string]any{"field": name, "before": before.Fields[name].display(), "after": state.display()})
			d.Revertible = d.Revertible && owners[[3]string{record.ID, after.TrackID, name}]
		}
		kind := TypeTrackAutoCorrection
		if invalidation {
			kind = TypeTrackAutoInvalidation
			if record.Type != operations.TypeRevert && record.RevertedByID == "" {
				invalidations = append(invalidations, record.ID)
			}
		}
		d.Changes = map[string]any{"kind": kind, "track": map[string]string{"id": after.TrackID, "title": after.TrackTitle}, "fields": changes}
		descriptions[record.ID] = d
	}
	return describeInvalidations(ctx, q, descriptions, invalidations, true)
}

func (trackAutoCorrectionKind) PreviewRevert(ctx context.Context, q operations.Queryer, record operations.Record) ([]operations.PreviewChange, error) {
	before, _, _, err := readTrackAutoStates(record)
	if err != nil {
		return nil, err
	}
	state, err := NewStore(q).loadTrackCorrectionState(ctx, before.TrackID, false)
	if err != nil {
		return nil, err
	}
	var changes []operations.PreviewChange
	for _, f := range state.Fields {
		if _, legacy := findCorrectionField(catalog.TrackCorrectableFields, f.Field); !legacy {
			continue
		}
		prior, ok := before.Fields[f.Field]
		if !ok {
			continue
		}
		after := f.ScanValue
		if f.Correction != nil {
			after = f.Correction.Value
		} else {
			after, err = previewAutoField(ctx, q, "track", before.TrackID, f.Field, record, prior, after)
			if err != nil {
				return nil, err
			}
		}
		changes = append(changes, operations.PreviewChange{Field: f.Field, Before: f.EffectiveValue, After: after})
	}
	return previewAdditionalFields(ctx, q, record, before.TrackID, before.Fields, changes)
}
