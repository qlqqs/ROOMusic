package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/libraryfilter"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

type FilteredAlbum struct {
	ReleaseGroupSummary
	MatchedReleaseID string          `json:"matched_release_id"`
	Matched          json.RawMessage `json:"matched"`
}

type FilteredTrack struct {
	TrackSummary
	Matched json.RawMessage `json:"matched"`
}

type FilteredAlbumPage struct {
	Items []FilteredAlbum
	Total int64
}

type filterHit struct {
	id, releaseID string
	matched       json.RawMessage
}

type filterHits struct {
	rows  []filterHit
	ids   []string
	total int64
}

func (s *Store) FilterReleaseGroups(ctx context.Context, p ListParams, where json.RawMessage, admin bool) (FilteredAlbumPage, error) {
	params := SearchParams{Query: p.Search, Type: "albums", Page: p.Page, PageSize: p.PageSize}
	return readLibraryFilter(ctx, s, params, where, admin, p.AttentionRequired, func(snapshot *Store, h filterHits) (FilteredAlbumPage, error) {
		items, err := snapshot.filteredAlbums(ctx, h)
		return FilteredAlbumPage{Items: items, Total: h.total}, err
	})
}

func (s *Store) SearchFiltered(ctx context.Context, p SearchParams, where json.RawMessage, admin bool) (SearchResult, error) {
	return readLibraryFilter(ctx, s, p, where, admin, false, func(snapshot *Store, h filterHits) (SearchResult, error) {
		state, _, err := snapshot.searchState(ctx)
		if err != nil {
			return SearchResult{}, err
		}
		result := SearchResult{Query: p.Query, Type: p.Type, CatalogState: state, Pagination: SearchPagination{
			Page: p.Page, PageSize: p.PageSize, Total: h.total, TotalRelation: "eq", HasMore: int64(p.Page*p.PageSize) < h.total,
		}}
		if p.Type == "albums" {
			items, err := snapshot.filteredAlbums(ctx, h)
			if err != nil {
				return SearchResult{}, err
			}
			type album struct {
				Group            ReleaseGroupSummary `json:"group"`
				MatchedReleaseID string              `json:"matched_release_id"`
				Matched          json.RawMessage     `json:"matched"`
			}
			out := make([]album, 0, len(items))
			for _, item := range items {
				out = append(out, album{item.ReleaseGroupSummary, item.MatchedReleaseID, item.Matched})
			}
			result.Items = out
		} else {
			summaries, err := snapshot.LoadTrackSummaries(ctx, h.ids)
			if err != nil {
				return SearchResult{}, err
			}
			items := make([]FilteredTrack, 0, len(h.rows))
			for _, hit := range h.rows {
				summary, ok := summaries[hit.id]
				if !ok {
					return SearchResult{}, fmt.Errorf("%w: missing filtered track summary", ErrQuery)
				}
				items = append(items, FilteredTrack{summary, hit.matched})
			}
			result.Items = items
		}
		return result, nil
	})
}

func (s *Store) filteredAlbums(ctx context.Context, h filterHits) ([]FilteredAlbum, error) {
	items := make([]FilteredAlbum, 0, len(h.rows))
	if len(h.rows) == 0 {
		return items, nil
	}
	summaries, err := s.loadScanAddedGroupSummaries(ctx, h.ids)
	if err != nil {
		return nil, err
	}
	for _, hit := range h.rows {
		summary, ok := summaries[hit.id]
		if !ok {
			return nil, fmt.Errorf("%w: missing filtered album summary", ErrQuery)
		}
		items = append(items, FilteredAlbum{summary, hit.releaseID, hit.matched})
	}
	return items, nil
}

func readLibraryFilter[T any](ctx context.Context, s *Store, p SearchParams, raw json.RawMessage, admin, attention bool, read func(*Store, filterHits) (T, error)) (T, error) {
	var zero T
	if p.Type != "tracks" && p.Type != "albums" {
		return zero, libraryfilter.Invalid("where 仅适用于 albums 和 tracks，artists 不支持 where")
	}
	if p.Page < 1 || p.Page > 1000000 || p.PageSize < 1 || p.PageSize > 50 {
		return zero, libraryfilter.Invalid("分页范围无效")
	}
	plan, err := libraryfilter.Compile(raw, p.Type == "tracks", admin)
	if err != nil {
		return zero, err
	}
	run := func(tx *sql.Tx) (T, error) {
		if _, err := tx.ExecContext(ctx, "SET LOCAL statement_timeout = '8s'"); err != nil {
			return zero, err
		}
		for _, pattern := range plan.Patterns {
			var match bool
			if err := tx.QueryRowContext(ctx, "SELECT '' ~ $1", pattern.Value).Scan(&match); err != nil {
				var pg *pgconn.PgError
				if errors.As(err, &pg) && pg.Code == "2201B" {
					return zero, libraryfilter.Invalid(pattern.Field + " 正则无效：" + pg.Message)
				}
				return zero, err
			}
		}
		query := libraryFilterSQL(&plan, p, attention)
		h, err := readFilterHits(ctx, tx, query, plan.Args)
		if err != nil {
			return zero, err
		}
		return read(NewStore(tx), h)
	}
	var result T
	switch db := s.database.(type) {
	case ReadTransactionBeginner:
		result, err = readWithLocalJITOff(ctx, db, run)
	case *sql.Tx:
		result, err = run(db)
	default:
		return zero, fmt.Errorf("%w: library filter requires a transaction", ErrQuery)
	}
	var pg *pgconn.PgError
	if ctx.Err() == nil && errors.As(err, &pg) && pg.Code == "57014" {
		return zero, libraryfilter.Invalid("条件命中范围太大或太慢，加条件缩小范围")
	}
	return result, err
}

