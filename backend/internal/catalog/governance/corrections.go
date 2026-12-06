package governance

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"maps"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

// 发行字段的人工修正（阶段 M3）。修正单独存放在 release_corrections，扫描只写 releases：每次读取经视图
// release_effective 把修正叠加在扫描值上，所以重扫不会覆盖修正。一个字段至多有一条当前意图——改成某个值（set）或
// 明确设为空（null）；没有这一行就是“没有修正”，字段显示自动值或扫描值。写入只经 operations.Run 的共同流程（鉴权、
// 幂等、预期版本与操作记录由它和传输层负责），这里提供它的执行器与读取投影。

// 普通文本及流派列表沿用编辑接口的上限。
const (
	maxCorrectionTextBytes = 4096
	maxCorrectionGenres    = 20
)

func correctableFieldNamed(name string) (catalog.CorrectableField, bool) {
	return findCorrectionField(catalog.CorrectableFields, name)
}

func findCorrectionField(fields []catalog.CorrectableField, name string) (catalog.CorrectableField, bool) {
	for _, field := range fields {
		if field.Name == name {
			return field, true
		}
	}
	return catalog.CorrectableField{}, false
}

// RawCorrectionChange 是请求体里对一个字段的修改：Mode 是 set、null 或 clear，Value 只有 set 时有值
// 编码使用字段声明的种类。
type RawCorrectionChange struct {
	Mode  string          `json:"mode"`
	Value json.RawMessage `json:"value"`
}

// CorrectionChange 是校验并规范化之后的修改：set 时年份用 Year，流派用 Genres，专辑类型用 AlbumTypes，文本用 Text。
type CorrectionChange struct {
	Value      any
	Mode       string
	Text       string
	Year       int
	Genres     []string
	AlbumTypes []string
}

// SetValue 返回已通过字段校验的 set 值。
func (change CorrectionChange) SetValue(name string) any {
	if change.Value != nil {
		return change.Value
	}
	switch name {
	case "year":
		return change.Year
	case "genre":
		return change.Genres
	case "album_type", "album_types":
		return change.AlbumTypes
	default:
		return change.Text
	}
}

func invalidCorrection(message i18n.Text) *operations.Failure {
	return operations.Invalid("invalid_correction", message)
}

// ParseCorrectionChanges 校验请求里的修改并规范化文本。键必须是可修正字段；set 的值按字段类型解释
// （文本去掉首尾空白并折叠内部空白后不能为空、不含控制字符、不超过 4096 字节；年份是 1 到 9999 的整数）；
// null 只用于可以留空的字段；clear 不带值。任何一项无效都整体拒绝，返回 invalid_correction。
func ParseCorrectionChanges(raw map[string]RawCorrectionChange) (map[string]CorrectionChange, error) {
	if _, legacy := raw["album_type"]; legacy {
		if _, duplicate := raw["album_types"]; duplicate {
			return nil, invalidCorrection(i18n.T("专辑类型重复。", "Album types must be unique."))
		}
		raw = maps.Clone(raw)
		canonicalAlbumType(raw)
	}
	return parseCorrectionChanges(raw, catalog.EditableReleaseFields)
}

func ParseTrackCorrectionChanges(raw map[string]RawCorrectionChange) (map[string]CorrectionChange, error) {
	return parseCorrectionChanges(raw, catalog.EditableTrackFields)
}

func parseCorrectionChanges(raw map[string]RawCorrectionChange, fields []catalog.CorrectableField) (map[string]CorrectionChange, error) {
	changes := make(map[string]CorrectionChange, len(raw))
	for name, item := range raw {
		field, known := findCorrectionField(fields, name)
		if !known {
			return nil, invalidCorrection(i18n.T("无法修正此项信息。", "This field can't be corrected."))
		}
		change, err := parseCorrectionChange(field, item)
		if err != nil {
			return nil, err
		}
		changes[name] = change
	}
	return changes, nil
}

