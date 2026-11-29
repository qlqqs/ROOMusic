-- 先用显式列解除流派子查询对新增列的依赖。
CREATE OR REPLACE VIEW catalog_layer_values(release_id,track_id,field,layer,source,value,evidence,scan_basis,operation_id,valid_context) AS
SELECT c.release_id,NULL::uuid,c.field,'manual','',coalesce(c.value,'null'::jsonb),NULL::jsonb,NULL::jsonb,c.operation_id,NULL::jsonb
FROM release_corrections c
UNION ALL
SELECT m.release_id,t.id,c.field,'manual','',coalesce(c.value,'null'),NULL,NULL,c.operation_id,NULL
FROM track_corrections c JOIN tracks t ON t.id=c.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT r.id,NULL,f.key,'scan',coalesce(d.selected_source,''),f.value,
       CASE WHEN d.release_id IS NOT NULL THEN jsonb_build_object('source',d.selected_source,'selected',d.selected_value,
           'candidates',d.candidates,'rule_id',d.rule_id,'reason',d.reason) END,
       f.value,NULL,CASE WHEN f.key='title' THEN jsonb_build_object('completed_scope',EXISTS (
        SELECT FROM curation_correction_scopes s WHERE s.release_ids @> ARRAY[r.id] AND s.status='done'
        AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=s.operation_id)
        AND NOT EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=s.operation_id AND v.release_id=r.id AND v.withdrawn_by IS NOT NULL))) END
FROM releases r CROSS JOIN LATERAL (
 SELECT key,value FROM jsonb_each(catalog_release_scan_fields(r))
 UNION ALL
 -- 发行状态、语言、文字只保留扫描事实。
 SELECT v.field,v.value FROM release_scan_values v WHERE v.release_id=r.id
 AND v.field NOT IN ('status','language','script')
) f
LEFT JOIN release_field_decisions d ON d.release_id=r.id AND d.field_key=CASE f.key WHEN 'album_types' THEN 'album_type' ELSE f.key END
UNION ALL
SELECT m.release_id,t.id,f.key,'scan',coalesce(o.source_kind,''),f.value,
    CASE WHEN o.track_id IS NOT NULL THEN jsonb_build_object('source',o.source_kind,'value',o.value,'inferred',o.inferred) END,
    f.value,NULL,NULL
FROM tracks t JOIN media m ON m.id=t.medium_id CROSS JOIN LATERAL jsonb_each(catalog_track_scan_fields(t,m)) f
LEFT JOIN track_observations o ON o.track_id=t.id AND o.field_name=f.key
UNION ALL
SELECT coalesce(m.release_id,v.release_id),v.track_id,
    CASE v.field WHEN 'album' THEN 'title' WHEN 'album_type' THEN 'album_types' WHEN 'medium' THEN 'media_type'
                 WHEN 'region' THEN 'country' ELSE v.field END,
    'model',coalesce(o.origin->>'provider',''),
    CASE v.field WHEN 'album_type' THEN jsonb_build_array(v.value)
                 WHEN 'isrc' THEN jsonb_build_array(replace(v.value,'-',''))
                 WHEN 'year' THEN to_jsonb(v.value::integer) ELSE to_jsonb(v.value) END,
    v.sources,v.scan_basis,v.operation_id,
    jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',v.withdrawn_by IS NOT NULL,'sequence',v.id,'writer_level',1)
FROM curation_correction_values v
LEFT JOIN tracks t ON t.id=v.track_id LEFT JOIN media m ON m.id=t.medium_id
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
    AND v.release_id=ANY(s.release_ids)
WHERE v.field NOT IN ('genre','composer','lyricist','arranger','conductor','performer','producer')
UNION ALL
-- 每项流派保存自己的引文；同一范围、操作内按首次出现的序号合成列表。
SELECT v.release_id,NULL,'genre','model',coalesce(o.origin->>'provider',''),
       jsonb_agg(v.value ORDER BY v.id) FILTER (WHERE v.occurrence=1),
       jsonb_path_query_array(jsonb_agg(v.sources ORDER BY v.id),'$[*][*]'),
       v.scan_basis,v.operation_id,
       jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',bool_or(v.withdrawn_by IS NOT NULL),
                          'sequence',max(v.id),'writer_level',1)
FROM (
    SELECT g.id,g.release_id,g.directory_key,g.source_digest,g.operation_id,g.value,
           g.sources,g.scan_basis,g.withdrawn_by,
           row_number() OVER (PARTITION BY g.release_id,g.directory_key,g.source_digest,g.operation_id,
        casefold(normalize(g.value,NFKC) COLLATE pg_unicode_fast) ORDER BY g.id) AS occurrence
    FROM curation_correction_values g WHERE g.field='genre' AND g.track_id IS NULL
) v
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
    AND v.release_id=ANY(s.release_ids)
