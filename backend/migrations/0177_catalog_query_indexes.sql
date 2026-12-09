CREATE INDEX artist_assignment_overrides_operation_id_idx ON artist_assignment_overrides(operation_id);

CREATE INDEX artist_candidate_ignores_operation_id_idx ON artist_candidate_ignores(operation_id);

CREATE INDEX artist_external_artworks_operation_id_idx ON artist_external_artworks(operation_id);

CREATE INDEX artist_external_bios_operation_id_idx ON artist_external_bios(operation_id);

CREATE INDEX artist_manual_aliases_operation_id_idx ON artist_manual_aliases(operation_id) WHERE operation_id IS NOT NULL;

CREATE INDEX artist_manual_artworks_operation_id_idx ON artist_manual_artworks(operation_id);

CREATE INDEX artist_manual_bios_operation_id_idx ON artist_manual_bios(operation_id);

CREATE INDEX artist_name_bindings_operation_id_idx ON artist_name_bindings(operation_id);

CREATE INDEX artist_overrides_name_operation_id_idx ON artist_overrides(name_operation_id) WHERE name_operation_id IS NOT NULL;

CREATE INDEX artist_overrides_redirect_operation_id_idx ON artist_overrides(redirect_operation_id) WHERE redirect_operation_id IS NOT NULL;

CREATE INDEX curation_artist_credit_proposals_operation_id_idx ON curation_artist_credit_proposals(operation_id);

CREATE INDEX curation_correction_scopes_operation_id_idx ON curation_correction_scopes(operation_id) WHERE operation_id IS NOT NULL;

CREATE INDEX curation_correction_values_withdrawn_by_idx ON curation_correction_values(withdrawn_by) WHERE withdrawn_by IS NOT NULL;

CREATE INDEX curation_match_names_basis_operation_id_idx ON curation_match_names(basis_operation_id);

CREATE INDEX curation_pending_items_decision_operation_id_idx ON curation_pending_items(decision_operation_id) WHERE decision_operation_id IS NOT NULL;

CREATE INDEX curation_release_match_results_match_operation_id_idx ON curation_release_match_results(match_operation_id) WHERE match_operation_id IS NOT NULL;

CREATE INDEX curation_suppressions_operation_id_idx ON curation_suppressions(operation_id) WHERE operation_id IS NOT NULL;

CREATE INDEX external_links_operation_id_idx ON external_links(operation_id) WHERE operation_id IS NOT NULL;

CREATE INDEX release_corrections_operation_id_idx ON release_corrections(operation_id);

CREATE INDEX release_external_artworks_operation_id_idx ON release_external_artworks(operation_id);

CREATE INDEX release_issue_reviews_operation_id_idx ON release_issue_reviews(operation_id);

CREATE INDEX release_match_credit_parts_operation_id_idx ON release_match_credit_parts(operation_id);

CREATE INDEX release_merges_operation_id_idx ON release_merges(operation_id);

CREATE INDEX steward_plan_items_operation_id_idx ON steward_plan_items(operation_id) WHERE operation_id IS NOT NULL;

CREATE INDEX track_corrections_operation_id_idx ON track_corrections(operation_id);

CREATE INDEX track_external_lyrics_operation_id_idx ON track_external_lyrics(operation_id);

CREATE INDEX artwork_retained_operation_id_idx ON artwork_retained(operation_id);

CREATE INDEX release_match_credit_parts_basis_link_id_idx ON release_match_credit_parts(basis_link_id);

CREATE INDEX curation_match_names_basis_link_id_idx ON curation_match_names(basis_link_id);

CREATE INDEX release_groups_default_release_id_idx ON release_groups(default_release_id) WHERE default_release_id IS NOT NULL;

CREATE INDEX curation_pending_items_target_id_idx ON curation_pending_items(target_id) WHERE target_id IS NOT NULL;

CREATE INDEX curation_correction_values_track_id_idx ON curation_correction_values(track_id) WHERE track_id IS NOT NULL;

