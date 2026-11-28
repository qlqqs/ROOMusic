-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 扫描依据使用原始 JSON；专辑类型、流派等复数列在这里换成统一字段名。
CREATE FUNCTION catalog_release_scan_fields(r releases) RETURNS jsonb
LANGUAGE sql STABLE PARALLEL SAFE AS $$
 SELECT jsonb_build_object('title',r.title,'album_artist',r.album_artist,'year',r.year,
    'genre',r.genres,'label',r.label,'catalog_number',r.catalog_number,'barcode',r.barcode,
    'edition',r.edition,'album_types',r.album_types,'media_type',r.media_type,'source_type',r.source_type,
    'artwork',(SELECT jsonb_build_object('ref',storage_key) FROM release_artworks WHERE release_id=r.id))
$$;
CREATE FUNCTION catalog_track_scan_fields(t tracks, m media) RETURNS jsonb
LANGUAGE sql STABLE PARALLEL SAFE AS $$
 SELECT jsonb_build_object('title',t.title,'artist',t.artist,'track_number',t.position::text,
    'disc_number',m.position,'lyrics',t.lyrics,'duration_ms',
    CASE WHEN t.duration_seconds > 0 AND t.duration_seconds < 'Infinity'::float8
         THEN round(t.duration_seconds*1000)::bigint END,
    'isrc',coalesce((SELECT jsonb_agg(value ORDER BY ordinal,value) FROM track_identifiers
                     WHERE track_id=t.id AND kind='isrc'),
                    CASE WHEN t.cue_isrc IS NOT NULL THEN jsonb_build_array(t.cue_isrc) END),
    'role_credits',(SELECT jsonb_agg(jsonb_build_object('role',role,'name',name) ORDER BY position,id)
                   FROM track_credits WHERE track_id=t.id),
    'works',CASE WHEN nullif(t.work_title,'') IS NOT NULL THEN
        jsonb_build_array(jsonb_build_object('title',t.work_title,'credits','[]'::jsonb)) END)
$$;

ALTER TABLE release_external_values ADD FOREIGN KEY (snapshot_id) REFERENCES external_snapshots(id);
ALTER TABLE track_external_values ADD FOREIGN KEY (snapshot_id) REFERENCES external_snapshots(id);

ALTER TABLE track_external_lyrics ADD COLUMN scan_basis jsonb;
-- 原写入允许本地歌词为空或无法解析。保留当时已明确为空的依据。
UPDATE track_external_lyrics e SET scan_basis='null'::jsonb FROM tracks t WHERE t.id=e.track_id AND t.lyrics IS NULL;

CREATE TABLE catalog_field_layers (
    release_id uuid NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
    track_id uuid REFERENCES tracks(id) ON DELETE CASCADE,
    field text NOT NULL, layer text NOT NULL, source text NOT NULL, rank integer NOT NULL,
    value jsonb NOT NULL, valid boolean NOT NULL, shown boolean NOT NULL, evidence jsonb, operation_id uuid,
    UNIQUE NULLS NOT DISTINCT (release_id,track_id,field,layer,source)
);
CREATE UNIQUE INDEX catalog_field_layers_release_display ON catalog_field_layers(release_id,field)
    WHERE shown AND track_id IS NULL;
CREATE UNIQUE INDEX catalog_field_layers_track_display ON catalog_field_layers(track_id,field)
    WHERE shown AND track_id IS NOT NULL;
CREATE INDEX catalog_field_layers_track ON catalog_field_layers(track_id) WHERE track_id IS NOT NULL;

-- 无范围模型以写入操作定位到当时的修正记录序号。相同序号的无范围写入按操作时间区分。
CREATE FUNCTION catalog_unscoped_context(owner uuid, target_release uuid, target_track uuid, slot text, level smallint)
RETURNS jsonb LANGUAGE sql STABLE PARALLEL SAFE AS $$
 SELECT jsonb_build_object(
   'scope_valid',NOT EXISTS (
     SELECT FROM curation_correction_values v
     WHERE o.origin->>'mode'='model_correction' AND v.operation_id=owner AND v.track_id IS NOT DISTINCT FROM target_track
       AND v.display_field=slot AND (v.withdrawn_by IS NOT NULL OR NOT EXISTS (
         SELECT FROM curation_correction_scopes s WHERE (s.directory_key,s.source_digest,s.operation_id)=
             (v.directory_key,v.source_digest,v.operation_id) AND v.release_id=ANY(s.release_ids)))),
   'withdrawn',EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=owner),
   'stored',true,'writer_level',level,'written_at',coalesce(o.created_at,now()),
   'sequence',coalesce((SELECT max(v.id) FROM curation_correction_values v JOIN operations prior ON prior.id=v.operation_id
                        WHERE v.release_id=target_release AND v.track_id IS NOT DISTINCT FROM target_track
                          AND prior.created_at<=coalesce(o.created_at,now())),0))
 FROM (VALUES (owner)) owned(id) LEFT JOIN operations o ON o.id=owned.id
