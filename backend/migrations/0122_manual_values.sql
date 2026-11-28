-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

ALTER TABLE release_corrections
    DROP CONSTRAINT release_corrections_field_ck,
    DROP CONSTRAINT release_corrections_required_field_ck,
    DROP CONSTRAINT release_corrections_value_ck,
    ADD COLUMN value jsonb;
UPDATE release_corrections SET value=coalesce(to_jsonb(text_value),to_jsonb(year_value),to_jsonb(list_value)),
    field=CASE WHEN field='album_type' THEN 'album_types' ELSE field END;

ALTER TABLE track_corrections
    DROP CONSTRAINT track_corrections_field_ck,
    DROP CONSTRAINT track_corrections_value_ck,
    DROP CONSTRAINT track_corrections_mode_ck,
    ADD COLUMN value jsonb;
UPDATE track_corrections SET value=to_jsonb(text_value);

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

ALTER TABLE release_corrections DROP COLUMN text_value, DROP COLUMN year_value, DROP COLUMN list_value,
    ADD CONSTRAINT release_corrections_value_ck CHECK (
        (mode='null' AND value IS NULL) OR (mode='set' AND value IS NOT NULL AND value <> 'null'::jsonb));
ALTER TABLE track_corrections DROP COLUMN text_value,
    ADD CONSTRAINT track_corrections_mode_ck CHECK (mode IN ('set','null')),
    ADD CONSTRAINT track_corrections_value_ck CHECK (
        (mode='null' AND value IS NULL) OR (mode='set' AND value IS NOT NULL AND value <> 'null'::jsonb));