GROUP BY v.release_id,v.directory_key,v.source_digest,v.operation_id,v.scan_basis,o.origin->>'provider',(s.directory_key IS NOT NULL)
UNION ALL
-- 角色拆分仍按原操作和标签出现次序核对，合为一首曲目的一份模型署名。
SELECT m.release_id,t.id,'role_credits','model',coalesce(o.origin->>'provider',''),
       jsonb_agg(jsonb_build_object('role',v.field,'name',part.name) ORDER BY v.id,part.ord),
       jsonb_path_query_array(jsonb_agg(v.sources ORDER BY v.id,part.ord),'$[*][*]'),
       v.scan_basis,v.operation_id,
       jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',bool_or(v.withdrawn_by IS NOT NULL),
                          'sequence',max(v.id),'writer_level',1)
FROM curation_correction_values v JOIN tracks t ON t.id=v.track_id JOIN media m ON m.id=t.medium_id
JOIN local_credit_parts p ON (p.operation_id,p.target_id,p.role,p.raw)=(v.operation_id,v.track_id,v.field,v.before_value)
 AND p.source_ref=t.id::text||'/'||(v.sources->0->>'tag')||'/'||(v.sources->0->>'occurrence_index')
CROSS JOIN LATERAL jsonb_array_elements_text(p.parts) WITH ORDINALITY part(name,ord)
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
 AND v.release_id=ANY(s.release_ids)
WHERE v.field IN ('composer','lyricist','arranger','conductor','performer','producer')
GROUP BY m.release_id,t.id,o.origin->>'provider',v.scan_basis,v.operation_id,(s.directory_key IS NOT NULL)
UNION ALL
-- 归组操作及其两个修正记录必须仍持有当前入口。
SELECT r.id,NULL,'album_title','model','group_title',to_jsonb(g.group_key),v.sources,
       to_jsonb(r.title),g.operation_id,jsonb_build_object('scope_valid',true,'sequence',v.id)
FROM releases r CROSS JOIN LATERAL (
 SELECT j.* FROM curation_owned_group_joins j JOIN releases anchor ON anchor.id=j.anchor_id AND anchor.group_id=j.group_id
 JOIN curation_release_group_keys mk ON mk.value_id=j.member_value_id AND mk.release_id=j.release_id
 JOIN curation_release_group_keys ak ON ak.value_id=j.anchor_value_id AND ak.release_id=j.anchor_id
 JOIN curation_eligible_releases member ON member.id=j.release_id JOIN curation_eligible_releases a ON a.id=j.anchor_id
 WHERE j.group_id=r.group_id ORDER BY j.operation_id LIMIT 1
) g JOIN curation_correction_values v ON v.id=g.member_value_id
UNION ALL
SELECT a.release_id,NULL,a.field,'model',a.source,a.value,NULL,a.scan_basis,a.operation_id,
       catalog_unscoped_context(a.operation_id,a.release_id,NULL,a.field,a.writer_level)
FROM release_unscoped_model_values a
UNION ALL
SELECT m.release_id,t.id,a.field,'model',a.source,a.value,NULL,a.scan_basis,a.operation_id,
       catalog_unscoped_context(a.operation_id,m.release_id,t.id,a.field,a.writer_level)
FROM track_unscoped_model_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT a.release_id,NULL,a.field,'external',a.source,a.value,jsonb_strip_nulls(jsonb_build_object('snapshot_id',a.snapshot_id)),
       a.scan_basis,a.operation_id,jsonb_build_object('stored',true,'writer_level',a.writer_level)
FROM release_external_values a
UNION ALL
SELECT m.release_id,t.id,a.field,'external',a.source,a.value,jsonb_strip_nulls(jsonb_build_object('snapshot_id',a.snapshot_id)),
       a.scan_basis,a.operation_id,jsonb_build_object('stored',true,'writer_level',a.writer_level)
FROM track_external_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT a.release_id,NULL,'artwork','external',a.source,jsonb_build_object('ref',a.storage_key),
       jsonb_build_object('external_id',a.external_id),'null'::jsonb,a.operation_id,NULL
FROM release_external_artworks a
UNION ALL
SELECT m.release_id,t.id,'lyrics','external',e.source,to_jsonb(e.lyrics),
       jsonb_build_object('external_id',e.external_id),e.scan_basis,e.operation_id,NULL
FROM track_external_lyrics e JOIN tracks t ON t.id=e.track_id JOIN media m ON m.id=t.medium_id;

