package catalog

// selectedArtistsCTE 是改用艺人缓存之前的列表选择语句，用作对照：$1 名字筛选（已转义的规范键）、$2 首字母、$3 角色。
func selectedArtistsCTE() string {
	return `WITH selected AS (
 SELECT a.id,p.list_sort_key AS sort_key,p.initial_group FROM artists a JOIN artist_profiles p ON p.artist_id=a.id
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE o.redirect_artist_id IS NULL AND ` + artistVisiblePredicate + `
 AND ($1='' OR p.sort_key LIKE '%'||$1||'%' ESCAPE '~' OR EXISTS (SELECT 1 FROM artist_search_names n WHERE n.artist_id=a.id AND n.normalized_value LIKE '%'||$1||'%' ESCAPE '~'))
 AND ($2='' OR p.initial_group=$2) AND ($3='' OR EXISTS (SELECT 1 FROM artist_effective_credits e WHERE e.artist_id=a.id AND (e.role=$3 OR ($3='album_artist' AND e.role='release_artist' AND e.release_id IS NOT NULL)) AND (
 EXISTS(SELECT 1 FROM tracks t WHERE t.id=e.track_id AND t.source_status='present') OR EXISTS(SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=e.release_id AND t.source_status='present')))))`
}
