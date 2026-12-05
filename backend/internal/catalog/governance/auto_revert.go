package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// AutoSuppressionWriter 由 curation 实现，在撤销事务中记录被撤掉的规范化意图与本次撤销者。
type AutoSuppressionWriter interface {
	SuppressReleaseValue(ctx context.Context, tx *sql.Tx, releaseID, field string, value catalog.CorrectionIntent, revertID, actorID string) error
}

// 本地拆分按段和连接词抑制，同一个显示名仍可采用别的署名结构。
type splitSuppressionWriter interface {
	SuppressCreditParts(ctx context.Context, tx *sql.Tx, owner, target, targetID, field, revertID, actorID string) (bool, error)
}

func suppressCreditParts(ctx context.Context, tx *sql.Tx, w any, owner, target, id, field, revertID string) (bool, error) {
	if field != "artist" && field != "album_artist" {
		return false, nil
	}
	if splits, ok := w.(splitSuppressionWriter); ok {
		return splits.SuppressCreditParts(ctx, tx, owner, target, id, field, revertID, operations.ActorID(ctx))
	}
	return false, nil
}

type autoCorrectionKind struct{ suppressions AutoSuppressionWriter }

// AutoCorrectionOperations 在装配时要求提供“不再提出”的写入能力。
func AutoCorrectionOperations(suppressions AutoSuppressionWriter) operations.Kind {
	if suppressions == nil {
		panic("注册自动整理操作需要提供不再提出标记的写入器")
	}
	return autoCorrectionKind{suppressions}
}

func (autoCorrectionKind) Type() string { return operations.TypeReleaseAutoCorrection }

var autoFields = fieldresolve.NewRegistry()

func readAutoState(raw json.RawMessage) (autoRecordState, error) {
	var state autoRecordState
	if err := json.Unmarshal(raw, &state); err != nil {
		return autoRecordState{}, err
	}
	if len(state.Fields) == 0 {
		return autoRecordState{}, errors.New("自动操作记录缺少字段")
	}
	for name, snapshot := range state.Fields {
		field, ok := correctableFieldNamed(name)
		if !ok {
			if _, known := autoFields.Field(fieldresolve.Release, name); !known {
				return autoRecordState{}, errors.New("自动操作记录的字段无效")
			}
			continue
		}
		if snapshot.Auto != nil && snapshot.Auto.SnapshotID != "" {
			continue
		}
		if snapshot.Auto != nil {
			intent, err := restoredIntent(field, &snapshot.Auto.CorrectionIntent)
			if err != nil {
				return autoRecordState{}, err
			}
			snapshot.Auto.CorrectionIntent = *intent
		}
	}
	return state, nil
}

func readAutoStates(record operations.Record) (before, after autoRecordState, invalidation bool, err error) {
	before, err = readAutoState(record.Before)
	if err != nil {
		return before, after, false, err
	}
	after, err = readAutoState(record.After)
	if err != nil {
		return before, after, false, err
	}
	return before, after, normalizeInvalidation(before.Fields, after.Fields), nil
}

func (k autoCorrectionKind) Revert(ctx context.Context, tx *sql.Tx, operationID string, original operations.Record) (operations.Outcome, error) {
	locked, err := lockAutoRelease(ctx, tx, original.TargetID, false)
	if err != nil {
		return operations.Outcome{}, err
	}
	prior, after, invalidation, err := readAutoStates(original)
	if err != nil {
		return operations.Outcome{}, err
	}
	if invalidation {
		return revertInvalidation(ctx, tx, locked, original, prior.Fields, false)
	}
	return revertAutoFields(ctx, tx, original, operationID, locked, prior.Fields, after.Fields, catalog.CorrectableFields, k.suppressions, k.suppressions.SuppressReleaseValue)
}