$$;

CREATE VIEW catalog_layer_values(release_id,track_id,field,layer,source,value,evidence,scan_basis,operation_id,valid_context) AS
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
FROM releases r CROSS JOIN LATERAL jsonb_each(catalog_release_scan_fields(r)) f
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
                 WHEN 'year' THEN to_jsonb(v.value::integer) ELSE to_jsonb(v.value) END,
    v.sources,v.scan_basis,v.operation_id,
    jsonb_build_object('scope_valid',s.operation_id IS NOT NULL,'withdrawn',v.withdrawn_by IS NOT NULL,'sequence',v.id,'writer_level',1)
FROM curation_correction_values v
LEFT JOIN tracks t ON t.id=v.track_id LEFT JOIN media m ON m.id=t.medium_id
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.source_digest,s.operation_id)=(v.directory_key,v.source_digest,v.operation_id)
    AND v.release_id=ANY(s.release_ids)
WHERE v.field NOT IN ('composer','lyricist','arranger','conductor','performer','producer')
UNION ALL
-- 角色拆分仍按原操作和标签出现次序核对，合为一首曲目的一份模型署名。
SELECT m.release_id,t.id,'role_credits','model',coalesce(o.origin->>'provider',''),
       jsonb_agg(jsonb_build_object('role',v.field,'name',part.name) ORDER BY v.id,part.ord),
       jsonb_path_query_array(jsonb_agg(v.sources ORDER BY v.id,part.ord),'$[*][*]'),
       v.scan_basis,v.operation_id,
       jsonb_build_object('scope_valid',s.operation_id IS NOT NULL,'withdrawn',bool_or(v.withdrawn_by IS NOT NULL),
                          'sequence',max(v.id),'writer_level',1)
FROM curation_correction_values v JOIN tracks t ON t.id=v.track_id JOIN media m ON m.id=t.medium_id
JOIN local_credit_parts p ON (p.operation_id,p.target_id,p.role,p.raw)=(v.operation_id,v.track_id,v.field,v.before_value)
 AND p.source_ref=t.id::text||'/'||(v.sources->0->>'tag')||'/'||(v.sources->0->>'occurrence_index')
CROSS JOIN LATERAL jsonb_array_elements_text(p.parts) WITH ORDINALITY part(name,ord)
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.source_digest,s.operation_id)=(v.directory_key,v.source_digest,v.operation_id)
 AND v.release_id=ANY(s.release_ids)
WHERE v.field IN ('composer','lyricist','arranger','conductor','performer','producer')
GROUP BY m.release_id,t.id,o.origin->>'provider',v.scan_basis,v.operation_id,s.operation_id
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

CREATE OR REPLACE VIEW release_effective AS
SELECT r.id,r.group_id,coalesce(v.fields->>'title','') AS title,
    CASE WHEN v.album_artist_override THEN coalesce(v.fields->>'album_artist','') ELSE r.artist END AS artist,
    r.created_at,r.source_root_id,r.relative_directory,r.candidate_anchor,r.candidate_kind,
    v.fields->>'album_artist' AS album_artist,(v.fields->>'year')::integer AS year,
    v.fields->>'source_type' AS source_type,v.fields->>'media_type' AS media_type,
    ARRAY(SELECT jsonb_array_elements_text(nullif(v.fields->'genre','null'))) AS genres,
    v.fields->>'catalog_number' AS catalog_number,v.fields->>'edition' AS edition,v.fields->>'label' AS label,
    v.fields->>'barcode' AS barcode,r.edit_revision,
    ARRAY(SELECT jsonb_array_elements_text(nullif(v.fields->'album_types','null'))) AS album_types
FROM releases r CROSS JOIN LATERAL (
    SELECT jsonb_object_agg(field,value) AS fields,bool_or(field='album_artist' AND layer<>'scan') AS album_artist_override
    FROM catalog_field_layers WHERE release_id=r.id AND track_id IS NULL AND shown
) v;

