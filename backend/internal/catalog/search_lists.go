package catalog

import (
	"context"
	"fmt"
)

// ListReleases 无 q 时保持原浏览路径；有 q 时在同一快照选择旧匹配或规范化相关性。
func (s *Store) ListReleases(ctx context.Context, params ListParams) (ReleasePage, error) {
	if params.Search == "" {
		return s.listReleasesLegacy(ctx, params)
	}
	return searchSnapshot(ctx, s, func(snapshot *Store, state CatalogState, generation int64) (ReleasePage, error) {
		if state.SearchMode == "legacy" {
			return snapshot.listReleasesLegacy(ctx, params)
		}
		result := ReleasePage{Items: []ReleaseSummary{}, SearchPagination: ExactPagination(params.Page, params.PageSize, 0)}
		plan := newSearchPlan(params.Search, "releases", state.SearchMode, generation)
		plan.artistAliases = state.ArtistsState == "ready"
		if plan.empty {
			return result, nil
		}
		plan, err := snapshot.prepareSearchPlan(ctx, plan)
		if err != nil {
			return result, err
		}
		if err := snapshot.database.QueryRowContext(ctx, plan.countSQL(true, params.AttentionRequired), plan.args...).Scan(&result.Total); err != nil {
			return result, err
		}
		result.Total, result.TotalRelation = boundedSearchTotal(result.Total)
		hits, hasMore, err := snapshot.searchPageFiltered(ctx, plan, params.PageSize, (params.Page-1)*params.PageSize, params.AttentionRequired)
		if err != nil {
			return result, err
		}
		result.HasMore = hasMore
		ids := make([]string, len(hits))
		for i, hit := range hits {
			ids[i] = hit.ID
		}
		summaries, err := snapshot.loadSearchReleases(ctx, ids)
		if err != nil {
			return result, err
		}
		for _, hit := range hits {
			summary, ok := summaries[hit.ID]
			if !ok {
				return result, fmt.Errorf("search release summary unavailable")
			}
			result.Items = append(result.Items, summary)
		}
		return result, nil
	})
}

// ListReleaseGroups 不带筛选时从浏览缓存取顺序与总数，写入期间可能落后；带筛选词或只看待关注时按当前目录精确查询。
func (s *Store) ListReleaseGroups(ctx context.Context, params ListParams) (ReleaseGroupPage, error) {
	if params.Search == "" {
		if params.AttentionRequired {
			return s.listReleaseGroupsLegacy(ctx, params)
		}
		library, err := s.browseLibrary(ctx)
		if err != nil {
			return ReleaseGroupPage{}, err
		}
		items, err := s.releaseGroupsInOrder(ctx, library.webAlbumPage(params.Sort, BrowsePage{Limit: params.PageSize, Offset: (params.Page - 1) * params.PageSize}))
		return ReleaseGroupPage{Items: items, SearchPagination: ExactPagination(params.Page, params.PageSize, int64(len(library.releases)))}, err
	}
	return searchSnapshot(ctx, s, func(snapshot *Store, state CatalogState, generation int64) (ReleaseGroupPage, error) {
		return snapshot.listReleaseGroupsSearch(ctx, params, state, generation)
	})
}

// listReleaseGroupsSearch 只在调用方已建立的只读快照中执行，避免加入时间入口嵌套事务。
func (snapshot *Store) listReleaseGroupsSearch(ctx context.Context, params ListParams, state CatalogState, generation int64) (ReleaseGroupPage, error) {
	if state.SearchMode == "legacy" {
		return snapshot.listReleaseGroupsLegacy(ctx, params)
	}
	result := ReleaseGroupPage{Items: []ReleaseGroupSummary{}, SearchPagination: ExactPagination(params.Page, params.PageSize, 0)}
	plan := newSearchPlan(params.Search, "albums", state.SearchMode, generation)
	plan.artistAliases = state.ArtistsState == "ready"
	if plan.empty {
		return result, nil
	}
	plan, err := snapshot.prepareSearchPlan(ctx, plan)
	if err != nil {
		return result, err
	}
	if err := snapshot.database.QueryRowContext(ctx, plan.countSQL(true, params.AttentionRequired), plan.args...).Scan(&result.Total); err != nil {
		return result, err
	}
	result.Total, result.TotalRelation = boundedSearchTotal(result.Total)
	var ids []string
	if params.Sort == ReleaseGroupSortAddedAtDesc {
		ids, result.HasMore, err = snapshot.searchGroupIDsByAddedAt(ctx, plan, params)
	} else {
		var hits []searchHit
		hits, result.HasMore, err = snapshot.searchPageFiltered(ctx, plan, params.PageSize, (params.Page-1)*params.PageSize, params.AttentionRequired)
		for _, hit := range hits {
			ids = append(ids, hit.ID)
		}
	}
	if err != nil {
		return result, err
	}
	summaries, err := snapshot.loadSearchGroups(ctx, ids)
	if err != nil {
		return result, err
	}
	for _, id := range ids {
		summary, ok := summaries[id]
		if !ok {
			return result, fmt.Errorf("search group summary unavailable")
		}
		result.Items = append(result.Items, summary)
	}
	return result, nil
}
