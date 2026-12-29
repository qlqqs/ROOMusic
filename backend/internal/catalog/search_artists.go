package catalog

import (
	"context"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

func (s *Store) searchArtists(ctx context.Context, library *artistLibrary, query string, page, size int, count bool) ([]SearchArtistItem, SearchPagination, error) {
	return s.searchArtistsOffset(ctx, library, query, page, size, (page-1)*size, count)
}

// searchArtistsOffset 的匹配与可见性在本快照里判断，library 只提供计数。
func (s *Store) searchArtistsOffset(ctx context.Context, library *artistLibrary, query string, page, size, offset int, count bool) ([]SearchArtistItem, SearchPagination, error) {
	items := []SearchArtistItem{}
	pagination := SearchPagination{Page: page, PageSize: size, TotalRelation: "eq"}
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, pagination, err
	}
	key := textnorm.SearchText(query)
	if key == "" {
		return items, pagination, nil
	}
	args := append(searchKeyArgs(key), punctuationQueryArgs(key)...)
	variants := args[3].([]string)
	var textTrigram, looseTrigram, compactTrigram bool
	if err := s.database.QueryRowContext(ctx, `SELECT $1::text ~ '[[:alnum:]]{3}',$2::text ~ '[[:alnum:]]{3}',$3::text ~ '[[:alnum:]]{3}'`, key, variants[0], variants[1]).Scan(&textTrigram, &looseTrigram, &compactTrigram); err != nil {
		return nil, pagination, err
	}
	branches := artistSearchBranches(key, variants, [3]bool{textTrigram, looseTrigram, compactTrigram})
	predicate, rankSQL := artistNamePredicate(branches), searchBranchesRank(branches)
	// 每个艺人先按自身名字判断，再有界计数；不把命中的名字数量当成艺人数。
	if count {
		var total int64
		err := s.database.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT a.id FROM artists a
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE o.redirect_artist_id IS NULL AND `+artistVisiblePredicate+`
 AND $1::text<>'' AND EXISTS (SELECT 1 FROM artist_search_names n WHERE n.artist_id=a.id AND `+predicate+`) LIMIT 1001) counted`, args...).Scan(&total)
		if err != nil {
			return nil, pagination, err
		}
		pagination.Total, pagination.TotalRelation = boundedSearchTotal(total)
	}
	// 先用名字索引选出候选，再检查艺人是否可见，避免稀疏查询为全库艺人逐个查名字。
	rows, err := s.database.QueryContext(ctx, `WITH matching_names AS MATERIALIZED (
 SELECT n.artist_id,n.original_value,n.name_id,n.id,`+rankSQL+` AS rank
 FROM artist_search_names n WHERE `+predicate+`
 ), matches AS (
 SELECT DISTINCT ON(n.artist_id) n.artist_id,n.original_value,n.name_id,n.rank
 FROM matching_names n JOIN artists a ON a.id=n.artist_id LEFT JOIN artist_overrides o ON o.artist_id=a.id
 WHERE o.redirect_artist_id IS NULL AND `+artistVisiblePredicate+`
 ORDER BY n.artist_id,rank,(n.name_id IS NULL) DESC,n.original_value COLLATE "C",n.id
 ) SELECT m.artist_id::text,m.original_value,m.rank,m.original_value=p.effective_display_name
 FROM matches m JOIN artist_profiles p ON p.artist_id=m.artist_id
 ORDER BY m.rank,p.sort_key COLLATE "C",m.artist_id LIMIT $7 OFFSET $8`, append(args, size+1, offset)...)
	if err != nil {
		return nil, pagination, err
	}
	ids := []string{}
	matches := []SearchMatch{}
	for rows.Next() {
		if len(ids) == size {
			pagination.HasMore = true
			break
		}
		var id, original string
		var rank int
		var primary bool
		if err := rows.Scan(&id, &original, &rank, &primary); err != nil {
			rows.Close()
			return nil, pagination, err
		}
		if rank < 0 || rank > 5 || len(original) > 4096 {
			rows.Close()
			return nil, pagination, fmt.Errorf("%w: invalid artist search match", ErrQuery)
		}
		match := SearchMatch{Kind: [...]string{"exact", "prefix", "contains"}[rank/2], Field: "artist_name", Original: original, ArtistID: &id}
		if !primary {
			match.Field = "artist_alias"
			match.Alias = &original
		}
		ids = append(ids, id)
		matches = append(matches, match)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, pagination, err
	}
	summaries, err := s.countedArtistSummaries(ctx, ids, library)
	if err != nil {
		return nil, pagination, err
	}
	for i, id := range ids {
		artist, ok := summaries[id]
		if !ok {
			return nil, pagination, fmt.Errorf("%w: artist search summary unavailable", ErrQuery)
		}
		items = append(items, SearchArtistItem{Artist: artist, Match: matches[i]})
	}
	return items, pagination, nil
}
