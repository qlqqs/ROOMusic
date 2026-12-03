package operations

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// RevertCandidate 只含单条撤销的分派与续页所需的信息。
type RevertCandidate struct {
	ID        string
	Type      string
	CreatedAt time.Time
}

// CurationRevertCandidates 按批次或来源倒序取一段尚未撤销的操作。
func CurationRevertCandidates(ctx context.Context, db Queryer, batchID, provider string, before time.Time, beforeID string, limit int, targets ...Target) ([]RevertCandidate, error) {
	scope := "o.batch_id=$1::uuid"
	value := batchID
	if provider != "" {
		scope = "o.origin->>'source' = 'curation' AND (o.origin->>'provider') = $1"
		if strings.HasPrefix(provider, "plugin:") {
			// 管家点名的插件对应和补值与后台插件操作共用来源撤销。
			scope = "(o.origin->>'provider')=$1 AND (o.origin->>'source'='curation' OR o.operation_type IN ('external_link','release_auto_correction','track_auto_correction') AND o.origin->>'provider_kind'='source')"
		}
		value = provider
	}
	args := []any{value, limit}
	query := `SELECT o.id::text,o.operation_type,o.created_at
 FROM operations o
 LEFT JOIN (
   SELECT reverts_operation_id AS id FROM operations WHERE reverts_operation_id IS NOT NULL
 ) r ON r.id=o.id
 WHERE ` + scope + ` AND o.operation_type<>'revert' AND r.id IS NULL
 AND (o.operation_type<>'model_correction' OR curation_correction_revertible(o.id))`
	if beforeID != "" {
		query += " AND (o.created_at,o.id)<($3::timestamptz,$4::uuid)"
		args = append(args, before, beforeID)
	}
	if len(targets) > 0 {
		// 曲目操作的主目标也是发行。只取主目标，避免把仅关联本发行的其他操作撤销。
		clauses := make([]string, 0, len(targets))
		for _, target := range targets {
			clauses = append(clauses, fmt.Sprintf("(o.target_type=$%d AND o.target_id=$%d::uuid)", len(args)+1, len(args)+2))
			args = append(args, target.Type, target.ID)
		}
		query += " AND (" + strings.Join(clauses, " OR ") + ")"
	}
	rows, err := db.QueryContext(ctx, query+" ORDER BY o.created_at DESC,o.id DESC LIMIT $2", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []RevertCandidate{}
	for rows.Next() {
		var item RevertCandidate
		if err := rows.Scan(&item.ID, &item.Type, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
