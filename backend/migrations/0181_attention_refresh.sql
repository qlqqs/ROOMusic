-- 设置写者只更新请求行。后台单独锁进度行，允许刷新期间再次保存设置。
CREATE TABLE catalog_attention_refresh_requests (
 id boolean PRIMARY KEY CHECK (id),
 generation bigint NOT NULL DEFAULT 0
);
CREATE TABLE catalog_attention_refresh_progress (
 id boolean PRIMARY KEY CHECK (id),
 generation bigint NOT NULL DEFAULT 0,
 cursor_id uuid
);
INSERT INTO catalog_attention_refresh_requests(id) VALUES (true);
INSERT INTO catalog_attention_refresh_progress(id) VALUES (true);

ALTER TABLE curation_settings DISABLE TRIGGER attention_model_begin;
ALTER TABLE steward_user_settings DISABLE TRIGGER attention_user_model_begin;

CREATE OR REPLACE FUNCTION catalog_attention_model_statement() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE catalog_attention_refresh_requests SET generation=generation+1 WHERE EXISTS (
   SELECT FROM new_rows n JOIN old_rows o USING(id)
   WHERE (n.model,n.enabled_by) IS DISTINCT FROM (o.model,o.enabled_by));
 RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION catalog_attention_user_model_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE changed_model boolean;
BEGIN
 IF TG_OP='UPDATE' THEN
   SELECT EXISTS (
     SELECT FROM new_rows n FULL JOIN old_rows o USING(user_id)
     JOIN curation_settings s ON s.enabled_by=coalesce(n.user_id,o.user_id)
     WHERE coalesce(s.model,'')='' AND (n.user_id IS NULL OR o.user_id IS NULL OR n.model IS DISTINCT FROM o.model))
   INTO changed_model;
 ELSE
   SELECT EXISTS (SELECT FROM changed c JOIN curation_settings s ON s.enabled_by=c.user_id
     WHERE coalesce(s.model,'')='') INTO changed_model;
 END IF;
 IF changed_model THEN UPDATE catalog_attention_refresh_requests SET generation=generation+1; END IF;
 RETURN NULL;
END $$;

CREATE FUNCTION catalog_refresh_attention_page() RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE requested bigint; processing bigint; last_id uuid; ids uuid[];
BEGIN
 SELECT r.generation,p.generation,p.cursor_id INTO requested,processing,last_id
 FROM catalog_attention_refresh_requests r JOIN catalog_attention_refresh_progress p USING(id)
 WHERE r.generation<>p.generation OR p.cursor_id IS NOT NULL FOR UPDATE OF p SKIP LOCKED;
 IF NOT FOUND THEN RETURN false; END IF;

 IF requested<>processing OR last_id IS NULL THEN
   SELECT ARRAY(SELECT id FROM releases ORDER BY id LIMIT 500) INTO ids;
 ELSE
   SELECT ARRAY(SELECT id FROM releases WHERE id>last_id ORDER BY id LIMIT 500) INTO ids;
 END IF;
 IF cardinality(ids)>0 THEN PERFORM catalog_refresh_attention(ids); END IF;
 UPDATE catalog_attention_refresh_progress SET generation=requested,cursor_id=ids[500];
 RETURN true;
END $$;
