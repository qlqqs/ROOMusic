UPDATE curation_work_states s SET next_attempt_at=NULL
FROM curation_edition_matches m
WHERE s.subject='release' AND s.target_id=m.release_id AND s.status='matched'
  AND (m.level='release_group' OR m.version_uncertain);
DROP TABLE curation_match_revert_receipts;
DROP TABLE operations_match_writes;
DROP VIEW curation_edition_matches;
ALTER TABLE curation_release_match_results DROP COLUMN multiple_editions, DROP COLUMN match_operation_id;
