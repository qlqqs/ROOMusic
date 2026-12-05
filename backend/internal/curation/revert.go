package curation

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type Scope struct {
	Kind      string `json:"kind"`
	ID        string `json:"id,omitempty"`
	Provider  string `json:"provider,omitempty"`
	ReleaseID string `json:"release_id,omitempty"`
}

type SkippedRevert struct {
	OperationID string `json:"operation_id"`
	Code        string `json:"code"`
}
type RevertResult struct {
	Reverted   int             `json:"reverted"`
	Skipped    []SkippedRevert `json:"skipped"`
	NextCursor *string         `json:"next_cursor"`
}

type Reverter struct {
	db    *sql.DB
	kinds map[string]operations.Kind
}

func NewReverter(db *sql.DB, kinds ...operations.Kind) *Reverter {
	r := &Reverter{db: db, kinds: make(map[string]operations.Kind, len(kinds))}
	for _, kind := range kinds {
		r.kinds[kind.Type()] = kind
	}
	return r
}

func (r *Reverter) RevertScope(ctx context.Context, actorID string, scope Scope, cursor, key, requestID string) (RevertResult, error) {
	key, ok := operations.NormalizeKey(key)
	if !ok {
		return RevertResult{}, operations.Invalid("invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key header with a UUID."))
	}
	switch {
	case scope.Kind == apicontract.CurationRevertBatch && uuid.Valid(scope.ID) && scope.Provider == "" && (scope.ReleaseID == "" || uuid.Valid(scope.ReleaseID)):
	case scope.Kind == apicontract.CurationRevertProvider && scope.ID == "" && scope.ReleaseID == "" && providerPattern.MatchString(scope.Provider):
	default:
		return RevertResult{}, operations.Invalid("invalid_input", i18n.T("撤销范围无效。", "The scope for undoing changes is invalid."))
	}
	var before time.Time
	var beforeID string
	if cursor != "" {
		stamp, id, ok := strings.Cut(cursor, "/")
		parsed, err := time.Parse(time.RFC3339Nano, stamp)
		if !ok || !uuid.Valid(id) || err != nil {
			return RevertResult{}, operations.Invalid("invalid_input", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		}
		before, beforeID = parsed, id
	}
	const limit = 100
	var targets []operations.Target
	if scope.ReleaseID != "" {
		var groupID sql.NullString
		err := r.db.QueryRowContext(ctx, `SELECT (SELECT group_id::text FROM releases WHERE id=$1::uuid)`, scope.ReleaseID).Scan(&groupID)
		if err != nil {
			return RevertResult{}, err
		}
		targets = append(targets, operations.Target{Type: operations.TargetRelease, ID: scope.ReleaseID})
		if groupID.Valid {
			targets = append(targets, operations.Target{Type: operations.TargetReleaseGroup, ID: groupID.String})
		}
	}
	items, err := operations.CurationRevertCandidates(ctx, r.db, scope.ID, scope.Provider, before, beforeID, limit+1, targets...)
	if err != nil {
		return RevertResult{}, err
	}
	result := RevertResult{Skipped: []SkippedRevert{}}
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		next := last.CreatedAt.UTC().Format(time.RFC3339Nano) + "/" + last.ID
		result.NextCursor = &next
	}
	for _, op := range items {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		spec, execute, err := r.revertOperation(actorID, key, requestID, op)
		if err == nil {
			var run operations.Result
			run, err = operations.Run(ctx, r.db, spec, execute)
			if err == nil && !run.Replayed {
				result.Reverted++
			}
		}
		if err != nil {
			_, code, _ := operations.Problem(err)
			result.Skipped = append(result.Skipped, SkippedRevert{op.ID, code})
		}
	}
	return result, nil
}

func (r *Reverter) revertOperation(actor, key, requestID string, op operations.RevertCandidate) (operations.Spec, operations.Executor, error) {
	kind, ok := r.kinds[op.Type]
	if !ok {
		return operations.Spec{}, nil, operations.Conflict("not_revertible", i18n.T("此操作不支持撤销。", "This action cannot be undone."))
	}
	spec := operations.Spec{Type: operations.TypeRevert, ActorID: actor, Key: DerivedKey(key, op.ID), RequestID: requestID,
		Fingerprint: operations.Fingerprint(map[string]any{"type": operations.TypeRevert, "operation_id": op.ID})}
	return spec, operations.RevertExecutor(kind, op.ID), nil
}

// RevertForced 按影子项的幂等键撤销一个模型结论，重放时返回原有的逐项结果。
func (r *Reverter) RevertForced(ctx context.Context, actor, key, operationID string) (operations.ForcedRevertResult, error) {
	var result operations.ForcedRevertResult
	key, ok := operations.NormalizeKey(key)
	if !ok || !uuid.Valid(actor) || !uuid.Valid(operationID) {
		return result, operations.Invalid("invalid_input", i18n.T("撤销操作的用户、请求标识或操作编号无效。", "The user, request ID, or action ID for undoing the change is invalid."))
	}
	spec := operations.Spec{Type: operations.TypeRevert, ActorID: actor, Key: key,
		Fingerprint: operations.Fingerprint([]string{"forced_revert", operationID})}
	run, err := operations.Run(operations.WithForcedRevert(ctx), r.db, spec, func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
		record, err := operations.Load(ctx, tx, operationID)
		if errors.Is(err, operations.ErrNotFound) {
			return operations.Outcome{}, operations.NotFound("not_found", i18n.T("操作记录不存在。", "Action record not found."))
		}
		if err != nil {
			return operations.Outcome{}, err
		}
		var origin operations.Origin
		if len(record.Origin) > 0 {
			if err := json.Unmarshal(record.Origin, &origin); err != nil {
				return operations.Outcome{}, err
			}
		}
		if origin.ProviderKind != "model" || origin.ReviewDecision == "human" || origin.ConfirmedBy != "" {
			return operations.Outcome{}, operations.Conflict("not_revertible", i18n.T("此判断并非由模型自动执行。", "This decision was made outside automatic model processing."))
		}
		switch record.Type {
		case operations.TypeReleaseAutoCorrection, governance.TypeTrackAutoCorrection, operations.TypeArtistLink, operations.TypeExternalLink, operations.TypeArtistMerge, operations.TypeReleaseAutoMerge:
			if kind := r.kinds[record.Type]; kind != nil {
				out, err := operations.RevertExecutor(kind, operationID)(ctx, tx, id)
				if err == nil {
					out.Response = operations.ForcedRevertResult{RevertResult: out.Response.(operations.RevertResult), ForcedRevertDetails: out.RevertDetails}
				}
				return out, err
			}
		}
		return operations.Outcome{}, operations.Conflict("not_revertible", i18n.T("无法通过重判撤销此操作。", "Reassessment cannot undo this action."))
	})
	if err != nil {
		return result, err
	}
	err = json.Unmarshal(run.Response, &result)
	return result, err
}

// DerivedKey 以请求键为命名空间，按步骤名称派生 UUIDv5。
func DerivedKey(key, name string) string {
	namespace, _ := hex.DecodeString(strings.ReplaceAll(key, "-", ""))
	digest := sha1.Sum(append(namespace, name...))
	digest[6] = digest[6]&0x0f | 0x50
	digest[8] = digest[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
}
