package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type fieldStorage struct {
	batch      *AutoFieldBatch
	operation  string
	tx         *sql.Tx
	target, id string
	keys       map[string]LayerField
	current    map[string]catalog.AutoValue
	undo       map[string]string
	restore    bool
}

func (s *fieldStorage) Current(field string) (catalog.AutoValue, bool) {
	v, ok := s.current[field]
	return v, ok
}

func (s *fieldStorage) SelectSource(ctx context.Context, provider string, level catalog.AutoWriterLevel, fields map[string]catalog.CorrectionIntent) error {
	layer := "external"
	if level == catalog.LevelModelLocal || level == catalog.LevelModelReference {
		layer = "model"
	}
	for field := range fields {
		if err := s.selectField(ctx, field, layer, provider); err != nil {
			return err
		}
	}
	return nil
}

func (s *fieldStorage) selectField(ctx context.Context, field, layer, source string) error {
	if s.keys == nil {
		s.keys = map[string]LayerField{}
		s.current = map[string]catalog.AutoValue{}
		s.undo = map[string]string{}
	}
	k := LayerField{s.target, s.id, fieldName(field), layer, source}
	s.keys[field] = k
	delete(s.current, field)
	v, err := k.read(ctx, s.tx)
	if err != nil || v == nil {
		return err
	}
	var value any
	if err = json.Unmarshal(v.Value, &value); err != nil {
		return err
	}
	s.current[field] = catalog.AutoValue{Mode: v.Mode, Value: value, OperationID: v.OperationID, Provider: source, WriterLevel: v.WriterLevel, ScanBasis: v.ScanBasis, SnapshotID: v.SnapshotID}
	return nil
}

func (s *fieldStorage) operationField(ctx context.Context, field string, v *ownedAutoIntent) (LayerField, error) {
	var source string
	var model bool
	err := s.tx.QueryRowContext(ctx, `SELECT coalesce(origin->>'provider',''),catalog_model_writer($2,origin) FROM operations WHERE id=$1`, v.OperationID, v.WriterLevel).Scan(&source, &model)
	layer := "external"
	if model {
		layer = "model"
	}
	return LayerField{s.target, s.id, fieldName(field), layer, source}, err
}

// 旧操作的前态可能属于另一个来源；只在原操作仍持有本位置时恢复同来源前态。
func (s *fieldStorage) prepareUndo(ctx context.Context, field string, after, prior *ownedAutoIntent) (*ownedAutoIntent, error) {
	k, err := s.operationField(ctx, field, after)
	if err != nil {
		return nil, err
	}
	if err = s.selectField(ctx, field, k.Layer, k.Source); err != nil {
		return nil, err
	}
	s.undo[field] = after.OperationID
	if prior != nil {
		old, err := s.operationField(ctx, field, prior)
		if err != nil {
			return nil, err
		}
		if old != k {
			return nil, nil
		}
	}
	return prior, nil
}

func (s *fieldStorage) write(ctx context.Context, field string, value *ownedAutoIntent) error {
	change := LayerChange{LayerField: s.keys[field], UndoOwner: s.undo[field], RestoreAbsent: s.restore}
	if value != nil {
		raw, err := json.Marshal(value.Value)
		if err != nil {
			return err
		}
		change.Next = &LayerValue{value.Mode, raw, value.OperationID, value.WriterLevel, value.ScanBasis, value.SnapshotID}
	}
	_, blocked, err := writeLayerValue(ctx, s.tx, change)
	if blocked {
		return operations.Conflict("nothing_to_apply", i18n.T("此信息已忽略。", "This field has already been ignored."))
	}
	return err
}

func (s *fieldStorage) storage() *fieldStorage { return s }

// 撤销预览与显示共用候选及扫描空缺判定，前态只参与同一层、同一来源的位置。
func previewAutoField(ctx context.Context, q operations.Queryer, target, id, field string, record operations.Record, prior autoFieldState, scan any) (any, error) {
	var raw, basis []byte
	if prior.Auto != nil && prior.InvalidatingScan != nil {
		prior.Auto = prior.restoredInvalidatedAuto()
	}
	previous, err := json.Marshal(prior.Auto)
	if err != nil {
		return nil, err
	}
	var candidate fieldresolve.Candidate
	err = q.QueryRowContext(ctx, `WITH previous AS (
 SELECT $3::jsonb AS entry,original.after_state->'fields'->$2::text->'auto' AS written,original.origin
 FROM operations original WHERE original.id=$1)
 SELECT CASE WHEN k.model THEN 'model' ELSE 'external' END,coalesce(owner.origin->>'provider',''),
 coalesce(entry->'value','null'),entry->'scan_basis',jsonb_strip_nulls(jsonb_build_object('snapshot_id',entry->>'snapshot_id')),
 (catalog_unscoped_context(owner.id, original_target.release_id, original_target.track_id,$4,(entry->>'writer_level')::smallint)->>'sequence')::bigint
 FROM previous JOIN operations owner ON owner.id=(entry->>'operation_id')::uuid
 CROSS JOIN LATERAL (SELECT owner.target_id AS release_id, nullif(owner.after_state->>'track_id','')::uuid AS track_id) original_target
 CROSS JOIN LATERAL (SELECT catalog_model_writer((entry->>'writer_level')::int,owner.origin) AS model) k
 WHERE written='null'::jsonb OR (owner.origin->>'provider' IS NOT DISTINCT FROM previous.origin->>'provider'
 AND k.model=catalog_model_writer((written->>'writer_level')::int,previous.origin))`, record.ID, field, previous, fieldName(field)).Scan(&candidate.Layer, &candidate.Source, &raw, &basis, &candidate.Evidence, &candidate.ValidContext.Sequence)
	var replacement *fieldresolve.Candidate
	if err == nil {
		candidate.Field = fieldName(field)
		candidate.ValidContext.ScopeValid = true
		candidate.Value = raw
		candidate.ScanBasis = basis
		replacement = &candidate
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	raw, err = fieldlayers.Preview(ctx, q, target, id, fieldName(field), record.ID, replacement)
	if errors.Is(err, sql.ErrNoRows) {
		return scan, nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var value any
	err = json.Unmarshal(raw, &value)
	return value, err
}
