-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

CREATE TABLE release_auto_values (
    release_id UUID NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
    field TEXT NOT NULL,
    mode TEXT NOT NULL,
    text_value TEXT,
    year_value INTEGER,
    list_value TEXT[],
    operation_id UUID NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    PRIMARY KEY (release_id, field),
    CONSTRAINT release_auto_values_field_ck CHECK (field IN ('title', 'album_artist', 'year', 'genre', 'label', 'catalog_number', 'edition', 'barcode')),
    CONSTRAINT release_auto_values_mode_ck CHECK (mode IN ('set', 'null')),
    CONSTRAINT release_auto_values_required_field_ck CHECK (NOT (field IN ('title', 'album_artist') AND mode = 'null')),
    CONSTRAINT release_auto_values_value_ck CHECK (
        (mode = 'null' AND text_value IS NULL AND year_value IS NULL AND list_value IS NULL)
        OR (mode = 'set' AND field = 'year' AND text_value IS NULL AND list_value IS NULL AND year_value BETWEEN 1 AND 9999)
        OR (mode = 'set' AND field = 'genre' AND text_value IS NULL AND year_value IS NULL
            AND list_value IS NOT NULL AND cardinality(list_value) BETWEEN 1 AND 20 AND array_position(list_value, NULL) IS NULL)
        OR (mode = 'set' AND field NOT IN ('year', 'genre') AND year_value IS NULL AND list_value IS NULL
            AND text_value IS NOT NULL AND BTRIM(text_value) <> '' AND OCTET_LENGTH(text_value) <= 4096)
    )
);

CREATE TABLE track_auto_values (
    track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    field TEXT NOT NULL,
    mode TEXT NOT NULL,
    text_value TEXT NOT NULL,
    operation_id UUID NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    PRIMARY KEY (track_id, field),
    CONSTRAINT track_auto_values_field_ck CHECK (field IN ('title','artist')),
    CONSTRAINT track_auto_values_mode_ck CHECK (mode = 'set'),
    CONSTRAINT track_auto_values_value_ck CHECK (btrim(text_value) <> '' AND octet_length(text_value) <= 4096)
);

ALTER TABLE release_auto_values
    ADD COLUMN writer_level SMALLINT CHECK (writer_level BETWEEN 1 AND 4),
    ADD COLUMN scan_basis JSONB;

ALTER TABLE track_auto_values
    ADD COLUMN writer_level SMALLINT CHECK (writer_level BETWEEN 1 AND 4),
    ADD COLUMN scan_basis JSONB;

ALTER TABLE release_auto_values
    DROP CONSTRAINT release_auto_values_field_ck,
    DROP CONSTRAINT release_auto_values_value_ck,
    ADD CONSTRAINT release_auto_values_field_ck CHECK (field IN ('title', 'album_artist', 'year', 'genre', 'label', 'catalog_number', 'edition', 'barcode', 'album_type')),
    ADD CONSTRAINT release_auto_values_value_ck CHECK (
        (mode = 'null' AND text_value IS NULL AND year_value IS NULL AND list_value IS NULL)
        OR (mode = 'set' AND field = 'year' AND text_value IS NULL AND list_value IS NULL AND year_value BETWEEN 1 AND 9999)
        OR (mode = 'set' AND field = 'genre' AND text_value IS NULL AND year_value IS NULL
            AND list_value IS NOT NULL AND cardinality(list_value) BETWEEN 1 AND 20 AND array_position(list_value, NULL) IS NULL)
        OR (mode = 'set' AND field = 'album_type' AND text_value IS NULL AND year_value IS NULL
            AND list_value IS NOT NULL AND cardinality(list_value) BETWEEN 1 AND 13 AND array_position(list_value, NULL) IS NULL)
        OR (mode = 'set' AND field NOT IN ('year', 'genre', 'album_type') AND year_value IS NULL AND list_value IS NULL
            AND text_value IS NOT NULL AND BTRIM(text_value) <> '' AND OCTET_LENGTH(text_value) <= 4096)
    );


