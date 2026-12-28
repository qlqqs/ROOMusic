package inbox

import (
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

// releaseCTE 汇总 visible 里待处理与已处理的发行，整库索引与按键复核共用。$1 是当前识别规则版本。
var releaseCTE = `issues AS (` + governance.InboxIssueCountsSQL + `), sources AS (` + curation.InboxOpenSourcesSQL + `),
 open_release AS (
 SELECT base.id,coalesce(greatest(i.open_at,s.at),base.created_at) at,
 array_remove(ARRAY[
 CASE WHEN s.id IS NOT NULL OR i.open_unidentified>0 THEN 'source' END,
 CASE WHEN i.open_artwork_missing+i.open_artwork_unselected>0 THEN 'artwork' END,
 CASE WHEN i.open_fields>0 THEN 'fields' END,CASE WHEN i.open_grouping>0 THEN 'grouping' END,
 CASE WHEN i.open_missing>0 THEN 'missing_tracks' END,CASE WHEN i.open_correction_shelved>0 THEN 'correction_shelved' END],NULL) categories,
 jsonb_build_object('source',CASE WHEN s.id IS NOT NULL OR i.open_unidentified>0 THEN jsonb_build_object('state',coalesce(s.state,'unidentified'),'candidates',coalesce(s.candidates,0)) END,
 'artwork',CASE WHEN i.open_artwork_missing>0 THEN 'artwork_missing' WHEN i.open_artwork_unselected>0 THEN 'artwork_unselected' END,
 'fields',coalesce(i.open_fields,0),'plugin',coalesce(i.open_plugin_unverified,0),'grouping',coalesce(i.open_grouping>0,false),
 'missing_tracks',coalesce(i.open_missing,0),'correction_shelved',coalesce(i.open_correction_shelved>0,false)) detail
 FROM issues i FULL JOIN sources s USING(id) JOIN releases base USING(id)),
 handled AS (` + curation.InboxHandledSQL + ` UNION ALL
 SELECT a.release_id,'reviewed' AS category,r.operation_id,1 FROM catalog_attention_reviews a JOIN visible v ON v.id=a.release_id
 JOIN release_issue_reviews r USING(release_id,issue) WHERE a.reviewed),
 handled_categories AS (
 SELECT h.id,h.category,sum(h.n) n,max(o.created_at) at,
 CASE WHEN h.category='relaxed' THEN '{"kind":"program","user":null,"model":null}'::jsonb
 ELSE (array_agg(` + operations.HandledBySQL + ` ORDER BY o.created_at DESC,o.id))[1] END AS by
 FROM handled h JOIN operations o ON o.id=h.operation_id GROUP BY h.id,h.category),
 done_release AS (
 SELECT id,max(at) at,array_agg(category) categories,
 jsonb_agg(jsonb_build_object('category',category,'count',n,'at',at,'by',by) ORDER BY at DESC,category) detail
 FROM handled_categories GROUP BY id)`

// indexCTE 列出全库的待处理与已处理对象，只带排序、过滤和计数要用的列。
var indexCTE = `WITH visible AS (` + catalog.VisibleReleaseIDsSQL + `), ` + releaseCTE + `,
 claims AS (` + governance.InboxClaimIndexSQL + `), artists AS (` + governance.InboxArtistIndexSQL + `),
 queue AS (SELECT view,kind,kind||':'||id AS key,at,categories FROM (
 SELECT 'open' AS view,'release' AS kind,id::text,at,categories FROM open_release
 UNION ALL SELECT 'done','release' AS kind,id::text,at,categories FROM done_release
 UNION ALL SELECT 'open','report' AS kind,id::text,created_at,ARRAY['report'] FROM steward_reports WHERE ` + openReportSQL + `
 UNION ALL SELECT 'open','claim' AS kind,id::text,at,ARRAY['claim'] FROM claims
 UNION ALL SELECT view,'artist' AS kind,key,at,ARRAY[CASE WHEN view='open' THEN 'artist' ELSE 'ignored' END] FROM artists) items)`

const openReportSQL = `origin='background' AND state='ready'`

const itemOrderSQL = `at DESC,key COLLATE "C"`

// indexSQL 不含认领项，它们取自待认领集合；规划时就去掉这一段，不会整库判断认领条件。$2 是读取的行数上限。
var indexSQL = indexCTE + ` SELECT view,key,at,array_to_string(categories,',') FROM queue WHERE kind<>'claim' ORDER BY ` + itemOrderSQL + ` LIMIT $2`

// currentPageSQL 现算一页的键与两个视图的计数。
var currentPageSQL = indexCTE + `,
 totals AS (SELECT view,category,count(*) n FROM queue CROSS JOIN LATERAL unnest(array_append(categories,'all')) c(category) GROUP BY view,category),
 page AS (SELECT key,at FROM queue WHERE view=$2 AND ($3='' OR $3=ANY(categories)) ORDER BY ` + itemOrderSQL + ` LIMIT $4 OFFSET $5)
 SELECT coalesce((SELECT jsonb_agg(key ORDER BY ` + itemOrderSQL + `) FROM page),'[]'),
 coalesce((SELECT jsonb_object_agg(view,counts) FROM (SELECT view,jsonb_object_agg(category,n) counts FROM totals GROUP BY view) t),'{}')`

// 逐张展开，使每张发行的 ID 以等值条件下推到各段内部，不读取其他发行。$2 是发行 ID。
var openReleasesSQL, doneReleasesSQL = releasesSQL("open_release"), releasesSQL("done_release")

func releasesSQL(from string) string {
	return `SELECT wanted.id::text,to_jsonb(r.at),array_to_string(r.categories,','),r.detail FROM unnest($2::uuid[]) wanted(id)
 CROSS JOIN LATERAL (WITH visible AS NOT MATERIALIZED (` + catalog.VisibleReleaseIDsSQL + ` AND releases.id=wanted.id), ` + releaseCTE + ` SELECT * FROM ` + from + `) r`
}

const reportsSQL = `SELECT id::text,to_jsonb(created_at),to_jsonb(r)-'signature' FROM steward_reports r WHERE ` + openReportSQL + ` AND id=ANY($1::uuid[])`