func parseCorrectionChange(field catalog.CorrectableField, item RawCorrectionChange) (CorrectionChange, error) {
	hasValue := len(bytes.TrimSpace(item.Value)) > 0 && !bytes.Equal(bytes.TrimSpace(item.Value), []byte("null"))
	switch item.Mode {
	case catalog.CorrectionClear:
		if hasValue {
			return CorrectionChange{}, invalidCorrection(i18n.Tf("清除%[1]s的修正时，请勿填写内容。",
				"Do not enter a value when clearing the correction for \"%[2]s\".", field.Label, field.LabelEn))
		}
		return CorrectionChange{Mode: catalog.CorrectionClear}, nil
	case catalog.CorrectionNull:
		if field.Required {
			return CorrectionChange{}, invalidCorrection(i18n.Tf("%[1]s不能留空。",
				"The \"%[2]s\" field can't be left blank.", field.Label, field.LabelEn))
		}
		if hasValue {
			return CorrectionChange{}, invalidCorrection(i18n.Tf("将%[1]s留空时，请勿填写内容。",
				"Do not enter a value when choosing to leave \"%[2]s\" blank.", field.Label, field.LabelEn))
		}
		return CorrectionChange{Mode: catalog.CorrectionNull}, nil
	case catalog.CorrectionSet:
		if !hasValue {
			if field.IsList {
				return CorrectionChange{}, invalidCorrection(i18n.Tf("%[1]s必须是文本列表。",
					"The \"%[2]s\" field must be a list of text values.", field.Label, field.LabelEn))
			}
			return CorrectionChange{}, invalidCorrection(i18n.Tf("请填写%[1]s，或选择留空。",
				"Enter a value for \"%[2]s\" or choose to leave it blank.", field.Label, field.LabelEn))
		}
		return parseCorrectionValue(field, item.Value)
	default:
		return CorrectionChange{}, invalidCorrection(i18n.Tf("%[1]s：修改方式无效。",
			"The edit option for \"%[2]s\" is invalid.", field.Label, field.LabelEn))
	}
}

func parseCorrectionValue(field catalog.CorrectableField, raw json.RawMessage) (CorrectionChange, error) {
	if field.IsYear {
		var year int
		if err := json.Unmarshal(raw, &year); err != nil || year < 1 || year > 9999 {
			return CorrectionChange{}, invalidCorrection(i18n.T("年份须为 1 至 9,999 的整数。", "The year must be a whole number from 1 to 9,999."))
		}
		return CorrectionChange{Mode: catalog.CorrectionSet, Year: year}, nil
	}
	if field.Name == "album_type" || field.Name == "album_types" {
		var values []string
		if err := json.Unmarshal(raw, &values); err != nil {
			return CorrectionChange{}, invalidCorrection(i18n.Tf("%[1]s必须是文本列表。",
				"The \"%[2]s\" field must be a list of text values.", field.Label, field.LabelEn))
		}
		types, valid := catalog.NormalizeAlbumTypes(values)
		if !valid || len(types) == 0 {
			return CorrectionChange{}, invalidCorrection(i18n.T("请从列表中选择专辑类型，最多选择 1 个主类型。", "Select album types from the list. You can choose at most one primary type."))
		}
		return CorrectionChange{Mode: catalog.CorrectionSet, AlbumTypes: types}, nil
	}
	if field.Name == "genre" {
		return parseGenreCorrection(field, raw)
	}
	if field.Declaration.Editable {
		value, valid := field.Declaration.ManualValue(raw)
		if !valid {
			if field.Name == "artwork" {
				return CorrectionChange{}, invalidArtworkRef()
			}
			return CorrectionChange{}, invalidCorrection(i18n.Tf("%[1]s的格式无效。",
				"The value for \"%[2]s\" has an invalid format.", field.Label, field.LabelEn))
		}
		if field.Declaration.Kind != fieldresolve.Text || field.Name == "lyrics" {
			return CorrectionChange{Mode: catalog.CorrectionSet, Value: value}, nil
		}
		raw, _ = json.Marshal(value)
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return CorrectionChange{}, invalidCorrection(i18n.Tf("%[1]s必须是文本。",
			"The \"%[2]s\" field must contain text.", field.Label, field.LabelEn))
	}
	text, err := normalizeCorrectionText(field, text)
	if err != nil {
		return CorrectionChange{}, err
	}
	if text == "" {
		return CorrectionChange{}, invalidCorrection(i18n.Tf("请填写%[1]s，或选择留空。",
			"Enter a value for \"%[2]s\" or choose to leave it blank.", field.Label, field.LabelEn))
	}
	return CorrectionChange{Mode: catalog.CorrectionSet, Text: text}, nil
}

