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
	// exactTotal 要求带筛选词时也给出精确总数，只供播放队列判断是否截断。
	exactTotal bool
}

// LibraryTrackPage 是一页歌曲和分页；带筛选词时总数有界。
type LibraryTrackPage struct {
	Items []TrackSummary
	SearchPagination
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
		Query: params.Query, Sort: params.Sort, Page: 1, PageSize: trackQueueLimit, exactTotal: true,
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
	result := LibraryTrackPage{Items: []TrackSummary{}, SearchPagination: ExactPagination(params.Page, params.PageSize, 0)}
	bounded := params.Query != "" && !params.exactTotal
	var total int64
	var plan searchPlan
	var err error
	if params.total != nil {
		total = *params.total
	} else if params.Query == "" {
		err = s.database.QueryRowContext(ctx, `SELECT count(*) FROM tracks WHERE source_status='present'`).Scan(&total)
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
		total, err = s.countSearch(ctx, plan, bounded)
	}
	if err != nil {
		return result, err
	}
	result.SearchPagination = ExactPagination(params.Page, params.PageSize, total)
	page := BrowsePage{Limit: params.PageSize, Offset: (params.Page - 1) * params.PageSize}
	if bounded {
		// 总数只是下界时不能据它判断还有没有下一页，多取一行得出。
		result.Total, result.TotalRelation = boundedSearchTotal(total)
		page.Limit++
	}
	if result.TotalRelation == "eq" && int64(page.Offset) >= total {
		return result, nil
	}
	ids, err := s.libraryTrackIDs(ctx, plan, params.Sort, page, seed)
	if err != nil {
		return result, err
	}
	if bounded {
		result.HasMore = len(ids) > params.PageSize
		ids = ids[:min(len(ids), params.PageSize)]
	}
	result.Items, err = s.completeTrackSummaries(ctx, ids, true)
	return result, err
}

func (s *Store) libraryTrackIDs(ctx context.Context, plan searchPlan, sort string, page BrowsePage, seed *string) ([]string, error) {
	filtered := plan.kind != ""
	if seed != nil {
		args := append(append([]any{}, plan.args...), *seed)
		query := `SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'`
		if filtered {
			query = plan.withArtistAliases(plan.matchingSourcesSQL(false)) + ` SELECT t.id::text FROM matching_tracks t`
		}
		return s.pagedTrackIDs(ctx, page, query+` ORDER BY `+randomTrackOrder(len(args)), args...)
	}
	if sort != LibraryTrackSortAddedAtDesc && sort != LibraryTrackSortArtist {
		if !filtered {
			return s.trackIDsByTitle(ctx, page)
		}
		return s.libraryRankedTrackIDs(ctx, plan, page)
	}
	order := `u.added DESC,u.release_id,u.medium,u.track,u.id`
	if sort == LibraryTrackSortArtist {
		order = `u.artist,u.album,u.release_id,u.medium,u.track,u.id`
	}
	window := pageWindowSQL(fmt.Sprintf("$%d", len(plan.args)+1), fmt.Sprintf("$%d", len(plan.args)+2))
	prefix, source := "", orderedTracksSQL(sort, "", window)
	if filtered {
		// 命中少时只给命中的曲目算排序键；命中多时沿排序索引逐首做完整匹配，凑满就停。旧搜索没有可逐首匹配的索引，只走前一路。
		// 密集时 matching_tracks 为空，稀疏时后一路整段不执行。
		normalized := plan.mode == "normalized"
		prefix, source = plan.withArtistAliases(plan.matchingSourcesSQL(normalized)), matchedTracksSQL(sort)
		if normalized {
			// 排序仍使用曲目本身的署名，只在匹配条件里展开艺人别名。
			filter := ` AND (SELECT n FROM count_probe)>` + rawHitProbeLimitSQL + ` AND ` +
				plan.aliasedValues(plan.normalizedEntityMatchSQL("t.id", "m.release_id", plan.matchPredicate))
			source += ` UNION ALL ` + orderedTracksSQL(sort, filter, window)
		}
	}
	return s.pagedTrackIDs(ctx, page, prefix+` SELECT u.id::text FROM (`+source+`) u ORDER BY `+order, plan.args...)
}