CREATE INDEX play_skips_track_id_idx ON play_skips(track_id);

CREATE INDEX playback_queue_entries_track_id_idx ON playback_queue_entries(track_id);

CREATE INDEX artist_candidate_signals_track_id_idx ON artist_candidate_signals(track_id) WHERE track_id IS NOT NULL;

CREATE INDEX catalog_attention_items_track_id_idx ON catalog_attention_items(track_id) WHERE track_id IS NOT NULL;

CREATE INDEX play_history_track_id_idx ON play_history(track_id);

CREATE INDEX release_match_credit_parts_track_id_idx ON release_match_credit_parts(track_id) WHERE track_id IS NOT NULL;

CREATE INDEX catalog_field_layers_valid_model_basis_idx ON catalog_field_layers(release_id,track_id,field,operation_id)
 WHERE layer='model' AND valid;

CREATE INDEX correction_values_directory_idx ON curation_correction_values(directory_key);

CREATE INDEX tracks_audio_directory_idx ON tracks(source_root_id,md5(regexp_replace(coalesce(cue_parent_relative_path,relative_path),'(^|/)[^/]*$',''))) WHERE source_status='present' AND regexp_replace(coalesce(cue_parent_relative_path,relative_path),'(^|/)[^/]*$','')<>'';

CREATE INDEX tracks_audio_parent_directory_idx ON tracks(source_root_id,md5(regexp_replace(regexp_replace(coalesce(cue_parent_relative_path,relative_path),'(^|/)[^/]*$',''),'/[^/]+$',''))) WHERE source_status='present' AND strpos(regexp_replace(coalesce(cue_parent_relative_path,relative_path),'(^|/)[^/]*$',''),'/')>0;

CREATE INDEX tracks_ineligible_media_idx ON tracks(medium_id) WHERE source_status='present' AND (scan_tags @> '{"podcast":true}' OR scan_tags @> '{"audiobook":true}');

CREATE INDEX artist_name_keys_bracket_outer_idx ON artist_name_keys(md5(replace(split_part(normalized_key,'(',1),' ',''))) WHERE normalized_key LIKE '%)';

CREATE INDEX artist_name_keys_bracket_inner_idx ON artist_name_keys(md5(replace(split_part(split_part(normalized_key,'(',2),')',1),' ',''))) WHERE normalized_key LIKE '%)';

CREATE INDEX local_model_grouping_paths_idx ON local_model_groupings USING gin(jsonb_path_query_array(assignments,'$[*].path'));

CREATE INDEX catalog_field_layers_track_short_display ON catalog_field_layers(track_id)
 WHERE shown AND track_id IS NOT NULL AND field<>'lyrics';

CREATE INDEX artist_name_keys_legacy_spaceless_idx ON artist_name_keys(md5(replace(normalized_key,' ','')))
 WHERE normalization_version=1;

CREATE INDEX artist_search_names_spaceless_idx ON artist_search_names(md5(replace(normalized_value,' ','')))
 WHERE manual_alias_id IS NULL;

CREATE OR REPLACE VIEW catalog_layer_values(release_id,track_id,field,layer,source,value,evidence,scan_basis,operation_id,valid_context) AS
SELECT c.release_id,NULL::uuid,c.field,'manual','',coalesce(c.value,'null'::jsonb),NULL::jsonb,NULL::jsonb,c.operation_id,NULL::jsonb
FROM release_corrections c
UNION ALL
SELECT m.release_id,t.id,c.field,'manual','',coalesce(c.value,'null'),NULL,NULL,c.operation_id,NULL
FROM track_corrections c JOIN tracks t ON t.id=c.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT r.id,NULL,f.key,'scan',coalesce(d.selected_source,''),f.value,
       CASE WHEN d.release_id IS NOT NULL THEN jsonb_build_object('source',d.selected_source,'selected',d.selected_value,
           'candidates',d.candidates,'rule_id',d.rule_id,'reason',d.reason) END,
       -- 编号图片只作展示兜底，外部封面的“缺少本地封面”依据仍然成立。
       CASE WHEN f.key='artwork' AND f.value @> '{"fallback":true}' THEN 'null'::jsonb ELSE f.value END,
       NULL,CASE WHEN f.key='title' THEN jsonb_build_object('completed_scope',EXISTS (
        SELECT FROM curation_correction_scopes s WHERE s.release_ids @> ARRAY[r.id] AND s.status='done'
        AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=s.operation_id)
        AND NOT EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=s.operation_id AND v.release_id=r.id AND v.withdrawn_by IS NOT NULL))) END
