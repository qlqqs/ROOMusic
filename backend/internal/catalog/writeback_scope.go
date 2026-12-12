package catalog

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

func (store *Store) WritebackReleaseIDs(ctx context.Context, params ListParams) ([]string, error) {
	if params.Search == "" {
		return store.writebackGroupMembers(ctx, params, CatalogState{SearchMode: "legacy"}, 0)
	}
	return searchSnapshot(ctx, store, func(snapshot *Store, state CatalogState, generation int64) ([]string, error) {
		return snapshot.writebackGroupMembers(ctx, params, state, generation)
	})
}

func (store *Store) writebackGroupMembers(ctx context.Context, params ListParams, state CatalogState, generation int64) ([]string, error) {
	var args []any
	var query string
	if state.SearchMode == "legacy" {
		query = `WITH ` + releaseGroupRankedCTE(false) + ` SELECT member.id::text FROM ranked member
		JOIN ranked ON ranked.group_id=member.group_id WHERE ranked.member_rank=1`
		if params.Search != "" {
			query += ` AND ` + releaseGroupAnyMemberMatchesSearch
			args = append(args, escapeLikePattern(params.Search))
		}
		if params.AttentionRequired {
			query += ` AND ` + releaseGroupAttentionExpression + `>0`
		}
	} else {
		plan := newSearchPlan(params.Search, "albums", state.SearchMode, generation)
		if plan.empty {
			return []string{}, nil
		}
		plan.artistAliases = state.ArtistsState == "ready"
		plan, err := store.prepareSearchPlan(ctx, plan)
		if err != nil {
			return nil, err
		}
		prefix, candidates := plan.normalizedCandidatesSQL(false, params.AttentionRequired)
		query = plan.withArtistAliases(prefix + ` SELECT releases.id::text FROM releases JOIN (` + candidates +
			`) matched ON matched.id=releases.group_id WHERE ` + releasesql.ReleaseVisiblePredicate)
		args = plan.args
	}
	rows, err := store.database.QueryContext(ctx, query+` ORDER BY 1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
