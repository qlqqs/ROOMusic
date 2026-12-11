CREATE TABLE local_scope_keys (
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    scope_key text NOT NULL
);
CREATE INDEX local_scope_keys_release ON local_scope_keys(release_id);
CREATE INDEX local_scope_keys_lookup ON local_scope_keys(md5(scope_key));

CREATE TABLE local_scope_key_state (
    release_id uuid PRIMARY KEY REFERENCES releases ON DELETE CASCADE
);
CREATE TABLE local_scope_dirty (
    release_id uuid PRIMARY KEY,
    generation bigint NOT NULL DEFAULT 1
);
CREATE TABLE local_scope_key_version (
    id boolean PRIMARY KEY CHECK (id),
    version text NOT NULL
);

-- 每个输入只声明参与归组的投影。UPDATE 对两份转换表求对称差，
-- 同时保留移动前后的目标；单条语句内每个发行只增加一次代次。
-- curation_review_values 是视图，待核实资格由最后两张基表共同决定。
DO $setup$
DECLARE
    src record;
    event text;
    transition text;
    changed text;
    old_projection text;
    new_projection text;
    fn text;
BEGIN
    FOR src IN SELECT * FROM (VALUES
        ('tracks', 'id, medium_id, source_root_id, relative_path, cue_parent_relative_path, source_status, sort_position, position',
         'true', 'SELECT m.release_id FROM changed c JOIN media m ON m.id=c.medium_id'),
        ('media', 'id, release_id, position', 'true', 'SELECT release_id FROM changed'),
        ('releases', 'id, artist', 'true', 'SELECT id FROM changed'),
        ('track_observations', 'track_id, value, source_kind, inferred', 'field_name=''album''',
         'SELECT m.release_id FROM changed c JOIN tracks t ON t.id=c.track_id JOIN media m ON m.id=t.medium_id'),
        ('catalog_field_layers', 'release_id, track_id, field, layer, source, rank, value, operation_id',
         'valid AND layer IN (''manual'',''model'',''scan'') AND ((track_id IS NULL AND field=''album_artist'') OR (track_id IS NOT NULL AND field=''track_number''))',
         'SELECT release_id FROM changed'),
        ('curation_correction_values', 'release_id, track_id, directory_key, source_digest, operation_id',
         'unverified AND withdrawn_by IS NULL AND field<>''group'' AND ((track_id IS NULL AND coalesce(display_field,field)=''album_artist'') OR (track_id IS NOT NULL AND coalesce(display_field,field)=''track_number''))',
         'SELECT release_id FROM changed'),
        ('curation_correction_scopes', 'directory_key, source_digest, operation_id, release_ids', 'operation_id IS NOT NULL',
         'SELECT unnest(release_ids) FROM changed')
    ) AS inputs(tbl, cols, predicate, owners)
    LOOP
        old_projection := format('SELECT %s FROM old_rows WHERE %s', src.cols, src.predicate);
        new_projection := format('SELECT %s FROM new_rows WHERE %s', src.cols, src.predicate);
        FOREACH event IN ARRAY ARRAY['INSERT','DELETE','UPDATE'] LOOP
            CASE event
            WHEN 'INSERT' THEN transition := 'NEW TABLE AS new_rows'; changed := new_projection;
            WHEN 'DELETE' THEN transition := 'OLD TABLE AS old_rows'; changed := old_projection;
            ELSE
                transition := 'OLD TABLE AS old_rows NEW TABLE AS new_rows';
                changed := format('(%1$s EXCEPT %2$s) UNION ALL (%2$s EXCEPT %1$s)', old_projection, new_projection);
            END CASE;
            fn := 'local_scope_' || src.tbl || '_' || lower(event);
            EXECUTE format($ddl$
                CREATE FUNCTION %I() RETURNS trigger LANGUAGE plpgsql AS $body$
                BEGIN
                    WITH changed AS (%s), affected(id) AS (%s)
                    INSERT INTO local_scope_dirty(release_id)
                    SELECT DISTINCT id FROM affected ORDER BY id
                    ON CONFLICT (release_id) DO UPDATE SET generation=local_scope_dirty.generation+1;
                    RETURN NULL;
                END $body$
            $ddl$, fn, changed, src.owners);
            EXECUTE format('CREATE TRIGGER %I AFTER %s ON %I REFERENCING %s FOR EACH STATEMENT EXECUTE FUNCTION %I()',
                           fn, event, src.tbl, transition, fn);
        END LOOP;
    END LOOP;
END $setup$;

-- 已计算状态被撤销时，把发行交回脏队列，普通读取无需反查全库缺少状态的发行。
CREATE FUNCTION local_scope_state_removed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO local_scope_dirty(release_id) SELECT release_id FROM old_rows ORDER BY release_id
    ON CONFLICT (release_id) DO UPDATE SET generation=local_scope_dirty.generation+1;
    RETURN NULL;
END $$;
CREATE TRIGGER local_scope_state_removed AFTER DELETE ON local_scope_key_state
    REFERENCING OLD TABLE AS old_rows FOR EACH STATEMENT EXECUTE FUNCTION local_scope_state_removed();

INSERT INTO local_scope_dirty(release_id) SELECT id FROM releases;
