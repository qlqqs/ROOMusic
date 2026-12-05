package governance

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// LayerField 标识一个写入位置，字段使用统一名。
type LayerField struct {
	Target, ID, Field, Layer, Source string
}

type LayerValue struct {
	Mode        string
	Value       json.RawMessage
	OperationID string
	WriterLevel catalog.AutoWriterLevel
	ScanBasis   json.RawMessage
	SnapshotID  string
}

// LayerChange 的撤销者须指定被撤销的操作。恢复作废行时要求原位置仍为空。
type LayerChange struct {
	LayerField
	Next          *LayerValue
	UndoOwner     string
	RestoreAbsent bool
}

func (k LayerField) table() (string, error) {
	if k.Target != "release" && k.Target != "track" {
		return "", fmt.Errorf("未知字段对象 %q", k.Target)
	}
	switch k.Layer {
	case "manual":
		return k.Target + "_corrections", nil
	case "external":
		return k.Target + "_external_values", nil
	case "model":
		return k.Target + "_unscoped_model_values", nil
	default:
		return "", fmt.Errorf("未知写入层 %q", k.Layer)
	}
}

func fieldName(name string) string {
	if name == "album_type" {
		return "album_types"
	}
	return name
}

func (k LayerField) read(ctx context.Context, tx *sql.Tx) (*LayerValue, error) {
	table, err := k.table()
	if err != nil {
		return nil, err
	}
	snapshot := "''"
	if k.Layer == "external" {
		snapshot = "coalesce(snapshot_id::text,'')"
	}
	var v LayerValue
	var raw, basis []byte
	if k.Layer == "manual" {
		err = tx.QueryRowContext(ctx, "SELECT mode,value,operation_id FROM "+table+" WHERE "+k.Target+"_id=$1 AND field=$2", k.ID, k.Field).Scan(&v.Mode, &raw, &v.OperationID)
	} else {
		err = tx.QueryRowContext(ctx, "SELECT mode,value,operation_id,coalesce(writer_level,0),scan_basis,"+snapshot+" FROM "+table+" WHERE "+k.Target+"_id=$1 AND field=$2 AND source=$3", k.ID, k.Field, k.Source).Scan(&v.Mode, &raw, &v.OperationID, &v.WriterLevel, &basis, &v.SnapshotID)
	}

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	v.Value, v.ScanBasis = raw, basis
	return &v, err
}

func (k LayerField) suppressed(ctx context.Context, tx *sql.Tx, v *LayerValue) (bool, error) {
	var value any
	if v.Mode != "null" {
		decoder := json.NewDecoder(bytes.NewReader(v.Value))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return false, err
		}
	}
	return FieldSuppressed(ctx, tx, k.Target, k.ID, k.Field, catalog.CorrectionIntent{Mode: v.Mode, Value: value})
}

// SuppressionField 将旧的专辑类型字段名映射到统一显示字段。
func SuppressionField(field string) string { return fieldName(field) }

func FieldSuppressed(ctx context.Context, tx *sql.Tx, target, id, field string, intent catalog.CorrectionIntent) (bool, error) {
	field = SuppressionField(field)
	_, hash, err := AutoValueKey(field, intent)
	if err != nil {
		return false, err
	}
	var found bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM curation_suppressions WHERE target_type=$1 AND target_id=$2 AND subject=$3 AND value_hash=$4)", target, id, field, hash).Scan(&found)
	return found, err
}

// WriteLayerValue 在调用方事务内写入或撤销单个来源，返回本位置的前态和抑制结果。
// 普通写入的意图、级别及扫描依据均相同时，保留原操作归属。
func WriteLayerValue(ctx context.Context, tx *sql.Tx, change LayerChange) (prior *LayerValue, suppressed bool, err error) {
	prior, suppressed, err = writeLayerValue(ctx, tx, change)
	if err != nil || suppressed {
		return prior, suppressed, err
	}
	if change.Target == "track" {
		var releaseID string
		if err = tx.QueryRowContext(ctx, `SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=$1`, change.ID).Scan(&releaseID); err == nil {
			err = refreshGovernedTrack(ctx, tx, releaseID, change.ID, change.Field == "artist" || change.Field == "role_credits")
		}
	} else {
		err = RefreshReleaseFields(ctx, tx, change.ID)
	}
	return prior, false, err
}

