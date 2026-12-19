package governance

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// NormalizeAutoFields 供调用方在计算指纹、过滤以及写入之前统一规范化字段。
func NormalizeAutoFields(fields map[string]catalog.CorrectionIntent) (map[string]catalog.CorrectionIntent, error) {
	return normalizeAutoFields(fields, catalog.CorrectableFields)
}

func NormalizeTrackAutoFields(fields map[string]catalog.CorrectionIntent) (map[string]catalog.CorrectionIntent, error) {
	return normalizeAutoFields(fields, catalog.TrackCorrectableFields)
}

func normalizeAutoFields(fields map[string]catalog.CorrectionIntent, definitions []catalog.CorrectableField) (map[string]catalog.CorrectionIntent, error) {
	if len(fields) == 0 {
		return nil, invalidCorrection(i18n.T("请至少选择一项要自动整理的信息。", "Select at least one field for automatic curation."))
	}
	raw := make(map[string]RawCorrectionChange, len(fields))
	for name, intent := range fields {
		if intent.Mode == catalog.CorrectionClear {
			return nil, invalidCorrection(i18n.T("自动整理仅支持填写内容或留空。", "Automatic curation can only fill in a field or leave it blank."))
		}
		value, err := json.Marshal(intent.Value)
		if err != nil {
			return nil, invalidCorrection(i18n.T("信息的内容无效。", "The field value is invalid."))
		}
		raw[name] = RawCorrectionChange{Mode: intent.Mode, Value: value}
	}
	changes, err := parseCorrectionChanges(raw, definitions)
	if err != nil {
		return nil, err
	}
	intents := make(map[string]catalog.CorrectionIntent, len(changes))
	for name, change := range changes {
		field, _ := findCorrectionField(definitions, name)
		intents[name] = *nextIntent(field, change)
	}
	return intents, nil
}

// AutoValueKey 对已规范化的意图编码，年份是整数，流派保留列表顺序。
// 字段名另存为不再提出标记的 subject，哈希只涵盖下面返回的 JSON 字节。
func AutoValueKey(field string, intent catalog.CorrectionIntent) (json.RawMessage, string, error) {
	value, err := json.Marshal(intent)
	if err != nil {
		return nil, "", fmt.Errorf("编码字段 %s 的自动意图: %w", field, err)
	}
	digest := sha256.Sum256(value)
	return value, hex.EncodeToString(digest[:]), nil
}

// LockedAutoRelease 只在取得目录写锁与发行行锁的事务内使用。
type LockedAutoRelease struct {
	revision     int64
	editRevision int64
	fieldStorage
}

// LockAutoRelease 锁定可见发行，供调用方随后在同一事务内核对设置、批次与不再提出标记。
func LockAutoRelease(ctx context.Context, tx *sql.Tx, releaseID string) (*LockedAutoRelease, error) {
	return lockAutoRelease(ctx, tx, releaseID, true)
}

func lockAutoRelease(ctx context.Context, tx *sql.Tx, releaseID string, requireVisible bool) (*LockedAutoRelease, error) {
	if err := writegate.Lock(ctx, tx); err != nil {
		return nil, err
	}
	return lockAutoReleaseRow(ctx, tx, releaseID, requireVisible)
}

