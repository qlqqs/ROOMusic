DROP TABLE curation_correction_values;
DROP TABLE curation_correction_scopes;
ALTER TABLE curation_model_state DROP COLUMN correction_since,DROP COLUMN correction_pause;
-- 旧版本无法解释跨发行的修正操作。只清理本层拥有的值、撤销记录和幂等收据。
CREATE TEMP TABLE correction_rollback_ids AS
SELECT id FROM operations WHERE operation_type IN ('model_correction','model_correction_withdrawal')
UNION SELECT undo.id FROM operations undo JOIN operations original ON original.id=undo.reverts_operation_id
WHERE original.operation_type='model_correction';
DELETE FROM curation_suppressions WHERE operation_id IN (SELECT id FROM correction_rollback_ids);
DELETE FROM local_credit_parts WHERE operation_id IN (SELECT id FROM correction_rollback_ids);
DELETE FROM release_auto_values WHERE operation_id IN (SELECT id FROM correction_rollback_ids);
DELETE FROM track_auto_values WHERE operation_id IN (SELECT id FROM correction_rollback_ids);
DELETE FROM curation_recheck_receipts WHERE scope LIKE 'correction/%';
DELETE FROM curation_match_revert_receipts WHERE scope LIKE 'correction/%';
UPDATE steward_plan_items SET operation_id=NULL WHERE operation_id IN (SELECT id FROM correction_rollback_ids);
-- 后续外部操作可能保存了已移除修正的写入者。降级后撤销这格时回到扫描值。
WITH restored AS (
 SELECT o.id,jsonb_object_agg(f.key,CASE WHEN owner.id IS NULL THEN f.value ELSE jsonb_set(f.value,'{auto}','null') END) fields
 FROM operations o CROSS JOIN LATERAL jsonb_each(o.before_state->'fields') f
 LEFT JOIN correction_rollback_ids owner ON owner.id::text=f.value->'auto'->>'operation_id'
 WHERE o.operation_type IN ('release_auto_correction','track_auto_correction')
 GROUP BY o.id HAVING count(owner.id)>0
)
UPDATE operations o SET before_state=jsonb_set(o.before_state,'{fields}',restored.fields) FROM restored WHERE o.id=restored.id;
DELETE FROM operations WHERE reverts_operation_id IN (SELECT id FROM correction_rollback_ids);
DELETE FROM operations WHERE id IN (SELECT id FROM correction_rollback_ids);
DROP TABLE correction_rollback_ids;
SET CONSTRAINTS ALL IMMEDIATE;
ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping'));
