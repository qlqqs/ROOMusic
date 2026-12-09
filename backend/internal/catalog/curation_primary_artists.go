package catalog

import "context"

// 有效署名可能来自旧艺人图。取原署名的层与字段来源，避免展示用署名参与整理。
const CurationCreditJoins = `
 JOIN artist_credits fact ON fact.id=c.credit_id
 JOIN artist_names spelling ON spelling.id=c.name_id
 LEFT JOIN track_observations obs ON obs.track_id=c.track_id AND obs.field_name='artist'
 LEFT JOIN release_field_decisions decision ON decision.release_id=c.release_id
  AND decision.field_key=CASE c.role WHEN 'album_artist' THEN 'album_artist' ELSE 'artist' END`

const UsableCurationCredit = `(fact.layer<>'scan' OR (
 COALESCE(obs.source_kind,decision.selected_source,'') NOT IN ('default_fallback','display_fallback','compilation')
 AND (spelling.spelling<>'未知艺术家' OR COALESCE(obs.source_kind,decision.selected_source,'')<>'')))`

// CurationReleaseCreditsCTE 先按发行或曲目的索引取得主署名，再展开这些艺人的有效家族。
func CurationReleaseCreditsCTE(releaseIDsSQL string) string {
	const usable = CurationCreditJoins + ` WHERE c.role IN ('release_artist','album_artist','track_artist') AND ` + UsableCurationCredit
	return `release_credits AS MATERIALIZED (
 SELECT c.release_id,c.artist_id FROM artist_effective_credits c ` + usable +
		` AND c.track_id IS NULL AND c.release_id IN (` + releaseIDsSQL + `)
 UNION ALL
 SELECT m.release_id,c.artist_id FROM media m JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 JOIN artist_effective_credits c ON c.track_id=t.id ` + usable + ` AND m.release_id IN (` + releaseIDsSQL + `)
 ), credit_owners AS MATERIALIZED (
 SELECT DISTINCT c.artist_id,coalesce(o.redirect_artist_id,c.artist_id) canonical_id
 FROM release_credits c LEFT JOIN artist_overrides o ON o.artist_id=c.artist_id
 ), ` + ArtistMediaFamilyForIDsCTE("SELECT canonical_id FROM credit_owners") + `, credits AS (
 SELECT DISTINCT c.release_id,f.canonical_id artist_id FROM release_credits c JOIN artist_media_family f ON f.artist_id=c.artist_id
 ) `
}

// CurationMissingArtistLinks 为一页发行返回有在库主署名且其艺人家族缺少 MB 对应的目标。
func CurationMissingArtistLinks(ctx context.Context, q Queryer, ids []string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `WITH `+CurationReleaseCreditsCTE("SELECT unnest($1::uuid[])")+`
 SELECT DISTINCT c.release_id FROM credits c WHERE NOT EXISTS (
 SELECT FROM artist_media_family member JOIN external_links l ON l.object_id=member.artist_id
 WHERE member.canonical_id=c.artist_id AND l.object_type='artist' AND l.source='musicbrainz')`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}
