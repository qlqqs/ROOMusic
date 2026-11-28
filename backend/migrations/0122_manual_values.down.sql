-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 旧结构无法表示新增字段的人工意图。回退删除这些行，操作记录保留。
DELETE FROM release_corrections WHERE field NOT IN ('title','album_artist','year','genre','label','catalog_number','edition','barcode','album_types');
DELETE FROM track_corrections WHERE field NOT IN ('title','artist') OR mode='null';

-- 还原 operation_id 相对各值列的顺序，保留整行读取的结构。
ALTER TABLE release_corrections RENAME COLUMN operation_id TO saved_operation_id;
ALTER TABLE track_corrections RENAME COLUMN operation_id TO saved_operation_id;
ALTER TABLE release_corrections DROP CONSTRAINT release_corrections_value_ck,
    ADD COLUMN text_value text, ADD COLUMN year_value integer, ADD COLUMN operation_id uuid, ADD COLUMN list_value text[];
UPDATE release_corrections SET operation_id=saved_operation_id,
    field=CASE field WHEN 'album_types' THEN 'album_type' ELSE field END,
    text_value=CASE WHEN jsonb_typeof(value)='string' THEN value #>> '{}' END,
    year_value=CASE WHEN field='year' THEN (value #>> '{}')::integer END,
    list_value=CASE WHEN jsonb_typeof(value)='array' THEN ARRAY(SELECT jsonb_array_elements_text(value)) END;
ALTER TABLE track_corrections DROP CONSTRAINT track_corrections_value_ck, DROP CONSTRAINT track_corrections_mode_ck,
    ADD COLUMN text_value text, ADD COLUMN operation_id uuid;
UPDATE track_corrections SET operation_id=saved_operation_id,text_value=value #>> '{}';

CREATE OR REPLACE VIEW release_governed_values AS
SELECT r.id,r.group_id,coalesce(v.fields->>'title',r.title) AS title,
       coalesce(v.fields->>'album_artist',r.artist) AS artist,
       r.created_at,r.source_root_id,r.relative_directory,r.candidate_anchor,r.candidate_kind,
       coalesce(v.fields->>'album_artist',r.album_artist) AS album_artist,
       CASE WHEN v.fields ? 'year' THEN (v.fields->>'year')::integer ELSE r.year END AS year,
       r.source_type,coalesce(v.fields->>'media_type',r.media_type) AS media_type,
       CASE WHEN v.fields ? 'genre' THEN ARRAY(SELECT jsonb_array_elements_text(nullif(v.fields->'genre','null'))) ELSE r.genres END AS genres,
       CASE WHEN v.fields ? 'catalog_number' THEN v.fields->>'catalog_number' ELSE r.catalog_number END AS catalog_number,
       CASE WHEN v.fields ? 'edition' THEN v.fields->>'edition' ELSE r.edition END AS edition,
       CASE WHEN v.fields ? 'label' THEN v.fields->>'label' ELSE r.label END AS label,
       CASE WHEN v.fields ? 'barcode' THEN v.fields->>'barcode' ELSE r.barcode END AS barcode,
       r.edit_revision,CASE WHEN v.fields ? 'album_type' THEN ARRAY(SELECT jsonb_array_elements_text(nullif(v.fields->'album_type','null'))) ELSE r.album_types END AS album_types
FROM releases r CROSS JOIN LATERAL (
    SELECT jsonb_object_agg(field,value ORDER BY manual) AS fields FROM (
        SELECT field,value,false AS manual FROM catalog_release_display_fields WHERE release_id=r.id
        UNION ALL SELECT field,coalesce(to_jsonb(text_value),to_jsonb(year_value),to_jsonb(list_value)),true
        FROM release_corrections WHERE release_id=r.id
    ) layers
) v;

CREATE OR REPLACE VIEW release_effective AS SELECT * FROM release_governed_values;
CREATE OR REPLACE VIEW track_effective AS
SELECT t.id, t.medium_id, t.position,
       COALESCE(ct.text_value, atitle.text_value, t.title) AS title,
       COALESCE(ca.text_value, aa.text_value, t.artist) AS artist,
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

ALTER TABLE track_corrections DROP COLUMN saved_operation_id;
ALTER TABLE track_corrections DROP COLUMN value, ALTER COLUMN operation_id SET NOT NULL,
    ADD FOREIGN KEY (operation_id) REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED, ALTER COLUMN text_value SET NOT NULL,
    ADD CONSTRAINT track_corrections_field_ck CHECK (field IN ('title','artist')),
    ADD CONSTRAINT track_corrections_mode_ck CHECK (mode='set'),
    ADD CONSTRAINT track_corrections_value_ck CHECK (btrim(text_value) <> '' AND octet_length(text_value) <= 4096);
ALTER TABLE release_corrections DROP COLUMN saved_operation_id;
ALTER TABLE release_corrections DROP COLUMN value, ALTER COLUMN operation_id SET NOT NULL,
    ADD FOREIGN KEY (operation_id) REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    ADD CONSTRAINT release_corrections_required_field_ck CHECK (NOT (field IN ('title', 'album_artist') AND mode = 'null')),
    ADD CONSTRAINT release_corrections_field_ck CHECK (field IN ('title', 'album_artist', 'year', 'genre', 'label', 'catalog_number', 'edition', 'barcode', 'album_type')),
    ADD CONSTRAINT release_corrections_value_ck CHECK (
        (mode = 'null' AND text_value IS NULL AND year_value IS NULL AND list_value IS NULL)
        OR (mode = 'set' AND field = 'year' AND text_value IS NULL AND list_value IS NULL AND year_value BETWEEN 1 AND 9999)
        OR (mode = 'set' AND field = 'genre' AND text_value IS NULL AND year_value IS NULL
            AND list_value IS NOT NULL AND cardinality(list_value) BETWEEN 1 AND 20 AND array_position(list_value, NULL) IS NULL)
        OR (mode = 'set' AND field = 'album_type' AND text_value IS NULL AND year_value IS NULL
            AND list_value IS NOT NULL AND cardinality(list_value) BETWEEN 1 AND 13 AND array_position(list_value, NULL) IS NULL)
        OR (mode = 'set' AND field NOT IN ('year', 'genre', 'album_type') AND year_value IS NULL AND list_value IS NULL
            AND text_value IS NOT NULL AND BTRIM(text_value) <> '' AND OCTET_LENGTH(text_value) <= 4096)
    );