ALTER TABLE curation_correction_values DROP COLUMN album_types;
DROP INDEX correction_scope_verify;
ALTER TABLE curation_correction_scopes DROP COLUMN verify_version;

-- 删列后按 0131 原始定义恢复视图。
CREATE OR REPLACE VIEW catalog_layer_values(release_id,track_id,field,layer,source,value,evidence,scan_basis,operation_id,valid_context) AS
SELECT c.release_id,NULL::uuid,c.field,'manual','',coalesce(c.value,'null'::jsonb),NULL::jsonb,NULL::jsonb,c.operation_id,NULL::jsonb
FROM release_corrections c
UNION ALL
SELECT m.release_id,t.id,c.field,'manual','',coalesce(c.value,'null'),NULL,NULL,c.operation_id,NULL
FROM track_corrections c JOIN tracks t ON t.id=c.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT r.id,NULL,f.key,'scan',coalesce(d.selected_source,''),f.value,
       CASE WHEN d.release_id IS NOT NULL THEN jsonb_build_object('source',d.selected_source,'selected',d.selected_value,
           'candidates',d.candidates,'rule_id',d.rule_id,'reason',d.reason) END,
       f.value,NULL,CASE WHEN f.key='title' THEN jsonb_build_object('completed_scope',EXISTS (
        SELECT FROM curation_correction_scopes s WHERE s.release_ids @> ARRAY[r.id] AND s.status='done'
        AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=s.operation_id)
        AND NOT EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=s.operation_id AND v.release_id=r.id AND v.withdrawn_by IS NOT NULL))) END
FROM releases r CROSS JOIN LATERAL (
 SELECT key,value FROM jsonb_each(catalog_release_scan_fields(r))
 UNION ALL
 -- 发行状态、语言、文字只保留扫描事实。
 SELECT v.field,v.value FROM release_scan_values v WHERE v.release_id=r.id
 AND v.field NOT IN ('status','language','script')
) f
LEFT JOIN release_field_decisions d ON d.release_id=r.id AND d.field_key=CASE f.key WHEN 'album_types' THEN 'album_type' ELSE f.key END
UNION ALL
SELECT m.release_id,t.id,f.key,'scan',coalesce(o.source_kind,''),f.value,
    CASE WHEN o.track_id IS NOT NULL THEN jsonb_build_object('source',o.source_kind,'value',o.value,'inferred',o.inferred) END,
    f.value,NULL,NULL
FROM tracks t JOIN media m ON m.id=t.medium_id CROSS JOIN LATERAL jsonb_each(catalog_track_scan_fields(t,m)) f
LEFT JOIN track_observations o ON o.track_id=t.id AND o.field_name=f.key
UNION ALL
SELECT coalesce(m.release_id,v.release_id),v.track_id,
    CASE v.field WHEN 'album' THEN 'title' WHEN 'album_type' THEN 'album_types' WHEN 'medium' THEN 'media_type'
                 WHEN 'region' THEN 'country' ELSE v.field END,
    'model',coalesce(o.origin->>'provider',''),
    CASE v.field WHEN 'album_type' THEN jsonb_build_array(v.value)
                 WHEN 'isrc' THEN jsonb_build_array(replace(v.value,'-',''))
                 WHEN 'year' THEN to_jsonb(v.value::integer) ELSE to_jsonb(v.value) END,
    v.sources,v.scan_basis,v.operation_id,
    jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',v.withdrawn_by IS NOT NULL,'sequence',v.id,'writer_level',1)
FROM curation_correction_values v
LEFT JOIN tracks t ON t.id=v.track_id LEFT JOIN media m ON m.id=t.medium_id
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
    AND v.release_id=ANY(s.release_ids)
WHERE v.field NOT IN ('genre','composer','lyricist','arranger','conductor','performer','producer')
UNION ALL
-- 每项流派保存自己的引文；同一范围、操作内按首次出现的序号合成列表。
SELECT v.release_id,NULL,'genre','model',coalesce(o.origin->>'provider',''),
       jsonb_agg(v.value ORDER BY v.id) FILTER (WHERE v.occurrence=1),
       jsonb_path_query_array(jsonb_agg(v.sources ORDER BY v.id),'$[*][*]'),
       v.scan_basis,v.operation_id,
       jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',bool_or(v.withdrawn_by IS NOT NULL),
                          'sequence',max(v.id),'writer_level',1)
FROM (
    SELECT g.*,row_number() OVER (PARTITION BY g.release_id,g.directory_key,g.source_digest,g.operation_id,
        casefold(normalize(g.value,NFKC) COLLATE pg_unicode_fast) ORDER BY g.id) AS occurrence
    FROM curation_correction_values g WHERE g.field='genre' AND g.track_id IS NULL
) v
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
    AND v.release_id=ANY(s.release_ids)
