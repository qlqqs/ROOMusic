package inbox

import (
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

// 先按对象汇合，再计数和分页。完整的发行、认领和艺人资料只为当前页加载。
var indexCTE = `WITH visible AS (` + catalog.VisibleReleaseIDsSQL + `),
 issues AS (` + governance.InboxIssueCountsSQL + `), sources AS (` + curation.InboxOpenSourcesSQL + `),
 open_release AS (
 SELECT id,greatest(i.open_at,s.at) at,
 array_remove(ARRAY[
 CASE WHEN s.id IS NOT NULL OR i.open_unidentified>0 THEN 'source' END,
 CASE WHEN i.open_artwork_missing+i.open_artwork_unselected>0 THEN 'artwork' END,
 CASE WHEN i.open_fields>0 THEN 'fields' END,CASE WHEN i.open_grouping>0 THEN 'grouping' END,
 CASE WHEN i.open_missing>0 THEN 'missing_tracks' END,CASE WHEN i.open_correction_shelved>0 THEN 'correction_shelved' END],NULL) categories,
 jsonb_build_object('source',CASE WHEN s.id IS NOT NULL OR i.open_unidentified>0 THEN jsonb_build_object('state',coalesce(s.state,'unidentified'),'candidates',coalesce(s.candidates,0)) END,
 'artwork',CASE WHEN i.open_artwork_missing>0 THEN 'artwork_missing' WHEN i.open_artwork_unselected>0 THEN 'artwork_unselected' END,
 'fields',coalesce(i.open_fields,0),'plugin',coalesce(i.open_plugin_unverified,0),'grouping',coalesce(i.open_grouping>0,false),
 'missing_tracks',coalesce(i.open_missing,0),'correction_shelved',coalesce(i.open_correction_shelved>0,false)) detail
 FROM issues i FULL JOIN sources s USING(id)),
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
 FROM handled_categories GROUP BY id),
 claims AS (` + governance.InboxClaimIndexSQL + `),
 artist_queue AS (SELECT DISTINCT ON (view,key) * FROM (` + governance.InboxArtistIndexSQL + `) a ORDER BY view,key,at DESC,pos),
 queue(view,key,kind,at,categories,open,done,artist_kind,pos) AS MATERIALIZED (
 SELECT 'open','release:'||r.id,'release' AS kind,coalesce(r.at,base.created_at),r.categories,r.detail,NULL::jsonb,NULL::text,NULL::bigint FROM open_release r JOIN releases base USING(id)
 UNION ALL SELECT 'done','release:'||id,'release' AS kind,at,categories,NULL,detail,NULL,NULL FROM done_release
 UNION ALL SELECT 'open','report:'||id,'report' AS kind,created_at,ARRAY['report'],to_jsonb(r)-'signature',NULL,NULL,NULL
 FROM steward_reports r WHERE origin='background' AND state='ready'
 UNION ALL SELECT 'open','claim:'||id,'claim' AS kind,at,ARRAY['claim'],NULL,NULL,NULL,NULL FROM claims
 UNION ALL SELECT view,key,'artist' AS kind,at,ARRAY[CASE WHEN view='open' THEN 'artist' ELSE 'ignored' END],NULL,
 CASE WHEN view='done' THEN jsonb_build_array(jsonb_build_object('category','ignored','count',1,'at',at,'by',ignored->'by')) END,kind,pos FROM artist_queue)`

const totalsCTE = `, totals AS (SELECT view,category,count(*) n FROM queue CROSS JOIN LATERAL unnest(array_append(categories,'all')) c(category) GROUP BY view,category)`

const pageCTE = `, page AS (SELECT * FROM queue WHERE view=$2 AND ($3='' OR $3=ANY(categories)) ORDER BY at DESC,key COLLATE "C" LIMIT $4 OFFSET $5)`

const pageColumns = ` SELECT coalesce((SELECT jsonb_agg(to_jsonb(p)-'categories'-'view' ORDER BY at DESC,key COLLATE "C") FROM page p),'[]')`
const totalsColumn = `, coalesce((SELECT jsonb_object_agg(view,counts) FROM (SELECT view,jsonb_object_agg(category,n) counts FROM totals GROUP BY view) t),'{}')`