FROM releases r CROSS JOIN LATERAL (
 SELECT key,value FROM jsonb_each(catalog_release_scan_fields(r))
 UNION ALL
 -- 发行状态、语言、文字只保留扫描事实。
 SELECT v.field,v.value FROM release_scan_values v WHERE v.release_id=r.id
 AND v.field NOT IN ('status','language','script')
) f
LEFT JOIN release_field_decisions d ON d.release_id=r.id AND d.field_key=CASE f.key WHEN 'album_types' THEN 'album_type' ELSE f.key END
UNION ALL
SELECT m.release_id,t.id,f.key,'scan',coalesce(o.source_kind,''),f.value,
    CASE WHEN o.track_id IS NOT NULL THEN jsonb_build_object('source',o.source_kind,'value',o.value,'inferred',o.inferred) END,
    f.value,NULL,NULL
FROM tracks t JOIN media m ON m.id=t.medium_id CROSS JOIN LATERAL jsonb_each(catalog_track_scan_fields(t,m)) f
LEFT JOIN track_observations o ON o.track_id=t.id AND o.field_name=f.key
UNION ALL
SELECT v.release_id,v.track_id,
    CASE v.field WHEN 'album' THEN 'title' WHEN 'album_type' THEN 'album_types' WHEN 'medium' THEN 'media_type'
                 WHEN 'region' THEN 'country' ELSE v.field END,
    'model',coalesce(o.origin->>'provider',''),
    CASE v.field WHEN 'album_type' THEN coalesce(to_jsonb(v.album_types),jsonb_build_array(v.value))
                 WHEN 'isrc' THEN jsonb_build_array(replace(v.value,'-',''))
                 WHEN 'year' THEN to_jsonb(v.value::integer) ELSE to_jsonb(v.value) END,
    v.sources,v.scan_basis,v.operation_id,
    jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',v.withdrawn_by IS NOT NULL,'sequence',v.id,'writer_level',1,'raw_category',v.review_basis IS NOT NULL AND v.field IN ('medium','album_type'))
FROM curation_correction_values v
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
    AND v.release_id=ANY(s.release_ids)
WHERE v.track_id IS NULL AND v.field NOT IN ('group','genre','composer','lyricist','arranger','conductor','performer','producer')
UNION ALL
SELECT m.release_id,v.track_id,
    CASE v.field WHEN 'album' THEN 'title' WHEN 'album_type' THEN 'album_types' WHEN 'medium' THEN 'media_type'
                 WHEN 'region' THEN 'country' ELSE v.field END,
    'model',coalesce(o.origin->>'provider',''),
    CASE v.field WHEN 'album_type' THEN coalesce(to_jsonb(v.album_types),jsonb_build_array(v.value))
                 WHEN 'isrc' THEN jsonb_build_array(replace(v.value,'-',''))
                 WHEN 'year' THEN to_jsonb(v.value::integer) ELSE to_jsonb(v.value) END,
    v.sources,v.scan_basis,v.operation_id,
    jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',v.withdrawn_by IS NOT NULL,'sequence',v.id,'writer_level',1,'raw_category',v.review_basis IS NOT NULL AND v.field IN ('medium','album_type'))
FROM curation_correction_values v
JOIN tracks t ON t.id=v.track_id JOIN media m ON m.id=t.medium_id
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
    AND v.release_id=ANY(s.release_ids)
