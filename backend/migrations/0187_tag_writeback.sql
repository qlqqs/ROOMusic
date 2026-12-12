ALTER TABLE library_roots ADD COLUMN tag_writeback_enabled boolean NOT NULL DEFAULT false;

-- 只调整物理快照的改基语句不改变目录、合并和声音向量的可见内容。
DO $$
DECLARE entry record;
BEGIN
    FOR entry IN SELECT * FROM (VALUES ('tracks','catalog'),('track_analyses','merge'),('track_embeddings','sonic')) AS watched(relation,domain) LOOP
        EXECUTE format('CREATE OR REPLACE TRIGGER catalog_read_update AFTER UPDATE ON %I
            REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT
            WHEN (current_setting(''roomusic.tag_writeback_rebase'',true) IS DISTINCT FROM ''on'')
            EXECUTE FUNCTION catalog_queue_read_change(%L)',entry.relation,entry.domain);
    END LOOP;
END $$;

CREATE TABLE tag_writeback_runs (
    id uuid PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('write','restore')),
    source text NOT NULL CHECK (source IN ('ui','steward')),
    requested_by uuid NOT NULL REFERENCES users(id),
    request_key uuid NOT NULL,
    scope jsonb NOT NULL CHECK (jsonb_typeof(scope)='object'),
    release_ids uuid[] NOT NULL DEFAULT '{}',
    waiting text,
    restorable_files bigint NOT NULL DEFAULT 0,
    recovered jsonb NOT NULL DEFAULT '{}',
    state text NOT NULL CHECK (state IN ('running','succeeded','failed','canceled')),
    cancel_requested boolean NOT NULL DEFAULT false,
    cursor bigint NOT NULL DEFAULT 0 CHECK (cursor>=0),
    total_files bigint NOT NULL DEFAULT 0 CHECK (total_files>=0),
    processed_files bigint NOT NULL DEFAULT 0 CHECK (processed_files>=0),
    changed_files bigint NOT NULL DEFAULT 0 CHECK (changed_files>=0),
    unchanged_files bigint NOT NULL DEFAULT 0 CHECK (unchanged_files>=0),
    changed_fields jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(changed_fields)='object'),
    skipped jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(skipped)='object'),
    reason text,
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    UNIQUE (requested_by,request_key)
);
CREATE UNIQUE INDEX tag_writeback_runs_running_idx ON tag_writeback_runs(state) WHERE state='running';
CREATE INDEX tag_writeback_runs_last_batch_idx ON tag_writeback_runs(started_at DESC,id DESC)
    WHERE state<>'running' AND scope->>'type' IN ('library','root','filter','run');

