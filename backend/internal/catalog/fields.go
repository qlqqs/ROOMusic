package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// 修正的三种修改方式：set 与 null 是存下来的意图，clear 删除意图（显示下一层的值）。
const (
	CorrectionSet   = "set"
	CorrectionNull  = "null"
	CorrectionClear = "clear"
)

// CorrectableField 描述首批可修正的一个发行字段（G2）。
type CorrectableField struct {
	Declaration fieldresolve.Field
	Name        string
	Label       string // 用于错误说明的中文名
	IsYear      bool
	IsList      bool
	Required    bool // 不能设为空：标题与专辑艺人
}

// CorrectableFields 的顺序就是接口里 fields 的顺序，也是 correctionValueProjection 的列顺序。
var CorrectableFields = []CorrectableField{
	{Name: "title", Label: "标题", Required: true},
	{Name: "album_artist", Label: "专辑艺人", Required: true},
	{Name: "year", Label: "年份", IsYear: true},
	{Name: "genre", Label: "流派", IsList: true},
	{Name: "label", Label: "厂牌"},
	{Name: "catalog_number", Label: "编号"},
	{Name: "edition", Label: "版本说明"},
	{Name: "barcode", Label: "条码"},
	{Name: "album_type", Label: "专辑类型", IsList: true},
}

// 人工入口由字段表决定。先列出原有字段，以保持操作摘要和编辑接口的顺序。
var (
	manualRegistry        = fieldresolve.NewRegistry()
	EditableReleaseFields = editableFields(fieldresolve.Release, CorrectableFields)
	EditableTrackFields   = editableFields(fieldresolve.Track, TrackCorrectableFields)
)

func editableFields(object fieldresolve.ObjectType, legacy []CorrectableField) []CorrectableField {
	fields := make([]CorrectableField, 0)
	seen := map[string]bool{}
	for _, f := range legacy {
		if f.Name == "album_type" {
			f.Name = "album_types"
		}
		if decl, ok := manualRegistry.Field(object, f.Name); ok && decl.Editable {
			f.Declaration = decl
			fields = append(fields, f)
			seen[f.Name] = true
		}
	}
	for _, f := range manualRegistry.Fields {
		if f.Object == object && f.Editable && !seen[f.Name] {
			fields = append(fields, CorrectableField{Name: f.Name, Label: f.Name, IsList: f.Kind == fieldresolve.List, Declaration: f})
		}
	}
	return fields
}

// CorrectableFieldNames 返回可修正字段的名称，按接口里的固定顺序。
func CorrectableFieldNames() []string {
	names := make([]string, len(CorrectableFields))
	for index, field := range CorrectableFields {
		names[index] = field.Name
	}
	return names
}

// CorrectionIntent 是一个字段当前的修正意图（没有修正时没有它）：set 带值，null 表示明确设为空。
type CorrectionIntent struct {
	Mode  string `json:"mode"`
	Value any    `json:"value,omitempty"`
}

// LoadCorrectionIntents 读取发行当前的修正意图，键是字段名。
func LoadCorrectionIntents(ctx context.Context, database Queryer, releaseID string) (map[string]CorrectionIntent, error) {
	return loadManualIntents(ctx, database, "SELECT field, mode, value FROM release_corrections WHERE release_id=$1", releaseID)
}