-- 旧版本每个字段只有一个位置。只合入旧版本能表达的字段，原来没有复制的线索不生成旧行。
INSERT INTO release_auto_values(release_id,field,mode,text_value,year_value,list_value,operation_id,writer_level,scan_basis)
SELECT DISTINCT ON (release_id,field) release_id,field,mode,
       CASE WHEN jsonb_typeof(value)='string' THEN value #>> '{}' END,
       CASE WHEN field='year' THEN (value #>> '{}')::integer END,
       CASE WHEN jsonb_typeof(value)='array' THEN ARRAY(SELECT jsonb_array_elements_text(value)) END,
       owner,level,scan_basis
FROM (
    SELECT release_id,field,mode,value,operation_id AS owner,writer_level AS level,scan_basis
    FROM catalog_release_stored_fields
    UNION ALL
    SELECT v.release_id,v.field,'set',v.value,coalesce((c.previous_auto_slot->>'operation_id')::uuid,v.operation_id),
           CASE WHEN c.previous_auto_slot IS NULL THEN 1 ELSE (c.previous_auto_slot->>'writer_level')::smallint END,
           CASE WHEN c.previous_auto_slot IS NULL THEN v.scan_basis ELSE c.previous_auto_slot->'scan_basis' END
    FROM catalog_scoped_model_fields v JOIN curation_correction_values c USING(id)
    WHERE v.track_id IS NULL AND (c.previous_auto_slot IS NOT NULL OR c.scan_basis IS NOT NULL)
) slots JOIN operations o ON o.id=slots.owner
WHERE field IN ('title','album_artist','year','genre','album_type','label','catalog_number','edition','barcode') ORDER BY release_id,field,o.created_at DESC,o.id DESC;

-- 旧版本每个字段只有一个位置。只合入旧版本能表达的字段，原来没有复制的线索不生成旧行。
INSERT INTO track_auto_values(track_id,field,mode,text_value,operation_id,writer_level,scan_basis)
SELECT DISTINCT ON (track_id,field) track_id,field,mode,
       CASE WHEN jsonb_typeof(value)='string' THEN value #>> '{}' END,
       owner,level,scan_basis
FROM (
    SELECT track_id,field,mode,value,operation_id AS owner,writer_level AS level,scan_basis
    FROM catalog_track_stored_fields
    UNION ALL
    SELECT v.track_id,v.field,'set',v.value,coalesce((c.previous_auto_slot->>'operation_id')::uuid,v.operation_id),
           CASE WHEN c.previous_auto_slot IS NULL THEN 1 ELSE (c.previous_auto_slot->>'writer_level')::smallint END,
           CASE WHEN c.previous_auto_slot IS NULL THEN v.scan_basis ELSE c.previous_auto_slot->'scan_basis' END
    FROM catalog_scoped_model_fields v JOIN curation_correction_values c USING(id)
    WHERE v.track_id IS NOT NULL AND (c.previous_auto_slot IS NOT NULL OR c.scan_basis IS NOT NULL)
) slots JOIN operations o ON o.id=slots.owner
WHERE field IN ('title','artist') ORDER BY track_id,field,o.created_at DESC,o.id DESC;

CREATE OR REPLACE VIEW release_governed_values AS
SELECT
    r.id,
    r.group_id,
    COALESCE(c_title.text_value, a_title.text_value, r.title) AS title,
    COALESCE(c_album_artist.text_value, a_album_artist.text_value, r.artist) AS artist,
    r.created_at,
    r.source_root_id,
    r.relative_directory,
    r.candidate_anchor,
    r.candidate_kind,
    COALESCE(c_album_artist.text_value, a_album_artist.text_value, r.album_artist) AS album_artist,
    CASE WHEN c_year.release_id IS NOT NULL THEN c_year.year_value
         WHEN a_year.release_id IS NOT NULL THEN a_year.year_value ELSE r.year END AS year,
    r.source_type,
    r.media_type,
    CASE WHEN c_genre.release_id IS NOT NULL THEN COALESCE(c_genre.list_value, '{}'::text[])
         WHEN a_genre.release_id IS NOT NULL THEN COALESCE(a_genre.list_value, '{}'::text[]) ELSE r.genres END AS genres,
    CASE WHEN c_catalog_number.release_id IS NOT NULL THEN c_catalog_number.text_value
         WHEN a_catalog_number.release_id IS NOT NULL THEN a_catalog_number.text_value ELSE r.catalog_number END AS catalog_number,
    CASE WHEN c_edition.release_id IS NOT NULL THEN c_edition.text_value
         WHEN a_edition.release_id IS NOT NULL THEN a_edition.text_value ELSE r.edition END AS edition,
    CASE WHEN c_label.release_id IS NOT NULL THEN c_label.text_value
         WHEN a_label.release_id IS NOT NULL THEN a_label.text_value ELSE r.label END AS label,
    CASE WHEN c_barcode.release_id IS NOT NULL THEN c_barcode.text_value
         WHEN a_barcode.release_id IS NOT NULL THEN a_barcode.text_value ELSE r.barcode END AS barcode,
    r.edit_revision,
    CASE WHEN c_type.release_id IS NOT NULL THEN COALESCE(c_type.list_value, '{}'::text[])
         WHEN a_type.release_id IS NOT NULL THEN COALESCE(a_type.list_value, '{}'::text[]) ELSE r.album_types END AS album_types
FROM releases r
LEFT JOIN release_corrections c_title ON c_title.release_id = r.id AND c_title.field = 'title'
LEFT JOIN release_corrections c_album_artist ON c_album_artist.release_id = r.id AND c_album_artist.field = 'album_artist'
LEFT JOIN release_corrections c_year ON c_year.release_id = r.id AND c_year.field = 'year'
LEFT JOIN release_corrections c_genre ON c_genre.release_id = r.id AND c_genre.field = 'genre'
LEFT JOIN release_corrections c_catalog_number ON c_catalog_number.release_id = r.id AND c_catalog_number.field = 'catalog_number'
LEFT JOIN release_corrections c_edition ON c_edition.release_id = r.id AND c_edition.field = 'edition'
LEFT JOIN release_corrections c_label ON c_label.release_id = r.id AND c_label.field = 'label'
LEFT JOIN release_corrections c_barcode ON c_barcode.release_id = r.id AND c_barcode.field = 'barcode'
LEFT JOIN release_auto_values a_title ON a_title.release_id = r.id AND a_title.field = 'title'
LEFT JOIN release_auto_values a_album_artist ON a_album_artist.release_id = r.id AND a_album_artist.field = 'album_artist'
LEFT JOIN release_auto_values a_year ON a_year.release_id = r.id AND a_year.field = 'year'
LEFT JOIN release_auto_values a_genre ON a_genre.release_id = r.id AND a_genre.field = 'genre'
LEFT JOIN release_auto_values a_catalog_number ON a_catalog_number.release_id = r.id AND a_catalog_number.field = 'catalog_number'
LEFT JOIN release_auto_values a_edition ON a_edition.release_id = r.id AND a_edition.field = 'edition'
LEFT JOIN release_auto_values a_label ON a_label.release_id = r.id AND a_label.field = 'label'
LEFT JOIN release_auto_values a_barcode ON a_barcode.release_id = r.id AND a_barcode.field = 'barcode'
LEFT JOIN release_corrections c_type ON c_type.release_id = r.id AND c_type.field = 'album_type'
LEFT JOIN release_auto_values a_type ON a_type.release_id = r.id AND a_type.field = 'album_type';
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
LEFT JOIN track_auto_values atitle ON atitle.track_id=t.id AND atitle.field='title'
LEFT JOIN track_auto_values aa ON aa.track_id=t.id AND aa.field='artist';
CREATE OR REPLACE VIEW release_effective AS
SELECT r.id, r.group_id, r.title, r.artist, r.created_at, r.source_root_id, r.relative_directory,
       r.candidate_anchor, r.candidate_kind, r.album_artist, r.year, r.source_type,
       coalesce((SELECT v.display_value FROM catalog_model_display_values v
                 WHERE v.release_id = r.id AND v.field = 'medium'), r.media_type) AS media_type,
       r.genres, r.catalog_number, r.edition, r.label, r.barcode, r.edit_revision,
       coalesce((SELECT coalesce(m.list_value, '{}'::text[]) FROM release_corrections m
                 WHERE m.release_id = r.id AND m.field = 'album_type'),
                (SELECT ARRAY[v.display_value] FROM catalog_model_display_values v
                 WHERE v.release_id = r.id AND v.field = 'album_type'),
                (SELECT s.album_types FROM releases s WHERE s.id = r.id AND cardinality(s.album_types) > 0),
                r.album_types) AS album_types
FROM release_governed_values r;

DROP VIEW catalog_track_display_fields, catalog_track_automatic_fields, catalog_track_field_candidates, catalog_track_stored_fields;
DROP FUNCTION catalog_track_external_gap(tracks,text);
DROP TABLE track_external_values, track_unscoped_model_values;

DROP VIEW catalog_release_display_fields, catalog_release_automatic_fields, catalog_release_field_candidates, catalog_release_stored_fields;
DROP FUNCTION catalog_release_external_gap(releases,text);
DROP TABLE release_external_values, release_unscoped_model_values;
DROP VIEW catalog_scoped_model_fields;
DROP FUNCTION catalog_has_scan_name(text);
ALTER TABLE curation_correction_values DROP COLUMN previous_auto_slot, DROP COLUMN scan_basis;
DROP FUNCTION catalog_model_writer(integer,jsonb);
