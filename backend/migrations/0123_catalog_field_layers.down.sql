-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

DROP VIEW track_display_durations;
ALTER VIEW track_scanned_durations RENAME TO track_display_durations;

DROP VIEW catalog_automatic_values,catalog_owned_field_values,catalog_layer_values;

-- 按 0119、0120 的顺序重建末尾三列，按修正记录主键恢复原有的扫描依据和自动值槽。
CREATE TEMP TABLE saved_correction_basis ON COMMIT DROP AS
SELECT id,scan_basis,previous_auto_slot FROM curation_correction_values
WHERE scan_basis IS NOT NULL OR previous_auto_slot IS NOT NULL;
ALTER TABLE curation_correction_values DROP COLUMN scan_basis, DROP COLUMN previous_auto_slot;
ALTER TABLE curation_correction_values ADD COLUMN display_value text,
    ADD COLUMN scan_basis jsonb, ADD COLUMN previous_auto_slot jsonb;
UPDATE curation_correction_values v SET scan_basis=s.scan_basis, previous_auto_slot=s.previous_auto_slot
FROM saved_correction_basis s WHERE s.id=v.id;

-- 仅回填仍由当前目录范围持有的线索。原文、出处、操作快照与撤销标记继续按原样保存。
WITH current_values AS (
    SELECT v.id, v.field, v.value
    FROM curation_correction_values v
    JOIN curation_correction_scopes s USING (directory_key, source_digest, operation_id)
    WHERE v.field IN ('album_type', 'medium') AND v.track_id IS NULL
      AND v.withdrawn_by IS NULL AND v.release_id = ANY(s.release_ids)
), normalized AS (
    SELECT id, CASE field
        WHEN 'album_type' THEN (
            SELECT name FROM unnest(ARRAY['Album','Single','EP','Broadcast','Other','Compilation','Soundtrack',
                'Spokenword','Interview','Audiobook','Audio drama','Live','Remix','DJ-mix','Mixtape/Street',
                'Demo','Field recording']) AS types(name) WHERE lower(name) = lower(btrim(value)))
        WHEN 'medium' THEN CASE token
            WHEN 'web-dl' THEN 'web' WHEN 'webdl' THEN 'web' WHEN 'download' THEN 'web' WHEN 'digital' THEN 'web'
            WHEN 'compact disc' THEN 'cd' ELSE nullif(token, '') END
        END AS display_value
    FROM current_values
    CROSS JOIN LATERAL (SELECT replace(lower(btrim(regexp_replace(value, '[[:space:]]+', ' ', 'g'))), '_', '-') AS token) norm
)
UPDATE curation_correction_values v SET display_value = n.display_value
FROM normalized n WHERE n.id = v.id AND n.display_value IS NOT NULL;

-- 专辑类型优先选标签引文，同级按记录顺序取最新值。介质沿用最新值。
CREATE VIEW catalog_model_display_values AS
SELECT DISTINCT ON (v.release_id, v.field)
       v.release_id, v.field, v.display_value
FROM curation_correction_values v
JOIN curation_correction_scopes s USING (directory_key, source_digest, operation_id)
WHERE v.track_id IS NULL AND v.withdrawn_by IS NULL AND v.display_value IS NOT NULL
  AND v.release_id = ANY(s.release_ids)
ORDER BY v.release_id, v.field, (v.field = 'album_type' AND v.sources @? '$[*].tag') DESC, v.id DESC;

CREATE VIEW catalog_scoped_model_fields AS
SELECT v.id, v.release_id, v.track_id, coalesce(v.display_field, CASE v.field
           WHEN 'album' THEN 'title' WHEN 'medium' THEN 'media_type' ELSE v.field END) AS field,
       CASE WHEN v.field='album_type' THEN jsonb_build_array(v.display_value)
            WHEN v.field='medium' THEN to_jsonb(v.display_value)
            WHEN v.field='year' THEN to_jsonb(v.value::integer)
            ELSE to_jsonb(v.value) END AS value,
       v.operation_id, v.scan_basis, v.sources @? '$[*].tag' AS cited_tag
FROM curation_correction_values v JOIN curation_correction_scopes s
    USING (directory_key, source_digest, operation_id)
WHERE v.release_id=ANY(s.release_ids) AND v.withdrawn_by IS NULL
  AND (v.field IN ('album','album_artist','year','edition','catalog_number','barcode','title','artist')
       OR v.field IN ('album_type','medium') AND v.display_value IS NOT NULL);

CREATE VIEW catalog_release_stored_fields AS
SELECT release_id, CASE field WHEN 'album_types' THEN 'album_type' ELSE field END AS field,
       mode,value,operation_id,scan_basis,writer_level,source,false AS model