func readFilterHits(ctx context.Context, tx *sql.Tx, query string, args []any) (filterHits, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return filterHits{}, err
	}
	defer rows.Close()
	var h filterHits
	for rows.Next() {
		var id, release sql.NullString
		var matched []byte
		if err := rows.Scan(&h.total, &id, &release, &matched); err != nil {
			return filterHits{}, err
		}
		if id.Valid {
			h.rows = append(h.rows, filterHit{id.String, release.String, matched})
			h.ids = append(h.ids, id.String)
		}
	}
	return h, rows.Err()
}

func libraryFilterSQL(plan *libraryfilter.Plan, p SearchParams, attention bool) string {
	var keyword string
	if p.Query != "" {
		keyword = plan.Bind(escapeLikePattern(p.Query)) + "::text"
	}
	var hits, order string
	if p.Type == "tracks" {
		hits, order = trackFilterHits(plan, keyword), "album_sort,disc,track_number,id"
	} else {
		hits, order = albumFilterHits(plan, keyword, attention), "album_sort,artist_sort,representative_id"
	}
	return hits + ", page AS (SELECT * FROM ordered ORDER BY " + order +
		" LIMIT " + plan.Bind(p.PageSize) + " OFFSET " + plan.Bind((p.Page-1)*p.PageSize) + `)
 SELECT n.total,page.id::text,page.release_id::text,page.matched
 FROM (SELECT count(*) AS total FROM hits) n LEFT JOIN page ON true ORDER BY ` + order
}

func trackFilterHits(plan *libraryfilter.Plan, keyword string) string {
	predicate := "t.source_status='present'"
	if keyword != "" {
		like := " ILIKE '%' || " + keyword + " || '%' ESCAPE '~'"
		predicate += " AND (" + libraryfilter.TrackTitle + like + " OR " + libraryfilter.TrackArtist + like + ")"
	}
	return `WITH candidates AS (
 SELECT t.id,releases.id AS release_id,` + plan.Columns + `,catalog_list_sort_key(` + libraryfilter.AlbumTitle + `) COLLATE "C" AS album_sort,
 ` + libraryfilter.TrackDisc + " AS disc," + libraryfilter.TrackNumber + ` AS track_number
 FROM tracks t JOIN media m ON m.id=t.medium_id JOIN releases ON releases.id=m.release_id WHERE ` + predicate + `
), hits AS MATERIALIZED (
 SELECT id,release_id,` + plan.Values + ` AS matched,album_sort,disc,track_number FROM candidates WHERE ` + plan.Predicate + `
), ordered AS (SELECT * FROM hits)`
}

func albumFilterHits(plan *libraryfilter.Plan, keyword string, attention bool) string {
	predicate := releasesql.ReleaseVisiblePredicate
	if keyword != "" {
		predicate += " AND " + releaseKeywordPredicate(keyword, libraryfilter.ReleaseTitle, libraryfilter.ReleaseArtist, libraryfilter.AlbumArtist, "tracks", libraryfilter.TrackTitle)
	}
	// 关注状态属于专辑组，其他条件在同一个可见版本上求值。
	match := plan.Predicate
	if attention {
		match += ` AND EXISTS(SELECT FROM releases JOIN catalog_attention_reviews a ON a.release_id=releases.id
 WHERE releases.group_id=candidates.id AND NOT a.reviewed AND ` + releasesql.ReleaseVisiblePredicate + ")"
	}
	return `WITH candidates AS (
 SELECT releases.group_id AS id,releases.id AS release_id,` + plan.Columns + " FROM releases WHERE " + predicate + `
), hits AS MATERIALIZED (
 SELECT DISTINCT ON (id) id,release_id,` + plan.Values + ` AS matched FROM candidates WHERE ` + match + ` ORDER BY id,release_id
), ordered AS (
 SELECT hits.*,catalog_list_sort_key(rep.title) COLLATE "C" AS album_sort,
 catalog_list_sort_key(rep.artist) COLLATE "C" AS artist_sort,rep.id AS representative_id
 FROM hits ` + filteredRepresentativeJoin + ")"
}

// 代表版本可与命中版本不同。只对命中的组取排序字段，完整摘要等翻页后批量读。
var filteredRepresentativeJoin = `CROSS JOIN LATERAL (SELECT releases.* FROM (
 SELECT releases.id,releases.group_id,releases.created_at,` + libraryfilter.ReleaseYear + ` AS year,` + libraryfilter.ReleaseTitle + ` AS title,` + libraryfilter.ReleaseArtist + ` AS artist
 FROM releases WHERE releases.group_id=hits.id AND ` + releasesql.ReleaseVisiblePredicate + `
) releases ORDER BY ` + releasesql.ReleaseGroupMemberOrder + ` LIMIT 1) rep`
