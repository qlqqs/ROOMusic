package catalog

// $1 是全部艺人，$2 是需要现算计数的艺人。角色最多九项，分别用存在性判断，不展开“角色 × 每首曲目”的参与明细。
// artistParticipationCTE 仍供含 missing 的详情和参与明细使用，不改变那些读取的合同。
var artistSummarySQL = `WITH page AS (
 SELECT a.id,COALESCE(o.redirect_artist_id,a.id) AS canonical_id FROM artists a
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE a.id=ANY($1::uuid[])
), ` + ArtistMediaFamilyForIDsCTE("SELECT canonical_id FROM page") + `, ` + artistCountsCTE("SELECT unnest($2::uuid[])") + ` SELECT a.id::text,p.effective_display_name,p.initial_group,COALESCE(c.albums,0),COALESCE(c.tracks,0),
 to_json(ARRAY(SELECT role FROM (VALUES ('release_artist'),('album_artist'),('track_artist'),('lyricist'),('composer'),('arranger'),('conductor'),('performer'),('producer')) roles(role)
 WHERE EXISTS (SELECT 1 FROM artist_effective_credits e WHERE e.artist_id=a.id AND e.role=roles.role AND (
 EXISTS (SELECT 1 FROM tracks t WHERE t.id=e.track_id AND t.source_status='present') OR
 EXISTS (SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=e.release_id AND t.source_status='present')))
 ORDER BY ` + artistRoleOrder + `)),
 (SELECT m.storage_key FROM artist_media_family f JOIN (` + ArtistImageRowsSQL + `) m ON m.artist_id=f.artist_id
  WHERE f.canonical_id=a.canonical_id ORDER BY ` + ArtistMediaDisplayOrder + ` LIMIT 1)
 FROM page a JOIN artist_profiles p ON p.artist_id=a.id LEFT JOIN counts c ON c.artist_id=a.id`

// artistCountsCTE 计算 selected 里艺人的专辑数与曲目数：曲目级与发行级参与取并集，跨角色去重，只算在场曲目。
// 先各自去重来源，再按（艺人、发行）合并。发行级参与包含该发行的全部在场曲目，与曲目级取较大值就是并集，不必物化全部（艺人、曲目）对。
func artistCountsCTE(selected string) string {
	return `summary_release_subjects AS MATERIALIZED (
 SELECT DISTINCT artist_id,release_id FROM artist_effective_credits
 WHERE artist_id IN (` + selected + `) AND release_id IS NOT NULL
), summary_track_subjects AS MATERIALIZED (
 SELECT DISTINCT artist_id,track_id FROM artist_effective_credits
 WHERE artist_id IN (` + selected + `) AND track_id IS NOT NULL
), summary_releases AS (
 SELECT e.artist_id,m.release_id,count(*) AS tracks FROM summary_track_subjects e
 JOIN tracks t ON t.id=e.track_id JOIN media m ON m.id=t.medium_id WHERE t.source_status='present' GROUP BY e.artist_id,m.release_id
 UNION ALL
 SELECT e.artist_id,e.release_id,count(*) FROM summary_release_subjects e
 JOIN media m ON m.release_id=e.release_id JOIN tracks t ON t.medium_id=m.id WHERE t.source_status='present' GROUP BY e.artist_id,e.release_id
), counts AS (
 SELECT s.artist_id,count(DISTINCT r.group_id) AS albums,sum(s.tracks)::bigint AS tracks
 FROM (SELECT artist_id,release_id,max(tracks) AS tracks FROM summary_releases GROUP BY artist_id,release_id) s
 JOIN releases r ON r.id=s.release_id GROUP BY s.artist_id
)`
}
