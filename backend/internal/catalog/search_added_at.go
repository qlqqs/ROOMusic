package catalog

import (
	"context"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// searchGroupIDsByAddedAt 取按加入时间倒序的一页命中组及是否还有下一页；搜索只决定完整匹配集合，不改变时间顺序。
func (s *Store) searchGroupIDsByAddedAt(ctx context.Context, plan searchPlan, params ListParams) ([]string, bool, error) {
	args := append(append([]any{}, plan.args...), params.PageSize+1, (params.Page-1)*params.PageSize)
	ids, err := s.artistIDs(ctx, plan.withArtistAliases(plan.addedAtPageSQL(params.AttentionRequired)), args...)
	if err != nil {
		return nil, false, err
	}
	if len(ids) > params.PageSize {
		return ids[:params.PageSize], true, nil
	}
	return ids, false, nil
}

// addedAtPageSQL 与计数用同一个原始命中探测选路，两路结果相同：组的加入时间是可见成员里最早的 created_at，
// 按时间与组 ID 倒序。
// 稀疏时从命中传播出组，只为这些组算加入时间；密集时沿 releases_created_idx 倒序走发行，
// 一个组只在它最早的可见成员处产出，逐组做完整匹配，凑满窗口就停。
func (p searchPlan) addedAtPageSQL(attention bool) string {
	limit, offset := "$"+strconv.Itoa(len(p.args)+1), "$"+strconv.Itoa(len(p.args)+2)
	window := pageWindowSQL(limit, offset)
	sparseFilter, denseFilter := "", ""
	if attention {
		sparseFilter = ` WHERE ` + p.attentionSQL("group_added.group_id")
		denseFilter = ` AND ` + p.attentionSQL("candidate.group_id")
	}
	// 候选流先排好序再过滤：OFFSET 0 保留这一次序，过滤条件的选择率估不准时也不会改成先过滤全部发行再排序。
	return p.matchingSourcesSQL(true) + `, group_added AS (
 SELECT releases.group_id,min(releases.created_at) AS added_at FROM releases
 WHERE releases.group_id IN (SELECT r.group_id FROM matching_releases mr JOIN releases r ON r.id=mr.release_id)
 AND ` + searchReleaseVisiblePredicate + `
 GROUP BY releases.group_id
 ) SELECT page.group_id::text FROM (
 SELECT * FROM (SELECT group_id,added_at FROM group_added` + sparseFilter + `
 ORDER BY added_at DESC,group_id DESC LIMIT ` + window + `) sparse WHERE (SELECT n FROM count_probe)<=` + rawHitProbeLimitSQL + `
 UNION ALL
 SELECT * FROM (SELECT candidate.group_id,candidate.created_at AS added_at FROM (
 SELECT id,group_id,created_at FROM releases ORDER BY created_at DESC,group_id DESC OFFSET 0
 ) candidate JOIN LATERAL (SELECT 1 WHERE candidate.id=(
 SELECT releases.id FROM ` + releasesql.ReleaseSource + ` WHERE releases.group_id=candidate.group_id AND ` + searchReleaseVisiblePredicate + `
 ORDER BY releases.created_at,releases.id LIMIT 1
 ) OFFSET 0) earliest ON TRUE
 WHERE (SELECT n FROM count_probe)>` + rawHitProbeLimitSQL + ` AND ` + p.normalizedEntityMatchSQL("candidate.group_id", "", p.matchPredicate) + denseFilter + `
 ORDER BY candidate.created_at DESC,candidate.group_id DESC LIMIT ` + window + `) dense
 ) page ORDER BY page.added_at DESC,page.group_id DESC LIMIT ` + limit + ` OFFSET ` + offset
}