func lockAutoReleaseRow(ctx context.Context, tx *sql.Tx, releaseID string, requireVisible bool) (*LockedAutoRelease, error) {
	locked := &LockedAutoRelease{fieldStorage: fieldStorage{tx: tx, target: "release", id: releaseID}}
	var err error
	// 自动字段写入只更新非键列，允许关注项同时检查发行外键。
	if requireVisible {
		err = tx.QueryRowContext(ctx, `SELECT auto_revision,edit_revision FROM releases WHERE releases.id=$1::uuid AND `+
			releasesql.ReleaseVisiblePredicate+` FOR NO KEY UPDATE`, releaseID).Scan(&locked.revision, &locked.editRevision)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT auto_revision, edit_revision FROM releases WHERE id=$1::uuid FOR NO KEY UPDATE`, releaseID).
			Scan(&locked.revision, &locked.editRevision)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, operations.NotFound("not_found", i18n.T("发行不存在。", "Release not found."))
	}
	if err != nil {
		return nil, err
	}
	return locked, nil
}

func LockAutoReleaseOfTrack(ctx context.Context, tx *sql.Tx, trackID string) (*LockedAutoRelease, error) {
	if err := writegate.Lock(ctx, tx); err != nil {
		return nil, err
	}
	var releaseID string
	err := tx.QueryRowContext(ctx, `SELECT m.release_id::text FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE t.id=$1::uuid AND t.source_status='present'`, trackID).Scan(&releaseID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, operations.NotFound("not_found", i18n.T("曲目不存在。", "Track not found."))
	}
	if err != nil {
		return nil, err
	}
	return lockAutoReleaseRow(ctx, tx, releaseID, true)
}

func LockAutoReleaseForRevert(ctx context.Context, tx *sql.Tx, releaseID string) (*LockedAutoRelease, error) {
	return lockAutoRelease(ctx, tx, releaseID, false)
}

// RefreshLyrics 只重新解析已锁定发行中目标曲目的歌词层。
func (r *LockedAutoRelease) RefreshLyrics(ctx context.Context, track string) error {
	return fieldlayers.RefreshLyrics(ctx, r.tx, r.id, track)
}

// RefreshWithdrawnLyrics 以曲目当前归属替换歌词，同时更新原操作发行的关注项。
func (r *LockedAutoRelease) RefreshWithdrawnLyrics(ctx context.Context, track string) error {
	var current string
	err := r.tx.QueryRowContext(ctx, `SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=$1`, track).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current != "" {
		if err := fieldlayers.RefreshLyrics(ctx, r.tx, current, track); err != nil {
			return err
		}
	}
	if current == r.id {
		return nil
	}
	_, err = r.tx.ExecContext(ctx, `SELECT catalog_refresh_attention(ARRAY[$1::uuid])`, r.id)
	return err
}

func (r *LockedAutoRelease) ID() string          { return r.id }
func (r *LockedAutoRelease) EditRevision() int64 { return r.editRevision }

func (r *LockedAutoRelease) CheckEdit(expected int64) error {
	if expected < 1 || expected >= 9007199254740991 {
		return operations.Invalid("invalid_input", i18n.T("发行版本号无效。", "Invalid release revision."))
	}
	if expected != r.editRevision {
		return operations.Conflict("revision_conflict", i18n.T("发行已被修改，请刷新后重试。", "The release has changed. Refresh and try again."))
	}
	return nil
}

func (r *LockedAutoRelease) BumpEdit(ctx context.Context) (expected, result int64, err error) {
	expected = r.editRevision
	err = r.tx.QueryRowContext(ctx, "UPDATE releases SET edit_revision=edit_revision+1 WHERE id=$1::uuid RETURNING edit_revision", r.id).Scan(&r.editRevision)
	return expected, r.editRevision, err
}

func (r *LockedAutoRelease) Bump(ctx context.Context) (expected, result int64, err error) {
	expected = r.revision
	err = r.tx.QueryRowContext(ctx, "UPDATE releases SET auto_revision=auto_revision+1 WHERE id=$1::uuid RETURNING auto_revision", r.id).Scan(&r.revision)
	return expected, r.revision, err
}

type ownedAutoIntent struct {
	SnapshotID string `json:"snapshot_id,omitempty"`
	catalog.CorrectionIntent
	OperationID string                  `json:"operation_id"`
	WriterLevel catalog.AutoWriterLevel `json:"writer_level,omitempty"`
	ScanBasis   json.RawMessage         `json:"scan_basis,omitempty"`
}

func ownedIntent(v catalog.AutoValue) *ownedAutoIntent {
	return &ownedAutoIntent{CorrectionIntent: v.Intent(), OperationID: v.OperationID, WriterLevel: v.WriterLevel, ScanBasis: v.ScanBasis, SnapshotID: v.SnapshotID}
}

type autoFieldState struct {
	InvalidatingScan json.RawMessage  `json:"scan_value,omitempty"`
	Auto             *ownedAutoIntent `json:"auto"`
	Effective        any              `json:"effective"`
}

// 普通补全的展示沿用原合同，作废记录另展示作废依据及其变化。
func (s autoFieldState) display() autoFieldState {
	if s.Auto != nil && s.InvalidatingScan == nil {
		s.Auto = &ownedAutoIntent{CorrectionIntent: s.Auto.CorrectionIntent, OperationID: s.Auto.OperationID}
	}
	return s
}

type autoRecordState struct {
	Fields map[string]autoFieldState `json:"fields"`
}

// Write 写入已由 NormalizeAutoFields 规范化、由调用方过滤后的字段，返回供 Run 保存的前后态。
func (r *LockedAutoRelease) Write(ctx context.Context, operationID string, fields map[string]catalog.CorrectionIntent, level catalog.AutoWriterLevel, basis map[string]json.RawMessage, snapshot string) (operations.Outcome, error) {
	return writeAutoFields(ctx, r, operationID, fields, level, basis, snapshot)
}

func writeAutoFields(ctx context.Context, target lockedAutoFields, operationID string, fields map[string]catalog.CorrectionIntent, level catalog.AutoWriterLevel, basis map[string]json.RawMessage, snapshot string) (operations.Outcome, error) {
	if len(fields) == 0 {
		return operations.Outcome{}, operations.Conflict("nothing_to_apply", i18n.T("没有可应用的自动整理结果。", "There are no automatic curation results to apply."))
	}
	next := make(map[string]*ownedAutoIntent, len(fields))
	for name, intent := range fields {
		next[name] = &ownedAutoIntent{CorrectionIntent: intent, OperationID: operationID, WriterLevel: level, ScanBasis: basis[name], SnapshotID: snapshot}
	}
	return target.replace(ctx, next)
}

// replace 在改写前后读取有效值。撤销时 next 携带原写入者，空指针表示原先没有自动行。
func (r *LockedAutoRelease) replace(ctx context.Context, next map[string]*ownedAutoIntent) (operations.Outcome, error) {
	effective, err := loadFieldValues(ctx, r.tx, releasesql.ReleaseSource, r.id)
	if err != nil {
		return operations.Outcome{}, err
	}
	before := autoRecordState{Fields: make(map[string]autoFieldState, len(next))}
	after := autoRecordState{Fields: make(map[string]autoFieldState, len(next))}
	for name := range next {
		previous := autoFieldState{}
		if old, exists := r.current[name]; exists {
			previous.Auto = ownedIntent(old)
		}
		before.Fields[name] = previous
	}
	if _, err := loadAdditionalEffective(ctx, r.tx, r.id, "", before.Fields); err != nil {
		return operations.Outcome{}, err
	}
	for name, value := range next {
		if err := r.write(ctx, name, value); err != nil {
			return operations.Outcome{}, err
		}
	}
	for i, field := range catalog.CorrectableFields {
		if entry, ok := before.Fields[field.Name]; ok {
			entry.Effective = effective[i]
			before.Fields[field.Name] = entry
		}
	}
	if _, err := r.tx.ExecContext(ctx, "UPDATE releases SET auto_revision=auto_revision+1 WHERE id=$1::uuid", r.id); err != nil {
		return operations.Outcome{}, err
	}
	final, err := r.finishFields(ctx, r.id, "", next, func() (any, error) {
		effective, err := loadFieldValues(ctx, r.tx, releasesql.ReleaseSource, r.id)
		if err != nil {
			return nil, err
		}
		for name, value := range next {
			after.Fields[name] = autoFieldState{Auto: value}
		}
		for i, field := range catalog.CorrectableFields {
			if value, ok := next[field.Name]; ok {
				after.Fields[field.Name] = autoFieldState{Auto: value, Effective: effective[i]}
			}
		}
		if _, err := loadAdditionalEffective(ctx, r.tx, r.id, "", after.Fields); err != nil {
			return nil, err
		}
		return after, nil
	})
	if err != nil {
		return operations.Outcome{}, err
	}
	return operations.Outcome{TargetType: operations.TargetRelease, TargetID: r.id, ExpectedRevision: r.revision, ResultRevision: r.revision + 1, Before: before, After: final}, nil
}

func (r *LockedAutoRelease) ScanBasis(ctx context.Context) (map[string]json.RawMessage, error) {
	return catalog.ReleaseScanBasis(ctx, r.tx, r.id)
}