FROM release_external_values
UNION ALL
SELECT release_id, CASE field WHEN 'album_types' THEN 'album_type' ELSE field END,
       mode,value,operation_id,scan_basis,writer_level,source,true
FROM release_unscoped_model_values;

CREATE VIEW catalog_release_field_candidates AS
SELECT a.*, false AS cited_tag, 0::bigint AS correction_id, o.created_at
FROM catalog_release_stored_fields a LEFT JOIN operations o ON o.id=a.operation_id
WHERE NOT (a.model AND o.origin->>'mode' IS NOT DISTINCT FROM 'model_correction' AND EXISTS (
    SELECT FROM curation_correction_values v WHERE v.operation_id=a.operation_id
      AND v.release_id=a.release_id AND v.track_id IS NULL AND v.display_field=a.field
      AND (v.withdrawn_by IS NOT NULL OR NOT EXISTS (
          SELECT FROM curation_correction_scopes s WHERE (s.directory_key,s.source_digest,s.operation_id)=
                (v.directory_key,v.source_digest,v.operation_id) AND v.release_id=ANY(s.release_ids)))))
UNION ALL
SELECT v.release_id,v.field,'set',v.value,v.operation_id,v.scan_basis,1::smallint,
       o.origin->>'provider',true,v.cited_tag,v.id,o.created_at
FROM catalog_scoped_model_fields v JOIN operations o ON o.id=v.operation_id
JOIN releases base ON base.id=v.release_id
WHERE (v.scan_basis IS NULL OR v.scan_basis=to_jsonb(base)->v.field) AND v.track_id IS NULL;