func normalizeCorrectionText(field catalog.CorrectableField, text string) (string, error) {
	text = metadata.NormalizeValue(text)
	switch {
	case !utf8.ValidString(text) || strings.IndexFunc(text, unicode.IsControl) >= 0:
		return "", invalidCorrection(i18n.Tf("%[1]s含有不允许的字符。",
			"The value for \"%[2]s\" contains invalid characters.", field.Label, field.LabelEn))
	case len(text) > maxCorrectionTextBytes:
		return "", invalidCorrection(i18n.Tf("%[1]s超过 %[3]d 字节。",
			"The value for \"%[2]s\" exceeds %[3]d bytes.", field.Label, field.LabelEn, maxCorrectionTextBytes))
	}
	return text, nil
}

func parseGenreCorrection(field catalog.CorrectableField, raw json.RawMessage) (CorrectionChange, error) {
	var values []any
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return CorrectionChange{}, invalidCorrection(i18n.T("流派必须是文本列表。", "Genres must be provided as a list of text values."))
	}
	genres := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		text, ok := value.(string)
		if !ok {
			return CorrectionChange{}, invalidCorrection(i18n.T("流派必须是文本列表。", "Genres must be provided as a list of text values."))
		}
		text, err := normalizeCorrectionText(field, text)
		if err != nil {
			return CorrectionChange{}, err
		}
		if text == "" {
			continue
		}
		key := metadata.GenreKey(text)
		if !seen[key] {
			seen[key] = true
			genres = append(genres, text)
		}
	}
	if len(genres) == 0 {
		return CorrectionChange{}, invalidCorrection(i18n.T("请至少填写一个流派，或选择留空。", "Enter at least one genre or choose to leave the field blank."))
	}
	if len(genres) > maxCorrectionGenres {
		return CorrectionChange{}, invalidCorrection(i18n.T("流派最多 20 个。", "You can enter up to 20 genres."))
	}
	return CorrectionChange{Mode: catalog.CorrectionSet, Genres: genres}, nil
}

// ArtworkBinder 在写入事务中锁住受管文件，并确认键仍存在。
type ArtworkBinder func(context.Context, *sql.Tx, string) (bool, error)

func invalidArtworkRef() error {
	return invalidCorrection(i18n.T("封面引用必须是已存储的图片键。请使用“设封面”功能选择图片。", "The artwork reference must be an existing stored image key. Use Set cover to choose an image."))
}

func (bind ArtworkBinder) validate(ctx context.Context, tx *sql.Tx, changes map[string]CorrectionChange) error {
	return ValidateArtworkRef(changes, func(key string) (bool, error) {
		if bind == nil {
			return false, nil
		}
		return bind(ctx, tx, key)
	})
}

// ValidateArtworkRef 供提案预览和正式写入共用；正式写入在事务内持有图片键锁。
func ValidateArtworkRef(changes map[string]CorrectionChange, check func(string) (bool, error)) error {
	change := changes["artwork"]
	if change.Mode != catalog.CorrectionSet {
		return nil
	}
	ref, ok := change.Value.(fieldresolve.ArtworkRef)
	if !ok {
		return invalidArtworkRef()
	}
	exists, err := check(ref.Ref)
	if err != nil {
		return err
	}
	if !exists {
		return invalidArtworkRef()
	}
	return nil
}