CREATE OR REPLACE VIEW track_effective AS
SELECT t.id,t.medium_id,CASE WHEN pg_input_is_valid(v.fields->>'track_number','integer') THEN (v.fields->>'track_number')::integer ELSE t.position END AS position,
    coalesce(v.fields->>'title','') AS title,coalesce(v.fields->>'artist','') AS artist,
    (v.fields->>'disc_number')::integer AS disc_number,t.source_root_id,t.relative_path,t.source_status,t.observed_at,
    t.source_kind,t.source_identity,(v.fields->>'duration_ms')::float8/1000 AS duration_seconds,t.codec,t.sample_rate,t.channels,t.bitrate,
    t.cue_sheet_path,t.cue_parent_relative_path,t.cue_referenced_file,t.cue_index_frames,t.cue_end_frames,v.fields->'isrc'->>0 AS cue_isrc,
    t.bit_depth,t.content_fingerprint,t.source_size,t.source_modified_at,v.fields->>'lyrics' AS lyrics,t.lyrics_source,
    v.fields->'works'->0->>'title' AS work_title,t.work_catalog,t.work_index,t.movement_number,t.movement_title,t.work_source,t.edit_revision,t.scan_tags,t.sort_position
FROM tracks t CROSS JOIN LATERAL (
    SELECT jsonb_object_agg(field,value) AS fields FROM catalog_field_layers WHERE track_id=t.id AND shown
) v;

-- 文件分析只修正本地扫描时长；选中其他层时，时长读取方使用该字段的显示行。
ALTER VIEW track_display_durations RENAME TO track_scanned_durations;
CREATE VIEW track_display_durations AS
SELECT d.track_id,CASE WHEN f.layer IS NULL OR f.layer='scan' THEN d.duration_seconds
      ELSE (f.value #>> '{}')::float8/1000 END AS duration_seconds
FROM track_scanned_durations d LEFT JOIN catalog_field_layers f
 ON f.track_id=d.track_id AND f.field='duration_ms' AND f.shown;

DROP VIEW release_governed_values,catalog_model_display_values,
    catalog_release_display_fields,catalog_track_display_fields,
    catalog_release_automatic_fields,catalog_track_automatic_fields,
    catalog_release_field_candidates,catalog_track_field_candidates,
    catalog_release_stored_fields,catalog_track_stored_fields,catalog_scoped_model_fields;
ALTER TABLE curation_correction_values DROP COLUMN display_value;

-- 操作前态和撤销按实际存放位置读取，包含被盖住与过期的来源。
CREATE VIEW catalog_owned_field_values AS
SELECT release_id,track_id,field,layer='model' AS model,source,value,operation_id,scan_basis,
       (valid_context->>'writer_level')::smallint AS writer_level
FROM catalog_layer_values WHERE valid_context @> '{"stored":true}';

-- 治理接口需要显示被覆盖的自动意图及其写入者。层序来自已推导的 rank。
CREATE VIEW catalog_automatic_values AS
SELECT DISTINCT ON (f.release_id,f.track_id,f.field)
    f.release_id,f.track_id,f.field,f.source,f.layer='model' AS model,f.shown,
    EXISTS(SELECT FROM catalog_field_layers scan WHERE scan.release_id=f.release_id AND scan.track_id IS NOT DISTINCT FROM f.track_id
        AND scan.field=f.field AND scan.layer='scan' AND scan.valid AND scan.rank<f.rank) AS hidden_by_scan,
    CASE WHEN f.value='null' THEN 'null' ELSE 'set' END AS mode,f.value,f.operation_id,
    CASE WHEN jsonb_typeof(f.value)='string' THEN f.value #>> '{}' END AS text_value,
    CASE WHEN f.field='year' THEN (f.value #>> '{}')::integer END AS year_value,
    CASE WHEN jsonb_typeof(f.value)='array' THEN ARRAY(SELECT jsonb_array_elements_text(f.value)) END AS list_value,
    c.scan_basis,(c.valid_context->>'writer_level')::smallint AS writer_level
FROM catalog_field_layers f
LEFT JOIN LATERAL (
    SELECT scan_basis,valid_context FROM catalog_layer_values v WHERE v.release_id=f.release_id
      AND v.track_id IS NOT DISTINCT FROM f.track_id AND v.layer=f.layer AND v.source=f.source
      AND v.field=f.field AND v.operation_id=f.operation_id ORDER BY (valid_context->>'sequence')::bigint DESC LIMIT 1
) c ON true
WHERE f.valid AND f.layer IN ('model','external')
ORDER BY f.release_id,f.track_id,f.field,f.rank,f.source;
