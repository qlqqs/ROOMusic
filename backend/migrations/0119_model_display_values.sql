ALTER TABLE curation_correction_values ADD COLUMN display_value text;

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

ALTER VIEW release_effective RENAME TO release_governed_values;
CREATE VIEW release_effective AS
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
