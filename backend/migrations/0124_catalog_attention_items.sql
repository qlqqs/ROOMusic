-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

CREATE TABLE catalog_attention_items (
    release_id uuid NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
    track_id uuid REFERENCES tracks(id) ON DELETE CASCADE,
    field text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('uncertain','model_external_mismatch','model_rejected','grouping','missing')),
    basis jsonb NOT NULL CHECK (jsonb_typeof(basis)='object'),
    detected_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE NULLS NOT DISTINCT (release_id,track_id,field,kind)
);

-- 由 Go 按字段声明比较，只在有效外部行上填写。
ALTER TABLE catalog_field_layers ADD COLUMN equals_shown boolean;
ALTER TABLE release_issue_reviews DROP CONSTRAINT release_issue_reviews_issue_ck,
    ADD CONSTRAINT release_issue_reviews_issue_ck CHECK (issue IN ('grouping','missing_tracks','source_type','media_type')
    OR issue ~ '^(uncertain|model_external_mismatch|model_rejected):([a-z0-9_]+|[0-9a-f-]{36}:[a-z0-9_]+)$');

CREATE VIEW catalog_attention_release_state AS
SELECT r.id AS release_id,
   coalesce(w.status IN ('matched','unmatched','conflict','query_error'),m.status IS NOT NULL)
   AND (NOT EXISTS (SELECT FROM curation_settings c LEFT JOIN steward_user_settings u ON u.user_id=c.enabled_by
                    WHERE c.id=1 AND coalesce(nullif(c.model,''),u.model,'')<>'')
        OR (EXISTS (SELECT FROM curation_correction_scopes s WHERE s.release_ids @> ARRAY[r.id] AND s.status='done')
        AND NOT EXISTS (SELECT FROM curation_correction_scopes s WHERE s.release_ids @> ARRAY[r.id] AND s.status<>'done'))) AS ready,
   coalesce(w.status,'matched')='matched' AND m.status='matched' AS matched,
   NOT m.accepted_differences && ARRAY['title_mismatch','artist_mismatch','title_artist_mismatch','tag_text_mismatch'] AS names_compared,
   m.match_operation_id,
   EXISTS (SELECT FROM external_links l WHERE l.object_id=r.id AND l.source=m.source
                 AND l.object_type IN ('release','release_group_match')
                 AND (m.match_operation_id IS NULL OR l.operation_id=m.match_operation_id)) AS release_linked
FROM releases r
LEFT JOIN curation_work_states w ON w.target_id=r.id AND w.subject='release'
LEFT JOIN curation_release_match_results m ON m.release_id=r.id AND m.source='musicbrainz';

-- 历史核对结果以物理文件编号为目标。编码与 operations.Fingerprint([]string{根编号,相对路径}) 一致。
CREATE FUNCTION catalog_correction_file_id(root_id uuid, path text) RETURNS text LANGUAGE sql IMMUTABLE STRICT AS $$
 SELECT encode(sha256(convert_to(replace(replace(replace(replace(replace(
    array_to_json(ARRAY[root_id::text,path])::text,'&','\u0026'),'<','\u003c'),'>','\u003e'),
    chr(8232),'\u2028'),chr(8233),'\u2029'),'UTF8')),'hex')
$$;

