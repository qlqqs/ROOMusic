package releasesql

// RoleCreditArtistInputs 由 catalog 传入原文和 metadata.RoleCreditJoins 给出的 UTF-8 字节边界。
const RoleCreditArtistInputs = ` FROM jsonb_to_recordset($1::jsonb)
 AS credits(ordinal integer,subject_id uuid,role text,name text,starts integer[],ends integer[])`

// 起点和终点都须在边界上，保留中间的连接词即可匹配模型合并的连续多段。
// 同名多次出现时使用首次匹配的位置。
const roleCreditPositionJoin = ` JOIN artist_names n ON n.id=e.name_id
 CROSS JOIN LATERAL (
 SELECT CASE WHEN n.spelling COLLATE "C"=credits.name THEN 0 WHEN credits.starts IS NOT NULL THEN (
 SELECT min(boundary.start_offset) FROM unnest(credits.starts) AS boundary(start_offset)
 WHERE boundary.start_offset+octet_length(n.spelling)=ANY(credits.ends)
 AND substring(convert_to(credits.name,'UTF8'),boundary.start_offset+1,octet_length(n.spelling))=convert_to(n.spelling,'UTF8')
 ) END AS name_position) matched `

const trackRoleCreditArtists = ` FROM artist_effective_credits e` + roleCreditPositionJoin
const trackRoleCreditMatch = ` WHERE e.track_id=credits.subject_id AND e.role=credits.role AND matched.name_position IS NOT NULL `

// TrackCreditArtistRefsProjection 按曲目、角色和原文字节边界匹配有效署名。
var TrackCreditArtistRefsProjection = `CASE WHEN ` + ArtistRefsReady + ` THEN COALESCE((
 SELECT jsonb_agg(` + artistRefsObject + ` ORDER BY refs.name_position,refs.position,refs.artist_id)
 FROM (SELECT e.artist_id,n.spelling,p.effective_display_name,false AS path_inferred,e.position,matched.name_position
 ` + trackRoleCreditArtists + ` LEFT JOIN artist_profiles p ON p.artist_id=e.artist_id` + trackRoleCreditMatch + `
 ORDER BY matched.name_position,e.position,e.artist_id LIMIT $2) refs),'[]'::jsonb) ELSE '[]'::jsonb END`

// ReleaseRoleCreditArtistRefsProjection 汇总发行内现存曲目的同角色署名，保留同名的不同作用域身份。
var ReleaseRoleCreditArtistRefsProjection = `CASE WHEN ` + ArtistRefsReady + ` THEN COALESCE((
 SELECT jsonb_agg(` + artistRefsObject + ` ORDER BY refs.name_position,refs.spelling COLLATE "C",refs.artist_id)
 FROM (SELECT DISTINCT e.artist_id,n.spelling COLLATE "C" AS spelling,p.effective_display_name,false AS path_inferred,matched.name_position
 FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN artist_effective_credits e ON e.track_id=t.id` + roleCreditPositionJoin + `
 LEFT JOIN artist_profiles p ON p.artist_id=e.artist_id
 WHERE m.release_id=credits.subject_id AND t.source_status='present' AND e.role=credits.role AND matched.name_position IS NOT NULL
 ORDER BY matched.name_position,n.spelling COLLATE "C",e.artist_id LIMIT $2) refs),'[]'::jsonb) ELSE '[]'::jsonb END`

// SearchRoleCreditArtistIDProjection 只给唯一有效身份生成搜索命中链接。
var SearchRoleCreditArtistIDProjection = `CASE WHEN ` + ArtistRefsReady + ` THEN (
 SELECT CASE WHEN count(*)=1 THEN min(artist_id::text) END
 FROM (SELECT DISTINCT e.artist_id` + trackRoleCreditArtists + trackRoleCreditMatch + `LIMIT 2) artists) END`