func writeLayerValue(ctx context.Context, tx *sql.Tx, change LayerChange) (prior *LayerValue, suppressed bool, err error) {
	k := change.LayerField
	table, err := k.table()
	if err != nil {
		return nil, false, err
	}
	if change.Next != nil && change.Next.SnapshotID != "" {
		if _, ok := autoFields.Field(fieldresolve.ObjectType(k.Target), k.Field); !ok {
			return nil, false, operations.Invalid("invalid_input", i18n.T("无法识别要恢复的信息。", "Couldn't identify the field to restore."))
		}
	}
	if err = writegate.Lock(ctx, tx); err != nil {
		return nil, false, err
	}
	prior, err = k.read(ctx, tx)
	if err != nil {
		return nil, false, err
	}
	if change.UndoOwner != "" {
		if (prior == nil || prior.OperationID != change.UndoOwner) && operations.FreshRedoID(ctx) == "" {
			return prior, false, operations.Conflict("revert_conflict", i18n.T("此信息已由其他操作修改。", "Another operation has changed this field."))
		}
	} else if change.RestoreAbsent {
		if prior != nil && operations.FreshRedoID(ctx) == "" {
			return prior, false, operations.Conflict("revert_conflict", i18n.T("此信息已重新写入。", "This field has been set again."))
		}
	} else if k.Layer != "manual" {
		if change.Next == nil {
			return prior, false, errors.New("移除字段需要原操作编号")
		}
		if blocked, err := k.suppressed(ctx, tx, change.Next); err != nil || blocked {
			return prior, blocked, err
		}
	}
	idColumn := k.Target + "_id"
	if k.Layer == "manual" {
		fields := catalog.EditableReleaseFields
		if k.Target == "track" {
			fields = catalog.EditableTrackFields
		}
		field, ok := findCorrectionField(fields, k.Field)
		if !ok {
			return prior, false, invalidCorrection(i18n.T("无法修正此项信息。", "This field can't be corrected."))
		}
		if change.Next == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+idColumn+"=$1 AND field=$2", k.ID, k.Field)
			return prior, false, err
		}
		v := change.Next
		normalized, err := parseCorrectionChange(field, RawCorrectionChange{Mode: v.Mode, Value: v.Value})
		if err != nil {
			return prior, false, err
		}
		var value []byte
		switch v.Mode {
		case catalog.CorrectionSet:
			value, err = json.Marshal(normalized.SetValue(k.Field))
			if err != nil {
				return prior, false, err
			}
		case catalog.CorrectionNull:
		default:
			return prior, false, invalidCorrection(i18n.T("请为手动修正填写内容或选择留空。", "Enter a value for the manual correction or choose to leave the field blank."))
		}
		query := "INSERT INTO " + table + " AS stored(" + idColumn + ",field,mode,value,operation_id) VALUES($1,$2,$3,$4::jsonb,$5) ON CONFLICT(" + idColumn + ",field) DO UPDATE SET mode=excluded.mode,value=excluded.value,operation_id=excluded.operation_id"
		if change.UndoOwner == "" {
			query += " WHERE (stored.mode,stored.value) IS DISTINCT FROM (excluded.mode,excluded.value)"
		}
		_, err = tx.ExecContext(ctx, query, k.ID, k.Field, v.Mode, value, v.OperationID)
		return prior, false, err
	}
	if change.Next == nil {
		_, err = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+idColumn+"=$1 AND field=$2 AND source=$3 AND operation_id=$4", k.ID, k.Field, k.Source, change.UndoOwner)
		return prior, false, err
	}
	v := change.Next
	columns := idColumn + ",field,source,mode,value,operation_id,writer_level,scan_basis"
	values := "$1,$2,$3,$4,$5::jsonb,$6,nullif($7::smallint,0),$8::jsonb"
	update := "mode=excluded.mode,value=excluded.value,operation_id=excluded.operation_id,writer_level=excluded.writer_level,scan_basis=excluded.scan_basis"
	args := []any{k.ID, k.Field, k.Source, v.Mode, []byte(v.Value), v.OperationID, v.WriterLevel, []byte(v.ScanBasis)}
	if k.Layer == "external" {
		columns += ",snapshot_id"
		values += ",nullif($9,'')::uuid"
		update += ",snapshot_id=excluded.snapshot_id"
		args = append(args, v.SnapshotID)
	}
	if change.UndoOwner == "" {
		update += ` WHERE (stored.mode, stored.value, stored.writer_level, stored.scan_basis) IS DISTINCT FROM (excluded.mode, excluded.value, excluded.writer_level, excluded.scan_basis)`
		if k.Layer == "external" {
			update += " OR stored.snapshot_id IS DISTINCT FROM excluded.snapshot_id"
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+table+" AS stored("+columns+") VALUES("+values+") ON CONFLICT("+idColumn+",field,source) DO UPDATE SET "+update, args...)
	return prior, false, err
}
