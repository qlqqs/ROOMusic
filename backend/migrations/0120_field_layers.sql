-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 范围修正沿用原始出处；拆表前已复制到共用表的记录只保留降级需要的归属信息。
ALTER TABLE curation_correction_values ADD COLUMN scan_basis jsonb,
    ADD COLUMN previous_auto_slot jsonb;

CREATE FUNCTION catalog_model_writer(level integer, origin jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT coalesce(nullif(level,0) IN (1,2), (origin->>'mode' IN ('local_cleanup','model_correction') OR
           origin->>'provider_kind'='model' AND origin->>'provider' IN ('library_evidence','web_search')),false)
$$;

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

CREATE TABLE release_external_values (
    release_id uuid NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
    field text NOT NULL, source text NOT NULL, mode text NOT NULL CHECK (mode IN ('set','null')),
    value jsonb NOT NULL, operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    scan_basis jsonb, writer_level smallint CHECK (writer_level BETWEEN 3 AND 4), snapshot_id uuid,
    PRIMARY KEY (release_id, field, source)
);
CREATE INDEX release_external_values_owner ON release_external_values(operation_id);

CREATE TABLE release_unscoped_model_values (
    release_id uuid NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
    field text NOT NULL, source text NOT NULL, mode text NOT NULL CHECK (mode IN ('set','null')),
    value jsonb NOT NULL, operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    scan_basis jsonb, writer_level smallint CHECK (writer_level BETWEEN 1 AND 2),
    PRIMARY KEY (release_id, field, source)
);
CREATE INDEX release_unscoped_model_values_owner ON release_unscoped_model_values(operation_id);

CREATE TEMP TABLE migrate_release_slots ON COMMIT DROP AS
SELECT a.release_id, a.field, CASE a.field WHEN 'album_type' THEN 'album_types' ELSE a.field END AS storage_field,
       a.mode, coalesce(to_jsonb(a.text_value),to_jsonb(a.year_value),to_jsonb(a.list_value),'null'::jsonb) AS value, a.operation_id, a.scan_basis, a.writer_level,
       coalesce(o.origin->>'provider','') AS source,
       catalog_model_writer(a.writer_level,o.origin) AS model
FROM release_auto_values a JOIN operations o ON o.id=a.operation_id;

WITH matched AS (
    SELECT DISTINCT ON (a.release_id,a.field) v.id, a.operation_id, a.writer_level, a.scan_basis
    FROM migrate_release_slots a JOIN catalog_scoped_model_fields v
      ON v.release_id=a.release_id AND v.field=a.field AND v.value=a.value
    WHERE a.model AND v.track_id IS NULL
    ORDER BY a.release_id,a.field,(v.operation_id=a.operation_id) DESC,v.cited_tag DESC,v.id DESC
)
UPDATE curation_correction_values v SET scan_basis=CASE WHEN v.operation_id=m.operation_id THEN m.scan_basis END,
    previous_auto_slot=jsonb_build_object('operation_id',m.operation_id,'writer_level',m.writer_level)
        || CASE WHEN m.scan_basis IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('scan_basis',m.scan_basis) END
FROM matched m WHERE v.id=m.id;

INSERT INTO release_unscoped_model_values (release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
SELECT release_id,storage_field,source,mode,value,operation_id,scan_basis,writer_level
FROM migrate_release_slots a WHERE model AND NOT EXISTS (
    SELECT FROM curation_correction_values v WHERE v.release_id=a.release_id AND coalesce(v.display_field,CASE v.field WHEN 'album' THEN 'title' WHEN 'medium' THEN 'media_type' ELSE v.field END)=a.field
    AND v.previous_auto_slot->>'operation_id'=a.operation_id::text AND v.track_id IS NULL);

INSERT INTO release_external_values (release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
SELECT release_id,storage_field,source,mode,value,operation_id,scan_basis,writer_level
FROM migrate_release_slots WHERE NOT model;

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

CREATE TABLE track_external_values (
    track_id uuid NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    field text NOT NULL, source text NOT NULL, mode text NOT NULL CHECK (mode IN ('set','null')),
    value jsonb NOT NULL, operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    scan_basis jsonb, writer_level smallint CHECK (writer_level BETWEEN 3 AND 4), snapshot_id uuid,
    PRIMARY KEY (track_id, field, source)
);
CREATE INDEX track_external_values_owner ON track_external_values(operation_id);

CREATE TABLE track_unscoped_model_values (
    track_id uuid NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    field text NOT NULL, source text NOT NULL, mode text NOT NULL CHECK (mode IN ('set','null')),
    value jsonb NOT NULL, operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    scan_basis jsonb, writer_level smallint CHECK (writer_level BETWEEN 1 AND 2),
    PRIMARY KEY (track_id, field, source)
);
CREATE INDEX track_unscoped_model_values_owner ON track_unscoped_model_values(operation_id);

CREATE TEMP TABLE migrate_track_slots ON COMMIT DROP AS
SELECT a.track_id, a.field, CASE a.field WHEN 'album_type' THEN 'album_types' ELSE a.field END AS storage_field,
       a.mode, to_jsonb(a.text_value) AS value, a.operation_id, a.scan_basis, a.writer_level,
       coalesce(o.origin->>'provider','') AS source,
       catalog_model_writer(a.writer_level,o.origin) AS model
FROM track_auto_values a JOIN operations o ON o.id=a.operation_id;

WITH matched AS (
    SELECT DISTINCT ON (a.track_id,a.field) v.id, a.operation_id, a.writer_level, a.scan_basis
    FROM migrate_track_slots a JOIN catalog_scoped_model_fields v
      ON v.track_id=a.track_id AND v.field=a.field AND v.value=a.value
    WHERE a.model
    ORDER BY a.track_id,a.field,(v.operation_id=a.operation_id) DESC,v.cited_tag DESC,v.id DESC
)
UPDATE curation_correction_values v SET scan_basis=CASE WHEN v.operation_id=m.operation_id THEN m.scan_basis END,
    previous_auto_slot=jsonb_build_object('operation_id',m.operation_id,'writer_level',m.writer_level)
        || CASE WHEN m.scan_basis IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('scan_basis',m.scan_basis) END
FROM matched m WHERE v.id=m.id;

INSERT INTO track_unscoped_model_values (track_id,field,source,mode,value,operation_id,scan_basis,writer_level)
SELECT track_id,storage_field,source,mode,value,operation_id,scan_basis,writer_level
FROM migrate_track_slots a WHERE model AND NOT EXISTS (
    SELECT FROM curation_correction_values v WHERE v.track_id=a.track_id AND coalesce(v.display_field,v.field)=a.field
    AND v.previous_auto_slot->>'operation_id'=a.operation_id::text);

INSERT INTO track_external_values (track_id,field,source,mode,value,operation_id,scan_basis,writer_level)
SELECT track_id,storage_field,source,mode,value,operation_id,scan_basis,writer_level
FROM migrate_track_slots WHERE NOT model;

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


-- 显示层只在扫描字段为空时采用外部值。标题、艺人的占位文字也表示空缺。
CREATE FUNCTION catalog_has_scan_name(name text) RETURNS boolean LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT nullif(btrim(name),'') IS NOT NULL AND normalize(btrim(name),NFKC) !~*
        '^(unknown([ _-]*(artist|album))?|<unknown>|未知(歌手|艺人|艺术家|专辑|藝人|藝術家|專輯)?|(audio[ _.-]*)?track[ _.#-]*[0-9]+|音[轨軌][ _.#-]*[0-9]+)$'
$$;

CREATE FUNCTION catalog_release_external_gap(r releases, field_name text) RETURNS boolean
LANGUAGE sql STABLE PARALLEL SAFE AS $$
    SELECT CASE field_name
    WHEN 'album_artist' THEN NOT catalog_has_scan_name(r.album_artist)
    WHEN 'title' THEN NOT catalog_has_scan_name(r.title)
    WHEN 'genre' THEN cardinality(r.genres)=0
    WHEN 'album_type' THEN cardinality(r.album_types)=0
    WHEN 'year' THEN r.year IS NULL
    WHEN 'label' THEN nullif(r.label,'') IS NULL
    WHEN 'edition' THEN nullif(r.edition,'') IS NULL
    WHEN 'catalog_number' THEN nullif(r.catalog_number,'') IS NULL
    WHEN 'barcode' THEN nullif(r.barcode,'') IS NULL END
    OR field_name IN ('title','album_artist') AND EXISTS (
        SELECT FROM release_field_decisions d WHERE d.release_id=r.id AND d.field_key=field_name
          AND d.selected_value=to_jsonb(r)->field_name
          AND d.selected_source IN ('garbled','default_fallback','display_fallback','compilation'))
$$;

CREATE VIEW catalog_release_display_fields AS
SELECT a.* FROM catalog_release_automatic_fields a JOIN releases r ON r.id=a.release_id
WHERE a.model OR catalog_release_external_gap(r,a.field);

CREATE FUNCTION catalog_track_external_gap(t tracks, field_name text) RETURNS boolean
LANGUAGE sql STABLE PARALLEL SAFE AS $$
    SELECT CASE field_name WHEN 'title' THEN NOT catalog_has_scan_name(t.title)
                              WHEN 'artist' THEN NOT catalog_has_scan_name(t.artist) END
    OR field_name IN ('title','artist') AND EXISTS (
        SELECT FROM track_observations obs WHERE obs.track_id=t.id AND obs.field_name=$2
          AND obs.value=to_jsonb(t)->>$2
          AND obs.source_kind IN ('garbled','default_fallback','display_fallback','compilation'))
$$;

CREATE VIEW catalog_track_display_fields AS
SELECT a.* FROM catalog_track_automatic_fields a JOIN tracks t ON t.id=a.track_id
WHERE a.model OR catalog_track_external_gap(t,a.field);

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

DROP TABLE release_auto_values,track_auto_values;
