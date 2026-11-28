-- 归组键按范围内当前写入者生效。同一发行出现互相矛盾的键时不参与归组。
CREATE VIEW curation_release_group_keys AS
SELECT v.release_id,min(v.value) AS group_key,min(v.id) AS value_id
FROM curation_correction_values v JOIN curation_correction_scopes s
 ON (s.directory_key,s.source_digest,s.operation_id)=(v.directory_key,v.source_digest,v.operation_id)
 AND v.release_id=ANY(s.release_ids)
WHERE v.field='group' AND v.withdrawn_by IS NULL AND btrim(v.value)<>''
GROUP BY v.release_id HAVING min(v.value)=max(v.value);

CREATE INDEX correction_group_values ON curation_correction_values(release_id)
 WHERE field='group' AND withdrawn_by IS NULL;

-- 只认仍持有这次移动的操作。普通撤销、后来的人工移动或外部归组都能取代它。
CREATE INDEX correction_group_operations ON operations ((after_state->>'group_id'),(after_state->>'correction_key'))
 WHERE operation_type='release_group_change' AND after_state ? 'correction_key';

CREATE VIEW curation_owned_group_joins AS
SELECT o.id AS operation_id,o.actor_id,o.target_id AS release_id,r.group_id,
 (o.after_state->>'anchor_release_id')::uuid AS anchor_id,o.after_state->>'correction_key' AS group_key,
 (o.after_state->>'member_value_id')::bigint AS member_value_id,
 (o.after_state->>'anchor_value_id')::bigint AS anchor_value_id
FROM operations o JOIN releases r ON r.id=o.target_id AND r.group_id::text=o.after_state->>'group_id'
WHERE o.operation_type='release_group_change' AND o.after_state ? 'correction_key'
 AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=o.id)
 AND NOT EXISTS(SELECT FROM operations n WHERE n.target_id=r.id AND n.operation_type='release_group_change'
     AND n.result_revision>o.result_revision AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=n.id));

-- 摘要按入口读取，查询计划不向列表及曲目批量投影展开。
CREATE FUNCTION catalog_correction_group_title(target_group uuid) RETURNS text
LANGUAGE sql STABLE PARALLEL SAFE AS $$
SELECT j.group_key FROM curation_owned_group_joins j
 JOIN releases anchor ON anchor.id=j.anchor_id AND anchor.group_id=j.group_id
 JOIN curation_release_group_keys mk ON mk.value_id=j.member_value_id AND mk.release_id=j.release_id
 JOIN curation_release_group_keys ak ON ak.value_id=j.anchor_value_id AND ak.release_id=j.anchor_id
 JOIN curation_eligible_releases m ON m.id=j.release_id JOIN curation_eligible_releases a ON a.id=j.anchor_id
 WHERE j.group_id=target_group ORDER BY j.operation_id LIMIT 1
$$;