// CorrectionRequest 是一次已校验的字段修正：目标发行、预期版本与规范化的修改。
type CorrectionRequest struct {
	BindArtwork      ArtworkBinder
	ReleaseID        string // 小写 UUID
	ExpectedRevision int64
	Changes          map[string]CorrectionChange
}

// Fingerprint 返回请求的规范化指纹：含操作类型、小写的目标 ID、预期版本与每个字段的完整语义，
// 所以 set、null、clear 与不同的值各不相同（map 的键按名排序，指纹不受字段顺序影响）。
func (request CorrectionRequest) Fingerprint() string {
	changes := make(map[string]any, len(request.Changes))
	for name, change := range request.Changes {
		entry := map[string]any{"mode": change.Mode}
		if change.Mode == catalog.CorrectionSet {
			entry["value"] = change.SetValue(name)
		}
		// 升级前的幂等收据已使用旧键计算指纹。
		if name == "album_types" {
			name = "album_type"
		}
		changes[name] = entry
	}
	return operations.Fingerprint(map[string]any{
		"type": operations.TypeReleaseCorrection, "release_id": strings.ToLower(request.ReleaseID),
		"expected_revision": request.ExpectedRevision, "changes": changes,
	})
}

// CorrectionField 是编辑发行信息时一个字段的状态：扫描值、当前的修正意图（没有时为 null）、有效值，
// 以及扫描对该字段的处理是否不确定。
type CorrectionField struct {
	afterClear     any
	Field          string                    `json:"field"`
	ScanValue      any                       `json:"scan_value"`
	Correction     *catalog.CorrectionIntent `json:"correction"`
	Auto           *catalog.AutoValue        `json:"auto"`
	EffectiveValue any                       `json:"effective_value"`
	Uncertain      bool                      `json:"uncertain"`
}

// ValueAfterClear 返回清除人工修正后实际显示的值，包括自动层明确设空的情况。
func (f CorrectionField) ValueAfterClear() any {
	return f.afterClear
}

// CorrectionState 是一张发行的修正状态：当前人工修改版本号与可修正字段（固定顺序）。
type CorrectionState struct {
	ReleaseID string            `json:"release_id"`
	Revision  int64             `json:"revision"`
	Fields    []CorrectionField `json:"fields"`
}

// CorrectionResult 是修正成功的响应：与读取相同的状态，加上这次操作的 ID（撤销用）。
type CorrectionResult struct {
	CorrectionState
	OperationID string `json:"operation_id"`
}

// correctionValueProjection 读取可修正字段的值，列顺序与 catalog.CorrectableFields 一致。专辑艺人与页面显示一致：
// 没有专辑艺人时是展示艺人。读 releases 得到扫描值，读 release_effective 得到有效值。
const correctionValueProjection = `releases.title,
		COALESCE(NULLIF(BTRIM(releases.album_artist), ''), releases.artist),
		NULLIF(releases.year, 0),
		to_jsonb(releases.genres)::text, NULLIF(BTRIM(releases.label), ''), NULLIF(BTRIM(releases.catalog_number), ''),
		NULLIF(BTRIM(releases.edition), ''), NULLIF(BTRIM(releases.barcode), ''),to_jsonb(releases.album_types)`

// loadFieldValues 读取可修正字段的值（字符串、整数、非空文本列表或 nil）；source 是 releases（扫描值）或 releasesql.ReleaseSource（有效值）。
func loadFieldValues(ctx context.Context, database catalog.Queryer, source, releaseID string) ([]any, error) {
	var title, albumArtist string
	var year sql.NullInt64
	var label, catalogNumber, edition, barcode sql.NullString
	var genresJSON, albumTypesJSON string
	if err := database.QueryRowContext(ctx, "SELECT "+correctionValueProjection+" FROM "+source+" WHERE releases.id=$1::uuid", releaseID).
		Scan(&title, &albumArtist, &year, &genresJSON, &label, &catalogNumber, &edition, &barcode, &albumTypesJSON); err != nil {
		return nil, err
	}
	text := func(value sql.NullString) any {
		if !value.Valid {
			return nil
		}
		return value.String
	}
	var yearValue any
	if year.Valid {
		yearValue = int(year.Int64)
	}
	var genres []string
	if err := json.Unmarshal([]byte(genresJSON), &genres); err != nil {
		return nil, err
	}
	var genreValue any
	if len(genres) > 0 {
		genreValue = genres
	}
	var types []string
	if err := json.Unmarshal([]byte(albumTypesJSON), &types); err != nil {
		return nil, err
	}
	var typeValue any
	if len(types) > 0 {
		typeValue = types
	}
	return []any{title, albumArtist, yearValue, genreValue, text(label), text(catalogNumber), text(edition), text(barcode), typeValue}, nil
}