WHERE v.field NOT IN ('group','genre','composer','lyricist','arranger','conductor','performer','producer')
UNION ALL
-- 每项流派保存自己的引文；同一范围、操作内按首次出现的序号合成列表。
SELECT v.release_id,NULL,'genre','model',coalesce(o.origin->>'provider',''),
       jsonb_agg(v.value ORDER BY v.id) FILTER (WHERE v.occurrence=1),
       jsonb_path_query_array(jsonb_agg(v.sources ORDER BY v.id),'$[*][*]'),
       v.scan_basis,v.operation_id,
       jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',bool_or(v.withdrawn_by IS NOT NULL),
                          'sequence',max(v.id),'writer_level',1)
FROM (
    SELECT g.*,row_number() OVER (PARTITION BY g.release_id,g.directory_key,g.source_digest,g.operation_id,
        casefold(normalize(g.value,NFKC) COLLATE pg_unicode_fast) ORDER BY g.id) AS occurrence
    FROM curation_correction_values g WHERE g.field='genre' AND g.track_id IS NULL
) v
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
    AND v.release_id=ANY(s.release_ids)
GROUP BY v.release_id,v.directory_key,v.source_digest,v.operation_id,v.scan_basis,o.origin->>'provider',(s.directory_key IS NOT NULL)
UNION ALL
-- 角色拆分仍按原操作和标签出现次序核对，合为一首曲目的一份模型署名。
SELECT m.release_id,t.id,'role_credits','model',coalesce(o.origin->>'provider',''),
       jsonb_agg(jsonb_build_object('role',v.field,'name',part.name) ORDER BY v.id,part.ord),
       jsonb_path_query_array(jsonb_agg(v.sources ORDER BY v.id,part.ord),'$[*][*]'),
       v.scan_basis,v.operation_id,
       jsonb_build_object('scope_valid',s.directory_key IS NOT NULL,'withdrawn',bool_or(v.withdrawn_by IS NOT NULL),
                          'sequence',max(v.id),'writer_level',1)
FROM curation_correction_values v JOIN tracks t ON t.id=v.track_id JOIN media m ON m.id=t.medium_id
LEFT JOIN local_credit_parts p ON (p.operation_id,p.target_id,p.role,p.raw)=(v.operation_id,v.track_id,v.field,v.before_value)
 AND p.source_ref=t.id::text||'/'||(v.sources->0->>'tag')||'/'||(v.sources->0->>'occurrence_index')
