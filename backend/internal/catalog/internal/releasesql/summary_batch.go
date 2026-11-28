package releasesql

// BatchSummaryCountsCTE 要求调用方先定义 summary_release_ids(id)，只含本批去重后的发行 UUID。
const BatchSummaryCountsCTE = `summary_counts AS MATERIALIZED (
 SELECT m.release_id, COUNT(DISTINCT m.id) AS medium_count, COUNT(*) AS track_count
 FROM summary_release_ids JOIN media m ON m.release_id=summary_release_ids.id
 JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 GROUP BY m.release_id
)`

// BatchSummaryColumns 供批量读取方给摘要的投影列命名。
const BatchSummaryColumns = `id,title,album_title,group_title,edition,artist,album_artist,year,source_type,media_type,album_types,medium_count,track_count,attention_count,artwork_key,artwork_mime,artwork_width,artwork_height,artist_refs,album_artist_refs`

// 批量投影与单张摘要采用相同的待处理计数。
const BatchSummaryProjection = releaseSummaryIdentityProjection + `,
 COALESCE(summary_counts.medium_count,0),COALESCE(summary_counts.track_count,0),
 ` + ReleaseAttentionExpression + `,` + ReleaseSummaryArtworkProjection + `,COALESCE(summary_artist_refs.artist_refs,'[]'::jsonb),COALESCE(summary_artist_refs.album_artist_refs,'[]'::jsonb)`

const BatchSummaryJoins = ` LEFT JOIN summary_counts ON summary_counts.release_id=releases.id
 LEFT JOIN summary_artist_refs ON summary_artist_refs.release_id=releases.id` + ReleaseSummaryArtworkJoin
