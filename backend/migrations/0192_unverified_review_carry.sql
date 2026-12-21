-- 待核实问题的核对行在关注项刷新时随已核实的值行更新，修正范围整轮替换后不重新打开。
CREATE OR REPLACE FUNCTION catalog_refresh_attention(ids uuid[]) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 -- 不同入口可以在同一发行上并发；取锁后再读取已提交的各项依据。
 -- 取散列低十位作为桶号，跨多次调用也至多持有 1024 把关注项锁。
 PERFORM pg_advisory_xact_lock(hashtext(current_schema() || ':attention'), bucket)
 FROM (SELECT DISTINCT (hashtext(id::text) & 1023) AS bucket FROM unnest(ids) id WHERE id IS NOT NULL) affected
 ORDER BY bucket;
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
       (jsonb_agg(value) FILTER (WHERE shown))->0 AS shown
    FROM catalog_field_layers f JOIN ready r USING (release_id)
    LEFT JOIN recordings rec ON rec.track_id=f.track_id
    WHERE f.field<>'lyrics'
    GROUP BY f.release_id,f.track_id,f.field
 ), decisions AS (
    SELECT d.release_id,k.field,
       CASE WHEN d.rule_id='album_artist_roster_v1' THEN 'album_artist_track_roster' ELSE d.reason END AS reason,
       to_jsonb(d)-ARRAY['id','release_id','scan_run_id','observed_at'] AS decision
    FROM release_field_decisions d JOIN ready USING (release_id)
    CROSS JOIN LATERAL (SELECT CASE d.field_key WHEN 'artist' THEN 'album_artist'
        WHEN 'album_type' THEN 'album_types' ELSE d.field_key END AS field) k
    WHERE d.rule_id='album_artist_roster_v1' OR d.action='uncertain_apply' AND (
        d.reason IS DISTINCT FROM 'inferred_value' OR EXISTS (
          SELECT FROM catalog_field_layers f WHERE f.release_id=d.release_id AND f.track_id IS NULL
          AND f.field=k.field AND f.layer='scan' AND f.shown
          AND CASE k.field WHEN 'album_types' THEN f.value=to_jsonb(string_to_array(d.selected_value #>> '{}','; '))
              WHEN 'genre' THEN f.value=d.candidates ELSE f.value #>> '{}'=d.selected_value #>> '{}' END))
 ), scope_checks AS (
    SELECT r.release_id,s.release_ids,s.directory_key,s.source_digest,s.model,c AS check_result
    FROM ready r JOIN curation_correction_scopes s ON s.release_ids @> ARRAY[r.release_id] AND s.status='done'
    CROSS JOIN LATERAL jsonb_array_elements(s.result) c
    WHERE NOT EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=s.operation_id AND v.release_id=r.release_id AND v.withdrawn_by IS NOT NULL)
      AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=s.operation_id)
 ), rejected AS (
    SELECT sc.*,
       CASE check_result->>'field' WHEN 'album' THEN 'title' WHEN 'album_type' THEN 'album_types' WHEN 'medium' THEN 'media_type'
            WHEN 'region' THEN 'country' WHEN 'composer' THEN 'role_credits' WHEN 'lyricist' THEN 'role_credits'
            WHEN 'arranger' THEN 'role_credits' WHEN 'conductor' THEN 'role_credits' WHEN 'performer' THEN 'role_credits'
            WHEN 'producer' THEN 'role_credits' ELSE check_result->>'field' END AS field
    FROM scope_checks sc WHERE check_result->>'field' IS DISTINCT FROM 'group'
      AND check_result->'accepted'='false' AND NOT check_result @> '{"unverified":true}'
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
    WHERE t.release_id=c.release_id AND c.field IN ('title','artist','role_credits','track_number','disc_number','alias','isrc')
       OR c.check_result->>'target'=c.release_id::text AND c.field IN ('title','album_artist','year','edition','catalog_number','barcode','album_types','country','media_type','alias','label','genre','release_date')
 ), rejected_fields AS (
    SELECT * FROM targets
    UNION ALL
    -- 无法还原目标或字段的答复归到范围首个成员，保留原答复的核对信息。
    SELECT c.release_id,c.release_ids,c.directory_key,c.source_digest,c.model,c.check_result,'model_output',NULL::uuid
    FROM rejected c WHERE c.release_id=c.release_ids[1]
      AND NOT EXISTS (SELECT FROM targets t WHERE t.directory_key=c.directory_key AND t.check_result=c.check_result)
 ), scan_issues AS (
    SELECT release_id,field,
       jsonb_build_object('decisions',jsonb_agg(decision ORDER BY decision->>'field_key'),
       'reason',(array_agg(reason ORDER BY (reason='album_artist_track_roster') DESC NULLS LAST,decision->>'field_key'))[1],
       'value',(array_agg(decision->'selected_value' ORDER BY decision->>'field_key'))[1],
       'candidates',(array_agg(decision->'candidates' ORDER BY decision->>'field_key'))[1],
       'candidate_track_counts',(array_agg(decision->'candidate_track_counts' ORDER BY decision->>'field_key'))[1]) AS detail
    FROM decisions GROUP BY release_id,field
 ), roster AS (
    SELECT release_id,'album_artist' AS field,jsonb_agg(jsonb_build_object(
       'directory_key',directory_key,'source_digest',source_digest,'model',model,'result',check_result)
       ORDER BY directory_key,check_result) AS checks,
       jsonb_agg(check_result->'value' ORDER BY directory_key,check_result) AS candidates
    FROM scope_checks
    WHERE check_result->>'reason'='album_artist_track_roster' AND check_result->>'target'=release_id::text
    GROUP BY release_id
 ), causes AS (
    SELECT release_id,NULL::uuid AS track_id,field,'uncertain' AS kind,
       CASE WHEN roster.checks IS NULL THEN scan.detail ELSE
         coalesce(scan.detail,'{}') || jsonb_build_object('reason','album_artist_track_roster','checks',roster.checks,
           'candidates',coalesce(nullif(scan.detail->'candidates','null'),'[]') || roster.candidates,'candidate_track_counts',NULL) END AS detail
    FROM scan_issues scan FULL JOIN roster USING (release_id,field)
    UNION ALL
    SELECT f.release_id,f.track_id,f.field,'uncertain',jsonb_build_object('reason','inferred_value',
       'value',f.value,'candidates',jsonb_build_array(o.value),'source',o.source_kind)
    FROM ready JOIN catalog_field_layers f USING (release_id)
    JOIN track_observations o ON o.track_id=f.track_id AND o.field_name=f.field AND o.inferred
    WHERE f.shown AND f.layer='scan' AND (f.value #>> '{}'=o.value OR f.value=jsonb_build_array(o.value))
    UNION ALL
    SELECT release_id,track_id,field,'model_rejected',jsonb_build_object('checks',
       jsonb_agg(jsonb_build_object('directory_key',directory_key,'source_digest',source_digest,'model',model,
       'result',check_result) ORDER BY directory_key,check_result),'candidates',jsonb_agg(check_result->'value' ORDER BY directory_key,check_result))
    FROM rejected_fields GROUP BY release_id,track_id,field
    UNION ALL
    SELECT v.release_id,v.track_id,v.issue_field,'model_unverified',jsonb_build_object(
      'reason',(array_agg(v.review_basis->0->>'reason' ORDER BY v.id))[1],
      'value_ids',to_jsonb(array_agg(v.id ORDER BY v.id)),
      'checks',jsonb_agg(jsonb_build_object('directory_key',v.directory_key,'source_digest',v.source_digest,
         'model',v.model,'result',check_row) ORDER BY v.id,ordinal),
      'candidates',jsonb_agg(check_row->'value' ORDER BY v.id,ordinal))
    FROM curation_review_values v JOIN ready USING (release_id)
    CROSS JOIN LATERAL jsonb_array_elements(v.review_basis) WITH ORDINALITY AS result(check_row,ordinal)
    GROUP BY v.release_id,v.track_id,v.issue_field
 ), items(release_id,track_id,field,kind,basis) AS MATERIALIZED (
 SELECT c.release_id,c.track_id,c.field,c.kind,c.detail || jsonb_build_object('field',c.field,'layers',coalesce(l.rows,'[]'),
        'shown',l.shown)
 FROM causes c JOIN ready r USING (release_id)
 LEFT JOIN layers l ON (l.release_id,l.field)=(c.release_id,c.field) AND l.track_id IS NOT DISTINCT FROM c.track_id
 WHERE NOT coalesce(l.manual,false) AND (c.kind='model_unverified' OR NOT coalesce(l.verified,false))
   AND (c.track_id IS NULL OR EXISTS(SELECT FROM tracks t WHERE t.id=c.track_id AND t.source_status='present'))
   AND NOT (c.kind<>'model_unverified' AND coalesce(r.matched AND r.names_compared,false) AND (
       c.track_id IS NULL AND c.field IN ('title','album_artist') AND r.release_linked OR
       c.field='artist' AND EXISTS (
         SELECT FROM recordings rec WHERE rec.track_id=c.track_id AND (
           EXISTS (SELECT FROM curation_match_names n WHERE n.release_id=c.release_id AND n.target_type='track'
             AND n.target_id=rec.track_id AND n.field='artist' AND n.mb_value=l.shown #>> '{}'
             AND (n.basis_link_id,n.basis_operation_id,n.external_id)=(rec.id,rec.operation_id,rec.external_id))
           OR EXISTS (SELECT FROM release_match_credit_parts p WHERE p.release_id=c.release_id AND p.track_id=rec.track_id
             AND p.role='track_artist' AND p.basis_link_id=rec.id AND p.local_text=l.shown #>> '{}')))))
 UNION ALL
 SELECT r.release_id,NULL,'unidentified','unidentified',
    jsonb_build_object('mode',w.result->>'mode','method',w.result->>'method')
 FROM ready r JOIN curation_work_states w ON w.target_id=r.release_id AND w.subject='release'
 WHERE w.status='done' AND w.result->'conflicts' ? 'insufficient_evidence'
 UNION ALL
 SELECT r.release_id,NULL,'correction_shelved','correction_shelved',jsonb_build_object('scopes',
    jsonb_agg(jsonb_build_object('directory_key',s.directory_key,'last_error',s.last_error,
       'attempts',s.attempts,'model',s.model) ORDER BY s.directory_key))
 FROM ready r JOIN curation_correction_scopes s ON s.release_ids @> ARRAY[r.release_id] AND s.status='shelved'
 GROUP BY r.release_id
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
 UNION ALL
 SELECT a.release_id,NULL::uuid,'artwork','plugin_unverified',
    jsonb_build_object('source',a.source,'external_id',a.external_id,'plugin_version',a.unverified_plugin_version,'operation_id',a.operation_id)
 FROM release_external_artworks a WHERE a.release_id=ANY(ids) AND a.unverified_plugin_version IS NOT NULL
 UNION ALL
 SELECT m.release_id,l.track_id,'lyrics','plugin_unverified',
    jsonb_build_object('source',l.source,'external_id',l.external_id,'plugin_version',l.unverified_plugin_version,'operation_id',l.operation_id)
 FROM media m JOIN tracks t ON t.medium_id=m.id JOIN track_external_lyrics l ON l.track_id=t.id
 WHERE m.release_id=ANY(ids) AND l.unverified_plugin_version IS NOT NULL
 UNION ALL
 SELECT r.release_id,NULL,'artwork','artwork_unselected',jsonb_build_object('attachments',
    jsonb_agg(jsonb_build_object('path',a.relative_path,'width',a.width,'height',a.height)
      ORDER BY a.relative_path COLLATE "C"))
 FROM ready r JOIN release_attachments a USING (release_id)
 WHERE a.kind='image' AND NOT EXISTS (SELECT FROM catalog_field_layers f WHERE f.release_id=r.release_id
   AND f.track_id IS NULL AND f.field='artwork' AND f.shown AND f.value ? 'ref')
 GROUP BY r.release_id
 UNION ALL
 SELECT r.release_id,NULL,'artwork','artwork_missing',jsonb_build_object('links',coalesce(links.items,'[]'))
 FROM ready r LEFT JOIN curation_work_states w ON w.subject='artwork' AND w.target_id=r.release_id
 CROSS JOIN LATERAL (
    SELECT jsonb_agg(jsonb_build_object('source',l.source,'external_id',l.external_id)
      ORDER BY l.source,l.external_id,l.object_type) AS items
    FROM external_links l WHERE l.object_id=r.release_id AND l.object_type IN ('release','release_group_match')
 ) links
 WHERE NOT EXISTS (SELECT FROM catalog_field_layers f WHERE f.release_id=r.release_id
   AND f.track_id IS NULL AND f.field='artwork' AND f.shown AND f.value ? 'ref')
 AND NOT EXISTS (SELECT FROM release_attachments a WHERE a.release_id=r.release_id AND a.kind='image')
 AND (w.target_id IS NULL AND links.items IS NULL OR w.status NOT IN ('pending','try_later') AND NOT w.needs_work)
 ), removed AS (
    DELETE FROM catalog_attention_items a WHERE release_id=ANY(ids) AND NOT EXISTS (
      SELECT FROM items i WHERE (i.release_id,i.field,i.kind)=(a.release_id,a.field,a.kind)
         AND i.track_id IS NOT DISTINCT FROM a.track_id)
 )
 INSERT INTO catalog_attention_items(release_id,track_id,field,kind,basis)
 SELECT release_id,track_id,field,kind,basis FROM items
 ON CONFLICT (release_id,track_id,field,kind) DO UPDATE SET basis=excluded.basis,detected_at=now()
 WHERE catalog_attention_items.basis<>excluded.basis;
 -- 核实状态以值行为准：待核实问题的依据换了新值行，而这些值行都已核实时，核对行随依据更新，问题仍算已核对。
 -- 依据里还有待核实的值时不改，问题重新打开。识别期间关注项不刷新，所以改写放在刷新里，不放在修正写入事务里。
 -- 从依据的值编号出发按主键查值行；写成 v.id IN (子查询) 时规划器会对每个关注项整表扫描待核实的值行。
 UPDATE release_issue_reviews r SET basis=a.basis
 FROM catalog_attention_reviews a
 WHERE a.release_id=ANY(ids) AND a.kind='model_unverified' AND NOT a.reviewed AND (r.release_id,r.issue)=(a.release_id,a.issue)
   AND NOT EXISTS(SELECT FROM jsonb_array_elements_text(a.basis->'value_ids') e
     JOIN curation_correction_values v ON v.id=e.value::bigint WHERE v.unverified);
END $$;
