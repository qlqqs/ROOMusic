package governance

import (
	"context"
	"database/sql"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// 汇总索引只返回对象键、时间和原列表的位置。详情继续采用队列自身的投影。
const InboxIssueCountsSQL = `WITH ` + visibleIssueCountsCTE + ` SELECT * FROM issue_counts WHERE open_all>0`
const InboxClaimIndexSQL = `SELECT releases.id,` + claimLastSeen + ` AS at FROM ` + releasesql.ReleaseSource + ` WHERE ` + releaseClaimablePredicate

var InboxArtistIndexSQL = "SELECT * FROM (" + artistIndexSQL + ") published WHERE " + releasesql.ArtistRefsReady

const artistIndexSQL = `SELECT 'open' AS view,'name' AS kind,'artist:name:'||first_artist||':'||second_artist AS key,at,pos,NULL::jsonb AS ignored FROM (
 ` + artistCandidatesGroupedSQL + `, stamps AS (
 SELECT v.first_artist,v.second_artist,max(coalesce(ev.observed_at,r.created_at)) AS at FROM visible v
 JOIN releases r ON r.id=v.release_id LEFT JOIN release_grouping_evidence ev ON ev.release_id=r.id GROUP BY v.first_artist,v.second_artist)
 SELECT g.*,at,row_number() OVER(ORDER BY ` + nameOrder + `) pos FROM grouped g JOIN stamps USING(first_artist,second_artist)) names
 UNION ALL SELECT 'done','name','artist:name:'||first_artist||':'||second_artist,ignored_at,pos,ignored FROM (
 ` + ignoredArtistCandidatesGroupedSQL + ` SELECT g.*,row_number() OVER(ORDER BY ` + ignoredNameOrder + `) pos,` + ignoredNameInfo + ` ignored FROM grouped g) names
 UNION ALL SELECT 'open','same_external','artist:same_external:'||external_id,at,pos,NULL FROM (
 ` + sameExternalPairsSQL + ` SELECT p.external_id,(SELECT max(l.created_at) FROM external_links l WHERE l.source='musicbrainz'
 AND l.object_type='artist' AND l.external_id=p.external_id) at,row_number() OVER(ORDER BY ` + sameExternalOrder + `) pos FROM pairs p) ext
 UNION ALL SELECT 'open','identity','artist:identity:'||CASE WHEN kind='resolve_artist_identity' THEN 'exception:' ELSE 'pending:' END||id,occurred_at,pos,NULL FROM (
 ` + identityCandidatesSQL + ` SELECT c.*,row_number() OVER(ORDER BY ` + identityOrder + `) pos FROM candidates c) identity_rows`

// 详情按原队列排序选择本页需要的位置，将同一类别的艺人摘要合并为一次批量读取。
func candidateWindow(from, order string, page, size int, positions []int) (string, []any) {
	if len(positions) == 0 {
		return "SELECT * FROM " + from + " ORDER BY " + order + " LIMIT $1 OFFSET $2", []any{size, (page - 1) * size}
	}
	return "SELECT * FROM (SELECT *, row_number() OVER (ORDER BY " + order + ") AS pos FROM " + from + ") ranked_page WHERE pos=ANY($1::bigint[])", []any{positions}
}

func mapPositions[T any](positions []int, items []T, err error) (map[int]any, error) {
	if err != nil {
		return nil, err
	}
	if len(positions) != len(items) {
		return nil, sql.ErrNoRows
	}
	result := make(map[int]any, len(items))
	for i, pos := range positions {
		result[pos] = items[i]
	}
	return result, nil
}

func ReadInboxArtists(ctx context.Context, tx *sql.Tx, kind string, ignored bool, positions []int) (map[int]any, error) {
	slices.Sort(positions)
	switch kind {
	case "name":
		var page catalog.ArtistPage[ArtistCandidate]
		err := readNameCandidates(ctx, tx, &page, ignored, positions...)
		return mapPositions(positions, page.Items, err)
	case "same_external":
		items, err := readSameExternal(ctx, tx, 0, 0, positions...)
		return mapPositions(positions, items, err)
	case "identity":
		items, err := readIdentityCandidates(ctx, tx, 0, 0, positions...)
		return mapPositions(positions, items, err)
	}
	return nil, sql.ErrNoRows
}
