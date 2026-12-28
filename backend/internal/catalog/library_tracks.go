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
	// total 是不带筛选词时在打开快照之前从缓存取得的总数；为空时在快照内现算。
	total *int64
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
// 不带筛选词时总数取自缓存，写入期间可能落后；播放队列按总数判断是否截断，仍在快照内现算。
func (s *Store) ListLibraryTracks(ctx context.Context, params LibraryTrackParams) (LibraryTrackPage, error) {
	if params.Query == "" {
		total, err := s.PresentTrackCount(ctx)
		if err != nil {
			return LibraryTrackPage{}, err
		}
		params.total = &total
	}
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
	if params.total != nil {
		result.Total = *params.total
	} else if params.Query == "" {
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
	if seed == nil && sort != LibraryTrackSortAddedAtDesc && sort != LibraryTrackSortArtist {
		if plan.kind == "" {
			return s.trackIDsByTitle(ctx, page)
		}
		return s.libraryRankedTrackIDs(ctx, plan, page)
	}
	var prefix, filter string
	args := plan.args
	if plan.kind != "" {
		// 只在命中集合中展开艺人别名，排序仍使用曲目本身的署名。
		prefix = plan.withArtistAliases("WITH " + plan.hits + `, hit_subjects AS MATERIALIZED (
 SELECT release_id,track_id FROM hits)`)
		filter = " AND " + trackHitPredicate
	}
	if seed != nil {
		args = append(args, *seed)
		return s.pagedTrackIDs(ctx, page, prefix+` SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE t.source_status='present'`+filter+` ORDER BY `+randomTrackOrder(len(args)), args...)
	}
	// 排序键跨表时整库连接再排序。拆成两路：每路按自己的索引顺序只取前 offset+limit 行，合并后再排序取页。
	limit := fmt.Sprintf("$%d::bigint+$%d::bigint", len(args)+1, len(args)+2)
	var query string
	if sort == LibraryTrackSortAddedAtDesc {
		// 文件建立时间与缺值时退回的发行 created_at 各成一路，走 tracks_present_created_idx 与 releases_created_idx。
		query = `SELECT u.id::text FROM (
 (SELECT t.id,t.source_created_at AS added,m.release_id,m.position AS medium,COALESCE(t.sort_position,t.position) AS track
  FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present' AND t.source_created_at IS NOT NULL` + filter + `
  ORDER BY 2 DESC,3,4,5,1 LIMIT ` + limit + `)
 UNION ALL
 (SELECT t.id,r.created_at,m.release_id,m.position,COALESCE(t.sort_position,t.position)
  FROM releases r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id WHERE t.source_status='present' AND t.source_created_at IS NULL` + filter + `
  ORDER BY 2 DESC,3,4,5,1 LIMIT ` + limit + `)
) u ORDER BY u.added DESC,u.release_id,u.medium,u.track,u.id`
	} else {
		// 有艺人投影的一路按 catalog_search_track_artist_order_idx 取，缺投影的退回有效艺人文本。
		// 多人署名按原顺序分别投影，只取首位，避免一首曲目出现多行。按前 128 字再按全文排序，与按全文排序等价（C 排序规则）。
		query = `SELECT u.id::text FROM (
 (SELECT t.id,a.normalized_value COLLATE "C" AS artist,` + releaseTitleOrder + ` AS album,m.release_id,m.position AS medium,COALESCE(t.sort_position,t.position) AS track
  FROM catalog_search_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins + `
  WHERE a.field='track_artist' AND a.position=1 AND t.source_status='present'` + filter + `
  ORDER BY left(a.normalized_value,128) COLLATE "C",2,3,4,5,6,1 LIMIT ` + limit + `)
 UNION ALL
 (SELECT t.id,(SELECT lower(et.artist) FROM track_effective et WHERE et.id=t.id) COLLATE "C",` + releaseTitleOrder + `,m.release_id,m.position,COALESCE(t.sort_position,t.position)
  FROM tracks t JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins + `
  WHERE t.source_status='present' AND NOT EXISTS(SELECT FROM catalog_search_values a WHERE a.track_id=t.id AND a.field='track_artist' AND a.position=1)` + filter + `
  ORDER BY 2,3,4,5,6,1 LIMIT ` + limit + `)
) u ORDER BY u.artist,u.album,u.release_id,u.medium,u.track,u.id`
	}
	return s.pagedTrackIDs(ctx, page, prefix+query, args...)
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
