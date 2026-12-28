package curation

// 参数 $1 是当前识别规则版本，visible 是调用方的可见发行索引。同一张发行有几种状态时，能立即选版本的在前，
// 其次是结论不全的查询出错。
const InboxOpenSourcesSQL = `SELECT release_id id,max(at) at,
 CASE WHEN bool_or(conflict) THEN 'conflict' WHEN bool_or(failed) THEN 'query_error' ELSE 'unmatched' END state,sum(candidates) candidates
 FROM (SELECT m.release_id,m.checked_at at,m.status='conflict' conflict,false failed,jsonb_array_length(m.candidates) candidates
 FROM curation_release_match_results m
 WHERE ` + installedMatchSourceSQL + ` AND (m.status='conflict' OR m.status='unmatched' AND EXISTS (SELECT FROM curation_work_states s WHERE ` + sourceWorkPredicate + ` AND ` + unmatchedCurrentSQL + `))
 AND ` + noMatchedSourceSQL + ` AND NOT EXISTS (SELECT FROM ` + activeDismissals + ` d WHERE d.release_id=m.release_id AND d.source=m.source)
 UNION ALL SELECT release_id,at,false,true,0 FROM (` + openQueryErrorsSQL + `) failures) m
 JOIN visible v ON v.id=m.release_id JOIN curation_eligible_releases e ON e.id=v.id
 GROUP BY release_id`

const InboxHandledSQL = `SELECT d.release_id id,'ignored' AS category,d.operation_id,1 AS n FROM ` + activeDismissals + ` d JOIN visible e ON e.id=d.release_id
 UNION ALL SELECT m.release_id,'relaxed' AS category,m.operation_id,1 FROM curation_edition_matches m JOIN visible e ON e.id=m.release_id WHERE m.relaxed
 UNION ALL SELECT v.release_id,'corrected' AS category,v.operation_id,count(*) FROM curation_correction_values v JOIN visible e ON e.id=v.release_id` + correctionScopeJoin + `
 WHERE NOT ` + correctionVerbatimSQL + ` AND (` + correctionInactiveReason + `) IS NULL GROUP BY v.release_id,v.operation_id`
