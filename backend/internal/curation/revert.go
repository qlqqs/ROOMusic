package curation

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/operations"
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
		return RevertResult{}, operations.Invalid("invalid_input", "请求需要 Idempotency-Key（UUID）")
	}
	switch {
	case scope.Kind == apicontract.CurationRevertBatch && uuid.Valid(scope.ID) && scope.Provider == "" && (scope.ReleaseID == "" || uuid.Valid(scope.ReleaseID)):
	case scope.Kind == apicontract.CurationRevertProvider && scope.ID == "" && scope.ReleaseID == "" && providerPattern.MatchString(scope.Provider):
	default:
		return RevertResult{}, operations.Invalid("invalid_input", "撤销范围无效")
	}
	var before time.Time
	var beforeID string
	if cursor != "" {
		stamp, id, ok := strings.Cut(cursor, "/")
		parsed, err := time.Parse(time.RFC3339Nano, stamp)
		if !ok || !uuid.Valid(id) || err != nil {
			return RevertResult{}, operations.Invalid("invalid_input", "续页游标无效")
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
		return operations.Spec{}, nil, operations.Conflict("not_revertible", "此操作不支持撤销")
	}
	spec := operations.Spec{Type: operations.TypeRevert, ActorID: actor, Key: DerivedKey(key, op.ID), RequestID: requestID,
		Fingerprint: operations.Fingerprint(map[string]any{"type": operations.TypeRevert, "operation_id": op.ID})}
	return spec, operations.RevertExecutor(kind, op.ID), nil
}

// DerivedKey 以请求键为命名空间，按步骤名称派生 UUIDv5。
func DerivedKey(key, name string) string {
	namespace, _ := hex.DecodeString(strings.ReplaceAll(key, "-", ""))
	digest := sha1.Sum(append(namespace, name...))
	digest[6] = digest[6]&0x0f | 0x50
	digest[8] = digest[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
}
