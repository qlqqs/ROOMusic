package curation

// 参数 $1 是当前识别规则版本，visible 是调用方的可见发行索引。
const InboxOpenSourcesSQL = `SELECT m.release_id id,max(m.checked_at) at,
 CASE WHEN bool_or(m.status='conflict') THEN 'conflict' ELSE 'unmatched' END state,sum(jsonb_array_length(m.candidates)) candidates
 FROM curation_release_match_results m JOIN visible v ON v.id=m.release_id JOIN curation_eligible_releases e ON e.id=v.id
 WHERE ` + installedMatchSourceSQL + ` AND (m.status='conflict' OR m.status='unmatched' AND EXISTS (SELECT FROM curation_work_states s WHERE ` + sourceWorkPredicate + ` AND ` + unmatchedCurrentSQL + `))
 AND ` + noMatchedSourceSQL + ` AND NOT EXISTS (SELECT FROM ` + activeDismissals + ` d WHERE d.release_id=m.release_id AND d.source=m.source)
 GROUP BY m.release_id`

const InboxHandledSQL = `SELECT d.release_id id,'ignored' AS category,d.operation_id,1 AS n FROM ` + activeDismissals + ` d JOIN visible e ON e.id=d.release_id
 UNION ALL SELECT m.release_id,'relaxed' AS category,m.operation_id,1 FROM curation_edition_matches m JOIN visible e ON e.id=m.release_id WHERE m.relaxed
 UNION ALL SELECT v.release_id,'corrected' AS category,v.operation_id,count(*) FROM curation_correction_values v JOIN visible e ON e.id=v.release_id` + correctionScopeJoin + `
 WHERE NOT ` + correctionVerbatimSQL + ` AND (` + correctionInactiveReason + `) IS NULL GROUP BY v.release_id,v.operation_id`