// 编辑状态与操作记录沿用基础字段的类型和空值约定，宽字段取对应的扫描行或显示行。
func loadManualReleaseValues(ctx context.Context, q catalog.Queryer, source, id string) (map[string]any, error) {
	values := map[string]any{}
	predicate := "shown"
	if source == "releases" {
		predicate = "layer='scan'"
	}
	rows, err := q.QueryContext(ctx, `SELECT field,value FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL AND `+predicate, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var field string
		var raw []byte
		if err := rows.Scan(&field, &raw); err != nil {
			return nil, err
		}
		if string(raw) != "null" {
			intent, err := catalog.DecodeManualIntent(field, catalog.CorrectionSet, raw)
			if err != nil {
				return nil, err
			}
			values[field] = intent.Value
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	old, err := loadFieldValues(ctx, q, source, id)
	if err != nil {
		return nil, err
	}
	for i, f := range catalog.CorrectableFields {
		values[fieldName(f.Name)] = old[i]
	}
	return values, nil
}

func withManualValues(values map[string]any, intents map[string]catalog.CorrectionIntent) {
	for name, intent := range intents {
		values[name] = intent.Value
	}
}

// loadCorrectionState 读取发行的修正状态；发行不存在或没有可见曲目时返回 ErrReleaseNotFound。第一条查询先读版本号：
// 读取期间若有修改提交，返回的版本号比数据旧，提交修改时会得到版本冲突，不会基于过期的状态覆盖新状态。
func loadCorrectionState(ctx context.Context, database catalog.Queryer, releaseID string) (CorrectionState, error) {
	state := CorrectionState{ReleaseID: strings.ToLower(releaseID)}
	var visible bool
	err := database.QueryRowContext(ctx, `SELECT releases.edit_revision, `+releasesql.ReleaseVisiblePredicate+` FROM releases WHERE releases.id=$1::uuid`, releaseID).Scan(&state.Revision, &visible)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !visible) {
		return CorrectionState{}, catalog.ErrReleaseNotFound
	}
	if err != nil {
		return CorrectionState{}, err
	}
	scanned, err := loadManualReleaseValues(ctx, database, "releases", releaseID)
	if err != nil {
		return CorrectionState{}, err
	}
	effective, err := loadManualReleaseValues(ctx, database, releasesql.ReleaseSource, releaseID)
	if err != nil {
		return CorrectionState{}, err
	}
	intents, err := catalog.LoadCorrectionIntents(ctx, database, releaseID)
	if err != nil {
		return CorrectionState{}, err
	}
	autoValues, err := catalog.LoadAutoValues(ctx, database, releaseID)
	if err != nil {
		return CorrectionState{}, err
	}
	uncertain, err := loadUncertainFields(ctx, database, releaseID)
	if err != nil {
		return CorrectionState{}, err
	}
	state.Fields = make([]CorrectionField, len(catalog.EditableReleaseFields))
	for index, field := range catalog.EditableReleaseFields {
		item := CorrectionField{afterClear: effective[field.Name], Field: field.Name, ScanValue: scanned[field.Name], EffectiveValue: effective[field.Name],
			// 展示艺人的不确定由专辑艺人的修正覆盖，所以两个字段的不确定都算作专辑艺人的。
			Uncertain: field.Name != "genre" && (uncertain[field.Name] || (field.Name == "album_artist" && uncertain["artist"]))}
		if intent, corrected := intents[field.Name]; corrected {
			item.Correction = &intent
			item.EffectiveValue = intent.Value
		}
		if auto, ok := autoValues[field.Name]; ok {
			item.Auto = &auto
		}
		state.Fields[index] = item
	}
	if err := previewManualClears(ctx, database, "release", releaseID, state.Fields); err != nil {
		return CorrectionState{}, err
	}
	return state, nil
}

// 逐个预览清除当前人工字段，保留同一次操作写入的其他字段。
func previewManualClears(ctx context.Context, q catalog.Queryer, kind, id string, fields []CorrectionField) error {
	for i := range fields {
		f := &fields[i]
		f.afterClear = f.EffectiveValue
		if f.Correction == nil {
			continue
		}
		raw, err := fieldlayers.PreviewManualClear(ctx, q, kind, id, f.Field)
		if err != nil {
			return err
		}
		f.afterClear = nil
		if len(raw) > 0 && string(raw) != "null" {
			intent, err := catalog.DecodeManualIntent(f.Field, catalog.CorrectionSet, raw)
			if err != nil {
				return err
			}
			f.afterClear = intent.Value
		}
	}
	return nil
}

// loadUncertainFields 返回扫描对哪些字段的处理是 uncertain_apply。
func loadUncertainFields(ctx context.Context, database catalog.Queryer, releaseID string) (map[string]bool, error) {
	rows, err := database.QueryContext(ctx, `SELECT DISTINCT field_key FROM release_field_decisions WHERE release_id=$1::uuid AND action='uncertain_apply'`, releaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	uncertain := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		uncertain[fieldName(key)] = true
	}
	return uncertain, rows.Err()
}

// LoadCorrectionState 读取发行的修正状态（管理员编辑发行信息用）；不存在或不可见时返回 ErrReleaseNotFound。
func (s *Store) LoadCorrectionState(ctx context.Context, releaseID string) (CorrectionState, error) {
	state, err := loadCorrectionState(ctx, s.database, releaseID)
	if errors.Is(err, catalog.ErrReleaseNotFound) {
		return CorrectionState{}, err
	}
	if err != nil {
		return CorrectionState{}, fmt.Errorf("%w: load corrections: %w", catalog.ErrQuery, err)
	}
	return state, nil
}

// correctionRecordState 是操作记录里的类型化状态：被改字段的修正意图（null 表示没有修正）与这些字段当时的有效值。
// 撤销用前态的意图恢复，不把历史有效值写回扫描列；有效值只供操作记录显示。
type correctionRecordState struct {
	ArtworkSource any                                  `json:"artwork_source,omitempty"`
	Fields        map[string]*catalog.CorrectionIntent `json:"fields"`
	Effective     map[string]any                       `json:"effective"`
}

func canonicalAlbumType[V any](fields map[string]V) {
	if old, ok := fields["album_type"]; ok {
		fields["album_types"] = old
		delete(fields, "album_type")
	}
}

// lockedRelease 是被锁住的发行行里受控操作关心的两项：当前的人工修改版本号与所在的组。
type lockedRelease struct {
	revision int64
	groupID  string // 小写 UUID
}

// lockVisibleRelease 锁住发行行并返回它的人工修改版本号与所在的组；发行不存在或没有可见曲目时返回 404 分类错误。
// 所有会改发行的受控操作（修正、归组、撤销）都先锁发行行，所以同一发行上的这些操作互相串行。
func lockVisibleRelease(ctx context.Context, tx *sql.Tx, releaseID string) (lockedRelease, error) {
	return lockRelease(ctx, tx, releaseID, true)
}

func lockRelease(ctx context.Context, tx *sql.Tx, releaseID string, requireVisible bool) (lockedRelease, error) {
	if err := writegate.Lock(ctx, tx); err != nil {
		return lockedRelease{}, err
	}
	var locked lockedRelease
	var visible bool
	err := tx.QueryRowContext(ctx, `SELECT releases.edit_revision, releases.group_id::text, `+releasesql.ReleaseVisiblePredicate+` FROM releases WHERE releases.id=$1::uuid FOR UPDATE`, releaseID).
		Scan(&locked.revision, &locked.groupID, &visible)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && requireVisible && !visible) {
		return lockedRelease{}, operations.NotFound("not_found", i18n.T("发行不存在。", "Release not found."))
	}
	return locked, err
}

