UPDATE curation_pending_items p SET resolution='undetermined' FROM curation_0140_kept_items old
 WHERE p.id=old.id AND p.updated_at=old.updated_at AND p.status='resolved' AND p.resolution='kept';
DROP TABLE curation_0140_kept_items;
DROP TABLE curation_verification_decisions;
-- 旧版继续识别关联与合并操作，仅移除新增结论类型的收据及引用。
CREATE TEMP TABLE verification_rollback_ids ON COMMIT DROP AS
 SELECT id FROM operations WHERE operation_type='verification_decision'
 UNION ALL SELECT undo.id FROM operations undo JOIN operations original ON original.id=undo.reverts_operation_id
 WHERE original.operation_type='verification_decision';
UPDATE curation_pending_items SET decision_operation_id=NULL WHERE decision_operation_id IN (SELECT id FROM verification_rollback_ids);
UPDATE steward_plan_items SET operation_id=NULL WHERE operation_id IN (SELECT id FROM verification_rollback_ids);
DELETE FROM operations WHERE id IN (SELECT id FROM verification_rollback_ids);
SET CONSTRAINTS ALL IMMEDIATE;
ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping','model_correction','model_correction_withdrawal','curation_match_dismissal','artist_alias_add','artist_alias_remove'));
