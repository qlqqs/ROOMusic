package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 受治理操作的撤销与列表展示：字段修正与人工归组各实现一个 operations.Kind，由 app 注册给 operations/httpapi。
// 撤销是一次新的操作，恢复之前的意图（修正）或原来的组（归组），不把历史有效值写回扫描列；
// 只有目标上最近一次修改可以被撤销（人工修改版本号等于记录的结果版本），之后又有修改就拒绝，不覆盖新状态。

// errRevertConflict 表示目标在这条操作之后又被修改过。
func errRevertConflict() error {
	return operations.Conflict("revert_conflict", i18n.T("此专辑已有后续修改，无法撤销此次操作。", "This album has changed since the operation, so it can't be undone."))
}

// CorrectionOperations 返回字段修正操作的撤销与展示能力。
func CorrectionOperations() operations.Kind { return correctionKind{} }

type GroupSuppressionWriter interface {
	SuppressGroupJoin(ctx context.Context, tx *sql.Tx, releaseID, groupID, revertID, actorID string) error
}

// GroupChangeOperations 在同一撤销事务里记录不再自动归入的专辑。
func GroupChangeOperations(suppressions GroupSuppressionWriter) operations.Kind {
	if suppressions == nil {
		panic("注册归组操作需要提供不再提出标记的写入器")
	}
	return groupChangeKind{suppressions}
}

func CorrectionOperationsWithArtwork(discard func(context.Context, string, string)) operations.Kind {
	return correctionKind{discard: discard}
}

type correctionKind struct {
	discard func(context.Context, string, string)
}

func (correctionKind) Type() string { return operations.TypeReleaseCorrection }

// genreListFrom 兼容升级前记录里的单个流派；新记录里的列表保持原顺序与写法。
func genreListFrom(value any) ([]string, bool) {
	switch value := value.(type) {
	case string:
		if value != "" {
			return []string{value}, true
		}
	case []any:
		genres := make([]string, 0, len(value))
		for _, item := range value {
			genre, ok := item.(string)
			if !ok || genre == "" {
				return nil, false
			}
			genres = append(genres, genre)
		}
		return genres, len(genres) > 0
	}
	return nil, false
}