const trackArtistText = `(SELECT lower(et.artist) FROM track_effective et WHERE et.id=t.id)`

// matchedTracksSQL 给 matching_tracks 里的曲目算出排序键，与 orderedTracksSQL 各列含义相同。
// OFFSET 0 让这一步按读出全部命中来规划；否则规划器会为凑满一页改走排序索引，并对每行重扫命中集合。
func matchedTracksSQL(sort string) string {
	if sort == LibraryTrackSortAddedAtDesc {
		return `(SELECT t.id,COALESCE(t.source_created_at,r.created_at) AS added,m.release_id,m.position AS medium,COALESCE(t.sort_position,t.position) AS track
  FROM matching_tracks matched JOIN tracks t ON t.id=matched.id JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id OFFSET 0)`
	}
	return `(SELECT t.id,COALESCE((SELECT a.normalized_value FROM catalog_search_values a WHERE a.track_id=t.id AND a.field='track_artist' AND a.position=1),
  ` + trackArtistText + `) COLLATE "C" AS artist,` + releaseTitleOrder + ` AS album,m.release_id,m.position AS medium,COALESCE(t.sort_position,t.position) AS track
  FROM matching_tracks matched JOIN tracks t ON t.id=matched.id JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins + ` OFFSET 0)`
}

// orderedTracksSQL 沿排序索引取前 window 首符合 filter 的在场曲目。排序键跨表，整库连接再排序代价太高，
// 所以拆成两路：每路按自己的索引顺序只取前 window 行，由调用方合并后再排序取页。
func orderedTracksSQL(sort, filter, window string) string {
	if sort == LibraryTrackSortAddedAtDesc {
		// 文件建立时间与缺值时退回的发行 created_at 各成一路，走 tracks_present_created_idx 与 releases_created_idx。
		return `(SELECT t.id,t.source_created_at AS added,m.release_id,m.position AS medium,COALESCE(t.sort_position,t.position) AS track
  FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present' AND t.source_created_at IS NOT NULL` + filter + `
  ORDER BY 2 DESC,3,4,5,1 LIMIT ` + window + `)
 UNION ALL
 (SELECT t.id,r.created_at,m.release_id,m.position,COALESCE(t.sort_position,t.position)
  FROM releases r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id WHERE t.source_status='present' AND t.source_created_at IS NULL` + filter + `
  ORDER BY 2 DESC,3,4,5,1 LIMIT ` + window + `)`
	}
	// 有艺人投影的一路按 catalog_search_track_artist_order_idx 取，缺投影的退回有效艺人文本。
	// 多人署名按原顺序分别投影，只取首位，避免一首曲目出现多行。按前 128 字再按全文排序，与按全文排序等价（C 排序规则）。
	return `(SELECT t.id,a.normalized_value COLLATE "C" AS artist,` + releaseTitleOrder + ` AS album,m.release_id,m.position AS medium,COALESCE(t.sort_position,t.position) AS track
  FROM catalog_search_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins + `
  WHERE a.field='track_artist' AND a.position=1 AND t.source_status='present'` + filter + `
  ORDER BY left(a.normalized_value,128) COLLATE "C",2,3,4,5,6,1 LIMIT ` + window + `)
 UNION ALL
 (SELECT t.id,` + trackArtistText + ` COLLATE "C",` + releaseTitleOrder + `,m.release_id,m.position,COALESCE(t.sort_position,t.position)
  FROM tracks t JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins + `
  WHERE t.source_status='present' AND NOT EXISTS(SELECT FROM catalog_search_values a WHERE a.track_id=t.id AND a.field='track_artist' AND a.position=1)` + filter + `
  ORDER BY 2,3,4,5,6,1 LIMIT ` + window + `)`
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