func loadManualIntents(ctx context.Context, database Queryer, query, id string) (map[string]CorrectionIntent, error) {
	rows, err := database.QueryContext(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	intents := map[string]CorrectionIntent{}
	for rows.Next() {
		var field, mode string
		var raw []byte
		if err := rows.Scan(&field, &mode, &raw); err != nil {
			return nil, err
		}
		intent, err := DecodeManualIntent(field, mode, raw)
		if err != nil {
			return nil, err
		}
		intents[field] = intent
	}
	return intents, rows.Err()
}

// DecodeManualIntent 恢复人工表的 JSON 值及设空意图。
func DecodeManualIntent(field, mode string, raw []byte) (CorrectionIntent, error) {
	intent := CorrectionIntent{Mode: mode}
	if mode == CorrectionNull {
		return intent, nil
	}
	// 同名的发行与曲目字段使用同一 JSON 种类。
	decl, ok := manualRegistry.Field(fieldresolve.Release, field)
	if !ok {
		decl, _ = manualRegistry.Field(fieldresolve.Track, field)
	}
	var dst any
	switch decl.Kind {
	case fieldresolve.Artwork:
		dst = new(fieldresolve.ArtworkRef)
	case fieldresolve.List:
		dst = new([]string)
	case fieldresolve.Int:
		dst = new(int)
	case fieldresolve.Credits:
		dst = new([]fieldresolve.Credit)
	case fieldresolve.Works:
		dst = new([]fieldresolve.Work)
	default:
		dst = &intent.Value
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return CorrectionIntent{}, err
	}
	switch v := dst.(type) {
	case *fieldresolve.ArtworkRef:
		intent.Value = *v
	case *[]string:
		intent.Value = *v
	case *int:
		intent.Value = *v
	case *[]fieldresolve.Credit:
		intent.Value = *v
	case *[]fieldresolve.Work:
		intent.Value = *v
	}
	return intent, nil
}

type fieldNames struct {
	corrected []string
	automatic []string
}

// loadReleaseFieldNames 批量读取两个来源的字段名，按 CorrectableFields 排序，人工修正优先。
func loadReleaseFieldNames(ctx context.Context, database Queryer, releaseIDs []string) (map[string]fieldNames, error) {
	return loadFieldNames(ctx, database, releaseIDs, EditableReleaseFields, `SELECT release_id::text, field, true FROM release_corrections
		WHERE release_id=ANY($1::text[]::uuid[])
		UNION ALL
		SELECT release_id::text, CASE field WHEN 'album_type' THEN 'album_types' ELSE field END, false FROM catalog_release_automatic_fields
		WHERE release_id=ANY($1::text[]::uuid[])`)
}

func loadTrackFieldNames(ctx context.Context, database Queryer, ids []string) (map[string]fieldNames, error) {
	return loadFieldNames(ctx, database, ids, EditableTrackFields, `SELECT track_id::text, field, true FROM track_corrections
		WHERE track_id=ANY($1::text[]::uuid[])
		UNION ALL
		SELECT track_id::text, field, false FROM catalog_track_automatic_fields
		WHERE track_id=ANY($1::text[]::uuid[])`)
}

func loadFieldNames(ctx context.Context, database Queryer, ids []string, order []CorrectableField, query string) (map[string]fieldNames, error) {
	rows, err := database.QueryContext(ctx, query, ids)
	if err != nil {
		return nil, fmt.Errorf("%w: load field names: %w", ErrQuery, err)
	}
	defer rows.Close()
	fieldsByID := make(map[string]map[string]bool, len(ids))
	for rows.Next() {
		var id, field string
		var corrected bool
		if err := rows.Scan(&id, &field, &corrected); err != nil {
			return nil, err
		}
		fields := fieldsByID[id]
		if fields == nil {
			fields = make(map[string]bool, len(order))
			fieldsByID[id] = fields
		}
		fields[field] = fields[field] || corrected
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	namesByID := make(map[string]fieldNames, len(ids))
	for _, id := range ids {
		if _, done := namesByID[id]; done {
			continue
		}
		fields := fieldsByID[id]
		names := fieldNames{corrected: []string{}}
		for _, field := range order {
			switch corrected, present := fields[field.Name]; {
			case corrected:
				names.corrected = append(names.corrected, field.Name)
			case present:
				names.automatic = append(names.automatic, field.Name)
			}
			delete(fields, field.Name)
		}
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			if fields[name] {
				names.corrected = append(names.corrected, name)
			} else {
				names.automatic = append(names.automatic, name)
			}
		}
		namesByID[id] = names
	}
	return namesByID, nil
}

func IsReleaseListField(name string) bool {
	for _, field := range CorrectableFields {
		if field.Name == name {
			return field.IsList
		}
	}
	return false
}

func decodeIntent(name, mode string, text, listJSON sql.NullString, year sql.NullInt64) (CorrectionIntent, error) {
	intent := CorrectionIntent{Mode: mode}
	switch {
	case mode != CorrectionSet:
	case IsReleaseListField(name):
		var genres []string
		if err := json.Unmarshal([]byte(listJSON.String), &genres); err != nil {
			return CorrectionIntent{}, err
		}
		intent.Value = genres
	case year.Valid:
		intent.Value = int(year.Int64)
	default:
		intent.Value = text.String
	}
	return intent, nil
}

type AutoWriterLevel int16

const (
	LevelModelLocal AutoWriterLevel = iota + 1
	LevelModelReference
	LevelModelExternal
	LevelProgramExternal
)

// AutoValue 是自动层当前的意图与来源。明确留空时只记录模式。
type AutoValue struct {
	HiddenByScan bool            `json:"-"`
	SnapshotID   string          `json:"-"`
	WriterLevel  AutoWriterLevel `json:"-"`
	ScanBasis    json.RawMessage `json:"-"`
	Mode         string          `json:"mode"`
	Value        any             `json:"value,omitempty"`
	OperationID  string          `json:"operation_id"`
	ProviderKind string          `json:"provider_kind"`
	Provider     string          `json:"provider"`
}

// Intent 返回可与规范化请求比较的意图。
func (v AutoValue) Intent() CorrectionIntent {
	return CorrectionIntent{Mode: v.Mode, Value: v.Value}
}

func LoadAutoValues(ctx context.Context, database Queryer, releaseID string) (map[string]AutoValue, error) {
	rows, err := database.QueryContext(ctx, `SELECT a.field, a.mode, a.text_value, a.year_value, to_jsonb(a.list_value)::text,
 a.operation_id::text, coalesce(o.origin->>'provider_kind',''), coalesce(o.origin->>'provider',''), COALESCE(a.writer_level,0),a.scan_basis,
 NOT a.model AND NOT catalog_release_external_gap(base,a.field)
 FROM catalog_release_automatic_fields a JOIN releases base ON base.id=a.release_id JOIN operations o ON o.id=a.operation_id WHERE a.release_id=$1::uuid AND a.field=ANY($2::text[])`, releaseID, CorrectableFieldNames())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]AutoValue{}
	for rows.Next() {
		var name string
		var value AutoValue
		var basis []byte
		var text, list sql.NullString
		var year sql.NullInt64
		if err := rows.Scan(&name, &value.Mode, &text, &year, &list, &value.OperationID, &value.ProviderKind, &value.Provider, &value.WriterLevel, &basis, &value.HiddenByScan); err != nil {
			return nil, err
		}
		intent, err := decodeIntent(name, value.Mode, text, list, year)
		if err != nil {
			return nil, err
		}
		value.Value = intent.Value
		value.ScanBasis = basis
		values[name] = value
	}
	return values, rows.Err()
}