// 只还原仍由旧操作持有的槽位；被改写的槽位仍按原快照写抑制。
func revertAutoFields(ctx context.Context, tx *sql.Tx, original operations.Record, id string, locked lockedAutoFields, prior, after map[string]autoFieldState, definitions []catalog.CorrectableField, writer any, suppress func(context.Context, *sql.Tx, string, string, catalog.CorrectionIntent, string, string) error) (operations.Outcome, error) {
	store := locked.storage()
	next := make(map[string]*ownedAutoIntent, len(prior))
	for _, name := range OrderedAutoNames(definitions, prior) {
		value := after[name].Auto
		if value == nil {
			return operations.Outcome{}, errors.New("撤销快照缺少自动值")
		}
		old, err := store.prepareUndo(ctx, name, value, prior[name].Auto)
		if err != nil {
			return operations.Outcome{}, err
		}
		current, exists := store.Current(name)
		if exists && current.OperationID == original.ID {
			next[name] = old
		} else if !operations.ForcedRevert(ctx) {
			label := catalog.EnglishFieldLabel(store.target == "track", fieldName(name))
			if !exists {
				return operations.Outcome{}, operations.Conflict("revert_conflict", i18n.Tf("%[1]s的自动值已移除。",
					"The automatic value for \"%[2]s\" has been removed.", name, label))
			}
			return operations.Outcome{}, operations.Conflict("revert_conflict", i18n.Tf("%[1]s已由操作 %[2]s 修改。",
				"Another operation changed the value for \"%[3]s\".", name, current.OperationID, label))
		}
	}
	var out operations.Outcome
	var err error
	if len(next) > 0 {
		out, err = locked.replace(ctx, next)
	} else {
		out, err = supersededAutoOutcome(ctx, locked, original.TargetID, after)
	}
	if err != nil {
		return operations.Outcome{}, err
	}
	for name := range prior {
		handled, err := suppressCreditParts(ctx, tx, writer, original.ID, store.target, store.id, name, id)
		if err != nil {
			return operations.Outcome{}, err
		}
		if !handled {
			intent := after[name].Auto.CorrectionIntent
			if current, ok := store.Current(name); ok && current.OperationID == original.ID {
				intent = current.Intent()
			}
			if err = suppress(ctx, tx, store.id, name, intent, id, operations.ActorID(ctx)); err != nil {
				return operations.Outcome{}, err
			}
		}
	}
	out.RevertDetails.Superseded = len(next) == 0
	out.ResponseRevision = locked.EditRevision()
	return out, nil
}

// 旧值均已失效，只记录本次抑制产生的版本，并保留真实的字段快照。
func supersededAutoOutcome(ctx context.Context, locked lockedAutoFields, releaseID string, written map[string]autoFieldState) (operations.Outcome, error) {
	store := locked.storage()
	var snapshot any
	var fields map[string]autoFieldState
	var trackID string
	if track, ok := locked.(*LockedAutoTrack); ok {
		names := make(map[string]*ownedAutoIntent, len(written))
		for name := range written {
			names[name] = nil
		}
		state := trackAutoSnapshot(track.state, names, store.current)
		releaseID, trackID, fields, snapshot = track.ReleaseID(), state.TrackID, state.Fields, state
	} else {
		effective, err := loadFieldValues(ctx, store.tx, releasesql.ReleaseSource, releaseID)
		if err != nil {
			return operations.Outcome{}, err
		}
		fields = make(map[string]autoFieldState, len(written))
		for name := range written {
			entry := autoFieldState{}
			if value, ok := store.Current(name); ok {
				entry.Auto = ownedIntent(value)
			}
			fields[name] = entry
		}
		for i, def := range catalog.CorrectableFields {
			if entry, ok := fields[def.Name]; ok {
				entry.Effective = effective[i]
				fields[def.Name] = entry
			}
		}
		snapshot = autoRecordState{Fields: fields}
	}
	if _, err := loadAdditionalEffective(ctx, store.tx, releaseID, trackID, fields); err != nil {
		return operations.Outcome{}, err
	}
	out := operations.Outcome{TargetType: operations.TargetRelease, TargetID: releaseID, Before: snapshot, After: snapshot}
	err := store.tx.QueryRowContext(ctx, `UPDATE releases SET auto_revision=auto_revision+1 WHERE id=$1 RETURNING auto_revision-1,auto_revision`, releaseID).Scan(&out.ExpectedRevision, &out.ResultRevision)
	return out, err
}

