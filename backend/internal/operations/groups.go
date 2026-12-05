package operations

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type GroupPage struct {
	Groups [][]Record
	Total  int64
}

// ListGroups 先按列表的筛选条件选记录，再分页返回完整的组及筛选后的总组数。
func ListGroups(ctx context.Context, database Queryer, params ListParams, limit int) (GroupPage, error) {
	where, arguments := listFilter(params)
	query := `WITH filtered AS MATERIALIZED (
 SELECT o.id, o.batch_id, o.created_at FROM operations o` + where + `
), top_groups AS (
 SELECT batch_id IS NOT NULL AS batched, COALESCE(batch_id,id) AS group_id,
   max(created_at) AS latest, count(*) OVER () AS total
 FROM filtered GROUP BY 1, 2
 ORDER BY latest DESC, group_id DESC, batched DESC LIMIT $` + strconv.Itoa(len(arguments)+1) + `
)
SELECT ` + listRecordProjection + `, g.total` + recordSource + `
 JOIN filtered f ON f.id=o.id
 JOIN top_groups g ON g.batched=(f.batch_id IS NOT NULL) AND g.group_id=COALESCE(f.batch_id,f.id)
 ORDER BY g.latest DESC,g.group_id DESC,g.batched DESC,o.created_at DESC,o.id DESC`
	rows, err := database.QueryContext(ctx, query, append(arguments, limit)...)
	if err != nil {
		return GroupPage{}, fmt.Errorf("%w: list operation groups: %w", ErrQuery, err)
	}
	defer rows.Close()
	page := GroupPage{Groups: make([][]Record, 0, limit)}
	var lastBatchID string
	for rows.Next() {
		record, err := scanRecord(ctx, rows, &page.Total)
		if err != nil {
			return GroupPage{}, err
		}
		if record.BatchID == nil || *record.BatchID != lastBatchID {
			page.Groups = append(page.Groups, nil)
		}
		lastBatchID = ""
		if record.BatchID != nil {
			lastBatchID = *record.BatchID
		}
		index := len(page.Groups) - 1
		page.Groups[index] = append(page.Groups[index], record)
	}
	return page, rows.Err()
}

type FieldSummary struct {
	Field      string `json:"field"`
	Target     string `json:"target"`
	Count      int    `json:"count"`
	ShownCount int    `json:"shown_count"`
}

type fieldState struct {
	Effective json.RawMessage `json:"effective"`
	Auto      *struct {
		Mode  string          `json:"mode"`
		Value json.RawMessage `json:"value"`
	} `json:"auto"`
}

// SummarizeFields 沿用已公开的改动投影，统计改变了有效值的字段。自动写入还须与当时的有效值相符。
func SummarizeFields(records []Record, descriptions map[string]Description) ([]FieldSummary, error) {
	type fieldKey struct{ Target, Field string }
	totals := make(map[fieldKey]FieldSummary)
	for _, record := range records {
		changes, _ := descriptions[record.ID].Changes.(map[string]any)
		kind, _ := changes["kind"].(string)
		switch kind {
		case TypeReleaseCorrection, TypeReleaseAutoCorrection, "release_auto_invalidation", "track_correction", "track_auto_correction", "track_auto_invalidation":
		default:
			continue
		}
		raw, err := json.Marshal(changes["fields"])
		if err != nil {
			return nil, err
		}
		var fields []struct {
			Field         string `json:"field"`
			Before, After fieldState
		}
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		target := "release"
		if strings.HasPrefix(kind, "track_") {
			target = "track"
		}
		for _, field := range fields {
			key := fieldKey{target, field.Field}
			tally := totals[key]
			tally.Target, tally.Field = key.Target, key.Field
			tally.Count++
			if !bytes.Equal(field.Before.Effective, field.After.Effective) && field.After.showsAutoValue() {
				tally.ShownCount++
			}
			totals[key] = tally
		}
	}
	result := make([]FieldSummary, 0, len(totals))
	for _, tally := range totals {
		result = append(result, tally)
	}
	slices.SortFunc(result, func(a, b FieldSummary) int {
		return cmp.Or(cmp.Compare(a.Target, b.Target), cmp.Compare(a.Field, b.Field))
	})
	return result, nil
}

func (after fieldState) showsAutoValue() bool {
	if after.Auto == nil {
		return true
	}
	if after.Auto.Mode == "null" {
		return bytes.Equal(after.Effective, []byte("null"))
	}
	return bytes.Equal(after.Effective, after.Auto.Value)
}
