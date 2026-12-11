DO $teardown$
DECLARE
    tbl text;
    event text;
    fn text;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['tracks','media','releases','track_observations','catalog_field_layers',
                                'curation_correction_values','curation_correction_scopes'] LOOP
        FOREACH event IN ARRAY ARRAY['insert','delete','update'] LOOP
            fn := 'local_scope_' || tbl || '_' || event;
            EXECUTE format('DROP TRIGGER %I ON %I', fn, tbl);
            EXECUTE format('DROP FUNCTION %I()', fn);
        END LOOP;
    END LOOP;
END $teardown$;

DROP TRIGGER local_scope_state_removed ON local_scope_key_state;
DROP FUNCTION local_scope_state_removed();
DROP TABLE local_scope_key_version, local_scope_dirty, local_scope_key_state, local_scope_keys;