// errRevisionConflict 表示预期版本与发行当前的人工修改版本号不一致。
func errRevisionConflict() error {
	return operations.Conflict("revision_conflict", i18n.T("此专辑已更新。请刷新后重试。", "This album has been updated. Refresh the page and try again."))
}

// CorrectionExecutor 返回字段修正的执行器，由 operations.Run 在事务里调用：锁发行行、核对预期版本、
// 只处理真正改变状态的条目（没有修正时 clear、与现有意图相同的 set 或 null 被忽略，全部被忽略返回 400 no_changes）、
// 写或删修正行、人工修改版本号加一，并把前后意图与有效值快照交给操作记录。
func CorrectionExecutor(request CorrectionRequest) operations.Executor {
	return correctionExecutor(request, nil, nil)
}

// ReleaseArtworkExecutor 在锁住发行并核对版本后保存文件，再复用字段修正的快照、投影与撤销。
func ReleaseArtworkExecutor(request CorrectionRequest, source any, prepare func(context.Context, *sql.Tx) (string, error)) operations.Executor {
	return correctionExecutor(request, source, prepare)
}

func correctionExecutor(request CorrectionRequest, source any, prepare func(context.Context, *sql.Tx) (string, error)) operations.Executor {
	return func(ctx context.Context, tx *sql.Tx, operationID string) (operations.Outcome, error) {
		locked, err := lockVisibleRelease(ctx, tx, request.ReleaseID)
		if err != nil {
			return operations.Outcome{}, err
		}
		revision := locked.revision
		if revision != request.ExpectedRevision {
			return operations.Outcome{}, errRevisionConflict()
		}
		if prepare != nil {
			key, err := prepare(ctx, tx)
			if err != nil {
				return operations.Outcome{}, err
			}
			change := CorrectionChange{Mode: catalog.CorrectionClear}
			if key != "" {
				change = CorrectionChange{Mode: catalog.CorrectionSet, Value: fieldresolve.ArtworkRef{Ref: key}}
			}
			request.Changes = map[string]CorrectionChange{"artwork": change}
		}
		if err := request.BindArtwork.validate(ctx, tx, request.Changes); err != nil {
			return operations.Outcome{}, err
		}
		current, err := catalog.LoadCorrectionIntents(ctx, tx, request.ReleaseID)
		if err != nil {
			return operations.Outcome{}, err
		}
		effectiveBefore, err := loadManualReleaseValues(ctx, tx, releasesql.ReleaseSource, request.ReleaseID)
		if err != nil {
			return operations.Outcome{}, err
		}

		before := correctionRecordState{Fields: map[string]*catalog.CorrectionIntent{}, Effective: map[string]any{}}
		after := correctionRecordState{ArtworkSource: source, Fields: map[string]*catalog.CorrectionIntent{}, Effective: map[string]any{}}
		withManualValues(effectiveBefore, current)
		var changedFields []string
		for _, field := range catalog.EditableReleaseFields {
			change, requested := request.Changes[field.Name]
			if !requested {
				continue
			}
			next := nextIntent(field, change)
			previous, hadPrevious := current[field.Name]
			if sameIntent(field, previous, hadPrevious, next) {
				continue
			}
			if field.Name == "artwork" && hadPrevious {
				var raw []byte
				if err := tx.QueryRowContext(ctx, `SELECT o.after_state->'artwork_source' FROM release_corrections c JOIN operations o ON o.id=c.operation_id WHERE c.release_id=$1 AND c.field='artwork'`, request.ReleaseID).Scan(&raw); err != nil {
					return operations.Outcome{}, err
				}
				if len(raw) > 0 {
					before.ArtworkSource = json.RawMessage(raw)
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO artwork_retained(storage_key,operation_id)
                   SELECT value->>'ref',$2 FROM release_corrections WHERE release_id=$1 AND field='artwork'
                   AND value->>'ref' ~ '^[A-Za-z0-9_.-]{1,255}$' ON CONFLICT DO NOTHING`, request.ReleaseID, operationID); err != nil {
					return operations.Outcome{}, err
				}
			}
			changedFields = append(changedFields, field.Name)
			if hadPrevious {
				before.Fields[field.Name] = &previous
			} else {
				before.Fields[field.Name] = nil
			}
			before.Effective[field.Name] = effectiveBefore[field.Name]
			after.Fields[field.Name] = next
			if err := writeIntent(ctx, tx, request.ReleaseID, field, next, operationID); err != nil {
				return operations.Outcome{}, err
			}
		}
		if len(changedFields) == 0 {
			return operations.Outcome{}, operations.Invalid("no_changes", i18n.T("没有可修改的内容。", "There are no changes to make."))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE releases SET edit_revision = edit_revision + 1 WHERE id=$1::uuid`, request.ReleaseID); err != nil {
			return operations.Outcome{}, err
		}
		if err := RefreshReleaseFields(ctx, tx, request.ReleaseID); err != nil {
			return operations.Outcome{}, err
		}
		state, err := loadCorrectionState(ctx, tx, request.ReleaseID)
		if err != nil {
			return operations.Outcome{}, err
		}
		for index, field := range catalog.EditableReleaseFields {
			if _, changed := after.Fields[field.Name]; changed {
				after.Effective[field.Name] = state.Fields[index].EffectiveValue
			}
		}
		return operations.Outcome{
			TargetType: operations.TargetRelease, TargetID: request.ReleaseID,
			ExpectedRevision: revision, ResultRevision: revision + 1,
			Before: before, After: after,
			Response: CorrectionResult{CorrectionState: state, OperationID: operationID},
		}, nil
	}
}

// nextIntent 把一个修改翻译成它之后的修正意图；nil 表示没有修正（clear）。
func nextIntent(field catalog.CorrectableField, change CorrectionChange) *catalog.CorrectionIntent {
	switch change.Mode {
	case catalog.CorrectionSet:
		return &catalog.CorrectionIntent{Mode: catalog.CorrectionSet, Value: change.SetValue(field.Name)}
	case catalog.CorrectionNull:
		return &catalog.CorrectionIntent{Mode: catalog.CorrectionNull}
	default:
		return nil
	}
}

func sameIntent(field catalog.CorrectableField, previous catalog.CorrectionIntent, hadPrevious bool, next *catalog.CorrectionIntent) bool {
	if next == nil || !hadPrevious {
		return next == nil && !hadPrevious
	}
	if previous.Mode != next.Mode {
		return false
	}
	return reflect.DeepEqual(previous.Value, next.Value)
}

// writeIntent 供发行修改、认领及认领撤销共用。
func writeIntent(ctx context.Context, tx *sql.Tx, releaseID string, field catalog.CorrectableField, next *catalog.CorrectionIntent, operationID string) error {
	return writeManualIntent(ctx, tx, LayerField{Target: "release", ID: releaseID, Field: field.Name, Layer: fieldresolve.Manual}, next, operationID, "", false)
}

func writeManualIntent(ctx context.Context, tx *sql.Tx, key LayerField, next *catalog.CorrectionIntent, operationID, undoOwner string, restoreAbsent bool) error {
	change := LayerChange{LayerField: key, UndoOwner: undoOwner, RestoreAbsent: restoreAbsent}
	if next != nil {
		raw, err := json.Marshal(next.Value)
		if err != nil {
			return err
		}
		change.Next = &LayerValue{Mode: next.Mode, Value: raw, OperationID: operationID}
	}
	_, _, err := writeLayerValue(ctx, tx, change)
	return err
}
