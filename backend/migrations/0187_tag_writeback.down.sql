CREATE OR REPLACE FUNCTION curation_release_file_digest(release_uuid uuid) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT encode(sha256(convert_to(jsonb_build_array(
        encode(r.curation_member_signature,'hex'),
        (SELECT jsonb_agg(jsonb_build_array(f.root_id,f.path,f.size,f.mtime)
                          ORDER BY f.root_id,f.path COLLATE "C",f.size,f.mtime)
         FROM (SELECT DISTINCT t.source_root_id AS root_id,
                      COALESCE(t.cue_parent_relative_path,t.relative_path) AS path,
                      t.source_size AS size,
                      (extract(epoch FROM t.source_modified_at)*1000000)::bigint AS mtime
               FROM media m JOIN tracks t ON t.medium_id=m.id
               WHERE m.release_id=r.id AND t.source_status='present') f)
    )::text,'UTF8')),'hex') FROM releases r WHERE r.id=release_uuid
$$;
DROP TABLE tag_writeback_baselines,tag_writeback_files,tag_writeback_runs;
DROP FUNCTION tag_writeback_update_restorable();
DO $$
DECLARE entry record;
BEGIN
    FOR entry IN SELECT * FROM (VALUES ('tracks','catalog'),('track_analyses','merge'),('track_embeddings','sonic')) AS watched(relation,domain) LOOP
        EXECUTE format('CREATE OR REPLACE TRIGGER catalog_read_update AFTER UPDATE ON %I
            REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT
            EXECUTE FUNCTION catalog_queue_read_change(%L)',entry.relation,entry.domain);
    END LOOP;
END $$;
ALTER TABLE library_roots DROP COLUMN tag_writeback_enabled;
