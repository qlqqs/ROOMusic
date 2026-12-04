package catalog

import (
	"context"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

type ReleaseReferenceSummary struct {
	ReleaseSummary
	GroupID string
	Country *string
	Label   *string
}

var loadReleaseSummariesSQL = `WITH summary_release_ids AS MATERIALIZED (
 SELECT releases.id FROM releases WHERE releases.id=ANY($1::text[]::uuid[]) AND ` + releasesql.ReleaseVisiblePredicate + `
), ` + releasesql.BatchSummaryCountsCTE + `, ` + releasesql.BatchSummaryArtistRefsCTE + `
SELECT ` + releasesql.BatchSummaryProjection + `, releases.group_id::text,
 (SELECT value #>> '{}' FROM catalog_field_layers WHERE release_id=releases.id AND track_id IS NULL AND field='country' AND shown),
 NULLIF(BTRIM(releases.label),'')
FROM summary_release_ids JOIN ` + releasesql.ReleaseSource + ` ON releases.id=summary_release_ids.id` + releasesql.BatchSummaryJoins

// LoadReleaseSummaries 批量读取可见版本的现有摘要及所在组、地区和厂牌。
// 忽略无效 UUID、按小写去重，最多接受 1,000 个不同的有效 ID。
func (s *Store) LoadReleaseSummaries(ctx context.Context, input []string) (map[string]ReleaseReferenceSummary, error) {
	return s.loadReleaseSummaries(ctx, input, false)
}

// LoadMetadataReleaseSummaries 为管理列表保留元数据中的原艺人名称。
func (s *Store) LoadMetadataReleaseSummaries(ctx context.Context, input []string) (map[string]ReleaseReferenceSummary, error) {
	return s.loadReleaseSummaries(ctx, input, true)
}

func (s *Store) loadReleaseSummaries(ctx context.Context, input []string, metadata bool) (map[string]ReleaseReferenceSummary, error) {
	ids, err := personalReadIDs(input, 1000)
	if err != nil {
		return nil, fmt.Errorf("load release summaries: %w", err)
	}
	result := make(map[string]ReleaseReferenceSummary, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := s.database.QueryContext(ctx, loadReleaseSummariesSQL, ids)
	if err != nil {
		return nil, fmt.Errorf("%w: load release summaries: %w", ErrQuery, err)
	}
	defer rows.Close()
	for rows.Next() {
		var item ReleaseReferenceSummary
		var columns ReleaseSummaryColumns
		targets := append(columns.ScanTargets(), &item.GroupID, &item.Country, &item.Label)
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("load release summaries: %w", err)
		}
		if metadata {
			item.ReleaseSummary, err = columns.MetadataSummary()
		} else {
			item.ReleaseSummary, err = columns.Summary()
		}
		if err != nil {
			return nil, fmt.Errorf("load release summaries: %w", err)
		}
		result[item.ID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load release summaries: %w", err)
	}
	return result, nil
}
