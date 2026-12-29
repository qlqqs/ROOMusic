package catalog

import (
	"context"
	"errors"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

type BrowseSearchParams struct {
	Query                  string
	Artists, Albums, Songs BrowsePage
}
type BrowseSearchResult struct {
	Artists []BrowseArtist
	Albums  []BrowseAlbum
	Songs   []BrowseTrack
}

// BrowseSearch 的三栏各自按绝对偏移分页，不查询总数；同步空查询也覆盖没有搜索投影的曲库。
func (s *Store) BrowseSearch(ctx context.Context, p BrowseSearchParams) (BrowseSearchResult, error) {
	var artists *artistLibrary
	var albumIDs, songIDs []string
	if p.Artists.Limit > 0 {
		var err error
		if p.Query != "" {
			artists, err = s.artistCounts(ctx)
		} else {
			artists, _, err = s.artistLibrary(ctx)
		}
		// 艺人整理期间不返回艺人栏，专辑和歌曲照常。
		if err != nil && !errors.Is(err, ErrArtistCatalogPreparing) {
			return BrowseSearchResult{}, err
		}
	}
	if p.Query == "" {
		var err error
		if p.Albums.Limit > 0 {
			if albumIDs, err = s.browseAlbumIDs(ctx, BrowseAlbumParams{BrowsePage: p.Albums}); err != nil {
				return BrowseSearchResult{}, err
			}
		}
		if p.Songs.Limit > 0 {
			if songIDs, err = s.syncSongIDs(ctx, p.Songs); err != nil {
				return BrowseSearchResult{}, err
			}
		}
	}
	return searchSnapshot(ctx, s, func(snapshot *Store, state CatalogState, generation int64) (BrowseSearchResult, error) {
		var r BrowseSearchResult
		var err error
		if artists != nil && state.ArtistsState == "ready" {
			if p.Query == "" {
				r.Artists, err = snapshot.browseArtistPage(ctx, artists, "", p.Artists)
			} else {
				var hits []SearchArtistItem
				hits, _, err = snapshot.searchArtistsOffset(ctx, artists, p.Query, 1, p.Artists.Limit, p.Artists.Offset, false)
				if err == nil {
					summaries := make([]ArtistSummary, len(hits))
					for i, h := range hits {
						summaries[i] = h.Artist
					}
					r.Artists, err = snapshot.browseArtistFields(ctx, summaries)
				}
			}
			if err != nil {
				return r, err
			}
		}
		if p.Albums.Limit > 0 {
			ids := albumIDs
			if p.Query != "" {
				ids, err = snapshot.browseSearchIDs(ctx, p.Query, "albums", p.Albums, state, generation)
			}
			if err != nil {
				return r, err
			}
			r.Albums, err = snapshot.browseAlbums(ctx, ids)
			if err != nil {
				return r, err
			}
		}
		if p.Songs.Limit > 0 {
			ids := songIDs
			if p.Query != "" {
				ids, err = snapshot.browseSearchIDs(ctx, p.Query, "tracks", p.Songs, state, generation)
			}
			if err != nil {
				return r, err
			}
			r.Songs, err = snapshot.browseTracks(ctx, ids)
		}
		return r, err
	})
}

// browseSearchIDs 取专辑栏或歌曲栏的一页 ID，只认各组当前可见代表版本本身的命中，等级相同时按标题与 ID 排。
func (s *Store) browseSearchIDs(ctx context.Context, query, kind string, page BrowsePage, state CatalogState, generation int64) ([]string, error) {
	plan := newSearchPlan(query, kind, state.SearchMode, generation)
	if plan.empty {
		return nil, nil
	}
	plan.artistAliases = state.ArtistsState == "ready"
	plan, err := s.prepareSearchPlan(ctx, plan)
	if err != nil {
		return nil, err
	}
	if plan.mode == "normalized" {
		plan.representativeOnly = true
		return s.normalizedPageIDs(ctx, plan, page)
	}
	// 搜索投影重建期间才走到这里，匹配本来就要扫描全表。
	// 同一首曲目可以同时命中名字和艺人。先取各来源的最佳等级，再按命中组选择可见的默认版本。
	querySQL := "WITH " + plan.hits + `, subjects AS MATERIALIZED (
 SELECT release_id,track_id,min(match_rank) AS match_rank FROM hits GROUP BY release_id,track_id
 ), matches AS MATERIALIZED (
 SELECT h.release_id,h.track_id,h.match_rank FROM subjects h WHERE h.release_id IS NOT NULL
 UNION ALL
 SELECT m.release_id,t.id,h.match_rank FROM subjects h JOIN tracks t ON t.id=h.track_id
 JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'
 ), matched_groups AS (
 SELECT DISTINCT r.group_id FROM matches h JOIN releases r ON r.id=h.release_id
 ), representatives AS MATERIALIZED (
 SELECT representative.* FROM matched_groups g CROSS JOIN LATERAL (
 SELECT releases.group_id,releases.id,releases.title FROM ` + releasesql.ReleaseSource + `
 WHERE releases.group_id=g.group_id AND ` + searchReleaseVisiblePredicate + `
 ORDER BY ` + releasesql.ReleaseGroupMemberOrder + ` LIMIT 1
 ) representative
 ), representative_hits AS (
 SELECT r.group_id,r.id,r.title,h.track_id,h.match_rank FROM representatives r JOIN matches h ON h.release_id=r.id
 )`
	pageSQL := ` SELECT group_id::text FROM representative_hits
 GROUP BY group_id,title ORDER BY min(match_rank),lower(title) COLLATE "C",group_id`
	if kind == "tracks" {
		pageSQL = `, song_hits AS (
 SELECT track_id,match_rank FROM representative_hits WHERE track_id IS NOT NULL
 UNION ALL
 SELECT t.id,h.match_rank FROM representative_hits h JOIN media m ON m.release_id=h.id
 JOIN tracks t ON t.medium_id=m.id WHERE h.track_id IS NULL AND t.source_status='present'
 ), songs AS (
 SELECT track_id,min(match_rank) AS match_rank FROM song_hits GROUP BY track_id
 ) SELECT s.track_id::text FROM songs s JOIN track_effective t ON t.id=s.track_id
 ORDER BY s.match_rank,lower(t.title) COLLATE "C",s.track_id`
	}
	querySQL += pageSQL + fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(plan.args)+1, len(plan.args)+2)
	return s.artistIDs(ctx, querySQL, append(plan.args, page.Limit, page.Offset)...)
}