func (autoCorrectionKind) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	infos, err := loadReleaseInfos(ctx, q, records)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(infos))
	for id := range infos {
		ids = append(ids, id)
	}
	rows, err := q.QueryContext(ctx, `SELECT release_id::text, field, operation_id::text FROM catalog_owned_field_values WHERE track_id IS NULL AND release_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := map[[3]string]bool{}
	for rows.Next() {
		var id, field, owner string
		if err := rows.Scan(&id, &field, &owner); err != nil {
			return nil, err
		}
		owners[[3]string{id, fieldName(field), owner}] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var invalidations []string
	descriptions := make(map[string]operations.Description, len(records))
	for _, record := range records {
		var d operations.Description
		if entry, ok := infos[record.TargetID]; ok {
			d.Release = &entry.info
		}
		before, after, invalidation, err := readAutoStates(record)
		if err == nil && len(before.Fields) == len(after.Fields) {
			changes := make([]map[string]any, 0, len(before.Fields))
			d.Revertible = record.Type != operations.TypeRevert && record.RevertedByID == ""
			for _, name := range OrderedAutoNames(catalog.CorrectableFields, before.Fields) {
				prior := before.Fields[name]
				next, ok := after.Fields[name]
				if !ok {
					break
				}
				changes = append(changes, map[string]any{"field": name, "before": prior.display(), "after": next.display()})
				d.Revertible = d.Revertible && owners[[3]string{record.TargetID, fieldName(name), record.ID}]
			}
			if len(changes) == len(before.Fields) {
				kind := operations.TypeReleaseAutoCorrection
				if invalidation {
					kind = TypeReleaseAutoInvalidation
					if record.Type != operations.TypeRevert && record.RevertedByID == "" {
						invalidations = append(invalidations, record.ID)
					}
				}
				d.Changes = map[string]any{"kind": kind, "fields": changes}
			} else {
				d.Revertible = false
			}
		}
		descriptions[record.ID] = d
	}
	return describeInvalidations(ctx, q, descriptions, invalidations, false)
}

func (autoCorrectionKind) PreviewRevert(ctx context.Context, q operations.Queryer, record operations.Record) ([]operations.PreviewChange, error) {
	before, _, _, err := readAutoStates(record)
	if err != nil {
		return nil, err
	}
	scan, err := loadFieldValues(ctx, q, "releases", record.TargetID)
	if err != nil {
		return nil, err
	}
	effective, err := loadFieldValues(ctx, q, releasesql.ReleaseSource, record.TargetID)
	if err != nil {
		return nil, err
	}
	corrections, err := catalog.LoadCorrectionIntents(ctx, q, record.TargetID)
	if err != nil {
		return nil, err
	}
	changes := make([]operations.PreviewChange, 0, len(before.Fields))
	for i, field := range catalog.CorrectableFields {
		prior, ok := before.Fields[field.Name]
		if !ok {
			continue
		}
		after := scan[i]
		if correction, ok := corrections[fieldName(field.Name)]; ok {
			after = correction.Value
		} else {
			after, err = previewAutoField(ctx, q, "release", record.TargetID, field.Name, record, prior, after)
			if err != nil {
				return nil, err
			}
		}
		changes = append(changes, operations.PreviewChange{Field: field.Name, Before: effective[i], After: after})
	}
	return previewAdditionalFields(ctx, q, record, "", before.Fields, changes)
}

// OrderedAutoNames 保留已有字段的展示顺序，其余字段按名字排列。
func OrderedAutoNames[T any](definitions []catalog.CorrectableField, fields map[string]T) []string {
	names := make([]string, 0, len(fields))
	rest := maps.Clone(fields)
	for _, field := range definitions {
		if _, ok := rest[field.Name]; ok {
			names = append(names, field.Name)
			delete(rest, field.Name)
		}
	}
	return append(names, slices.Sorted(maps.Keys(rest))...)
}
