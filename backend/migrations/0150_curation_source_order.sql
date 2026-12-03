CREATE TABLE curation_source_order_versions (
    capability text PRIMARY KEY,
    version bigint NOT NULL DEFAULT 0 CHECK (version >= 0)
);
INSERT INTO curation_source_order_versions(capability) VALUES
    ('identification'), ('cover_art'), ('lyrics'), ('artist_image'), ('artist_bio');

CREATE TABLE curation_source_order (
    capability text NOT NULL REFERENCES curation_source_order_versions(capability),
    source text NOT NULL,
    position integer NOT NULL CHECK (position >= 0),
    PRIMARY KEY (capability, source),
    UNIQUE (capability, position)
);

CREATE FUNCTION curation_order_capabilities(declared jsonb) RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
    SELECT ARRAY(SELECT capability FROM (VALUES
        ('identification', declared ?| ARRAY['album_search','track_search']),
        ('cover_art', declared ? 'cover_art'), ('lyrics', declared ? 'lyrics'),
        ('artist_image', declared ? 'artist_image'), ('artist_bio', declared ? 'artist_bio')
    ) AS supported(capability, present) WHERE present);
$$;

CREATE VIEW curation_plugin_order_sources AS
SELECT capability, 'plugin:' || p.id AS source, p.manifest->>'name' AS name, p.installed_at
FROM source_plugins p CROSS JOIN LATERAL unnest(curation_order_capabilities(p.capabilities)) AS caps(capability);

-- 目录在自己的写事务内读取识别先后，和管理接口共用插件声明及已保存的位置。
CREATE VIEW curation_identification_order AS
SELECT 'musicbrainz' AS source, 0::bigint AS priority
UNION ALL
SELECT p.source, row_number() OVER (ORDER BY o.position NULLS LAST, p.installed_at, p.source)
FROM curation_plugin_order_sources p
LEFT JOIN curation_source_order o USING (capability, source)
WHERE p.capability='identification';

CREATE TABLE catalog_external_order_refresh (
    release_id uuid PRIMARY KEY REFERENCES releases(id) ON DELETE CASCADE
);

CREATE FUNCTION catalog_mark_external_order_refresh() RETURNS void LANGUAGE sql AS $$
    INSERT INTO catalog_external_order_refresh(release_id)
    SELECT release_id FROM release_external_values GROUP BY release_id, field HAVING count(DISTINCT source)>1
    UNION
    SELECT m.release_id FROM (
        SELECT track_id FROM track_external_values GROUP BY track_id, field HAVING count(DISTINCT source)>1
    ) competing JOIN tracks t ON t.id=competing.track_id JOIN media m ON m.id=t.medium_id
    ON CONFLICT DO NOTHING;
$$;

CREATE FUNCTION curation_version_plugin_orders() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    before_caps text[] := '{}';
    after_caps text[] := '{}';
BEGIN
    IF TG_OP <> 'INSERT' THEN
        before_caps := curation_order_capabilities(OLD.capabilities);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        after_caps := curation_order_capabilities(NEW.capabilities);
    END IF;
    IF TG_OP = 'DELETE' THEN
        DELETE FROM curation_source_order WHERE source='plugin:' || OLD.id;
    END IF;
    IF before_caps <> after_caps THEN
        IF ('identification'=ANY(before_caps)) <> ('identification'=ANY(after_caps)) THEN
            -- 与目录字段刷新共用 CATP，标记和来源集合一起提交。
            PERFORM pg_advisory_xact_lock(1128354896, hashtext(current_schema()));
            PERFORM catalog_mark_external_order_refresh();
        END IF;
        UPDATE curation_source_order_versions SET version=version+1
        WHERE (capability=ANY(before_caps)) <> (capability=ANY(after_caps));
    END IF;
    RETURN NULL;
END;
$$;

CREATE TRIGGER curation_plugin_order_change AFTER INSERT OR UPDATE OF capabilities OR DELETE ON source_plugins
FOR EACH ROW EXECUTE FUNCTION curation_version_plugin_orders();

SELECT catalog_mark_external_order_refresh();