CREATE FUNCTION catalog_refresh_attention(ids uuid[]) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 -- 不同入口可以在同一发行上并发；取锁后再读取已提交的各项依据。
 PERFORM pg_advisory_xact_lock(hashtextextended(current_schema() || ':attention:' || id::text,0))
 FROM (SELECT DISTINCT id FROM unnest(ids) id ORDER BY id) affected;
 WITH ready AS MATERIALIZED (
    SELECT * FROM catalog_attention_release_state WHERE release_id=ANY(ids) AND ready
 ), recordings AS (
    SELECT m.release_id,t.id AS track_id,l.id,l.operation_id,l.external_id
    FROM ready r JOIN media m USING (release_id) JOIN tracks t ON t.medium_id=m.id
    JOIN external_links l ON l.source='musicbrainz' AND l.object_type='track' AND l.object_id=t.id
    WHERE r.matched
 ), layers AS MATERIALIZED (
    SELECT f.release_id,f.track_id,f.field,
       jsonb_agg(to_jsonb(f)-ARRAY['equals_shown','track_id','release_id'] ORDER BY rank,layer,source) AS rows,
       bool_or(layer='manual' AND valid) AS manual, bool_or(f.equals_shown AND f.source='musicbrainz' AND r.matched
          AND CASE WHEN f.track_id IS NULL THEN r.release_linked ELSE rec.id IS NOT NULL END
          AND (NOT f.evidence ? 'snapshot_id' OR EXISTS (
             SELECT FROM external_snapshots s JOIN external_links link ON link.source=s.source AND link.external_id=s.entity_id
             WHERE s.id=(f.evidence->>'snapshot_id')::uuid AND (
                s.entity_type='release' AND link.object_type='release' AND link.object_id=r.release_id
                  AND (r.match_operation_id IS NULL OR link.operation_id=r.match_operation_id)
                OR s.entity_type='recording' AND link.id=rec.id)))) AS verified,
       bool_or(equals_shown=false) AND bool_or(shown AND layer IN ('scan','model')) AS mismatch,
       (jsonb_agg(value) FILTER (WHERE shown))->0 AS shown
    FROM catalog_field_layers f JOIN ready r USING (release_id)
    LEFT JOIN recordings rec ON rec.track_id=f.track_id
    GROUP BY f.release_id,f.track_id,f.field
 ), decisions AS (
    SELECT d.release_id,NULL::uuid AS track_id,
       CASE d.field_key WHEN 'artist' THEN 'album_artist' WHEN 'album_type' THEN 'album_types' ELSE d.field_key END AS field,
       to_jsonb(d)-ARRAY['id','release_id','scan_run_id','observed_at'] AS decision
    FROM release_field_decisions d JOIN ready USING (release_id)
    WHERE d.action='uncertain_apply' AND (d.reason IS DISTINCT FROM 'inferred_value'
      OR d.selected_source NOT IN ('default_fallback','display_fallback','folder_fallback','path_order_fallback','model_inferred','compilation'))
    UNION ALL
    SELECT m.release_id,t.id,o.field_name,jsonb_build_object('field_key',o.field_name,'selected_source',o.source_kind,
        'selected_value',o.value,'reason','inferred_value','candidates',jsonb_build_array(o.value))
    FROM ready JOIN media m USING (release_id) JOIN tracks t ON t.medium_id=m.id JOIN track_observations o ON o.track_id=t.id
    WHERE t.source_status='present' AND o.inferred AND o.field_name IN ('title','artist','disc_number','track_number','isrc')
      AND o.source_kind NOT IN ('default_fallback','display_fallback','folder_fallback','path_order_fallback','model_inferred','compilation') AND o.value<>''
 ), rejected AS (
    SELECT r.release_id,s.release_ids,s.directory_key,s.source_digest,s.model,c AS check_result,
       CASE c->>'field' WHEN 'album' THEN 'title' WHEN 'album_type' THEN 'album_types' WHEN 'medium' THEN 'media_type'
            WHEN 'region' THEN 'country' WHEN 'composer' THEN 'role_credits' WHEN 'lyricist' THEN 'role_credits'
            WHEN 'arranger' THEN 'role_credits' WHEN 'conductor' THEN 'role_credits' WHEN 'performer' THEN 'role_credits'
            WHEN 'producer' THEN 'role_credits' ELSE c->>'field' END AS field
    FROM ready r JOIN curation_correction_scopes s ON s.release_ids @> ARRAY[r.release_id] AND s.status='done'
    CROSS JOIN LATERAL jsonb_array_elements(s.result) c
    WHERE c->'accepted'='false'
      AND NOT EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=s.operation_id AND v.release_id=r.release_id AND v.withdrawn_by IS NOT NULL)
      AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=s.operation_id)
 ), targets AS (
    SELECT c.*,t.id AS track_id FROM rejected c
    -- 核对器的文件映射按范围成员、碟号、曲序填入，同一物理文件采用最后一项。
    LEFT JOIN LATERAL (
       SELECT t.id,m.release_id FROM media m JOIN tracks t ON t.medium_id=m.id
       WHERE c.check_result->>'target'<>c.release_id::text AND m.release_id=ANY(c.release_ids)
         AND t.source_status='present' AND c.check_result->>'target'=
          catalog_correction_file_id(t.source_root_id,coalesce(t.cue_parent_relative_path,t.relative_path))
       ORDER BY array_position(c.release_ids,m.release_id) DESC,m.position DESC,coalesce(t.sort_position,t.position) DESC,t.id DESC LIMIT 1
    ) t ON true
    WHERE t.release_id=c.release_id AND c.field IN ('title','artist','role_credits','track_number','disc_number','alias')
       OR c.check_result->>'target'=c.release_id::text AND c.field IN ('title','album_artist','year','edition','catalog_number','barcode','album_types','country','media_type','alias')
       OR c.field='group' AND EXISTS(SELECT FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=c.release_id
          AND t.source_status='present' AND c.check_result->>'target'=coalesce(nullif(regexp_replace(
          coalesce(t.cue_parent_relative_path,t.relative_path),'(^|/)[^/]*$',''),''),'.'))
 ), causes AS (
    SELECT release_id,track_id,field,'uncertain' AS kind,
       jsonb_build_object('decisions',jsonb_agg(decision ORDER BY decision->>'field_key'),
       'reason',(array_agg(decision->>'reason' ORDER BY decision->>'field_key'))[1],
       'value',(array_agg(decision->'selected_value' ORDER BY decision->>'field_key'))[1],
       'candidates',(array_agg(decision->'candidates' ORDER BY decision->>'field_key'))[1],
       'candidate_track_counts',(array_agg(decision->'candidate_track_counts' ORDER BY decision->>'field_key'))[1]) AS detail
    FROM decisions GROUP BY release_id,track_id,field
    UNION ALL
    SELECT release_id,track_id,field,'model_external_mismatch',jsonb_build_object('value',shown,'candidates',
      (SELECT jsonb_agg(v->'value' ORDER BY ord) FROM jsonb_array_elements(rows) WITH ORDINALITY e(v,ord)
       WHERE (v->>'shown')::bool OR (v->>'valid')::bool AND v->>'layer'='external'))
    FROM layers WHERE mismatch
    UNION ALL
    SELECT release_id,track_id,field,'model_rejected',jsonb_build_object('checks',
       jsonb_agg(jsonb_build_object('directory_key',directory_key,'source_digest',source_digest,'model',model,
       'result',check_result) ORDER BY directory_key,check_result),'candidates',jsonb_agg(check_result->'value' ORDER BY directory_key,check_result))
    FROM targets GROUP BY release_id,track_id,field
 ), items(release_id,track_id,field,kind,basis) AS MATERIALIZED (
 SELECT c.release_id,c.track_id,c.field,c.kind,c.detail || jsonb_build_object('field',c.field,'layers',coalesce(l.rows,'[]'),
        'shown',l.shown)
 FROM causes c JOIN ready r USING (release_id)
 LEFT JOIN layers l ON (l.release_id,l.field)=(c.release_id,c.field) AND l.track_id IS NOT DISTINCT FROM c.track_id
 WHERE NOT coalesce(l.manual,false) AND NOT coalesce(l.verified,false)
   AND (c.track_id IS NULL OR EXISTS(SELECT FROM tracks t WHERE t.id=c.track_id AND t.source_status='present'))
   AND NOT (coalesce(r.matched AND r.names_compared,false) AND (
       c.track_id IS NULL AND c.field IN ('title','album_artist') AND r.release_linked OR
       c.field='artist' AND EXISTS (
         SELECT FROM recordings rec WHERE rec.track_id=c.track_id AND (
           EXISTS (SELECT FROM curation_match_names n WHERE n.release_id=c.release_id AND n.target_type='track'
             AND n.target_id=rec.track_id AND n.field='artist' AND n.mb_value=l.shown #>> '{}'
             AND (n.basis_link_id,n.basis_operation_id,n.external_id)=(rec.id,rec.operation_id,rec.external_id))
           OR EXISTS (SELECT FROM release_match_credit_parts p WHERE p.release_id=c.release_id AND p.track_id=rec.track_id
             AND p.role='track_artist' AND p.basis_link_id=rec.id AND p.local_text=l.shown #>> '{}')))))
 UNION ALL
 SELECT g.release_id,NULL,'grouping','grouping',jsonb_build_object('reason',g.reason,'source_refs',g.source_refs)
 FROM release_grouping_evidence g JOIN ready USING (release_id) JOIN releases r ON r.id=g.release_id
 WHERE nullif(btrim(g.reason),'') IS NOT NULL AND NOT (g.reason='same_directory_conflict' AND EXISTS (
    -- 同一来源目录的拆分成员全部同组，且有仍生效的人工归入操作。
    SELECT FROM releases peer JOIN release_grouping_evidence e ON e.release_id=peer.id AND e.reason=g.reason
    WHERE (peer.source_root_id,peer.relative_directory)=(r.source_root_id,r.relative_directory)
      AND EXISTS (SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=peer.id AND t.source_status='present')
    HAVING count(*)>1 AND bool_and(peer.group_id=r.group_id) AND bool_or((
       SELECT o.after_state->>'action'='join' AND o.after_state->>'group_id'=peer.group_id::text
          AND ((o.origin->>'source') IS DISTINCT FROM 'curation' OR o.origin ? 'confirmed_by')
       FROM operations o WHERE o.target_type='release' AND o.target_id=peer.id AND o.operation_type='release_group_change'
         AND NOT EXISTS (SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)
       ORDER BY o.result_revision DESC LIMIT 1)) IS TRUE
 ))
 UNION ALL
 SELECT release_id,id,'missing_tracks','missing',jsonb_build_object('seen_at',(extract(epoch FROM observed_at)*1000000)::bigint,
      'source_root_id',source_root_id,'relative_path',relative_path,'cue_sheet_path',cue_sheet_path,'cue_index_frames',cue_index_frames)
 FROM (
    SELECT DISTINCT ON (m.release_id,identity) m.release_id,t.id,t.observed_at,t.source_root_id,t.relative_path,t.cue_sheet_path,t.cue_index_frames
    FROM ready JOIN media m USING (release_id) JOIN tracks t ON t.medium_id=m.id
    CROSS JOIN LATERAL (SELECT coalesce(nullif(t.source_identity,''),t.source_root_id::text||':'||t.relative_path) AS identity) k
    WHERE t.source_status='missing' AND NOT EXISTS(SELECT FROM replaced_missing_sources x WHERE x.id=t.id)
    ORDER BY m.release_id,identity,t.id
 ) missing
 ), removed AS (
    DELETE FROM catalog_attention_items a WHERE release_id=ANY(ids) AND NOT EXISTS (
      SELECT FROM items i WHERE (i.release_id,i.field,i.kind)=(a.release_id,a.field,a.kind)
         AND i.track_id IS NOT DISTINCT FROM a.track_id)
 )
 INSERT INTO catalog_attention_items(release_id,track_id,field,kind,basis)
 SELECT release_id,track_id,field,kind,basis FROM items
 ON CONFLICT (release_id,track_id,field,kind) DO UPDATE SET basis=excluded.basis,detected_at=now()
 WHERE catalog_attention_items.basis<>excluded.basis;
END $$;

CREATE VIEW catalog_attention_reviews AS
SELECT i.*,k.issue,coalesce(CASE WHEN i.kind='missing' THEN v.basis->'tracks'->i.track_id::text=i.basis->'seen_at'
    WHEN i.kind='uncertain' AND i.track_id IS NULL AND i.field IN ('media_type','source_type') AND NOT v.basis ? 'layers'
      THEN v.basis=jsonb_build_object('reason',i.basis->'reason','value',i.basis->'value','candidates',i.basis->'candidates')
    ELSE v.basis=i.basis END,false) AS reviewed
FROM catalog_attention_items i
CROSS JOIN LATERAL (SELECT CASE WHEN i.kind IN ('grouping','missing') OR i.kind='uncertain' AND i.track_id IS NULL
    AND i.field IN ('media_type','source_type') THEN i.field ELSE concat_ws(':',i.kind,i.track_id::text,i.field) END AS issue) k
LEFT JOIN release_issue_reviews v ON (v.release_id,v.issue)=(i.release_id,k.issue);

-- 识别结论和模型配置可独立于字段写入改变。只在影响判定的列变化时重算。
CREATE FUNCTION catalog_attention_state_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 CASE TG_TABLE_NAME
 WHEN 'curation_work_states' THEN
   IF coalesce(NEW.subject,OLD.subject)<>'release' OR TG_OP='UPDATE' AND NEW.status=OLD.status THEN RETURN NULL; END IF;
   ids=ARRAY[coalesce(NEW.target_id,OLD.target_id)];
 WHEN 'curation_release_match_results' THEN
   IF TG_OP='UPDATE' AND (NEW.status,NEW.accepted_differences,NEW.match_operation_id) IS NOT DISTINCT FROM (OLD.status,OLD.accepted_differences,OLD.match_operation_id) THEN RETURN NULL; END IF;
   ids=ARRAY[coalesce(NEW.release_id,OLD.release_id)];
 WHEN 'curation_correction_scopes' THEN
   IF TG_OP='UPDATE' AND (NEW.status,NEW.result,NEW.release_ids) IS NOT DISTINCT FROM (OLD.status,OLD.result,OLD.release_ids) THEN RETURN NULL; END IF;
   IF TG_OP='UPDATE' AND OLD.status<>'done' AND NEW.status<>'done' AND OLD.release_ids=NEW.release_ids THEN RETURN NULL; END IF;
   ids=OLD.release_ids || NEW.release_ids;
 WHEN 'external_links' THEN
   IF coalesce(NEW.source,OLD.source)<>'musicbrainz' THEN RETURN NULL; END IF;
   IF coalesce(NEW.object_type,OLD.object_type)='track' THEN
      SELECT ARRAY[m.release_id] INTO ids FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=coalesce(NEW.object_id,OLD.object_id);
   ELSIF coalesce(NEW.object_type,OLD.object_type) IN ('release','release_group_match') THEN
      ids=ARRAY[coalesce(NEW.object_id,OLD.object_id)];
   END IF;
 WHEN 'steward_user_settings' THEN
   IF NOT EXISTS(SELECT FROM curation_settings WHERE enabled_by=coalesce(NEW.user_id,OLD.user_id) AND coalesce(model,'')='') THEN RETURN NULL; END IF;
   SELECT array_agg(id) INTO ids FROM releases;
 WHEN 'curation_settings' THEN
   IF (NEW.model,NEW.enabled_by) IS NOT DISTINCT FROM (OLD.model,OLD.enabled_by) THEN RETURN NULL; END IF;
   SELECT array_agg(id) INTO ids FROM releases;
 END CASE;
 IF cardinality(ids)>0 THEN PERFORM catalog_refresh_attention(ids); END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER attention_work_state AFTER INSERT OR UPDATE OF status OR DELETE ON curation_work_states
 FOR EACH ROW EXECUTE FUNCTION catalog_attention_state_changed();
CREATE TRIGGER attention_match_result AFTER INSERT OR UPDATE OF status,accepted_differences,match_operation_id OR DELETE ON curation_release_match_results
 FOR EACH ROW EXECUTE FUNCTION catalog_attention_state_changed();
CREATE TRIGGER attention_scope AFTER INSERT OR UPDATE OF status,result,release_ids OR DELETE ON curation_correction_scopes
 FOR EACH ROW EXECUTE FUNCTION catalog_attention_state_changed();
-- 名字核对按发行批量写入，每条语句只为同一发行重算一次。
CREATE FUNCTION catalog_attention_names_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 SELECT array_agg(DISTINCT release_id) INTO ids FROM changed_names WHERE target_type='track' AND field='artist';
 IF ids IS NOT NULL THEN PERFORM catalog_refresh_attention(ids); END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER attention_names_inserted AFTER INSERT ON curation_match_names REFERENCING NEW TABLE AS changed_names
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_names_changed();
CREATE TRIGGER attention_names_updated AFTER UPDATE ON curation_match_names REFERENCING NEW TABLE AS changed_names
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_names_changed();
CREATE TRIGGER attention_names_deleted AFTER DELETE ON curation_match_names REFERENCING OLD TABLE AS changed_names
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_names_changed();
CREATE TRIGGER attention_match_link AFTER INSERT OR UPDATE OF external_id,operation_id OR DELETE ON external_links
 FOR EACH ROW EXECUTE FUNCTION catalog_attention_state_changed();
CREATE TRIGGER attention_model AFTER UPDATE OF model,enabled_by ON curation_settings
 FOR EACH ROW EXECUTE FUNCTION catalog_attention_state_changed();
CREATE TRIGGER attention_user_model AFTER INSERT OR UPDATE OF model OR DELETE ON steward_user_settings
 FOR EACH ROW EXECUTE FUNCTION catalog_attention_state_changed();
