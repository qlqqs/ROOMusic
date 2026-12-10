LOCK TABLE catalog_attention_refresh_progress IN EXCLUSIVE MODE;
ALTER TABLE curation_settings ENABLE TRIGGER attention_model_begin;
ALTER TABLE steward_user_settings ENABLE TRIGGER attention_user_model_begin;

-- 降级前完成待处理的代次，使同步触发器接手时关注项已经追平。
DO $$ BEGIN
 IF EXISTS (SELECT FROM catalog_attention_refresh_requests r JOIN catalog_attention_refresh_progress p USING(id)
   WHERE r.generation<>p.generation OR p.cursor_id IS NOT NULL) THEN
   PERFORM catalog_refresh_attention(ARRAY(SELECT id FROM releases));
 END IF;
END $$;

CREATE OR REPLACE FUNCTION catalog_attention_model_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 SELECT array_agg(r.id) INTO ids FROM releases r WHERE EXISTS (
   SELECT FROM new_rows n JOIN old_rows o USING(id)
   WHERE (n.model,n.enabled_by) IS DISTINCT FROM (o.model,o.enabled_by));
 PERFORM catalog_attention_statement_finish(TG_RELID,ids);
 RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION catalog_attention_user_model_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 IF TG_OP='UPDATE' THEN
   SELECT array_agg(r.id) INTO ids FROM releases r WHERE EXISTS (
     SELECT FROM new_rows n FULL JOIN old_rows o USING(user_id)
     JOIN curation_settings s ON s.enabled_by=coalesce(n.user_id,o.user_id)
     WHERE coalesce(s.model,'')='' AND (n.user_id IS NULL OR o.user_id IS NULL OR n.model IS DISTINCT FROM o.model));
 ELSE
   SELECT array_agg(r.id) INTO ids FROM releases r WHERE EXISTS (
     SELECT FROM changed c JOIN curation_settings s ON s.enabled_by=c.user_id WHERE coalesce(s.model,'')='');
 END IF;
 PERFORM catalog_attention_statement_finish(TG_RELID,ids);
 RETURN NULL;
END $$;

DROP FUNCTION catalog_refresh_attention_page();
DROP TABLE catalog_attention_refresh_progress, catalog_attention_refresh_requests;