CREATE TABLE tag_writeback_files (
    root_id uuid NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
    relative_path text NOT NULL,
    directory text GENERATED ALWAYS AS (scan_path_directory(relative_path)) STORED NOT NULL,
    track_ids uuid[] NOT NULL,
    run_ids uuid[] NOT NULL DEFAULT '{}',
    state text NOT NULL CHECK (state IN ('writing','done','failed','superseded')),
    original_tags jsonb NOT NULL,
    original_cover text,
    written_tags jsonb NOT NULL DEFAULT '{}',
    written_metadata text,
    original_observation jsonb NOT NULL,
    written_observation jsonb,
    written_size bigint,
    written_modified_at timestamptz,
    content_fingerprint text NOT NULL,
    pending jsonb,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (root_id,relative_path)
);
CREATE INDEX tag_writeback_files_pending_idx ON tag_writeback_files(state) WHERE state='writing';
CREATE INDEX tag_writeback_files_directory_idx ON tag_writeback_files(root_id,directory);
CREATE INDEX tag_writeback_files_tracks_idx ON tag_writeback_files USING gin(track_ids);
CREATE INDEX tag_writeback_files_runs_idx ON tag_writeback_files USING gin(run_ids);
CREATE INDEX tag_writeback_files_cover_idx ON tag_writeback_files(original_cover) WHERE original_cover IS NOT NULL;
CREATE INDEX tag_writeback_files_front_idx ON tag_writeback_files((nullif(original_tags#>>'{Front,Digest}','')));
CREATE INDEX tag_writeback_files_wave_idx ON tag_writeback_files((nullif(original_tags->>'Wave','')));

CREATE FUNCTION tag_writeback_update_restorable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        UPDATE tag_writeback_runs r SET restorable_files=restorable_files+changes.amount FROM (
            SELECT id,count(*) amount FROM current_files f CROSS JOIN LATERAL unnest(f.run_ids) id
            WHERE f.state IN ('done','writing') GROUP BY id
        ) changes WHERE r.id=changes.id;
    ELSIF TG_OP='DELETE' THEN
        UPDATE tag_writeback_runs r SET restorable_files=restorable_files-changes.amount FROM (
            SELECT id,count(*) amount FROM previous_files f CROSS JOIN LATERAL unnest(f.run_ids) id
            WHERE f.state IN ('done','writing') GROUP BY id
        ) changes WHERE r.id=changes.id;
    ELSE
        UPDATE tag_writeback_runs r SET restorable_files=restorable_files+changes.amount FROM (
            SELECT id,sum(delta) amount FROM (
                SELECT unnest(run_ids) id,1 delta FROM current_files WHERE state IN ('done','writing')
                UNION ALL SELECT unnest(run_ids),-1 FROM previous_files WHERE state IN ('done','writing')
            ) entries GROUP BY id HAVING sum(delta)<>0
        ) changes WHERE r.id=changes.id;
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER tag_writeback_count_inserts AFTER INSERT ON tag_writeback_files
    REFERENCING NEW TABLE AS current_files FOR EACH STATEMENT EXECUTE FUNCTION tag_writeback_update_restorable();
CREATE TRIGGER tag_writeback_count_updates AFTER UPDATE ON tag_writeback_files
    REFERENCING OLD TABLE AS previous_files NEW TABLE AS current_files
    FOR EACH STATEMENT EXECUTE FUNCTION tag_writeback_update_restorable();
CREATE TRIGGER tag_writeback_count_deletes AFTER DELETE ON tag_writeback_files
    REFERENCING OLD TABLE AS previous_files FOR EACH STATEMENT EXECUTE FUNCTION tag_writeback_update_restorable();

-- 恢复后填充和键名大小写仍可能不同，仅在物理快照匹配时沿用受影响的扫描字段。
CREATE TABLE tag_writeback_baselines (
    root_id uuid NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
    relative_path text NOT NULL,
    directory text GENERATED ALWAYS AS (scan_path_directory(relative_path)) STORED NOT NULL,
    original_size bigint NOT NULL,
    original_ns bigint NOT NULL,
    original_modified_at timestamptz NOT NULL,
    physical_size bigint NOT NULL,
    physical_ns bigint NOT NULL,
    physical_modified_at timestamptz NOT NULL,
    restored_fields jsonb,
    PRIMARY KEY (root_id,relative_path)
);
CREATE INDEX tag_writeback_baselines_directory_idx ON tag_writeback_baselines(root_id,directory);

CREATE OR REPLACE FUNCTION curation_release_file_digest(release_uuid uuid) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT encode(sha256(convert_to(jsonb_build_array(
        encode(r.curation_member_signature,'hex'),
        (SELECT jsonb_agg(jsonb_build_array(f.root_id,f.path,f.size,f.mtime)
                          ORDER BY f.root_id,f.path COLLATE "C",f.size,f.mtime)
         FROM (SELECT DISTINCT t.source_root_id AS root_id,
                      COALESCE(t.cue_parent_relative_path,t.relative_path) AS path,
                      coalesce(b.original_size,t.source_size) AS size,
                      (extract(epoch FROM coalesce(b.original_modified_at,t.source_modified_at))*1000000)::bigint AS mtime
               FROM media m JOIN tracks t ON t.medium_id=m.id
               LEFT JOIN tag_writeback_baselines b ON b.root_id=t.source_root_id AND b.relative_path=t.relative_path
                 AND (b.physical_size,b.physical_modified_at)=(t.source_size,t.source_modified_at)
               WHERE m.release_id=r.id AND t.source_status='present') f)
    )::text,'UTF8')),'hex') FROM releases r WHERE r.id=release_uuid
$$;
