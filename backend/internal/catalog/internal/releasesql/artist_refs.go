package releasesql

import (
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// ArtistRefsReady 与当前艺人协议一致，版本取自 textnorm.Version 和 artistgraph.Version。
// 状态检查和 refs 子查询始终处于同一条 SQL 的快照。
// 缺行、未封存、代次或规则版本不匹配都只展示原文，不读取正在重建的图。
var ArtistRefsReady = `COALESCE((SELECT status='ready' AND manifest_sealed
 AND target_generation=published_generation AND textnorm_version=` + strconv.Itoa(textnorm.Version) + ` AND published_textnorm_version=` + strconv.Itoa(textnorm.Version) + `
 AND search_projection_version=` + strconv.Itoa(artistgraph.Version) + ` AND published_search_projection_version=` + strconv.Itoa(artistgraph.Version) + `
 FROM catalog_projection_state WHERE capability='artists'),FALSE)`

// 角色仅用于查询选择，不进入 ArtistRef DTO：release_artist、album_artist、track_artist、lyricist、composer、arranger、conductor、performer、producer。
// 每个数组最多传出 101 项供 Go 检测超限，绝不静默截成 100 项。
// 身份只来自 effective_credits；原文来自对应 name，不能按名字重新解析全局绑定而丢失作用域拆分。
const artistRefsObject = `jsonb_build_object('artist_id',refs.artist_id::text,'name',refs.spelling,
 'display_name',refs.effective_display_name,'path_inferred',refs.path_inferred)`

// 只有当前有效事实属于扫描层，才采用该字段的路径来源。标签分布虽是推断，仍保留标签署名。
const pathSources = `('folder','folder_fallback','filename_fallback')`
const trackPathSourceJoin = ` LEFT JOIN track_observations path_source ON path_source.track_id=e.track_id
 AND path_source.field_name='artist' AND path_source.source_kind IN ` + pathSources + `
 LEFT JOIN artist_credits path_credit ON path_source.track_id IS NOT NULL AND path_credit.id=e.credit_id AND path_credit.layer='scan' `

var releaseArtistRefsProjection = `CASE WHEN ` + ArtistRefsReady + ` THEN COALESCE((
 SELECT jsonb_agg(` + artistRefsObject + ` ORDER BY refs.position,refs.spelling COLLATE "C",refs.artist_id)
 FROM (SELECT e.artist_id,n.spelling,p.effective_display_name,false AS path_inferred,e.role,e.position
 FROM artist_effective_credits e JOIN artist_names n ON n.id=e.name_id
 LEFT JOIN artist_profiles p ON p.artist_id=e.artist_id
 WHERE e.release_id=releases.id AND e.role='release_artist'
 ORDER BY e.position,n.spelling COLLATE "C",e.artist_id LIMIT 101) refs),'[]'::jsonb) ELSE '[]'::jsonb END`

var releaseAlbumArtistRefsProjection = `CASE WHEN ` + ArtistRefsReady + ` THEN COALESCE((
 SELECT jsonb_agg(` + artistRefsObject + ` ORDER BY refs.position,refs.spelling COLLATE "C",refs.artist_id)
 FROM (SELECT e.artist_id,n.spelling,p.effective_display_name,false AS path_inferred,e.role,e.position
 FROM artist_effective_credits e JOIN artist_names n ON n.id=e.name_id
 LEFT JOIN artist_profiles p ON p.artist_id=e.artist_id
 WHERE e.release_id=releases.id AND e.role='album_artist'
 ORDER BY e.position,n.spelling COLLATE "C",e.artist_id LIMIT 101) refs),'[]'::jsonb) ELSE '[]'::jsonb END`

var releaseSummaryArtistRefsProjection = releaseArtistRefsProjection + `,` + releaseAlbumArtistRefsProjection

// 扫描层会把曲目艺人按姓名排序并以斜杠连接。展示多名署名时从对应标签取回原来的顺序和连接词。
const TrackArtistTagText = `CASE WHEN t.artist LIKE '% / %' AND EXISTS (
 SELECT FROM catalog_field_layers f WHERE f.track_id=t.id AND f.field='artist' AND f.layer='scan' AND f.shown
 ) THEN coalesce((SELECT scan_tags->>'title_featured_artist' FROM tracks WHERE id=t.id),
 (SELECT string_agg(tags.raw_value,' / ' ORDER BY tags.occurrence,tags.tag,tags.raw_value COLLATE "C") FROM (
 SELECT e.raw_value,min(e.occurrence_index) AS occurrence,min(e.tag_key COLLATE "C") AS tag
 FROM artist_tag_evidence e WHERE e.track_id=t.id AND e.role='track_artist' GROUP BY e.raw_value
 ) tags),(SELECT o.value FROM track_observations o WHERE o.track_id=t.id AND o.field_name='artist')) END`

// TrackArtistRefsProjection 要求外层曲目别名为 t；含 missing，不依赖文件存在性。
// 曲目艺人展示串由写者按原文排序，refs 同样使用 C 排序，不能套主名排序或原始标签次序。
var TrackArtistRefsProjection = `CASE WHEN ` + ArtistRefsReady + ` THEN COALESCE((
 SELECT jsonb_agg(` + artistRefsObject + ` ORDER BY refs.spelling COLLATE "C",refs.artist_id)
 FROM (SELECT e.artist_id,n.spelling,p.effective_display_name,path_credit.id IS NOT NULL AS path_inferred,e.role,e.position
 FROM artist_effective_credits e JOIN artist_names n ON n.id=e.name_id
 LEFT JOIN artist_profiles p ON p.artist_id=e.artist_id` + trackPathSourceJoin + `
 WHERE e.track_id=t.id AND e.role='track_artist'
 ORDER BY n.spelling COLLATE "C",e.artist_id LIMIT 101) refs),'[]'::jsonb) ELSE '[]'::jsonb END`

// ReleaseCreditArtistRefsProjection 要求外层为 credits，$1 是发行 ID。
// 主署名按原文匹配，album_artist 的有效展示串可以聚合多名。
var ReleaseCreditArtistRefsProjection = `CASE WHEN credits.role IN ('release_artist','album_artist') AND ` + ArtistRefsReady + ` THEN COALESCE((
 SELECT jsonb_agg(` + artistRefsObject + ` ORDER BY refs.spelling COLLATE "C",refs.artist_id)
 FROM (SELECT DISTINCT e.artist_id,n.spelling COLLATE "C" AS spelling,p.effective_display_name,false AS path_inferred
 FROM artist_effective_credits e JOIN artist_names n ON n.id=e.name_id
 LEFT JOIN artist_profiles p ON p.artist_id=e.artist_id
 WHERE e.release_id=$1::uuid AND e.role=credits.role
 AND (n.spelling=credits.name OR (credits.role='album_artist' AND credits.name=(
 SELECT album_artist FROM release_effective WHERE id=$1::uuid)))
 ORDER BY n.spelling COLLATE "C",e.artist_id LIMIT 101) refs),'[]'::jsonb) ELSE '[]'::jsonb END`

// BatchSummaryArtistRefsCTE 仅聚合 summary_release_ids 指定的发行，两个角色一次读取。
// 窗口每角色最多保留 101 项供边界校验；避免两个相关子查询被估算为每发行重扫而触发 JIT。
var BatchSummaryArtistRefsCTE = `summary_artist_refs AS MATERIALIZED (
 SELECT refs.release_id,
 COALESCE(jsonb_agg(` + artistRefsObject + ` ORDER BY refs.position,refs.spelling COLLATE "C",refs.artist_id)
 FILTER (WHERE refs.role='release_artist'),'[]'::jsonb) AS artist_refs,
 COALESCE(jsonb_agg(` + artistRefsObject + ` ORDER BY refs.position,refs.spelling COLLATE "C",refs.artist_id)
 FILTER (WHERE refs.role='album_artist'),'[]'::jsonb) AS album_artist_refs
 FROM (SELECT e.release_id,e.artist_id,n.spelling,p.effective_display_name,false AS path_inferred,e.role,e.position,
 row_number() OVER (PARTITION BY e.release_id,e.role ORDER BY e.position,n.spelling COLLATE "C",e.artist_id) AS ordinal
 FROM summary_release_ids ids JOIN artist_effective_credits e ON e.release_id=ids.id
 JOIN artist_names n ON n.id=e.name_id LEFT JOIN artist_profiles p ON p.artist_id=e.artist_id
 WHERE ` + ArtistRefsReady + ` AND e.role IN ('release_artist','album_artist')) refs
 WHERE refs.ordinal<=101 GROUP BY refs.release_id
)`

// SelectedTrackArtistRefsCTE 只读取本批 selected_tracks，不按曲目逐项执行相关图查询。
var SelectedTrackArtistRefsCTE = `track_artist_refs AS MATERIALIZED (
 SELECT refs.track_id,jsonb_agg(` + artistRefsObject + ` ORDER BY refs.spelling COLLATE "C",refs.artist_id) AS artist_refs
 FROM (SELECT e.track_id,e.artist_id,n.spelling,p.effective_display_name,path_credit.id IS NOT NULL AS path_inferred,e.position,
 row_number() OVER (PARTITION BY e.track_id ORDER BY n.spelling COLLATE "C",e.artist_id) AS ordinal
 FROM selected_tracks t JOIN artist_effective_credits e ON e.track_id=t.id
 JOIN artist_names n ON n.id=e.name_id LEFT JOIN artist_profiles p ON p.artist_id=e.artist_id` + trackPathSourceJoin + `
 WHERE ` + ArtistRefsReady + ` AND e.role='track_artist') refs
 WHERE refs.ordinal<=101 GROUP BY refs.track_id
)`
