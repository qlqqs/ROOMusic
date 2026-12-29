package catalog

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// 本文件原样保存改用艺人缓存之前的读取写法，只作对照：每次读取都对全部艺人重算可见性与计数。

// selectedArtistsCTE 是改用艺人缓存之前的列表选择语句，用作对照：$1 名字筛选（已转义的规范键）、$2 首字母、$3 角色。
func selectedArtistsCTE() string {
	return `WITH selected AS (
 SELECT a.id,p.list_sort_key AS sort_key,p.initial_group FROM artists a JOIN artist_profiles p ON p.artist_id=a.id
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE o.redirect_artist_id IS NULL AND ` + artistVisiblePredicate + `
 AND ($1='' OR p.sort_key LIKE '%'||$1||'%' ESCAPE '~' OR EXISTS (SELECT 1 FROM artist_search_names n WHERE n.artist_id=a.id AND n.normalized_value LIKE '%'||$1||'%' ESCAPE '~'))
 AND ($2='' OR p.initial_group=$2) AND ($3='' OR EXISTS (SELECT 1 FROM artist_effective_credits e WHERE e.artist_id=a.id AND (e.role=$3 OR ($3='album_artist' AND e.role='release_artist' AND e.release_id IS NOT NULL)) AND (
 EXISTS(SELECT 1 FROM tracks t WHERE t.id=e.track_id AND t.source_status='present') OR EXISTS(SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=e.release_id AND t.source_status='present')))))`
}

var legacyArtistSummarySQL = `WITH page AS (
 SELECT a.id,COALESCE(o.redirect_artist_id,a.id) AS canonical_id FROM artists a
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE a.id=ANY($1::uuid[])
), ` + ArtistMediaFamilyForIDsCTE("SELECT canonical_id FROM page") + `, ` + legacyArtistCountsCTE("SELECT unnest($1::uuid[])") + ` SELECT a.id::text,p.effective_display_name,p.initial_group,COALESCE(c.albums,0),COALESCE(c.tracks,0),
 to_json(ARRAY(SELECT role FROM (VALUES ('release_artist'),('album_artist'),('track_artist'),('lyricist'),('composer'),('arranger'),('conductor'),('performer'),('producer')) roles(role)
 WHERE EXISTS (SELECT 1 FROM artist_effective_credits e WHERE e.artist_id=a.id AND e.role=roles.role AND (
 EXISTS (SELECT 1 FROM tracks t WHERE t.id=e.track_id AND t.source_status='present') OR
 EXISTS (SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=e.release_id AND t.source_status='present')))
 ORDER BY ` + artistRoleOrder + `)),
 (SELECT m.storage_key FROM artist_media_family f JOIN (` + ArtistImageRowsSQL + `) m ON m.artist_id=f.artist_id
  WHERE f.canonical_id=a.canonical_id ORDER BY ` + ArtistMediaDisplayOrder + ` LIMIT 1)
 FROM page a JOIN artist_profiles p ON p.artist_id=a.id LEFT JOIN counts c ON c.artist_id=a.id`

// legacyArtistCountsCTE 物化全部（艺人、曲目）对再去重。
func legacyArtistCountsCTE(selected string) string {
	return `summary_release_subjects AS MATERIALIZED (
 SELECT DISTINCT artist_id,release_id FROM artist_effective_credits
 WHERE artist_id IN (` + selected + `) AND release_id IS NOT NULL
), summary_track_subjects AS MATERIALIZED (
 SELECT DISTINCT artist_id,track_id FROM artist_effective_credits
 WHERE artist_id IN (` + selected + `) AND track_id IS NOT NULL
), summary_tracks AS MATERIALIZED (
 SELECT e.artist_id,t.id AS track_id,m.release_id FROM summary_track_subjects e
 JOIN tracks t ON t.id=e.track_id JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'
 UNION
 SELECT e.artist_id,t.id,m.release_id FROM summary_release_subjects e
 JOIN media m ON m.release_id=e.release_id JOIN tracks t ON t.medium_id=m.id WHERE t.source_status='present'
), counts AS (
 SELECT s.artist_id,count(DISTINCT r.group_id) AS albums,count(*) AS tracks
 FROM summary_tracks s JOIN releases r ON r.id=s.release_id GROUP BY s.artist_id
)`
}

func (s *Store) legacyArtistSummaries(ctx context.Context, ids []string) (map[string]ArtistSummary, error) {
	rows, err := s.database.QueryContext(ctx, legacyArtistSummarySQL, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]ArtistSummary, len(ids))
	for rows.Next() {
		var item ArtistSummary
		var roles []byte
		if err := rows.Scan(&item.ID, &item.Name, &item.InitialGroup, &item.AlbumCount, &item.TrackCount, &roles, &item.Image); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(roles, &item.Roles); err != nil {
			return nil, err
		}
		item.Available = item.TrackCount > 0
		result[item.ID] = item
	}
	return result, rows.Err()
}

// legacyListArtists 返回 params 选中的全部艺人，不分页；次序带艺人 ID，切片就是各页。
func (s *Store) legacyListArtists(ctx context.Context, params ArtistListParams) ([]ArtistSummary, error) {
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, err
	}
	prefix, from := selectedArtistsCTE(), " FROM selected"
	order := `CASE WHEN initial_group='kana' THEN 'ZZ' WHEN initial_group='#' THEN 'ZZZ' ELSE initial_group END COLLATE "C",sort_key COLLATE "C",id`
	if params.Sort == "album_count" {
		prefix += ", " + legacyArtistCountsCTE("SELECT id FROM selected")
		from += " LEFT JOIN counts c ON c.artist_id=selected.id"
		order = `COALESCE(c.albums,0) DESC,sort_key COLLATE "C",id`
	}
	ids, err := s.artistIDs(ctx, prefix+` SELECT id::text`+from+` ORDER BY `+order, searchindex.EscapeLike(textnorm.SearchText(params.Query)), params.Initial, params.Role)
	if err != nil {
		return nil, err
	}
	summaries, err := s.legacyArtistSummaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	items := make([]ArtistSummary, len(ids))
	for i, id := range ids {
		items[i] = summaries[id]
	}
	return items, nil
}

func (s *Store) legacySearchArtistsOffset(ctx context.Context, query string, page, size, offset int, count bool) ([]SearchArtistItem, SearchPagination, error) {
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
	summaries, err := s.legacyArtistSummaries(ctx, ids)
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
