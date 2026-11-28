DROP VIEW curation_active_match_dismissals;
DROP TABLE curation_match_dismissals;

-- 只清理本层的操作、撤销收据及方案卡对这些收据的引用。
CREATE TEMP TABLE dismissal_rollback_ids ON COMMIT DROP AS
SELECT id FROM operations WHERE operation_type='curation_match_dismissal'
UNION ALL SELECT undo.id FROM operations undo JOIN operations original ON original.id=undo.reverts_operation_id
WHERE original.operation_type='curation_match_dismissal';
UPDATE steward_plan_items SET operation_id=NULL WHERE operation_id IN (SELECT id FROM dismissal_rollback_ids);
DELETE FROM operations WHERE id IN (SELECT id FROM dismissal_rollback_ids);
SET CONSTRAINTS ALL IMMEDIATE;
ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping','model_correction','model_correction_withdrawal'));
