package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// OpenUnidentified 返回发行未核对的“无法识别”问题的依据。
func OpenUnidentified(ctx context.Context, q operations.Queryer, id string) (basis []byte, open bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT basis FROM catalog_attention_reviews WHERE release_id=$1 AND kind='unidentified' AND NOT reviewed`, id).Scan(&basis)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return basis, err == nil, err
}

// 调用方已锁定发行。只核对当前未核对的依据，同时保存可能已过期的原核对行。
func ReviewOpenUnidentified(ctx context.Context, tx *sql.Tx, id, op string) (previous json.RawMessage, changed bool, err error) {
	basis, open, err := OpenUnidentified(ctx, tx, id)
	if err != nil || !open {
		return nil, false, err
	}
	old, err := loadIssueReview(ctx, tx, id, IssueCategoryUnidentified)
	if err != nil {
		return nil, false, err
	}
	previous, err = json.Marshal(old)
	if err != nil {
		return nil, false, err
	}
	err = writeIssueReview(ctx, tx, id, IssueCategoryUnidentified, old, &issueReviewSnapshot{Basis: basis, OperationID: op})
	return previous, true, err
}

func RestoreUnidentifiedReview(ctx context.Context, tx *sql.Tx, id, op string, previous json.RawMessage) error {
	current, err := loadIssueReview(ctx, tx, id, IssueCategoryUnidentified)
	if err != nil {
		return err
	}
	if current == nil || current.OperationID != op {
		return operations.Conflict("revert_conflict", i18n.T("此问题的核对已变化。", "The review for this issue has changed."))
	}
	var prior *issueReviewSnapshot
	if err := json.Unmarshal(previous, &prior); err != nil {
		return err
	}
	return writeIssueReview(ctx, tx, id, IssueCategoryUnidentified, current, prior)
}