// syncSongIDs 从缓存的同步顺序里取一页。同一代次内各页前后一致，换代后接着翻的页可能与之前的重叠或遗漏，由客户端下次同步补齐。
func (s *Store) syncSongIDs(ctx context.Context, page BrowsePage) ([]string, error) {
	library, err := s.browseLibrary(ctx)
	if err != nil {
		return nil, err
	}
	s.browse.syncUsed.Store(true)
	order, _, err := library.syncOrder.Get(ctx, s.browse.lifecycle, 0, func(ctx context.Context) ([]int32, int64, error) {
		order, err := browseRead(ctx, s, func(snapshot *Store) ([]int32, error) { return snapshot.readSyncOrder(ctx, library) })
		return order, 0, err
	})
	if err != nil {
		return nil, err
	}
	positions := pageOf(order, page)
	ids := make([]string, len(positions))
	for i, at := range positions {
		ids[i] = library.tracks[at].String()
	}
	return ids, nil
}

// 按标题索引取有投影的曲目，末页不足时再接上未投影的曲目。
func (s *Store) trackIDsByTitle(ctx context.Context, page BrowsePage) ([]string, error) {
	const visible = ` WHERE s.subject_kind='track' AND EXISTS(
 SELECT FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=s.subject_id
 AND t.source_status='present' OFFSET 0)`
	ids, err := s.pagedTrackIDs(ctx, page, `SELECT s.subject_id::text FROM catalog_projection_subject_state s`+visible+`
 ORDER BY left(s.search_title,128) COLLATE "C",s.search_title COLLATE "C",s.subject_id`)
	if err != nil || len(ids) == page.Limit {
		return ids, err
	}
	offset := 0
	if len(ids) == 0 && page.Offset > 0 {
		var count int
		if err := s.database.QueryRowContext(ctx, `SELECT count(*) FROM catalog_projection_subject_state s`+visible).Scan(&count); err != nil {
			return nil, err
		}
		offset = page.Offset - count
	}
	rest, err := s.pagedTrackIDs(ctx, BrowsePage{Limit: page.Limit - len(ids), Offset: offset}, `SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE t.source_status='present'
 AND NOT EXISTS (SELECT FROM catalog_projection_subject_state s WHERE s.subject_kind='track' AND s.subject_id=t.id)
 ORDER BY t.id`)
	return append(ids, rest...), err
}

func (s *Store) pagedTrackIDs(ctx context.Context, page BrowsePage, query string, args ...any) ([]string, error) {
	query += fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	return s.artistIDs(ctx, query, append(args, page.Limit, page.Offset)...)
}