CREATE VIEW catalog_release_automatic_fields AS
SELECT DISTINCT ON (release_id,field) release_id,field,mode,value,operation_id,scan_basis,writer_level,source,model,
       CASE WHEN jsonb_typeof(value)='string' THEN value #>> '{}' END AS text_value,
       CASE WHEN field='year' THEN (value #>> '{}')::integer END AS year_value,
       CASE WHEN jsonb_typeof(value)='array' THEN ARRAY(SELECT jsonb_array_elements_text(value)) END AS list_value
FROM catalog_release_field_candidates
ORDER BY release_id,field,model DESC,cited_tag DESC,created_at DESC,correction_id DESC,source;

CREATE VIEW catalog_track_stored_fields AS
SELECT track_id, CASE field WHEN 'album_types' THEN 'album_type' ELSE field END AS field,
       mode,value,operation_id,scan_basis,writer_level,source,false AS model
FROM track_external_values
UNION ALL
SELECT track_id, CASE field WHEN 'album_types' THEN 'album_type' ELSE field END,
       mode,value,operation_id,scan_basis,writer_level,source,true
FROM track_unscoped_model_values;

CREATE VIEW catalog_track_field_candidates AS
SELECT a.*, false AS cited_tag, 0::bigint AS correction_id, o.created_at
FROM catalog_track_stored_fields a LEFT JOIN operations o ON o.id=a.operation_id
WHERE NOT (a.model AND o.origin->>'mode' IS NOT DISTINCT FROM 'model_correction' AND EXISTS (
    SELECT FROM curation_correction_values v WHERE v.operation_id=a.operation_id
      AND v.track_id=a.track_id AND v.display_field=a.field
      AND (v.withdrawn_by IS NOT NULL OR NOT EXISTS (
          SELECT FROM curation_correction_scopes s WHERE (s.directory_key,s.source_digest,s.operation_id)=
                (v.directory_key,v.source_digest,v.operation_id) AND v.release_id=ANY(s.release_ids)))))
UNION ALL
SELECT v.track_id,v.field,'set',v.value,v.operation_id,v.scan_basis,1::smallint,
       o.origin->>'provider',true,v.cited_tag,v.id,o.created_at
FROM catalog_scoped_model_fields v JOIN operations o ON o.id=v.operation_id
JOIN tracks base ON base.id=v.track_id
WHERE (v.scan_basis IS NULL OR v.scan_basis=to_jsonb(base)->v.field) AND v.track_id IS NOT NULL;

CREATE VIEW catalog_track_automatic_fields AS
SELECT DISTINCT ON (track_id,field) track_id,field,mode,value,operation_id,scan_basis,writer_level,source,model,
       CASE WHEN jsonb_typeof(value)='string' THEN value #>> '{}' END AS text_value,
       CASE WHEN field='year' THEN (value #>> '{}')::integer END AS year_value,
       CASE WHEN jsonb_typeof(value)='array' THEN ARRAY(SELECT jsonb_array_elements_text(value)) END AS list_value
FROM catalog_track_field_candidates
ORDER BY track_id,field,model DESC,cited_tag DESC,created_at DESC,correction_id DESC,source;

CREATE VIEW catalog_release_display_fields AS
SELECT a.* FROM catalog_release_automatic_fields a JOIN releases r ON r.id=a.release_id
WHERE a.model OR catalog_release_external_gap(r,a.field);

CREATE VIEW catalog_track_display_fields AS
SELECT a.* FROM catalog_track_automatic_fields a JOIN tracks t ON t.id=a.track_id
WHERE a.model OR catalog_track_external_gap(t,a.field);

CREATE OR REPLACE VIEW release_governed_values AS
SELECT r.id,r.group_id,coalesce(v.fields->>'title',r.title) AS title,
       coalesce(v.fields->>'album_artist',r.artist) AS artist,
       r.created_at,r.source_root_id,r.relative_directory,r.candidate_anchor,r.candidate_kind,
       coalesce(v.fields->>'album_artist',r.album_artist) AS album_artist,
       CASE WHEN v.fields ? 'year' THEN (v.fields->>'year')::integer ELSE r.year END AS year,
       CASE WHEN v.fields ? 'source_type' THEN v.fields->>'source_type' ELSE r.source_type END AS source_type,
       CASE WHEN v.fields ? 'media_type' THEN v.fields->>'media_type' ELSE r.media_type END AS media_type,
       CASE WHEN v.fields ? 'genre' THEN ARRAY(SELECT jsonb_array_elements_text(nullif(v.fields->'genre','null'))) ELSE r.genres END AS genres,
       CASE WHEN v.fields ? 'catalog_number' THEN v.fields->>'catalog_number' ELSE r.catalog_number END AS catalog_number,
       CASE WHEN v.fields ? 'edition' THEN v.fields->>'edition' ELSE r.edition END AS edition,
       CASE WHEN v.fields ? 'label' THEN v.fields->>'label' ELSE r.label END AS label,
       CASE WHEN v.fields ? 'barcode' THEN v.fields->>'barcode' ELSE r.barcode END AS barcode,
       r.edit_revision,CASE WHEN v.fields ? 'album_types' THEN ARRAY(SELECT jsonb_array_elements_text(nullif(v.fields->'album_types','null'))) ELSE r.album_types END AS album_types
FROM releases r CROSS JOIN LATERAL (
    SELECT jsonb_object_agg(field,value ORDER BY manual) AS fields FROM (
        SELECT CASE field WHEN 'album_type' THEN 'album_types' ELSE field END AS field,value,false AS manual FROM catalog_release_display_fields WHERE release_id=r.id
        UNION ALL SELECT field,value,true
        FROM release_corrections WHERE release_id=r.id
    ) layers
) v;

CREATE OR REPLACE VIEW release_effective AS SELECT * FROM release_governed_values;
CREATE OR REPLACE VIEW track_effective AS
SELECT t.id, t.medium_id, t.position,
       COALESCE(ct.value #>> '{}', atitle.text_value, t.title) AS title,
       COALESCE(ca.value #>> '{}', aa.text_value, t.artist) AS artist,
       t.disc_number, t.source_root_id, t.relative_path, t.source_status, t.observed_at,
       t.source_kind, t.source_identity, t.duration_seconds, t.codec, t.sample_rate, t.channels, t.bitrate,
       t.cue_sheet_path, t.cue_parent_relative_path, t.cue_referenced_file, t.cue_index_frames,
       t.cue_end_frames, t.cue_isrc, t.bit_depth, t.content_fingerprint, t.source_size, t.source_modified_at,
       t.lyrics, t.lyrics_source, t.work_title, t.work_catalog, t.work_index,
       t.movement_number, t.movement_title, t.work_source, t.edit_revision, t.scan_tags, t.sort_position
FROM tracks t
LEFT JOIN track_corrections ct ON ct.track_id=t.id AND ct.field='title'
LEFT JOIN track_corrections ca ON ca.track_id=t.id AND ca.field='artist'
LEFT JOIN catalog_track_display_fields atitle ON atitle.track_id=t.id AND atitle.field='title'
LEFT JOIN catalog_track_display_fields aa ON aa.track_id=t.id AND aa.field='artist';


DROP TABLE catalog_field_layers;
DROP FUNCTION catalog_unscoped_context(uuid,uuid,uuid,text,smallint);
DROP FUNCTION catalog_release_scan_fields(releases),catalog_track_scan_fields(tracks,media);
ALTER TABLE release_external_values DROP CONSTRAINT release_external_values_snapshot_id_fkey;
ALTER TABLE track_external_values DROP CONSTRAINT track_external_values_snapshot_id_fkey;
ALTER TABLE track_external_lyrics DROP COLUMN scan_basis;