// restoredIntent 校验记录里的前态意图：年份从 JSON 数字还原为整数，旧流派字符串还原为列表。
func restoredIntent(field catalog.CorrectableField, intent *catalog.CorrectionIntent) (*catalog.CorrectionIntent, error) {
	if intent == nil {
		return nil, nil
	}
	if intent.Mode == catalog.CorrectionNull && intent.Value == nil && !field.Required {
		return &catalog.CorrectionIntent{Mode: catalog.CorrectionNull}, nil
	}
	if intent.Mode != catalog.CorrectionSet {
		return nil, fmt.Errorf("recorded correction for %s is malformed", field.Name)
	}
	value := intent.Value
	if field.Name == "genre" {
		if text, ok := value.(string); ok {
			value = []string{text}
		}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	change, err := parseCorrectionValue(field, raw)
	if err != nil {
		return nil, err
	}
	return nextIntent(field, change), nil
}

// Revert 把被这条修正改过的字段恢复成它之前的意图（没有修正、设值或设空），清除修正后显示当前自动值或扫描值。
func (k correctionKind) Revert(ctx context.Context, tx *sql.Tx, operationID string, original operations.Record) (operations.Outcome, error) {
	locked, err := lockVisibleRelease(ctx, tx, original.TargetID)
	if err != nil {
		return operations.Outcome{}, err
	}
	if locked.revision != original.ResultRevision && operations.FreshRedoID(ctx) == "" {
		return operations.Outcome{}, errRevertConflict()
	}
	var recorded correctionRecordState
	if err := json.Unmarshal(original.Before, &recorded); err != nil {
		return operations.Outcome{}, fmt.Errorf("decode recorded correction state: %w", err)
	}
	var written correctionRecordState
	if err := json.Unmarshal(original.After, &written); err != nil {
		return operations.Outcome{}, err
	}
	canonicalAlbumType(written.Fields)
	canonicalAlbumType(recorded.Fields)
	current, err := catalog.LoadCorrectionIntents(ctx, tx, original.TargetID)
	if err != nil {
		return operations.Outcome{}, err
	}
	effectiveBefore, err := loadManualReleaseValues(ctx, tx, releasesql.ReleaseSource, original.TargetID)
	if err != nil {
		return operations.Outcome{}, err
	}

	withManualValues(effectiveBefore, current)
	before := correctionRecordState{ArtworkSource: written.ArtworkSource, Fields: map[string]*catalog.CorrectionIntent{}, Effective: map[string]any{}}
	after := correctionRecordState{ArtworkSource: recorded.ArtworkSource, Fields: map[string]*catalog.CorrectionIntent{}, Effective: map[string]any{}}
	var replacedKey *string
	for _, field := range catalog.EditableReleaseFields {
		intent, wasChanged := recorded.Fields[field.Name]
		if !wasChanged {
			continue
		}
		restored, err := restoredIntent(field, intent)
		if err != nil {
			return operations.Outcome{}, err
		}
		if field.Name == "artwork" && k.discard != nil {
			if err := tx.QueryRowContext(ctx, `SELECT (SELECT m.storage_key FROM release_corrections c JOIN manual_artwork_resources m ON m.storage_key=c.value->>'ref' WHERE c.release_id=$1 AND c.field='artwork')`, original.TargetID).Scan(&replacedKey); err != nil {
				return operations.Outcome{}, err
			}
		}
		if now, has := current[field.Name]; has {
			before.Fields[field.Name] = &now
		} else {
			before.Fields[field.Name] = nil
		}
		before.Effective[field.Name] = effectiveBefore[field.Name]
		after.Fields[field.Name] = restored
		owner := original.ID
		present := written.Fields[field.Name] != nil
		if !present {
			owner = ""
		}
		if err := writeManualIntent(ctx, tx, LayerField{Target: "release", ID: original.TargetID, Field: field.Name, Layer: "manual"}, restored, operationID, owner, !present); err != nil {
			return operations.Outcome{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE releases SET edit_revision = edit_revision + 1 WHERE id=$1::uuid`, original.TargetID); err != nil {
		return operations.Outcome{}, err
	}
	if err := RefreshReleaseFields(ctx, tx, original.TargetID); err != nil {
		return operations.Outcome{}, err
	}
	effectiveAfter, err := loadManualReleaseValues(ctx, tx, releasesql.ReleaseSource, original.TargetID)
	if err != nil {
		return operations.Outcome{}, err
	}
	for _, field := range catalog.EditableReleaseFields {
		if _, restoredField := after.Fields[field.Name]; restoredField {
			after.Effective[field.Name] = effectiveAfter[field.Name]
			if intent := after.Fields[field.Name]; intent != nil {
				after.Effective[field.Name] = intent.Value
			}
		}
	}
	out := operations.Outcome{
		TargetType: operations.TargetRelease, TargetID: original.TargetID,
		ExpectedRevision: locked.revision, ResultRevision: locked.revision + 1,
		Before: before, After: after,
	}
	if replacedKey != nil {
		out.AfterCommit = func() { k.discard(ctx, *replacedKey, original.TargetID) }
	}
	return out, nil
}

// correctionFieldChange 是列表里一个字段的改动：改动前后的修正意图（null 表示没有修正）与当时的有效值。
type correctionFieldChange struct {
	Field  string               `json:"field"`
	Before correctionFieldState `json:"before"`
	After  correctionFieldState `json:"after"`
}

type correctionFieldState struct {
	Correction *catalog.CorrectionIntent `json:"correction"`
	Effective  any                       `json:"effective"`
}

// normalizeGenres 只转换历史流派的展示形状，不改写操作记录；无效记录沿用 changes 为 null 的合同。
func (state correctionRecordState) normalizeGenres() bool {
	canonicalAlbumType(state.Fields)
	canonicalAlbumType(state.Effective)
	if intent := state.Fields["genre"]; intent != nil && intent.Mode == catalog.CorrectionSet {
		genres, valid := genreListFrom(intent.Value)
		if !valid {
			return false
		}
		intent.Value = genres
	}
	if value := state.Effective["genre"]; value != nil {
		genres, valid := genreListFrom(value)
		if !valid {
			return false
		}
		state.Effective["genre"] = genres
	}
	return true
}

func (correctionKind) Describe(ctx context.Context, database operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	infos, err := loadReleaseInfos(ctx, database, records)
	if err != nil {
		return nil, err
	}
	descriptions := make(map[string]operations.Description, len(records))
	for _, record := range records {
		description := infos.describe(record)
		var before, after correctionRecordState
		if json.Unmarshal(record.Before, &before) == nil && json.Unmarshal(record.After, &after) == nil && before.normalizeGenres() && after.normalizeGenres() {
			fields := []correctionFieldChange{}
			for _, field := range catalog.EditableReleaseFields {
				if _, changed := after.Fields[field.Name]; changed {
					fields = append(fields, correctionFieldChange{
						Field:  field.Name,
						Before: correctionFieldState{Correction: before.Fields[field.Name], Effective: before.Effective[field.Name]},
						After:  correctionFieldState{Correction: after.Fields[field.Name], Effective: after.Effective[field.Name]},
					})
				}
			}
			description.Changes = map[string]any{"kind": operations.TypeReleaseCorrection, "fields": fields}
		}
		descriptions[record.ID] = description
	}
	return descriptions, nil
}

type groupChangeKind struct{ suppressions GroupSuppressionWriter }

func (groupChangeKind) Type() string { return operations.TypeReleaseGroupChange }

// Revert 把版本移回它原来的组。组从不删除，所以原来的组总在；它可能已经没有别的可见版本，这个版本回去之后它再次可见。
func (k groupChangeKind) Revert(ctx context.Context, tx *sql.Tx, operationID string, original operations.Record) (operations.Outcome, error) {
	locked, err := lockRelease(ctx, tx, original.TargetID, true)
	if err != nil {
		return operations.Outcome{}, err
	}
	if locked.revision != original.ResultRevision && operations.FreshRedoID(ctx) == "" {
		return operations.Outcome{}, errRevertConflict()
	}
	var recordedBefore groupRecordState
	var recordedAfter groupAfterState
	if err := json.Unmarshal(original.Before, &recordedBefore); err != nil {
		return operations.Outcome{}, fmt.Errorf("decode recorded group state: %w", err)
	}
	if err := json.Unmarshal(original.After, &recordedAfter); err != nil {
		return operations.Outcome{}, fmt.Errorf("decode recorded group state: %w", err)
	}
	if recordedAfter.LocalEvidence != nil || recordedAfter.LegacyKey != "" {
		// 本地归组后，MusicBrainz 可能又确认了这个入口。
		confirmed, err := catalog.ReleaseMatchesCurrentGroup(ctx, tx, original.TargetID)
		if err != nil {
			return operations.Outcome{}, err
		}
		if confirmed && operations.FreshRedoID(ctx) == "" {
			return operations.Outcome{}, errRevertConflict()
		}
	}
	origin := strings.ToLower(recordedBefore.GroupID)
	if locked.groupID != strings.ToLower(recordedAfter.GroupID) {
		return operations.Outcome{}, errRevertConflict()
	}
	existing, err := lockGroups(ctx, tx, locked.groupID, origin)
	if err != nil {
		return operations.Outcome{}, err
	}
	if !existing[origin] {
		return operations.Outcome{}, errRevertConflict()
	}
	currentTitle, err := representativeTitle(ctx, tx, locked.groupID)
	if err != nil {
		return operations.Outcome{}, err
	}
	// 原来的组可能已经空了：回去的就是这个版本自己，用它的有效标题。
	originTitle, err := representativeTitle(ctx, tx, origin)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT title FROM `+releasesql.ReleaseSource+` WHERE releases.id=$1::uuid`, original.TargetID).Scan(&originTitle)
	}
	if err != nil {
		return operations.Outcome{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE releases SET group_id=$2::uuid, edit_revision = edit_revision + 1 WHERE id=$1::uuid`, original.TargetID, origin); err != nil {
		return operations.Outcome{}, err
	}
	if recordedAfter.Action == GroupJoin && len(original.Origin) > 0 {
		var source operations.Origin
		if err := json.Unmarshal(original.Origin, &source); err != nil {
			return operations.Outcome{}, err
		}
		if source.Source == "curation" || source.ProviderKind == "source" && source.Provider == "steward" {
			if err := k.suppressions.SuppressGroupJoin(ctx, tx, original.TargetID, locked.groupID, operationID, operations.ActorID(ctx)); err != nil {
				return operations.Outcome{}, err
			}
		}
	}
	return operations.Outcome{
		TargetType: operations.TargetRelease, TargetID: original.TargetID,
		ExpectedRevision: locked.revision, ResultRevision: locked.revision + 1,
		AfterRecord: func(ctx context.Context, tx *sql.Tx) error {
			if err := ingest.InvalidateDirectoryStates(ctx, tx, ingest.DirectoryStateScope{GroupChangeOperationID: original.ID}); err != nil {
				return err
			}
			return projections.RefreshGroups(ctx, tx, original.TargetID, []string{locked.groupID, origin})
		},
		Before: groupRecordState{GroupID: locked.groupID, GroupTitle: currentTitle},
		After:  groupRecordState{GroupID: origin, GroupTitle: originTitle},
	}, nil
}

func (groupChangeKind) Describe(ctx context.Context, database operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	infos, err := loadReleaseInfos(ctx, database, records)
	if err != nil {
		return nil, err
	}
	descriptions := make(map[string]operations.Description, len(records))
	for _, record := range records {
		description := infos.describe(record)
		var before, after groupRecordState
		if json.Unmarshal(record.Before, &before) == nil && json.Unmarshal(record.After, &after) == nil {
			description.Changes = map[string]any{"kind": operations.TypeReleaseGroupChange, "from": before, "to": after}
		}
		descriptions[record.ID] = description
	}
	return descriptions, nil
}

// releaseInfos 是一批记录所指发行的当前状态，键是小写的发行 ID。
type releaseInfos map[string]struct {
	info     operations.ReleaseInfo
	revision int64
}

// loadReleaseInfos 用一条查询读取这些记录所指发行的当前有效标题、所在的组、是否可见与人工修改版本号。
func loadReleaseInfos(ctx context.Context, database operations.Queryer, records []operations.Record) (releaseInfos, error) {
	ids := make([]string, 0, len(records))
	for _, record := range records {
		ids = append(ids, record.TargetID)
	}
	return readReleaseInfos(ctx, database, ids)
}

// DescribeReleaseEdits 按发行可见性与人工版本统一判断撤销资格。
func DescribeReleaseEdits(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	infos, err := loadReleaseInfos(ctx, q, records)
	if err != nil {
		return nil, err
	}
	result := make(map[string]operations.Description, len(records))
	for _, r := range records {
		result[r.ID] = infos.describe(r)
	}
	return result, nil
}

func LoadOperationReleases(ctx context.Context, q operations.Queryer, ids []string) (map[string]operations.ReleaseInfo, error) {
	entries, err := readReleaseInfos(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	infos := make(map[string]operations.ReleaseInfo, len(entries))
	for id, entry := range entries {
		infos[id] = entry.info
	}
	return infos, nil
}

func readReleaseInfos(ctx context.Context, database operations.Queryer, ids []string) (releaseInfos, error) {
	infos := releaseInfos{}
	if len(ids) == 0 {
		return infos, nil
	}
	rows, err := database.QueryContext(ctx, `SELECT releases.id::text, releases.title, releases.group_id::text, releases.edit_revision, `+releasesql.ReleaseVisiblePredicate+
		` FROM `+releasesql.ReleaseSource+` WHERE releases.id = ANY($1::text[]::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry struct {
			info     operations.ReleaseInfo
			revision int64
		}
		if err := rows.Scan(&entry.info.ID, &entry.info.Title, &entry.info.GroupID, &entry.revision, &entry.info.Visible); err != nil {
			return nil, err
		}
		infos[entry.info.ID] = entry
	}
	return infos, rows.Err()
}

// describe 给一条记录配上目标当前的展示信息；目标仍可见且人工修改版本号等于记录的结果版本时，这条记录可以被撤销。
func (infos releaseInfos) describe(record operations.Record) operations.Description {
	entry, exists := infos[strings.ToLower(record.TargetID)]
	if !exists {
		return operations.Description{}
	}
	info := entry.info
	return operations.Description{Release: &info, Revertible: info.Visible && entry.revision == record.ResultRevision}
}
