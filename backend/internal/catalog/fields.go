package catalog

import (
	"context"
	"encoding/json"
	"strings"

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
	LabelEn     string
	IsYear      bool
	IsList      bool
	Required    bool // 不能设为空：标题与专辑艺人
}

// CorrectableFields 的顺序就是接口里 fields 的顺序，也是 correctionValueProjection 的列顺序。
var CorrectableFields = []CorrectableField{
	{Name: "title", Label: "标题", LabelEn: "Title", Required: true},
	{Name: "album_artist", Label: "专辑艺人", LabelEn: "Album artist", Required: true},
	{Name: "year", Label: "年份", LabelEn: "Year", IsYear: true},
	{Name: "genre", Label: "流派", LabelEn: "Genre", IsList: true},
	{Name: "label", Label: "厂牌", LabelEn: "Label"},
	{Name: "catalog_number", Label: "编号", LabelEn: "Catalog no."},
	{Name: "edition", Label: "版本说明", LabelEn: "Edition"},
	{Name: "barcode", Label: "条码", LabelEn: "Barcode"},
	{Name: "album_type", Label: "专辑类型", LabelEn: "Album type", IsList: true},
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
			fields = append(fields, CorrectableField{
				Name: f.Name, Label: f.Name, LabelEn: additionalFieldLabels[f.Name].en,
				IsList: f.Kind == fieldresolve.List, Declaration: f,
			})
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

func IsReleaseListField(name string) bool {
	for _, field := range CorrectableFields {
		if field.Name == name {
			return field.IsList
		}
	}
	return false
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
	return loadAutomaticValues(ctx, database, "a.release_id=$1 AND a.track_id IS NULL", releaseID)
}

func loadAutomaticValues(ctx context.Context, q Queryer, predicate, id string) (map[string]AutoValue, error) {
	rows, err := q.QueryContext(ctx, `SELECT a.field,a.mode,a.value,a.operation_id::text,
 coalesce(o.origin->>'provider_kind',''),coalesce(o.origin->>'provider',''),coalesce(a.writer_level,0),a.scan_basis,a.hidden_by_scan
 FROM catalog_automatic_values a LEFT JOIN operations o ON o.id=a.operation_id WHERE `+predicate, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]AutoValue{}
	for rows.Next() {
		var field string
		var value AutoValue
		var raw, basis []byte
		if err := rows.Scan(&field, &value.Mode, &raw, &value.OperationID, &value.ProviderKind, &value.Provider, &value.WriterLevel, &basis, &value.HiddenByScan); err != nil {
			return nil, err
		}
		intent, err := DecodeManualIntent(field, value.Mode, raw)
		if err != nil {
			return nil, err
		}
		value.Value = intent.Value
		value.ScanBasis = basis
		values[field] = value
	}
	return values, rows.Err()
}

var TrackCorrectableFields = []CorrectableField{
	{Name: "title", Label: "曲目标题", LabelEn: "Track title", Required: true},
	{Name: "artist", Label: "曲目艺人", LabelEn: "Track artist", Required: true},
}

func LoadTrackCorrectionIntents(ctx context.Context, database Queryer, trackID string) (map[string]CorrectionIntent, error) {
	return loadManualIntents(ctx, database, "SELECT field, mode, value FROM track_corrections WHERE track_id=$1", trackID)
}

func LoadTrackAutoValues(ctx context.Context, database Queryer, trackID string) (map[string]AutoValue, error) {
	return loadAutomaticValues(ctx, database, "a.track_id=$1", trackID)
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

// ShownField 标记字段的显示层；外部层同时标记来源名。
type ShownField struct {
	Layer  string  `json:"layer"`
	Source *string `json:"source,omitempty"`
}

func (s *Store) ShownFieldLayers(ctx context.Context, releaseID, trackID string) (map[string]ShownField, error) {
	id := strings.ToLower(releaseID)
	if trackID != "" {
		id = strings.ToLower(trackID)
	}
	layers, err := s.shownLayers(ctx, []string{id}, trackID != "")
	return layers[id], err
}

func (s *Store) shownLayers(ctx context.Context, ids []string, tracks bool) (map[string]map[string]ShownField, error) {
	column, predicate := "release_id", "track_id IS NULL AND release_id=ANY($1::uuid[])"
	if tracks {
		column, predicate = "track_id", "track_id=ANY($1::uuid[])"
	}
	rows, err := s.database.QueryContext(ctx, `SELECT `+column+`::text,field,layer,CASE WHEN layer='external' THEN source END
 FROM catalog_field_layers WHERE shown AND `+predicate, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	layers := make(map[string]map[string]ShownField, len(ids))
	for _, id := range ids {
		layers[id] = map[string]ShownField{}
	}
	for rows.Next() {
		var id, name string
		var field ShownField
		if err := rows.Scan(&id, &name, &field.Layer, &field.Source); err != nil {
			return nil, err
		}
		layers[id][name] = field
	}
	return layers, rows.Err()
}

// FieldLabel 返回问题与修正预览共用的中文字段名。
func FieldLabel(track bool, name string) string {
	return fieldLabels(track, name).zh
}

// EnglishFieldLabel 返回报错中使用的英文字段名。
func EnglishFieldLabel(track bool, name string) string {
	return fieldLabels(track, name).en
}

func fieldLabels(track bool, name string) fieldLabel {
	fields := EditableReleaseFields
	if track {
		fields = EditableTrackFields
	}
	for _, field := range fields {
		if field.Name == name && field.Label != name {
			return fieldLabel{zh: field.Label, en: field.LabelEn}
		}
	}
	return additionalFieldLabels[name]
}

type fieldLabel struct {
	zh string
	en string
}

var additionalFieldLabels = map[string]fieldLabel{
	"album_title":         {"专辑名", "Album title"},
	"source_type":         {"来源类型", "Source type"},
	"media_type":          {"介质类型", "Media type"},
	"release_date":        {"发行日期", "Release date"},
	"first_release_date":  {"首发日期", "First release date"},
	"country":             {"地区", "Country"},
	"status":              {"发行状态", "Release status"},
	"packaging":           {"包装", "Packaging"},
	"language":            {"语言", "Language"},
	"script":              {"文字", "Script"},
	"release_group_title": {"发行组标题", "Release group title"},
	"media_formats":       {"碟格式", "Disc formats"},
	"disc_ids":            {"碟 ID", "Disc IDs"},
	"artwork":             {"封面", "Cover art"},
	"role_credits":        {"角色署名", "Role credits"},
	"track_number":        {"曲号", "Track no."},
	"disc_number":         {"碟号", "Disc no."},
	"duration_ms":         {"时长", "Duration"},
	"lyrics":              {"歌词", "Lyrics"},
	"isrc":                {"ISRC", "ISRC"},
	"recording_title":     {"录音标题", "Recording title"},
	"works":               {"作品", "Works"},
	"group":               {"共同专辑名（已停用）", "Shared album title (retired)"},
	"alias":               {"别名", "Alias"},
}
