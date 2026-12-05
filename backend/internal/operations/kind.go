package operations

import (
	"context"
	"database/sql"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// Kind 是一种操作类型的撤销与展示能力，由拥有对应业务表的包实现，经 app 注册给传输层（operations/httpapi），
// 所以 operations 不需要知道任何业务规则。一个类型对应一个 Kind；撤销记录的状态与它所撤销的操作同类型（见 Record.ChangeType）。
type Kind interface {
	// Type 是它处理的 operation_type（TypeReleaseCorrection、TypeReleaseGroupChange、TypeReleaseGroupDefault、TypeReleaseIssueReview、TypeReleaseClaim）。
	Type() string
	// Revert 在事务里锁定目标，按类型核对版本或字段写入者，恢复前态并返回目标、前后版本与前后状态。
	// original 已被锁住并确认不是撤销、没有被撤销过；RevertsID 与响应由 RevertExecutor 填写。
	Revert(ctx context.Context, tx *sql.Tx, operationID string, original Record) (Outcome, error)
	// Describe 批量补充记录在列表里的展示信息（每条记录一项，键是记录 ID）：目标当前的状态、改动摘要，以及目标现在是否仍可撤销它。
	// 传入的记录都属于这个类型（含它们的撤销记录）。
	Describe(ctx context.Context, database Queryer, records []Record) (map[string]Description, error)
}

// ReleaseInfo 是记录所指发行当前的展示信息：有效标题、所在的组，以及它现在是否可见。
type ReleaseInfo struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	GroupID string `json:"group_id"`
	Visible bool   `json:"visible"`
}

// AlbumInfo 是组目标的记录所指专辑当前的展示信息：代表版本的有效标题，以及它现在是否可见（至少有一个可见版本）。
type AlbumInfo struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Visible bool   `json:"visible"`
}

// ArtistInfo 是艺人操作的当前安全摘要。
type ArtistInfo struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Visible          bool    `json:"visible"`
	RedirectArtistID *string `json:"redirect_artist_id"`
}

// Description 是一条记录在列表里的展示信息，由 Kind.Describe 批量提供。目标是发行的记录给 Release，目标是专辑的记录给 Album，
// 其他目标项为 nil；艺人类型提供 Artist。
type Description struct {
	Release    *ReleaseInfo // 目标发行；发行已不存在时为 nil
	Album      *AlbumInfo   // 目标专辑；专辑已不存在时为 nil
	Artist     *ArtistInfo
	Changes    any  // 改动摘要（可序列化成 JSON，结构由类型决定，含 kind 字段）
	Revertible bool // 目标现在仍可撤销这条记录；是否未被撤销、是否本身是撤销由调用方判断
}

// RevertResult 是撤销成功的响应：新的撤销记录、被撤销的记录，以及目标（类型与 ID）和它新的人工修改版本号。
type RevertResult struct {
	OperationID        string `json:"operation_id"`
	RevertsOperationID string `json:"reverts_operation_id"`
	TargetType         string `json:"target_type"`
	TargetID           string `json:"target_id"`
	Revision           int64  `json:"revision"`
}

type forcedRevertKey struct{}

type freshRedoKey struct{}

// WithFreshRedo 将正在撤销的操作归入本次全库重做。
func WithFreshRedo(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, freshRedoKey{}, runID)
}

func FreshRedoID(ctx context.Context) string {
	id, _ := ctx.Value(freshRedoKey{}).(string)
	return id
}

// WithForcedRevert 供影子重判在撤销旧结论的事务中使用。
func WithForcedRevert(ctx context.Context) context.Context {
	return context.WithValue(ctx, forcedRevertKey{}, true)
}

func ForcedRevert(ctx context.Context) bool {
	forced, _ := ctx.Value(forcedRevertKey{}).(bool)
	return forced
}

// RemovedLink 标识重判时实际删除的人工对应及其写入操作。
type RemovedLink struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	ObjectType  string `json:"object_type"`
	ObjectID    string `json:"object_id"`
	ExternalID  string `json:"external_id"`
	OperationID string `json:"operation_id,omitempty"`
}

// ForcedRevertDetails 区分普通撤销、越过人工修改和旧结论已失效。
type ForcedRevertDetails struct {
	Forced       bool          `json:"forced,omitempty"`
	Superseded   bool          `json:"superseded,omitempty"`
	RemovedLinks []RemovedLink `json:"removed_links,omitempty"`
}

type ForcedRevertResult struct {
	RevertResult
	ForcedRevertDetails
}

// RevertExecutor 返回撤销的执行器，交给 Run 执行（Spec.Type 为 TypeRevert）。它先锁住并重新读取原记录，所以对同一条记录的并发撤销
// 串行；不存在返回 404 not_found，本身是撤销返回 409 not_revertible，已被撤销返回 409 already_reverted；之后交给 kind 撤销业务变化。
func RevertExecutor(kind Kind, originalID string) Executor {
	return func(ctx context.Context, tx *sql.Tx, operationID string) (Outcome, error) {
		original, err := LoadForUpdate(ctx, tx, originalID)
		if errors.Is(err, ErrNotFound) {
			return Outcome{}, NotFound("not_found", i18n.T("操作记录不存在。", "Operation not found."))
		}
		if err != nil {
			return Outcome{}, err
		}
		switch {
		case original.Type == TypeRevert:
			return Outcome{}, Conflict("not_revertible", i18n.T("撤销操作无法再撤销。如需恢复，请重新修改。", "You can't undo an undo. To restore the changes, make them again."))
		case original.Type != kind.Type():
			return Outcome{}, Conflict("not_revertible", i18n.T("此类操作不支持撤销。", "This type of operation can't be undone."))
		case original.RevertedByID != "":
			return Outcome{}, Conflict("already_reverted", i18n.T("此操作已撤销。", "This operation has already been undone."))
		}
		outcome, err := kind.Revert(ctx, tx, operationID, original)
		if err != nil {
			return Outcome{}, err
		}
		outcome.RevertsID = original.ID
		revision := outcome.ResultRevision
		if outcome.ResponseRevision != 0 {
			revision = outcome.ResponseRevision
		}
		outcome.Response = RevertResult{
			OperationID: operationID, RevertsOperationID: original.ID,
			TargetType: outcome.TargetType, TargetID: outcome.TargetID, Revision: revision,
		}
		return outcome, nil
	}
}

// PreviewChange 是业务能力提供的撤销预览，不携带内部操作引用。
type PreviewChange struct {
	Field         string
	Before, After any
}

// RevertPreviewer 为需要当前扫描值或多目标状态的类型提供只读撤销预览。
type RevertPreviewer interface {
	PreviewRevert(context.Context, Queryer, Record) ([]PreviewChange, error)
}
