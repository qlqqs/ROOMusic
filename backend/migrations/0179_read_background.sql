-- 各读取域的版本按提交顺序产生。并发的可重复读事务各插入自己的版本，
-- 避免两个无关的业务写入因更新同一旧快照中的行而出现序列化失败。
CREATE TABLE catalog_read_revisions (
    domain text NOT NULL,
    revision bigint GENERATED ALWAYS AS IDENTITY,
    PRIMARY KEY (domain, revision)
);
INSERT INTO catalog_read_revisions(domain) VALUES ('catalog'),('indexes'),('sonic'),('merge'),('inbox');
CREATE VIEW catalog_read_versions AS SELECT true AS id,
    (SELECT revision FROM catalog_read_revisions WHERE domain='catalog' ORDER BY revision DESC LIMIT 1) AS catalog,
    (SELECT revision FROM catalog_read_revisions WHERE domain='indexes' ORDER BY revision DESC LIMIT 1) AS indexes,
    (SELECT revision FROM catalog_read_revisions WHERE domain='sonic' ORDER BY revision DESC LIMIT 1) AS sonic,
    (SELECT revision FROM catalog_read_revisions WHERE domain='merge' ORDER BY revision DESC LIMIT 1) AS merge_inputs,
    (SELECT revision FROM catalog_read_revisions WHERE domain='inbox' ORDER BY revision DESC LIMIT 1) AS inbox;

-- 每个事务每类输入仅排一次，提交时才获取版本发布顺序锁。
CREATE TABLE catalog_read_changes (
    transaction_id xid8 NOT NULL,
    domain text NOT NULL,
    PRIMARY KEY (transaction_id, domain)
);
CREATE FUNCTION catalog_queue_read_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'TRUNCATE' THEN
        IF NOT EXISTS (SELECT FROM changed_rows) THEN RETURN NULL; END IF;
    END IF;
    INSERT INTO catalog_read_changes VALUES (pg_current_xact_id(), TG_ARGV[0]) ON CONFLICT DO NOTHING;
    RETURN NULL;
END
$$;
CREATE FUNCTION catalog_publish_read_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- 只在提交阶段排序。先发布的事务释放锁后，下一个事务才能分配版本。
    PERFORM pg_advisory_xact_lock(1380209201, 1);
    -- RR 快照仍能看到已被另一个发布者删除的旧行；这些行已有 xmax。
    DELETE FROM catalog_read_revisions WHERE domain=NEW.domain AND xmax='0'::xid;
    INSERT INTO catalog_read_revisions(domain) VALUES (NEW.domain);
    DELETE FROM catalog_read_changes WHERE transaction_id=NEW.transaction_id AND domain=NEW.domain;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER catalog_publish_read_change AFTER INSERT ON catalog_read_changes
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION catalog_publish_read_change();

DO $$
DECLARE
    entry record;
BEGIN
    FOR entry IN SELECT * FROM (VALUES
        ('tracks','catalog'),
        ('media','catalog'),
        ('releases','catalog'),
        ('release_groups','catalog'),
        ('catalog_field_layers','catalog'),
        ('artist_effective_credits','catalog'),
        ('catalog_projection_state','catalog'),
        ('artist_profiles','catalog'),
        ('artists','indexes'),
        ('artist_overrides','indexes'),
        ('artist_manual_artworks','indexes'),
        ('artist_external_artworks','indexes'),
        ('external_links','indexes'),
        ('rating_artists','indexes'),
        ('artist_favorites','indexes'),
        ('operations','indexes'),
        ('operations_artist_targets','indexes'),
        ('track_embeddings','sonic'),
        ('library_roots','sonic'),
        ('release_merges','merge'),
        ('curation_settings','merge'),
        ('curation_suppressions','merge'),
        ('track_identifiers','merge'),
        ('track_credits','merge'),
        ('track_observations','merge'),
        ('track_file_ids','merge'),
        ('release_field_decisions','merge'),
        ('artist_tag_evidence','merge'),
        ('curation_correction_values','merge'),
        ('release_external_artworks','merge'),
        ('track_external_lyrics','merge'),
        ('track_analyses','merge'),
        ('curation_correction_scopes','merge'),
        ('external_snapshots','merge'),
        ('steward_user_settings','merge'),
        ('release_corrections','merge'),
        ('track_corrections','merge'),
        ('release_external_values','merge'),
        ('track_external_values','merge'),
        ('source_plugins','inbox'),
        ('curation_release_match_results','inbox'),
        ('curation_work_states','inbox'),
        ('curation_pending_items','inbox'),
        ('catalog_attention_items','inbox'),
        ('release_issue_reviews','inbox'),
        ('steward_reports','inbox')
    ) AS watched(relation,domain) LOOP
        EXECUTE format('CREATE TRIGGER catalog_read_insert AFTER INSERT ON %I REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_queue_read_change(%L)',entry.relation,entry.domain);
        EXECUTE format('CREATE TRIGGER catalog_read_update AFTER UPDATE ON %I REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_queue_read_change(%L)',entry.relation,entry.domain);
        EXECUTE format('CREATE TRIGGER catalog_read_delete AFTER DELETE ON %I REFERENCING OLD TABLE AS changed_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_queue_read_change(%L)',entry.relation,entry.domain);
        EXECUTE format('CREATE TRIGGER catalog_read_truncate AFTER TRUNCATE ON %I FOR EACH STATEMENT EXECUTE FUNCTION catalog_queue_read_change(%L)',entry.relation,entry.domain);
    END LOOP;
END
$$;

-- 两类运行标识可同时存在，数组保留原有 OR 的归属。
ALTER TABLE curation_pending_items ADD COLUMN judgement_runs text[] GENERATED ALWAYS AS
    (array_remove(ARRAY[evidence#>>'{redo,run}',CASE WHEN kind='rejudge' THEN evidence->>'redo_run' END],NULL::text)) STORED;
CREATE INDEX curation_judgement_runs_idx ON curation_pending_items USING gin(judgement_runs)
    WHERE status NOT IN ('resolved','shelved');
ALTER TABLE curation_pending_items
    ADD COLUMN merge_external_id text GENERATED ALWAYS AS
        (CASE WHEN kind='release_merge' THEN evidence->>'external_id' END) STORED,
    ADD COLUMN merge_queued boolean GENERATED ALWAYS AS
        (kind='release_merge' AND evidence ? 'queued') STORED;
CREATE INDEX curation_merge_external_idx ON curation_pending_items (merge_external_id)
    WHERE kind='release_merge';
CREATE TABLE curation_merge_patrol (
    external_id text PRIMARY KEY,
    revision bigint NOT NULL,
    item_versions text NOT NULL,
    plan_digest text NOT NULL,
    rule_version smallint NOT NULL
);

ALTER TABLE curation_work_states ADD COLUMN queue_class_revision bigint;
