ALTER TABLE releases ADD COLUMN album_types TEXT[] NOT NULL DEFAULT '{}';
ALTER TABLE curation_work_states ADD COLUMN album_type_version SMALLINT NOT NULL DEFAULT 0;
CREATE TABLE curation_album_type_groups (
    group_mbid TEXT NOT NULL,
    rule_version SMALLINT NOT NULL,
    album_types TEXT[] NOT NULL,
    PRIMARY KEY (group_mbid, rule_version)
);

ALTER TABLE release_corrections
    DROP CONSTRAINT release_corrections_field_ck,
    DROP CONSTRAINT release_corrections_value_ck,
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

CREATE OR REPLACE VIEW release_effective AS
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