GROUP BY v.release_id,v.directory_key,v.source_digest,v.operation_id,v.scan_basis,o.origin->>'provider',(s.directory_key IS NOT NULL)
UNION ALL
-- 角色拆分仍按原操作和标签出现次序核对，合为一首曲目的一份模型署名。
SELECT m.release_id,t.id,'role_credits','model',coalesce(o.origin->>'provider',''),
       jsonb_agg(jsonb_build_object('role',v.field,'name',part.name) ORDER BY v.id,part.ord),
       jsonb_path_query_array(jsonb_agg(v.sources ORDER BY v.id,part.ord),'$[*][*]'),
       v.scan_basis,v.operation_id,
       jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',bool_or(v.withdrawn_by IS NOT NULL),
                          'sequence',max(v.id),'writer_level',1)
FROM curation_correction_values v JOIN tracks t ON t.id=v.track_id JOIN media m ON m.id=t.medium_id
JOIN local_credit_parts p ON (p.operation_id,p.target_id,p.role,p.raw)=(v.operation_id,v.track_id,v.field,v.before_value)
 AND p.source_ref=t.id::text||'/'||(v.sources->0->>'tag')||'/'||(v.sources->0->>'occurrence_index')
CROSS JOIN LATERAL jsonb_array_elements_text(p.parts) WITH ORDINALITY part(name,ord)
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
 AND v.release_id=ANY(s.release_ids)
WHERE v.field IN ('composer','lyricist','arranger','conductor','performer','producer')
GROUP BY m.release_id,t.id,o.origin->>'provider',v.scan_basis,v.operation_id,(s.directory_key IS NOT NULL)
UNION ALL
-- 归组操作及其两个修正记录必须仍持有当前入口。
SELECT r.id,NULL,'album_title','model','group_title',to_jsonb(g.group_key),v.sources,
       to_jsonb(r.title),g.operation_id,jsonb_build_object('scope_valid',true,'sequence',v.id)
FROM releases r CROSS JOIN LATERAL (
 SELECT j.* FROM curation_owned_group_joins j JOIN releases anchor ON anchor.id=j.anchor_id AND anchor.group_id=j.group_id
 JOIN curation_release_group_keys mk ON mk.value_id=j.member_value_id AND mk.release_id=j.release_id
 JOIN curation_release_group_keys ak ON ak.value_id=j.anchor_value_id AND ak.release_id=j.anchor_id
 JOIN curation_eligible_releases member ON member.id=j.release_id JOIN curation_eligible_releases a ON a.id=j.anchor_id
 WHERE j.group_id=r.group_id ORDER BY j.operation_id LIMIT 1
) g JOIN curation_correction_values v ON v.id=g.member_value_id
UNION ALL
SELECT a.release_id,NULL,a.field,'model',a.source,a.value,NULL,a.scan_basis,a.operation_id,
       catalog_unscoped_context(a.operation_id,a.release_id,NULL,a.field,a.writer_level)
FROM release_unscoped_model_values a
UNION ALL
SELECT m.release_id,t.id,a.field,'model',a.source,a.value,NULL,a.scan_basis,a.operation_id,
       catalog_unscoped_context(a.operation_id,m.release_id,t.id,a.field,a.writer_level)
FROM track_unscoped_model_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT a.release_id,NULL,a.field,'external',a.source,a.value,jsonb_strip_nulls(jsonb_build_object('snapshot_id',a.snapshot_id)),
       a.scan_basis,a.operation_id,jsonb_build_object('stored',true,'writer_level',a.writer_level)
FROM release_external_values a
UNION ALL
SELECT m.release_id,t.id,a.field,'external',a.source,a.value,jsonb_strip_nulls(jsonb_build_object('snapshot_id',a.snapshot_id)),
       a.scan_basis,a.operation_id,jsonb_build_object('stored',true,'writer_level',a.writer_level)
FROM track_external_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT a.release_id,NULL,'artwork','external',a.source,jsonb_build_object('ref',a.storage_key),
       jsonb_build_object('external_id',a.external_id),'null'::jsonb,a.operation_id,NULL
FROM release_external_artworks a
UNION ALL
SELECT m.release_id,t.id,'lyrics','external',e.source,to_jsonb(e.lyrics),
       jsonb_build_object('external_id',e.external_id),e.scan_basis,e.operation_id,NULL
FROM track_external_lyrics e JOIN tracks t ON t.id=e.track_id JOIN media m ON m.id=t.medium_id;
