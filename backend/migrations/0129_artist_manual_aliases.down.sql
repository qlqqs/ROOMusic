DELETE FROM artist_search_names WHERE manual_alias_id IS NOT NULL;
ALTER TABLE artist_search_names
    DROP CONSTRAINT artist_search_names_origin_key,
    DROP COLUMN manual_alias_id,
    ADD UNIQUE NULLS NOT DISTINCT (artist_id,name_id,source_artist_id);
DROP TABLE artist_manual_aliases;

CREATE TEMP TABLE alias_rollback_ids ON COMMIT DROP AS
SELECT id FROM operations WHERE operation_type IN ('artist_alias_add','artist_alias_remove')
UNION ALL SELECT r.id FROM operations r JOIN operations o ON o.id=r.reverts_operation_id
WHERE o.operation_type IN ('artist_alias_add','artist_alias_remove');
UPDATE steward_plan_items SET operation_id=NULL WHERE operation_id IN (SELECT id FROM alias_rollback_ids);
DELETE FROM operations WHERE id IN (SELECT id FROM alias_rollback_ids);
SET CONSTRAINTS ALL IMMEDIATE;

ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping','model_correction','model_correction_withdrawal','curation_match_dismissal'));
