package catalog

import (
	"context"
	"fmt"
)

const (
	LibraryTrackSortTitle       = "title"
	LibraryTrackSortAddedAtDesc = "added_at_desc"
	LibraryTrackSortArtist      = "artist"
)

type LibraryTrackParams struct {
	Query, Sort    string
	Page, PageSize int
}

type LibraryTrackPage struct {
	Items []TrackSummary
	Total int64
}

type LibraryQueueParams struct {
	Query, Sort, Order string
	Seed               *string
}

type LibraryQueue struct {
	Order     string         `json:"order"`
	Seed      *string        `json:"seed"`
	Items     []TrackSummary `json:"items"`
	Total     int64          `json:"total"`
	Returned  int            `json:"returned"`
	Limit     int            `json:"limit"`
	Truncated bool           `json:"truncated"`
}

// ListLibraryTracks 列出所有版本的在场曲目，搜索和分页共用同一份目录快照。
func (s *Store) ListLibraryTracks(ctx context.Context, params LibraryTrackParams) (LibraryTrackPage, error) {
	return s.libraryTrackPage(ctx, params, nil)
}

func (s *Store) LoadLibraryQueue(ctx context.Context, params LibraryQueueParams) (LibraryQueue, error) {
	order := params.Order
	if order == "" {
		order = "list"
	}
	var seed *string
	if order == "random" {
		if params.Seed == nil {
			return LibraryQueue{}, fmt.Errorf("missing queue seed")
		}
		seed = params.Seed
	}
	page, err := s.libraryTrackPage(ctx, LibraryTrackParams{
		Query: params.Query, Sort: params.Sort, Page: 1, PageSize: trackQueueLimit,
	}, seed)
	if err != nil {
		return LibraryQueue{}, err
	}
	return LibraryQueue{
		Order: order, Seed: seed, Items: page.Items, Total: page.Total,
		Returned: len(page.Items), Limit: trackQueueLimit, Truncated: page.Total > int64(len(page.Items)),
	}, nil
}

func (s *Store) libraryTrackPage(ctx context.Context, params LibraryTrackParams, seed *string) (LibraryTrackPage, error) {
	return searchSnapshot(ctx, s, func(snapshot *Store, state CatalogState, generation int64) (LibraryTrackPage, error) {
		return snapshot.listLibraryTracks(ctx, params, seed, state, generation)
	})
}

func (s *Store) listLibraryTracks(ctx context.Context, params LibraryTrackParams, seed *string, state CatalogState, generation int64) (LibraryTrackPage, error) {
	result := LibraryTrackPage{Items: []TrackSummary{}}
	var plan searchPlan
	var err error
	if params.Query == "" {
		err = s.database.QueryRowContext(ctx, `SELECT count(*) FROM tracks WHERE source_status='present'`).Scan(&result.Total)
	} else {
		plan = newSearchPlan(params.Query, "tracks", state.SearchMode, generation)
		if plan.empty {
			return result, nil
		}
		plan.artistAliases = state.ArtistsState == "ready"
		plan, err = s.prepareSearchPlan(ctx, plan)
		if err != nil {
			return result, err
		}
		result.Total, err = s.countSearch(ctx, plan, false)
	}
	page := BrowsePage{Limit: params.PageSize, Offset: (params.Page - 1) * params.PageSize}
	if err != nil || int64(page.Offset) >= result.Total {
		return result, err
	}
	ids, err := s.libraryTrackIDs(ctx, plan, params.Sort, page, seed)
	if err != nil {
		return result, err
	}
	result.Items, err = s.completeTrackSummaries(ctx, ids, true)
	return result, err
}

func (s *Store) libraryTrackIDs(ctx context.Context, plan searchPlan, sort string, page BrowsePage, seed *string) ([]string, error) {
	var prefix, joins, filter, order string
	args := plan.args
	switch {
	case seed != nil:
		args = append(args, *seed)
		order = randomTrackOrder(len(args))
	case sort == LibraryTrackSortAddedAtDesc:
		joins = ` JOIN releases r ON r.id=m.release_id`
		order = `COALESCE(t.source_created_at, r.created_at) DESC,` + releaseTrackOrder
	case sort == LibraryTrackSortArtist:
		// 多人署名按原顺序分别投影，只取首位，避免一首曲目出现多行。
		joins = trackReleaseOrderingJoins + `
 LEFT JOIN catalog_search_values a ON a.track_id=t.id AND a.field='track_artist' AND a.position=1`
		order = `COALESCE(a.normalized_value,(SELECT lower(et.artist) FROM track_effective et WHERE et.id=t.id)) COLLATE "C",` + artistTrackOrder
	default:
		if plan.kind == "" {
			return s.trackIDsByTitle(ctx, page, "")
		}
		return s.libraryRankedTrackIDs(ctx, plan, page)
	}
	if plan.kind != "" {
		// 只在命中集合中展开艺人别名，排序仍使用曲目本身的署名。
		prefix = plan.withArtistAliases("WITH " + plan.hits + `, hit_subjects AS MATERIALIZED (
 SELECT release_id,track_id FROM hits)`)
		filter = " AND " + trackHitPredicate
	}
	return s.pagedTrackIDs(ctx, page, prefix+` SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id`+joins+
		` WHERE t.source_status='present'`+filter+` ORDER BY `+order, args...)
}

func (s *Store) libraryRankedTrackIDs(ctx context.Context, plan searchPlan, page BrowsePage) ([]string, error) {
	if plan.mode == "normalized" {
		query := plan.withArtistAliases(plan.normalizedPageCTE(false) + `
 SELECT entity_id::text FROM page ORDER BY match_rank,sort_title COLLATE "C",page.entity_id`)
		return s.artistIDs(ctx, query, append(plan.args, page.Limit, page.Offset)...)
	}
	// 旧搜索的曲目页按标题排序。歌曲页保留同一匹配关系，按曲目的最佳命中等级排在标题之前。
	return s.pagedTrackIDs(ctx, page, "WITH "+plan.hits+", "+plan.entityHitsSQL()+`, ranked AS (
 SELECT entity_id,min(match_rank) AS match_rank FROM entity_hits GROUP BY entity_id
 ) SELECT t.id::text FROM ranked h JOIN track_effective t ON t.id=h.entity_id
 LEFT JOIN catalog_projection_subject_state s ON s.subject_kind='track' AND s.subject_id=t.id
 ORDER BY h.match_rank,COALESCE(s.search_title,lower(t.title)) COLLATE "C",t.id`, plan.args...)
}
