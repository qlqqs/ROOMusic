-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

CREATE OR REPLACE FUNCTION catalog_refresh_attention(ids uuid[]) RETURNS void LANGUAGE plpgsql AS $$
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
    SELECT d.release_id,
       CASE d.field_key WHEN 'artist' THEN 'album_artist' WHEN 'album_type' THEN 'album_types' ELSE d.field_key END AS field,
       to_jsonb(d)-ARRAY['id','release_id','scan_run_id','observed_at'] AS decision
    FROM release_field_decisions d JOIN ready USING (release_id)
    WHERE d.action='uncertain_apply' AND d.reason IS DISTINCT FROM 'inferred_value'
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
    SELECT release_id,NULL::uuid AS track_id,field,'uncertain' AS kind,
       jsonb_build_object('decisions',jsonb_agg(decision ORDER BY decision->>'field_key'),
       'reason',(array_agg(decision->>'reason' ORDER BY decision->>'field_key'))[1],
       'value',(array_agg(decision->'selected_value' ORDER BY decision->>'field_key'))[1],
       'candidates',(array_agg(decision->'candidates' ORDER BY decision->>'field_key'))[1],
       'candidate_track_counts',(array_agg(decision->'candidate_track_counts' ORDER BY decision->>'field_key'))[1]) AS detail
    FROM decisions GROUP BY release_id,field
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

SELECT catalog_refresh_attention(ARRAY(SELECT id FROM releases));