var TrackCorrectableFields = []CorrectableField{
	{Name: "title", Label: "曲目标题", Required: true},
	{Name: "artist", Label: "曲目艺人", Required: true},
}

func LoadTrackCorrectionIntents(ctx context.Context, database Queryer, trackID string) (map[string]CorrectionIntent, error) {
	return loadManualIntents(ctx, database, "SELECT field, mode, value FROM track_corrections WHERE track_id=$1", trackID)
}

func LoadTrackAutoValues(ctx context.Context, database Queryer, trackID string) (map[string]AutoValue, error) {
	rows, err := database.QueryContext(ctx, `SELECT a.field, a.mode, a.text_value, a.operation_id::text,
		coalesce(o.origin->>'provider_kind',''), coalesce(o.origin->>'provider',''), COALESCE(a.writer_level,0),a.scan_basis,
 NOT a.model AND NOT catalog_track_external_gap(base,a.field)
		FROM catalog_track_automatic_fields a JOIN tracks base ON base.id=a.track_id JOIN operations o ON o.id=a.operation_id WHERE a.track_id=$1::uuid AND a.field IN ('title','artist')`, trackID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]AutoValue{}
	for rows.Next() {
		var field, text string
		var value AutoValue
		var basis []byte
		if err := rows.Scan(&field, &value.Mode, &text, &value.OperationID, &value.ProviderKind, &value.Provider, &value.WriterLevel, &basis, &value.HiddenByScan); err != nil {
			return nil, err
		}
		value.Value = text
		value.ScanBasis = basis
		values[field] = value
	}
	return values, rows.Err()
}

// ReleaseScanBasis 返回可修正字段在同一基础表行上的扫描值，包括 JSON null。
func ReleaseScanBasis(ctx context.Context, q Queryer, id string) (map[string]json.RawMessage, error) {
	var raw []byte
	if err := q.QueryRowContext(ctx, "SELECT "+releasesql.ScanFieldsJSON+" FROM releases WHERE id=$1", id).Scan(&raw); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	err := json.Unmarshal(raw, &fields)
	return fields, err
}