CROSS JOIN LATERAL jsonb_array_elements_text(coalesce(p.parts,v.review_basis->0->'parts')) WITH ORDINALITY part(name,ord)
LEFT JOIN operations o ON o.id=v.operation_id
LEFT JOIN curation_correction_scopes s ON (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
 AND v.release_id=ANY(s.release_ids)
WHERE v.field IN ('composer','lyricist','arranger','conductor','performer','producer')
GROUP BY m.release_id,t.id,o.origin->>'provider',v.scan_basis,v.operation_id,(s.directory_key IS NOT NULL)
UNION ALL
SELECT a.release_id,NULL,a.field,'model',a.source,a.value,NULL,a.scan_basis,a.operation_id,
       catalog_unscoped_context(a.operation_id,a.release_id,NULL,a.field,a.writer_level)
FROM release_unscoped_model_values a
UNION ALL
SELECT m.release_id,t.id,a.field,'model',a.source,a.value,NULL,a.scan_basis,a.operation_id,
       catalog_unscoped_context(a.operation_id,m.release_id,t.id,a.field,a.writer_level)
FROM track_unscoped_model_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT a.release_id,NULL,a.field,'external',a.source,a.value,jsonb_strip_nulls(jsonb_build_object('snapshot_id',a.snapshot_id)),
       a.scan_basis,a.operation_id,jsonb_build_object('stored',true,'writer_level',a.writer_level)
FROM release_external_values a
UNION ALL
SELECT m.release_id,t.id,a.field,'external',a.source,a.value,jsonb_strip_nulls(jsonb_build_object('snapshot_id',a.snapshot_id)),
       a.scan_basis,a.operation_id,jsonb_build_object('stored',true,'writer_level',a.writer_level)
FROM track_external_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id
UNION ALL
SELECT a.release_id,NULL,'artwork','external',a.source,jsonb_build_object('ref',a.storage_key),
       jsonb_build_object('external_id',a.external_id),'null'::jsonb,a.operation_id,NULL
FROM release_external_artworks a
UNION ALL
SELECT m.release_id,t.id,'lyrics','external',e.source,to_jsonb(e.lyrics),
       jsonb_build_object('external_id',e.external_id),e.scan_basis,e.operation_id,NULL
FROM track_external_lyrics e JOIN tracks t ON t.id=e.track_id JOIN media m ON m.id=t.medium_id;

CREATE OR REPLACE VIEW track_effective AS
SELECT t.id,t.medium_id,CASE WHEN pg_input_is_valid(v.fields->>'track_number','integer') THEN (v.fields->>'track_number')::integer ELSE t.position END AS position,
    coalesce(v.fields->>'title','') AS title,coalesce(v.fields->>'artist','') AS artist,
    (v.fields->>'disc_number')::integer AS disc_number,t.source_root_id,t.relative_path,t.source_status,t.observed_at,
    t.source_kind,t.source_identity,(v.fields->>'duration_ms')::float8/1000 AS duration_seconds,t.codec,t.sample_rate,t.channels,t.bitrate,
    t.cue_sheet_path,t.cue_parent_relative_path,t.cue_referenced_file,t.cue_index_frames,t.cue_end_frames,v.fields->'isrc'->>0 AS cue_isrc,
    t.bit_depth,t.content_fingerprint,t.source_size,t.source_modified_at,(SELECT f.value #>> '{}' FROM catalog_field_layers f WHERE f.track_id=t.id AND f.field='lyrics' AND f.shown) AS lyrics,t.lyrics_source,
    v.fields->'works'->0->>'title' AS work_title,t.work_catalog,t.work_index,t.movement_number,t.movement_title,t.work_source,t.edit_revision,t.scan_tags,t.sort_position
FROM tracks t CROSS JOIN LATERAL (
    SELECT jsonb_object_agg(field,value) AS fields FROM catalog_field_layers WHERE track_id=t.id AND shown AND field<>'lyrics'
) v;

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
END $$;

-- UPSERT 将插入和冲突更新放在不同的转换表。同一表各事件的 BEFORE 均先于 AFTER，
-- 最后一个 AFTER 合并编号并刷新。计数和编号按事务和表隔离，级联写入也在该表最后一个事件结束后清空。
CREATE FUNCTION catalog_attention_statement_begin() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 slot text := 'roomusic.attention_' || TG_RELID;
 outstanding integer := coalesce(nullif(current_setting(slot,true),'')::integer,0);
BEGIN
 PERFORM set_config(slot,(outstanding+1)::text,true);
 RETURN NULL;
END $$;

CREATE FUNCTION catalog_attention_statement_finish(relation_id oid,ids uuid[]) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
 slot text := 'roomusic.attention_' || relation_id;
 remaining integer := current_setting(slot)::integer-1;
 pending uuid[] := nullif(current_setting(slot || '_ids',true),'')::uuid[];
BEGIN
 PERFORM set_config(slot,remaining::text,true);
 IF remaining>0 THEN
   IF cardinality(ids)>0 THEN PERFORM set_config(slot || '_ids',(pending || ids)::text,true); END IF;
   RETURN;
 END IF;
 IF pending IS NOT NULL THEN
   SELECT array_agg(DISTINCT id) INTO ids FROM unnest(pending || ids) id;
   PERFORM set_config(slot || '_ids','',true);
 END IF;
 IF cardinality(ids)>0 THEN PERFORM catalog_refresh_attention(ids); END IF;
END $$;

DROP TRIGGER attention_work_state ON curation_work_states;
CREATE TRIGGER attention_work_state_begin BEFORE INSERT OR UPDATE OR DELETE ON curation_work_states
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_statement_begin();
CREATE FUNCTION catalog_attention_work_state_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 IF TG_OP='UPDATE' THEN
   SELECT array_agg(DISTINCT target_id) INTO ids FROM new_rows n FULL JOIN old_rows o USING(subject,target_id)
     WHERE subject IN ('release','artwork') AND (
       n.status IS DISTINCT FROM o.status OR subject='artwork' AND n.needs_work IS DISTINCT FROM o.needs_work
       OR n.status='done' AND (n.result->'conflicts',n.result->'mode',n.result->'method')
         IS DISTINCT FROM (o.result->'conflicts',o.result->'mode',o.result->'method'));
 ELSE
   SELECT array_agg(DISTINCT target_id) INTO ids FROM changed
     WHERE subject IN ('release','artwork');
 END IF;
 PERFORM catalog_attention_statement_finish(TG_RELID,ids);
 RETURN NULL;
END $$;
CREATE TRIGGER attention_work_state_insert AFTER INSERT ON curation_work_states
 REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_work_state_statement();
CREATE TRIGGER attention_work_state_update AFTER UPDATE ON curation_work_states
 REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_work_state_statement();
CREATE TRIGGER attention_work_state_delete AFTER DELETE ON curation_work_states
 REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_work_state_statement();

DROP TRIGGER attention_match_result ON curation_release_match_results;
CREATE TRIGGER attention_match_result_begin BEFORE INSERT OR UPDATE OR DELETE ON curation_release_match_results
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_statement_begin();
CREATE FUNCTION catalog_attention_match_result_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 IF TG_OP='UPDATE' THEN
   SELECT array_agg(DISTINCT release_id) INTO ids FROM new_rows n FULL JOIN old_rows o USING(release_id,source)
     WHERE (n.status,n.accepted_differences,n.match_operation_id) IS DISTINCT FROM (o.status,o.accepted_differences,o.match_operation_id);
 ELSE
   SELECT array_agg(DISTINCT release_id) INTO ids FROM changed;
 END IF;
 PERFORM catalog_attention_statement_finish(TG_RELID,ids);
 RETURN NULL;
END $$;
CREATE TRIGGER attention_match_result_insert AFTER INSERT ON curation_release_match_results
 REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_match_result_statement();
CREATE TRIGGER attention_match_result_update AFTER UPDATE ON curation_release_match_results
 REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_match_result_statement();
CREATE TRIGGER attention_match_result_delete AFTER DELETE ON curation_release_match_results
 REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_match_result_statement();

DROP TRIGGER attention_scope ON curation_correction_scopes;
CREATE TRIGGER attention_scope_begin BEFORE INSERT OR UPDATE OR DELETE ON curation_correction_scopes
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_statement_begin();
CREATE FUNCTION catalog_attention_scope_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 IF TG_OP='UPDATE' THEN
   SELECT array_agg(DISTINCT id) INTO ids FROM new_rows n FULL JOIN old_rows o USING(directory_key)
     CROSS JOIN LATERAL unnest(o.release_ids || n.release_ids) id
     WHERE (n.status,n.result,n.release_ids,n.last_error,n.attempts,n.model)
       IS DISTINCT FROM (o.status,o.result,o.release_ids,o.last_error,o.attempts,o.model)
       AND (n.directory_key IS NULL OR o.directory_key IS NULL OR NOT
         (o.status IN ('waiting','in_progress') AND n.status IN ('waiting','in_progress') AND o.release_ids=n.release_ids));
 ELSE
   SELECT array_agg(DISTINCT id) INTO ids FROM changed CROSS JOIN LATERAL unnest(release_ids) id;
 END IF;
 PERFORM catalog_attention_statement_finish(TG_RELID,ids);
 RETURN NULL;
END $$;
CREATE TRIGGER attention_scope_insert AFTER INSERT ON curation_correction_scopes
 REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_scope_statement();
CREATE TRIGGER attention_scope_update AFTER UPDATE ON curation_correction_scopes
 REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_scope_statement();
CREATE TRIGGER attention_scope_delete AFTER DELETE ON curation_correction_scopes
 REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_scope_statement();

DROP TRIGGER attention_match_link ON external_links;
CREATE TRIGGER attention_match_link_begin BEFORE INSERT OR UPDATE OR DELETE ON external_links
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_statement_begin();
CREATE FUNCTION catalog_attention_match_link_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 IF TG_OP='UPDATE' THEN
   WITH links AS (
     SELECT n.object_type,n.object_id FROM new_rows n LEFT JOIN old_rows o USING(id)
     WHERE (n.source='musicbrainz' OR n.object_type='release') AND
       (o.id IS NULL OR (n.external_id,n.operation_id) IS DISTINCT FROM (o.external_id,o.operation_id))
   )
   SELECT array_agg(DISTINCT release_id) INTO ids FROM (
     SELECT l.object_id AS release_id FROM links l WHERE l.object_type IN ('release','release_group_match')
     UNION ALL SELECT m.release_id FROM links l JOIN tracks t ON t.id=l.object_id JOIN media m ON m.id=t.medium_id
       WHERE l.object_type='track'
   ) affected;
 ELSE
   WITH links AS (SELECT object_type,object_id FROM changed WHERE (source='musicbrainz' OR object_type='release'))
   SELECT array_agg(DISTINCT release_id) INTO ids FROM (
     SELECT l.object_id AS release_id FROM links l WHERE l.object_type IN ('release','release_group_match')
     UNION ALL SELECT m.release_id FROM links l JOIN tracks t ON t.id=l.object_id JOIN media m ON m.id=t.medium_id
       WHERE l.object_type='track'
   ) affected;
 END IF;
 PERFORM catalog_attention_statement_finish(TG_RELID,ids);
 RETURN NULL;
END $$;
CREATE TRIGGER attention_match_link_insert AFTER INSERT ON external_links
 REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_match_link_statement();
CREATE TRIGGER attention_match_link_update AFTER UPDATE ON external_links
 REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_match_link_statement();
CREATE TRIGGER attention_match_link_delete AFTER DELETE ON external_links
 REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_match_link_statement();

DROP TRIGGER attention_model ON curation_settings;
CREATE TRIGGER attention_model_begin BEFORE UPDATE ON curation_settings
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_statement_begin();
CREATE FUNCTION catalog_attention_model_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids uuid[];
BEGIN
 SELECT array_agg(r.id) INTO ids FROM releases r WHERE EXISTS (
   SELECT FROM new_rows n JOIN old_rows o USING(id)
   WHERE (n.model,n.enabled_by) IS DISTINCT FROM (o.model,o.enabled_by));
 PERFORM catalog_attention_statement_finish(TG_RELID,ids);
 RETURN NULL;
END $$;
CREATE TRIGGER attention_model_update AFTER UPDATE ON curation_settings
 REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_model_statement();

DROP TRIGGER attention_user_model ON steward_user_settings;
CREATE TRIGGER attention_user_model_begin BEFORE INSERT OR UPDATE OR DELETE ON steward_user_settings
 FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_statement_begin();
CREATE FUNCTION catalog_attention_user_model_statement() RETURNS trigger LANGUAGE plpgsql AS $$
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
CREATE TRIGGER attention_user_model_insert AFTER INSERT ON steward_user_settings
 REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_user_model_statement();
CREATE TRIGGER attention_user_model_update AFTER UPDATE ON steward_user_settings
 REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_user_model_statement();
CREATE TRIGGER attention_user_model_delete AFTER DELETE ON steward_user_settings
 REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION catalog_attention_user_model_statement();
