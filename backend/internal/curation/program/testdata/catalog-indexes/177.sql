-- 从 5220d007 提取的业务 SQL。按 plan 标记逐条绑定合成夹具参数执行。

-- plan S11
WITH owners AS (
 SELECT operation_id,coalesce(track_id,release_id) AS target FROM catalog_field_layers
 WHERE shown AND layer='model' AND release_id=ANY($1::uuid[]) AND
 ((track_id IS NULL AND field='album_artist') OR (track_id IS NOT NULL AND field='artist'))
 ), parts AS (
 SELECT p.* FROM owners o JOIN local_credit_parts p ON (p.operation_id,p.target_id)=(o.operation_id,o.target) WHERE p.role IN ('album_artist','track_artist','release_artist')
 ), sources AS (
 SELECT DISTINCT p.operation_id,p.target_id,e.track_id,e.role FROM parts p JOIN artist_tag_evidence e
 ON e.track_id=CASE WHEN pg_input_is_valid(split_part(p.source_ref,'/',1),'uuid') THEN split_part(p.source_ref,'/',1)::uuid END
 AND p.source_ref=e.track_id::text||'/'||e.tag_key||'/'||e.occurrence_index::text
 AND p.raw=e.raw_value AND e.role=CASE p.role WHEN 'release_artist' THEN 'track_artist' ELSE p.role END
 ), entries AS (
 SELECT s.target_id,s.track_id::text||'/'||s.role AS source,e.occurrence_index,e.tag_key,e.raw_value,p.parts
 FROM sources s JOIN artist_tag_evidence e ON (e.track_id,e.role)=(s.track_id,s.role)
 LEFT JOIN parts p ON p.operation_id=s.operation_id AND p.target_id=s.target_id AND p.raw=e.raw_value
 AND p.source_ref=e.track_id::text||'/'||e.tag_key||'/'||e.occurrence_index::text
 AND e.role=CASE p.role WHEN 'release_artist' THEN 'track_artist' ELSE p.role END
 UNION ALL SELECT target_id,source_ref,0,'',raw,parts FROM parts WHERE source_ref=target_id::text||'/scan/'||role
 ) SELECT target_id::text,source,raw_value,parts FROM entries ORDER BY target_id,source,occurrence_index,tag_key

-- plan S15-alias-pairs
WITH batch AS (SELECT n.key_id FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id
 WHERE c.release_id=ANY($1::uuid[])
 UNION SELECT n.key_id FROM media m JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 JOIN artist_effective_credits c ON c.track_id=t.id JOIN artist_names n ON n.id=c.name_id WHERE m.release_id=ANY($1::uuid[])), pairs AS (
 SELECT p.bracket_key_id,p.alias_key_id,p.alias_part FROM jsonb_to_recordset($2::jsonb)
 AS p(bracket_key_id uuid,alias_key_id uuid,alias_part text)
 WHERE p.bracket_key_id IN (SELECT key_id FROM batch) OR p.alias_key_id IN (SELECT key_id FROM batch)
 ), keys AS (
 SELECT bracket_key_id AS key_id FROM pairs UNION SELECT alias_key_id FROM pairs
 ), occurrences AS (
 SELECT n.key_id,c.release_id,n.spelling FROM keys k JOIN artist_names n ON n.key_id=k.key_id
 JOIN artist_effective_credits c ON c.name_id=n.id WHERE c.release_id IS NOT NULL
 AND EXISTS(SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id
 WHERE m.release_id=c.release_id AND t.source_status='present')
 UNION ALL
 SELECT n.key_id,m.release_id,n.spelling FROM keys k JOIN artist_names n ON n.key_id=k.key_id
 JOIN artist_effective_credits c ON c.name_id=n.id JOIN tracks t ON t.id=c.track_id AND t.source_status='present'
 JOIN media m ON m.id=t.medium_id
 ), occ AS (
 SELECT key_id,release_id,min(spelling COLLATE "C") AS spelling FROM occurrences GROUP BY key_id,release_id
 ) INSERT INTO artist_alias_signals(left_key_id,right_key_id,bracket_key_id,alias_part,release_id,alias_release_id,left_name,right_name)
 SELECT least(p.bracket_key_id,p.alias_key_id),greatest(p.bracket_key_id,p.alias_key_id),p.bracket_key_id,p.alias_part,
 b.release_id,a.release_id,CASE WHEN p.bracket_key_id<p.alias_key_id THEN b.spelling ELSE a.spelling END,
 CASE WHEN p.bracket_key_id<p.alias_key_id THEN a.spelling ELSE b.spelling END
 FROM pairs p JOIN occ b ON b.key_id=p.bracket_key_id JOIN occ a ON a.key_id=p.alias_key_id
 WHERE b.release_id=ANY($1::uuid[]) OR a.release_id=ANY($1::uuid[]) ON CONFLICT DO NOTHING

-- plan S15-alias
WITH batch AS (SELECT n.key_id FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id
 WHERE c.release_id=ANY($1::uuid[])
 UNION SELECT n.key_id FROM media m JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 JOIN artist_effective_credits c ON c.track_id=t.id JOIN artist_names n ON n.id=c.name_id WHERE m.release_id=ANY($1::uuid[])), names AS (
 SELECT DISTINCT md5(replace(k.normalized_key,' ','')) AS hash FROM batch b JOIN artist_name_keys k ON k.id=b.key_id
 ), brackets AS (
 SELECT k.id FROM batch b JOIN artist_name_keys k ON k.id=b.key_id WHERE k.normalized_key LIKE '%)'
 UNION SELECT k.id FROM names n JOIN artist_name_keys k
 ON md5(replace(split_part(k.normalized_key,'(',1),' ',''))=n.hash WHERE k.normalized_key LIKE '%)'
 UNION SELECT k.id FROM names n JOIN artist_name_keys k
 ON md5(replace(split_part(split_part(k.normalized_key,'(',2),')',1),' ',''))=n.hash WHERE k.normalized_key LIKE '%)'
 ) SELECT b.id::text,n.spelling FROM brackets b JOIN artist_names n ON n.key_id=b.id

-- plan S15-facts
WITH scoped AS MATERIALIZED (
 SELECT id,release_id,track_id,role,name_id,layer FROM artist_credits WHERE release_id=ANY($1::uuid[])
 UNION ALL SELECT c.id,c.release_id,c.track_id,c.role,c.name_id,c.layer FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN artist_credits c ON c.track_id=t.id WHERE m.release_id=ANY($1::uuid[])
 ) DELETE FROM artist_credits target USING scoped c WHERE target.id=c.id AND NOT EXISTS
 (SELECT 1 FROM jsonb_to_recordset($2::jsonb) AS f(release_id uuid,track_id uuid,role text,name_id uuid,position int,layer text)
 WHERE coalesce(f.track_id,f.release_id)=coalesce(c.track_id,c.release_id) AND (f.track_id IS NULL)=(c.track_id IS NULL) AND f.role=c.role AND f.name_id=c.name_id AND f.layer=c.layer)

-- plan S15-match-names
SELECT EXISTS(SELECT FROM external_links l WHERE l.source='musicbrainz' AND l.object_type IN ('release','release_group_match','track') AND l.object_id IN (SELECT $1::uuid UNION ALL SELECT t.id FROM tracks t JOIN media d ON t.medium_id=d.id WHERE d.release_id=$1) AND NOT EXISTS(SELECT FROM curation_match_names n WHERE n.basis_link_id=l.id))

-- plan S15-protect
WITH lookup AS (SELECT unnest($1::text[]) AS name),
 matching AS (
 SELECT k.id,k.normalized_key,k.initial_artist_id FROM lookup w JOIN artist_name_keys k
 ON k.key_hash=sha256(convert_to(w.name,'UTF8')) AND k.normalized_key=w.name UNION ALL SELECT k.id,k.normalized_key,k.initial_artist_id FROM unnest($3::text[]) w(name) JOIN artist_name_keys k ON md5(replace(k.normalized_key,' ',''))=md5(w.name) AND replace(k.normalized_key,' ','')=w.name WHERE k.normalization_version=1
 ), keys AS (
 SELECT k.id,k.normalized_key,coalesce(o.redirect_artist_id,b.artist_id,k.initial_artist_id) AS artist_id
 FROM matching k LEFT JOIN artist_name_bindings b ON b.key_id=k.id
 LEFT JOIN artist_overrides o ON o.artist_id=coalesce(b.artist_id,k.initial_artist_id)
 ), names AS (
 SELECT s.artist_id,s.original_value FROM lookup w JOIN artist_search_names s ON md5(s.normalized_value)=md5(w.name)
 AND s.manual_alias_id IS NULL AND s.normalized_value=w.name UNION ALL SELECT artist_id,original_value FROM unnest($3::text[]) w(name) JOIN artist_search_names s ON md5(replace(s.normalized_value,' ',''))=md5(w.name) AND replace(s.normalized_value,' ','')=w.name WHERE s.manual_alias_id IS NULL
 ), wanted AS (SELECT artist_id FROM keys UNION SELECT artist_id FROM names),
 sources AS (
 SELECT w.artist_id,w.artist_id AS source_id FROM wanted w
 WHERE NOT EXISTS(SELECT FROM artist_overrides o WHERE o.artist_id=w.artist_id AND o.redirect_artist_id IS NOT NULL)
 UNION ALL SELECT w.artist_id,o.artist_id FROM wanted w JOIN artist_overrides o ON o.redirect_artist_id=w.artist_id
 ), linked AS (
 SELECT DISTINCT s.artist_id FROM sources s JOIN external_links l
 ON l.source='musicbrainz' AND l.object_type='artist' AND l.object_id=s.source_id
 )
 SELECT k.normalized_key FROM keys k WHERE EXISTS(SELECT FROM artist_names n JOIN artist_credits c ON c.name_id=n.id
 LEFT JOIN tracks t ON t.id=c.track_id LEFT JOIN media m ON m.id=t.medium_id
 WHERE n.key_id=k.id AND c.role IN ('release_artist','album_artist','track_artist')
 AND coalesce(c.release_id,m.release_id)<>ALL(coalesce($2::uuid[],'{}')))
 OR k.artist_id IN (SELECT artist_id FROM linked)
 UNION SELECT s.original_value FROM names s JOIN linked USING(artist_id)

-- plan S15-relaxed
WITH visible AS (SELECT releases.id FROM releases WHERE EXISTS (
		SELECT 1
		FROM tracks visible_tracks
		JOIN media visible_media ON visible_media.id = visible_tracks.medium_id
		WHERE visible_media.release_id = releases.id
		  AND visible_tracks.source_status = 'present'
	)), matches AS (
 SELECT m.*,r.group_id,r.title,coalesce(nullif(r.album_artist,''),r.artist,'') artist
 FROM curation_edition_matches m JOIN visible v ON v.id=m.release_id
 JOIN release_effective r ON r.id=m.release_id WHERE m.relaxed AND m.release_id=$5::uuid), filtered AS(SELECT * FROM matches WHERE $1='all' OR version_uncertain),
 paged AS (SELECT * FROM filtered ORDER BY checked_at DESC,release_id LIMIT $3 OFFSET ($2::bigint-1)*$3)
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(m)||jsonb_build_object(
 'source','musicbrainz','method',o.after_state->'method','basis',coalesce(o.origin->'basis_i18n'->$4::text,o.origin->'basis'),'external',o.after_state->'external',
 'external_edition',CASE WHEN snap.id IS NOT NULL THEN jsonb_build_object(
   'title',snap.body->'title','artist_credit',snap.body->'artist-credit','date',snap.body->'date','country',snap.body->'country',
   'barcode',snap.body->'barcode','label_info',snap.body->'label-info',
   'media',(SELECT jsonb_agg(jsonb_build_object('position',disc->'position','format',disc->'format','track_count',disc->'track-count') ORDER BY n)
     FROM jsonb_array_elements(snap.body->'media') WITH ORDINALITY d(disc,n))) END,
 'verification',w.result->'verification','rule',w.result->'rule','local',(SELECT jsonb_build_object('fields',coalesce((SELECT jsonb_object_agg(field,value) FROM (
   SELECT DISTINCT ON (field) field,value FROM catalog_field_layers
   WHERE release_id=m.release_id AND track_id IS NULL AND valid AND layer IN ('manual','model','scan')
   AND field IN ('title','album_artist','artist','year','edition','release_date','label','country','barcode','catalog_number','media_type')
   ORDER BY field,rank,source) fields),'{}'), 'tracks',coalesce((
 SELECT jsonb_agg(jsonb_build_object('track_id',t.id,'disc',d.position,'position',t.position,'title',t.title,'artist',t.artist,
 'duration_seconds',t.duration_seconds,'identifiers',(SELECT coalesce(jsonb_agg(jsonb_build_object('kind',i.kind,'value',i.value) ORDER BY i.kind,i.value),'[]')
 FROM track_identifiers i WHERE i.track_id=t.id)) ORDER BY d.position,t.position,t.id)
 FROM media d JOIN tracks t ON t.medium_id=d.id AND t.source_status='present' WHERE d.release_id=m.release_id),'[]')))) ORDER BY m.checked_at DESC,m.release_id)
 FROM paged m JOIN operations o ON o.id=m.operation_id
 JOIN curation_release_match_results result ON result.release_id=m.release_id AND result.source='musicbrainz' AND result.match_operation_id=m.operation_id
 LEFT JOIN external_snapshots snap ON snap.id=result.snapshot_id AND snap.source=result.source AND snap.entity_type='release' AND snap.entity_id=m.external_id
 LEFT JOIN curation_work_states w ON w.subject='release' AND w.target_id=m.release_id),'[]'),
 'pagination',jsonb_build_object('page',$2::bigint,'page_size',$3::integer,'total',(SELECT count(*) FROM filtered)))

-- plan S2
SELECT count(DISTINCT v.release_id),count(*)
 FROM curation_correction_values v JOIN curation_eligible_releases e ON e.id=v.release_id LEFT JOIN curation_correction_scopes s ON s.directory_key=v.directory_key
 AND s.source_digest=v.source_digest AND v.release_id=ANY(s.release_ids)
 WHERE NOT (v.before_value IS NOT DISTINCT FROM v.value AND v.album_types IS NULL
 AND NOT EXISTS (SELECT FROM local_credit_parts p WHERE p.operation_id=v.operation_id
   AND p.target_id=coalesce(v.track_id,v.release_id)
   AND p.role=CASE v.field WHEN 'artist' THEN 'track_artist' ELSE v.field END
   AND jsonb_array_length(p.parts)>1)) AND (CASE
 WHEN v.withdrawn_by IS NOT NULL THEN 'reverted'
 WHEN EXISTS(SELECT FROM release_corrections m WHERE v.track_id IS NULL AND m.release_id=v.release_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'album_artist' END))
   OR EXISTS(SELECT FROM track_corrections m WHERE m.track_id=v.track_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'artist' END))
 THEN 'manual'
 WHEN s.directory_key IS NULL THEN 'local_changed'
 WHEN s.operation_id IS DISTINCT FROM v.operation_id THEN 'superseded'
 WHEN v.field='group' OR (v.display_field IS NOT NULL
   AND NOT CASE WHEN v.track_id IS NULL THEN
     EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id IS NULL
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid)
   ELSE
     EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id=v.track_id
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid)
   END)
 THEN 'basis_invalid'
 END) IS NULL

-- plan S3
WITH visible AS (SELECT releases.id FROM releases WHERE EXISTS (
		SELECT 1
		FROM tracks visible_tracks
		JOIN media visible_media ON visible_media.id = visible_tracks.medium_id
		WHERE visible_media.release_id = releases.id
		  AND visible_tracks.source_status = 'present'
	)),
 issues AS (WITH issue_counts AS (
		SELECT releases.id,NOT state.ready AS processing, max(a.detected_at) FILTER (WHERE NOT a.reviewed) AS open_at,
        count(*) FILTER (WHERE a.kind IS NOT NULL AND NOT a.reviewed) AS open_all,
        count(*) FILTER (WHERE a.kind IN ('uncertain','model_external_mismatch','model_rejected','model_unverified','plugin_unverified') AND NOT a.reviewed) AS open_fields,
        count(*) FILTER (WHERE a.kind='uncertain' AND NOT a.reviewed) AS open_uncertain,
        count(*) FILTER (WHERE a.kind='model_rejected' AND NOT a.reviewed) AS open_model_rejected,
        count(*) FILTER (WHERE a.kind='model_unverified' AND NOT a.reviewed) AS open_model_unverified,
        count(*) FILTER (WHERE a.kind='plugin_unverified' AND NOT a.reviewed) AS open_plugin_unverified,
        count(*) FILTER (WHERE a.kind='unidentified' AND NOT a.reviewed) AS open_unidentified,
        count(*) FILTER (WHERE a.kind='artwork_unselected' AND NOT a.reviewed) AS open_artwork_unselected,
        count(*) FILTER (WHERE a.kind='artwork_missing' AND NOT a.reviewed) AS open_artwork_missing,
        count(*) FILTER (WHERE a.kind='correction_shelved' AND NOT a.reviewed) AS open_correction_shelved,
        count(*) FILTER (WHERE a.kind='grouping' AND NOT a.reviewed) AS open_grouping,
        count(*) FILTER (WHERE a.kind='missing' AND NOT a.reviewed) AS open_missing,
        count(*) FILTER (WHERE a.kind IS NOT NULL AND a.reviewed) AS reviewed_all,
        count(*) FILTER (WHERE a.kind IN ('uncertain','model_external_mismatch','model_rejected','model_unverified','plugin_unverified') AND a.reviewed) AS reviewed_fields,
        count(*) FILTER (WHERE a.kind='uncertain' AND a.reviewed) AS reviewed_uncertain,
        count(*) FILTER (WHERE a.kind='model_rejected' AND a.reviewed) AS reviewed_model_rejected,
        count(*) FILTER (WHERE a.kind='model_unverified' AND a.reviewed) AS reviewed_model_unverified,
        count(*) FILTER (WHERE a.kind='plugin_unverified' AND a.reviewed) AS reviewed_plugin_unverified,
        count(*) FILTER (WHERE a.kind='unidentified' AND a.reviewed) AS reviewed_unidentified,
        count(*) FILTER (WHERE a.kind='artwork_unselected' AND a.reviewed) AS reviewed_artwork_unselected,
        count(*) FILTER (WHERE a.kind='artwork_missing' AND a.reviewed) AS reviewed_artwork_missing,
        count(*) FILTER (WHERE a.kind='correction_shelved' AND a.reviewed) AS reviewed_correction_shelved,
        count(*) FILTER (WHERE a.kind='grouping' AND a.reviewed) AS reviewed_grouping,
        count(*) FILTER (WHERE a.kind='missing' AND a.reviewed) AS reviewed_missing
        FROM visible releases JOIN catalog_attention_release_state state ON state.release_id=releases.id
        LEFT JOIN catalog_attention_reviews a ON a.release_id=releases.id
        GROUP BY releases.id,state.ready
	) SELECT * FROM issue_counts WHERE open_all>0), sources AS (SELECT m.release_id id,max(m.checked_at) at,
 CASE WHEN bool_or(m.status='conflict') THEN 'conflict' ELSE 'unmatched' END state,sum(jsonb_array_length(m.candidates)) candidates
 FROM curation_release_match_results m JOIN visible v ON v.id=m.release_id JOIN curation_eligible_releases e ON e.id=v.id
 WHERE (m.source='musicbrainz' OR EXISTS (SELECT FROM source_plugins p WHERE 'plugin:'||p.id=m.source)) AND (m.status='conflict' OR m.status='unmatched' AND EXISTS (SELECT FROM curation_work_states s WHERE s.subject=CASE WHEN m.source LIKE 'plugin:%' THEN 'plugin_release' ELSE 'release' END AND s.target_id=m.release_id AND (m.source LIKE 'plugin:%' OR s.status='unmatched' AND coalesce(s.match_rule_version,s.rule_version)=$1)))
 AND NOT EXISTS (SELECT FROM curation_release_match_results x WHERE x.release_id=m.release_id AND x.status='matched')
   AND NOT EXISTS (SELECT FROM curation_work_states mb WHERE mb.subject='release' AND mb.target_id=m.release_id AND mb.status='matched') AND NOT EXISTS (SELECT FROM (SELECT release_id,source,file_digest,reason,operation_id,created_at FROM curation_active_match_dismissals
 UNION ALL SELECT o.target_id,m.source,o.after_state->>'file_digest',o.after_state->>'reason',o.id,o.created_at
 FROM operations o JOIN curation_release_match_results m ON m.release_id=o.target_id AND m.source LIKE 'plugin:%'
 AND m.status IN ('conflict','unmatched') AND o.after_state->'sources' ? m.source
 WHERE o.operation_type='curation_match_dismissal' AND o.after_state->>'scope'='release'
 AND o.after_state->>'file_digest'=curation_release_file_digest(o.target_id)
 AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)) d WHERE d.release_id=m.release_id AND d.source=m.source)
 GROUP BY m.release_id),
 open_release AS (
 SELECT id,greatest(i.open_at,s.at) at,
 array_remove(ARRAY[
 CASE WHEN s.id IS NOT NULL OR i.open_unidentified>0 THEN 'source' END,
 CASE WHEN i.open_artwork_missing+i.open_artwork_unselected>0 THEN 'artwork' END,
 CASE WHEN i.open_fields>0 THEN 'fields' END,CASE WHEN i.open_grouping>0 THEN 'grouping' END,
 CASE WHEN i.open_missing>0 THEN 'missing_tracks' END,CASE WHEN i.open_correction_shelved>0 THEN 'correction_shelved' END],NULL) categories,
 jsonb_build_object('source',CASE WHEN s.id IS NOT NULL OR i.open_unidentified>0 THEN jsonb_build_object('state',coalesce(s.state,'unidentified'),'candidates',coalesce(s.candidates,0)) END,
 'artwork',CASE WHEN i.open_artwork_missing>0 THEN 'artwork_missing' WHEN i.open_artwork_unselected>0 THEN 'artwork_unselected' END,
 'fields',coalesce(i.open_fields,0),'plugin',coalesce(i.open_plugin_unverified,0),'grouping',coalesce(i.open_grouping>0,false),
 'missing_tracks',coalesce(i.open_missing,0),'correction_shelved',coalesce(i.open_correction_shelved>0,false)) detail
 FROM issues i FULL JOIN sources s USING(id)),
 handled AS (SELECT d.release_id id,'ignored' category,d.operation_id,1 AS n FROM (SELECT release_id,source,file_digest,reason,operation_id,created_at FROM curation_active_match_dismissals
 UNION ALL SELECT o.target_id,m.source,o.after_state->>'file_digest',o.after_state->>'reason',o.id,o.created_at
 FROM operations o JOIN curation_release_match_results m ON m.release_id=o.target_id AND m.source LIKE 'plugin:%'
 AND m.status IN ('conflict','unmatched') AND o.after_state->'sources' ? m.source
 WHERE o.operation_type='curation_match_dismissal' AND o.after_state->>'scope'='release'
 AND o.after_state->>'file_digest'=curation_release_file_digest(o.target_id)
 AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)) d JOIN visible e ON e.id=d.release_id
 UNION ALL SELECT m.release_id,'relaxed',m.operation_id,1 FROM curation_edition_matches m JOIN visible e ON e.id=m.release_id WHERE m.relaxed
 UNION ALL SELECT v.release_id,'corrected',v.operation_id,count(*) FROM curation_correction_values v JOIN visible e ON e.id=v.release_id LEFT JOIN curation_correction_scopes s ON s.directory_key=v.directory_key
 AND s.source_digest=v.source_digest AND v.release_id=ANY(s.release_ids)
 WHERE NOT (v.before_value IS NOT DISTINCT FROM v.value AND v.album_types IS NULL
 AND NOT EXISTS (SELECT FROM local_credit_parts p WHERE p.operation_id=v.operation_id
   AND p.target_id=coalesce(v.track_id,v.release_id)
   AND p.role=CASE v.field WHEN 'artist' THEN 'track_artist' ELSE v.field END
   AND jsonb_array_length(p.parts)>1)) AND (CASE
 WHEN v.withdrawn_by IS NOT NULL THEN 'reverted'
 WHEN EXISTS(SELECT FROM release_corrections m WHERE v.track_id IS NULL AND m.release_id=v.release_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'album_artist' END))
   OR EXISTS(SELECT FROM track_corrections m WHERE m.track_id=v.track_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'artist' END))
 THEN 'manual'
 WHEN s.directory_key IS NULL THEN 'local_changed'
 WHEN s.operation_id IS DISTINCT FROM v.operation_id THEN 'superseded'
 WHEN v.field='group' OR (v.display_field IS NOT NULL
   AND NOT CASE WHEN v.track_id IS NULL THEN
     EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id IS NULL
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid)
   ELSE
     EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id=v.track_id
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid)
   END)
 THEN 'basis_invalid'
 END) IS NULL GROUP BY v.release_id,v.operation_id UNION ALL
 SELECT a.release_id,'reviewed',r.operation_id,1 FROM catalog_attention_reviews a JOIN visible v ON v.id=a.release_id
 JOIN release_issue_reviews r USING(release_id,issue) WHERE a.reviewed),
 handled_categories AS (
 SELECT h.id,h.category,sum(h.n) n,max(o.created_at) at,
 CASE WHEN h.category='relaxed' THEN '{"kind":"program","user":null,"model":null}'::jsonb
 ELSE (array_agg(jsonb_build_object(
 'kind',CASE WHEN coalesce(o.origin->>'source','web')='web' THEN 'user'
             WHEN o.origin->>'source' IN ('chat','mcp') THEN 'steward'
             WHEN o.origin @> '{"source":"curation","provider_kind":"model"}' THEN 'model' ELSE 'program' END,
 'user',CASE WHEN coalesce(o.origin->>'source','web')='web' THEN
   (SELECT jsonb_build_object('id',u.id,'username',u.username) FROM users u WHERE u.id=o.actor_id) END,
 'model',CASE WHEN o.origin @> '{"source":"curation","provider_kind":"model"}' THEN o.origin->>'provider' END) ORDER BY o.created_at DESC,o.id))[1] END AS by
 FROM handled h JOIN operations o ON o.id=h.operation_id GROUP BY h.id,h.category),
 done_release AS (
 SELECT id,max(at) at,array_agg(category) categories,
 jsonb_agg(jsonb_build_object('category',category,'count',n,'at',at,'by',by) ORDER BY at DESC,category) detail
 FROM handled_categories GROUP BY id),
 claims AS (SELECT releases.id,COALESCE(
	(SELECT MAX(last_track.observed_at) FROM tracks last_track JOIN media last_medium ON last_medium.id = last_track.medium_id WHERE last_medium.release_id = releases.id),
	(SELECT last_evidence.observed_at FROM release_grouping_evidence last_evidence WHERE last_evidence.release_id = releases.id),
	releases.created_at) AS at FROM release_effective releases WHERE (CASE WHEN NOT EXISTS (
		SELECT 1
		FROM tracks visible_tracks
		JOIN media visible_media ON visible_media.id = visible_tracks.medium_id
		WHERE visible_media.release_id = releases.id
		  AND visible_tracks.source_status = 'present'
	)
	AND NOT EXISTS (SELECT 1 FROM release_merges WHERE source_release_id = releases.id)
	THEN (
		EXISTS (SELECT 1 FROM release_corrections claim_correction WHERE claim_correction.release_id = releases.id)
		OR EXISTS (SELECT 1 FROM releases claim_sibling WHERE claim_sibling.group_id = releases.group_id AND claim_sibling.id <> releases.id)
		OR EXISTS (SELECT 1 FROM release_groups claim_default WHERE claim_default.default_release_id = releases.id)
		OR EXISTS (SELECT 1 FROM release_issue_reviews claim_review WHERE claim_review.release_id = releases.id)
		OR EXISTS (SELECT 1 FROM track_corrections c WHERE c.track_id IN (SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=releases.id))
		OR EXISTS (SELECT 1 FROM (SELECT 'release' AS kind, ARRAY[releases.id] AS ids
    UNION ALL SELECT 'track', ARRAY(SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=releases.id)) claim_object CROSS JOIN LATERAL (
    SELECT l.* FROM external_links l WHERE l.object_type=claim_object.kind AND l.object_id=ANY(claim_object.ids)
    OFFSET 0
) l LEFT JOIN operations w ON w.id=l.operation_id WHERE (w.id IS NOT NULL AND (
    (w.origin->>'source') IS DISTINCT FROM 'curation' OR coalesce(w.origin->>'confirmed_by','')<>''
    OR coalesce(w.origin->>'review_decision','')='human')))
		OR EXISTS (SELECT 1 FROM (SELECT 'release' AS kind, releases.id UNION ALL SELECT 'track', t.id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=releases.id) claim_object JOIN curation_suppressions s
    ON s.target_type=claim_object.kind AND s.target_id=claim_object.id)
	) ELSE false END)),
 artist_queue AS (SELECT DISTINCT ON (view,key) * FROM (SELECT * FROM (SELECT 'open' AS view,'name' AS kind,'artist:name:'||first_artist||':'||second_artist AS key,at,pos,NULL::jsonb AS ignored FROM (
 WITH resolved AS (
 SELECT s.id,s.left_key_id,s.right_key_id,s.kind,s.release_id,s.alias_release_id,s.track_id,s.role,s.left_name,s.right_name,s.bracket_key_id,s.alias_part,
 COALESCE(lo.redirect_artist_id,lt.artist_id,lr.artist_id,lb.artist_id,lk.initial_artist_id) AS left_artist_id,
 COALESCE(ro.redirect_artist_id,rt.artist_id,rr.artist_id,rb.artist_id,rk.initial_artist_id) AS right_artist_id
 FROM (
 SELECT id,left_key_id,right_key_id,kind,release_id,NULL::uuid AS alias_release_id,track_id,role,left_name,right_name,
 NULL::uuid AS bracket_key_id,NULL::text AS alias_part FROM artist_candidate_signals
 UNION ALL
 SELECT id,left_key_id,right_key_id,'bracket_alias',release_id,alias_release_id,NULL::uuid,NULL::text,left_name,right_name,
 bracket_key_id,alias_part FROM artist_alias_signals
 ) s
 JOIN artist_name_keys lk ON lk.id=s.left_key_id JOIN artist_name_keys rk ON rk.id=s.right_key_id
 LEFT JOIN artist_name_bindings lb ON lb.key_id=lk.id LEFT JOIN artist_name_bindings rb ON rb.key_id=rk.id
 LEFT JOIN artist_assignment_overrides lt ON lt.track_id=s.track_id AND lt.key_id=lk.id
 LEFT JOIN artist_assignment_overrides rt ON rt.track_id=s.track_id AND rt.key_id=rk.id
 LEFT JOIN artist_assignment_overrides lr ON lr.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND lr.key_id=lk.id
 LEFT JOIN artist_assignment_overrides rr ON rr.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND rr.key_id=rk.id
 LEFT JOIN artist_overrides lo ON lo.artist_id=COALESCE(lt.artist_id,lr.artist_id,lb.artist_id,lk.initial_artist_id)
 LEFT JOIN artist_overrides ro ON ro.artist_id=COALESCE(rt.artist_id,rr.artist_id,rb.artist_id,rk.initial_artist_id)
 WHERE (s.track_id IS NULL OR EXISTS(SELECT 1 FROM tracks t WHERE t.id=s.track_id AND t.source_status='present'))
 AND NOT EXISTS (
 SELECT 1 FROM unnest(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AS required(release_id)
 WHERE NOT EXISTS (SELECT 1 FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=required.release_id AND t.source_status='present'))
 AND lt.id IS NULL AND rt.id IS NULL AND lr.id IS NULL AND rr.id IS NULL
 AND (s.track_id IS NOT NULL OR NOT EXISTS (
 SELECT 1 FROM artist_assignment_overrides scoped JOIN tracks st ON st.id=scoped.track_id
 JOIN media sm ON sm.id=st.medium_id WHERE sm.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND st.source_status='present'
 AND scoped.key_id IN (s.left_key_id,s.right_key_id)))
), visible AS MATERIALIZED (
 SELECT r.*,LEAST(left_artist_id,right_artist_id) AS first_artist,GREATEST(left_artist_id,right_artist_id) AS second_artist
 FROM resolved r WHERE left_artist_id<>right_artist_id AND NOT EXISTS (
 SELECT 1 FROM artist_candidate_ignores i WHERE i.left_key_id=r.left_key_id AND i.right_key_id=r.right_key_id) AND NOT EXISTS (
 SELECT 1 FROM artist_effective_credits a
 JOIN artist_effective_credits b ON b.track_id=a.track_id AND b.role=a.role
 JOIN tracks t ON t.id=a.track_id AND t.source_status='present'
 WHERE a.artist_id=r.left_artist_id AND b.artist_id=r.right_artist_id)
), pairs AS (
 SELECT first_artist,second_artist,left_key_id,right_key_id,count(*) AS evidence_count FROM visible
 GROUP BY first_artist,second_artist,left_key_id,right_key_id
), ranked AS (
 SELECT *, (row_number() OVER (PARTITION BY first_artist,second_artist ORDER BY left_key_id,right_key_id)-1)/100 AS chunk FROM pairs
), grouped AS (
 SELECT first_artist,second_artist,chunk,sum(evidence_count)::bigint AS evidence_count,
 jsonb_agg(jsonb_build_object('left_key_id',left_key_id,'right_key_id',right_key_id) ORDER BY left_key_id,right_key_id) AS key_pairs
 FROM ranked GROUP BY first_artist,second_artist,chunk
), stamps AS (
 SELECT v.first_artist,v.second_artist,max(coalesce(ev.observed_at,r.created_at)) AS at FROM visible v
 JOIN releases r ON r.id=v.release_id LEFT JOIN release_grouping_evidence ev ON ev.release_id=r.id GROUP BY v.first_artist,v.second_artist)
 SELECT g.*,at,row_number() OVER(ORDER BY g.evidence_count DESC,g.first_artist,g.second_artist,g.chunk) pos FROM grouped g JOIN stamps USING(first_artist,second_artist)) names
 UNION ALL SELECT 'done','name','artist:name:'||first_artist||':'||second_artist,ignored_at,pos,ignored FROM (
 WITH resolved AS (
 SELECT s.id,s.left_key_id,s.right_key_id,s.kind,s.release_id,s.alias_release_id,s.track_id,s.role,s.left_name,s.right_name,s.bracket_key_id,s.alias_part,
 COALESCE(lo.redirect_artist_id,lt.artist_id,lr.artist_id,lb.artist_id,lk.initial_artist_id) AS left_artist_id,
 COALESCE(ro.redirect_artist_id,rt.artist_id,rr.artist_id,rb.artist_id,rk.initial_artist_id) AS right_artist_id
 FROM (
 SELECT id,left_key_id,right_key_id,kind,release_id,NULL::uuid AS alias_release_id,track_id,role,left_name,right_name,
 NULL::uuid AS bracket_key_id,NULL::text AS alias_part FROM artist_candidate_signals
 UNION ALL
 SELECT id,left_key_id,right_key_id,'bracket_alias',release_id,alias_release_id,NULL::uuid,NULL::text,left_name,right_name,
 bracket_key_id,alias_part FROM artist_alias_signals
 ) s
 JOIN artist_name_keys lk ON lk.id=s.left_key_id JOIN artist_name_keys rk ON rk.id=s.right_key_id
 LEFT JOIN artist_name_bindings lb ON lb.key_id=lk.id LEFT JOIN artist_name_bindings rb ON rb.key_id=rk.id
 LEFT JOIN artist_assignment_overrides lt ON lt.track_id=s.track_id AND lt.key_id=lk.id
 LEFT JOIN artist_assignment_overrides rt ON rt.track_id=s.track_id AND rt.key_id=rk.id
 LEFT JOIN artist_assignment_overrides lr ON lr.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND lr.key_id=lk.id
 LEFT JOIN artist_assignment_overrides rr ON rr.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND rr.key_id=rk.id
 LEFT JOIN artist_overrides lo ON lo.artist_id=COALESCE(lt.artist_id,lr.artist_id,lb.artist_id,lk.initial_artist_id)
 LEFT JOIN artist_overrides ro ON ro.artist_id=COALESCE(rt.artist_id,rr.artist_id,rb.artist_id,rk.initial_artist_id)
 WHERE (s.track_id IS NULL OR EXISTS(SELECT 1 FROM tracks t WHERE t.id=s.track_id AND t.source_status='present'))
 AND NOT EXISTS (
 SELECT 1 FROM unnest(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AS required(release_id)
 WHERE NOT EXISTS (SELECT 1 FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=required.release_id AND t.source_status='present'))
 AND lt.id IS NULL AND rt.id IS NULL AND lr.id IS NULL AND rr.id IS NULL
 AND (s.track_id IS NOT NULL OR NOT EXISTS (
 SELECT 1 FROM artist_assignment_overrides scoped JOIN tracks st ON st.id=scoped.track_id
 JOIN media sm ON sm.id=st.medium_id WHERE sm.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND st.source_status='present'
 AND scoped.key_id IN (s.left_key_id,s.right_key_id)))
), visible AS MATERIALIZED (
 SELECT r.*,LEAST(left_artist_id,right_artist_id) AS first_artist,GREATEST(left_artist_id,right_artist_id) AS second_artist,
 (SELECT o.created_at FROM artist_candidate_ignores i JOIN operations o ON o.id=i.operation_id
 WHERE i.left_key_id=r.left_key_id AND i.right_key_id=r.right_key_id) AS ignored_at
 FROM resolved r WHERE left_artist_id<>right_artist_id AND EXISTS (
 SELECT 1 FROM artist_candidate_ignores i WHERE i.left_key_id=r.left_key_id AND i.right_key_id=r.right_key_id) AND NOT EXISTS (
 SELECT 1 FROM artist_effective_credits a
 JOIN artist_effective_credits b ON b.track_id=a.track_id AND b.role=a.role
 JOIN tracks t ON t.id=a.track_id AND t.source_status='present'
 WHERE a.artist_id=r.left_artist_id AND b.artist_id=r.right_artist_id)
), pairs AS (
 SELECT first_artist,second_artist,left_key_id,right_key_id,count(*) AS evidence_count,max(ignored_at) AS ignored_at FROM visible
 GROUP BY first_artist,second_artist,left_key_id,right_key_id
), ranked AS (
 SELECT *, (row_number() OVER (PARTITION BY first_artist,second_artist ORDER BY left_key_id,right_key_id)-1)/100 AS chunk FROM pairs
), grouped AS (
 SELECT first_artist,second_artist,chunk,sum(evidence_count)::bigint AS evidence_count,max(ignored_at) AS ignored_at,
 jsonb_agg(jsonb_build_object('left_key_id',left_key_id,'right_key_id',right_key_id) ORDER BY left_key_id,right_key_id) AS key_pairs
 FROM ranked GROUP BY first_artist,second_artist,chunk
) SELECT g.*,row_number() OVER(ORDER BY g.ignored_at DESC,g.evidence_count DESC,g.first_artist,g.second_artist,g.chunk) pos,(SELECT jsonb_build_object('at',o.created_at,'operation_id',o.id,'by',jsonb_build_object(
 'kind',CASE WHEN coalesce(o.origin->>'source','web')='web' THEN 'user'
             WHEN o.origin->>'source' IN ('chat','mcp') THEN 'steward'
             WHEN o.origin @> '{"source":"curation","provider_kind":"model"}' THEN 'model' ELSE 'program' END,
 'user',CASE WHEN coalesce(o.origin->>'source','web')='web' THEN
   (SELECT jsonb_build_object('id',u.id,'username',u.username) FROM users u WHERE u.id=o.actor_id) END,
 'model',CASE WHEN o.origin @> '{"source":"curation","provider_kind":"model"}' THEN o.origin->>'provider' END))
 FROM jsonb_to_recordset(g.key_pairs) k(left_key_id uuid,right_key_id uuid)
 JOIN artist_candidate_ignores i USING(left_key_id,right_key_id) JOIN operations o ON o.id=i.operation_id
 ORDER BY o.created_at DESC,o.id LIMIT 1) ignored FROM grouped g) names
 UNION ALL SELECT 'open','same_external','artist:same_external:'||external_id,at,pos,NULL FROM (
 WITH visible_artists AS NOT MATERIALIZED (
 SELECT a.id FROM artists a JOIN artist_profiles p ON p.artist_id=a.id
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE o.redirect_artist_id IS NULL
 AND EXISTS (SELECT FROM artist_effective_credits c WHERE c.artist_id=a.id AND (
 EXISTS (SELECT FROM tracks t WHERE t.id=c.track_id AND t.source_status='present') OR
 EXISTS (SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=c.release_id AND t.source_status='present')))), links AS (
 SELECT DISTINCT l.external_id,a.id FROM external_links l
 LEFT JOIN artist_overrides o ON o.artist_id=l.object_id JOIN visible_artists a ON a.id=coalesce(o.redirect_artist_id,l.object_id)
 WHERE l.source='musicbrainz' AND l.object_type='artist'
), separated(first_id,second_id) AS (
 SELECT least(coalesce(lo.redirect_artist_id,s.target_id),coalesce(ro.redirect_artist_id,b.id)),
 greatest(coalesce(lo.redirect_artist_id,s.target_id),coalesce(ro.redirect_artist_id,b.id))
 FROM curation_suppressions s JOIN artists b ON b.id::text=s.value->>'artist_id'
 LEFT JOIN artist_overrides lo ON lo.artist_id=s.target_id LEFT JOIN artist_overrides ro ON ro.artist_id=b.id
 WHERE s.target_type='artist' AND s.subject='artist_merge'
 UNION ALL
 SELECT least(coalesce(lo.redirect_artist_id,lb.artist_id,lk.initial_artist_id),coalesce(ro.redirect_artist_id,rb.artist_id,rk.initial_artist_id)),
 greatest(coalesce(lo.redirect_artist_id,lb.artist_id,lk.initial_artist_id),coalesce(ro.redirect_artist_id,rb.artist_id,rk.initial_artist_id))
 FROM artist_candidate_ignores i JOIN artist_name_keys lk ON lk.id=i.left_key_id JOIN artist_name_keys rk ON rk.id=i.right_key_id
 LEFT JOIN artist_name_bindings lb ON lb.key_id=lk.id LEFT JOIN artist_name_bindings rb ON rb.key_id=rk.id
 LEFT JOIN artist_overrides lo ON lo.artist_id=coalesce(lb.artist_id,lk.initial_artist_id)
 LEFT JOIN artist_overrides ro ON ro.artist_id=coalesce(rb.artist_id,rk.initial_artist_id)
), pairs AS (
 SELECT a.external_id,a.id AS first_id,b.id AS second_id FROM links a JOIN links b ON b.external_id=a.external_id AND a.id<b.id
 WHERE NOT EXISTS(SELECT FROM separated s WHERE s.first_id=a.id AND s.second_id=b.id)
) SELECT p.external_id,(SELECT max(l.created_at) FROM external_links l WHERE l.source='musicbrainz'
 AND l.object_type='artist' AND l.external_id=p.external_id) at,row_number() OVER(ORDER BY external_id COLLATE "C",first_id,second_id) pos FROM pairs p) ext
 UNION ALL SELECT 'open','identity','artist:identity:'||CASE WHEN kind='resolve_artist_identity' THEN 'exception:' ELSE 'pending:' END||id,occurred_at,pos,NULL FROM (
 WITH visible_artists AS NOT MATERIALIZED (
 SELECT a.id FROM artists a JOIN artist_profiles p ON p.artist_id=a.id
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE o.redirect_artist_id IS NULL
 AND EXISTS (SELECT FROM artist_effective_credits c WHERE c.artist_id=a.id AND (
 EXISTS (SELECT FROM tracks t WHERE t.id=c.track_id AND t.source_status='present') OR
 EXISTS (SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=c.release_id AND t.source_status='present')))), identity_rows AS (
 SELECT x.id,x.created_at AS occurred_at,'resolve_artist_identity' AS kind,p.artist_id AS first_artist,NULL::uuid AS second_artist,
 NULL::uuid AS release_id,x.input || jsonb_build_object('evidence',x.evidence,'changes',x.preview->'changes','reason_code',x.reason_code,'reasons',x.reasons) AS input
 FROM curation_model_exceptions x JOIN curation_pending_items p ON p.id=x.pending_item_id
 JOIN visible_artists a ON a.id=p.artist_id
 WHERE x.tool='resolve_artist_identity' AND x.status='open'
 UNION ALL
 SELECT p.id,p.updated_at,p.kind,a.id,b.id,p.target_id,
 p.evidence || jsonb_build_object('state',CASE WHEN p.status='shelved' THEN 'shelved' ELSE p.resolution END,'shelved_reason',p.shelved_reason,'shelved_reason_en',p.shelved_reason_en)
 FROM curation_pending_items p JOIN curation_eligible_releases r ON r.id=p.target_id
 CROSS JOIN LATERAL (SELECT coalesce(p.evidence->>'artist_a',p.evidence#>>'{local,artist_id}')::uuid AS first_id,
 (p.evidence->>'artist_b')::uuid AS second_id) ids
 LEFT JOIN visible_artists a ON a.id=ids.first_id LEFT JOIN visible_artists b ON b.id=ids.second_id
 WHERE p.kind IN ('verify_artist_credit','verify_artist_merge') AND (p.status='shelved' OR (p.status='resolved' AND p.resolution='undetermined'))
 AND (ids.first_id IS NULL OR a.id IS NOT NULL) AND (ids.second_id IS NULL OR b.id IS NOT NULL)
 AND (p.evidence @> '{"rejudge":true}' OR NOT EXISTS(SELECT FROM curation_artist_negative_pairs n WHERE n.name_low=p.evidence->>'pair_low' AND n.name_high=p.evidence->>'pair_high'))
), candidates AS (
 SELECT * FROM identity_rows WHERE kind='resolve_artist_identity' OR input->>'state'='shelved') SELECT c.*,row_number() OVER(ORDER BY occurred_at DESC,id DESC,kind) pos FROM candidates c) identity_rows) published WHERE COALESCE((SELECT status='ready' AND manifest_sealed
 AND target_generation=published_generation AND textnorm_version=2 AND published_textnorm_version=2
 AND search_projection_version=9 AND published_search_projection_version=9
 FROM catalog_projection_state WHERE capability='artists'),FALSE)) a ORDER BY view,key,at DESC,pos),
 queue(view,key,kind,at,categories,open,done,artist_kind,pos) AS MATERIALIZED (
 SELECT 'open','release:'||r.id,'release',coalesce(r.at,base.created_at),r.categories,r.detail,NULL::jsonb,NULL::text,NULL::bigint FROM open_release r JOIN releases base USING(id)
 UNION ALL SELECT 'done','release:'||id,'release',at,categories,NULL,detail,NULL,NULL FROM done_release
 UNION ALL SELECT 'open','report:'||id,'report',created_at,ARRAY['report'],to_jsonb(r)-'signature',NULL,NULL,NULL
 FROM steward_reports r WHERE origin='background' AND state='ready'
 UNION ALL SELECT 'open','claim:'||id,'claim',at,ARRAY['claim'],NULL,NULL,NULL,NULL FROM claims
 UNION ALL SELECT view,key,'artist',at,ARRAY[CASE WHEN view='open' THEN 'artist' ELSE 'ignored' END],NULL,
 CASE WHEN view='done' THEN jsonb_build_array(jsonb_build_object('category','ignored','count',1,'at',at,'by',ignored->'by')) END,kind,pos FROM artist_queue),
 totals AS (SELECT view,category,count(*) n FROM queue CROSS JOIN LATERAL unnest(array_append(categories,'all')) c(category) GROUP BY view,category),
 page AS (SELECT * FROM queue WHERE view=$2 AND ($3='' OR $3=ANY(categories)) ORDER BY at DESC,key COLLATE "C" LIMIT $4 OFFSET $5)
 SELECT coalesce((SELECT jsonb_agg(to_jsonb(p)-'categories'-'view' ORDER BY at DESC,key COLLATE "C") FROM page p),'[]'),
 coalesce((SELECT jsonb_object_agg(view,counts) FROM (SELECT view,jsonb_object_agg(category,n) counts FROM totals GROUP BY view) t),'{}')

-- plan S4
WITH audio AS NOT MATERIALIZED (
 SELECT m.release_id,t.source_root_id AS root_id,regexp_replace(COALESCE(t.cue_parent_relative_path,t.relative_path),'(^|/)[^/]*$','') AS dir
 FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'
 ), wanted AS (
 SELECT DISTINCT root_id,CASE WHEN strpos(dir,'/')>0 THEN regexp_replace(dir,'/[^/]+$','') END AS parent,dir
 FROM audio WHERE release_id=ANY($1::uuid[])
 ), peers AS (
 SELECT a.release_id FROM audio a JOIN wanted w ON a.root_id=w.root_id AND md5(a.dir)=md5(w.dir) AND a.dir=w.dir WHERE a.dir<>''
 UNION SELECT a.release_id FROM audio a JOIN (SELECT DISTINCT root_id,parent FROM wanted WHERE parent IS NOT NULL) w
 ON a.root_id=w.root_id AND strpos(a.dir,'/')>0 AND md5(regexp_replace(a.dir,'/[^/]+$',''))=md5(w.parent) AND regexp_replace(a.dir,'/[^/]+$','')=w.parent)
 SELECT e.id::text FROM (SELECT release_id FROM peers UNION SELECT unnest($1::uuid[])) p
 JOIN curation_eligible_releases e ON e.id=p.release_id ORDER BY e.id

-- plan S5-credits
SELECT DISTINCT ON (target) target::text,names FROM (
 SELECT c.release_id target,c.role,jsonb_agg(n.spelling ORDER BY c.position,c.id) names
 FROM artist_credits c JOIN artist_names n ON n.id=c.name_id
 WHERE c.layer='scan' AND c.release_id=ANY($1::uuid[]) AND c.role IN ('album_artist','release_artist')
 GROUP BY c.release_id,c.role
 UNION ALL
 SELECT c.track_id,c.role,jsonb_agg(n.spelling ORDER BY c.position,c.id)
 FROM media m JOIN tracks t ON t.medium_id=m.id JOIN artist_credits c ON c.track_id=t.id
 JOIN artist_names n ON n.id=c.name_id
 WHERE c.layer='scan' AND c.role='track_artist' AND m.release_id=ANY($1::uuid[])
 GROUP BY c.track_id,c.role) credits ORDER BY target,role

-- plan S5-grouping
WITH grouped AS (
 SELECT op.target_id AS release_id FROM operations op
 WHERE op.target_type='release' AND op.target_id=ANY($1::uuid[]) AND op.operation_type='local_model_grouping' AND (op.origin->>'source') IS DISTINCT FROM 'curation'
 AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=op.id)
 UNION
 SELECT m.release_id FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN local_model_groupings g ON g.root_id=t.source_root_id AND jsonb_path_query_array(g.assignments,'$[*].path') ? t.relative_path
 JOIN operations op ON op.id=g.operation_id WHERE m.release_id=ANY($1::uuid[]) AND t.source_status='present' AND op.operation_type='local_model_grouping' AND (op.origin->>'source') IS DISTINCT FROM 'curation'
 AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=op.id)
 ) SELECT id::text, EXISTS(SELECT FROM release_merges WHERE source_release_id=r.id OR target_release_id=r.id) OR EXISTS(SELECT FROM operations o WHERE o.target_id=r.id AND o.operation_type IN ('release_merge','release_group_change') AND ((o.origin->>'source') IS DISTINCT FROM 'curation' OR o.origin->>'review_decision'='human') AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)),
 EXISTS(SELECT FROM grouped g WHERE g.release_id=r.id),
 (SELECT jsonb_object_agg(field_key,candidates) FROM release_field_decisions WHERE release_id=r.id AND reason='tied_candidates')
 FROM releases r WHERE id=ANY($1::uuid[]) ORDER BY id

-- plan S6
SELECT f.release_id,coalesce(f.track_id::text,''),
 jsonb_object_agg(CASE f.field WHEN 'album_types' THEN 'album_type' ELSE f.field END,f.operation_id)
 FROM catalog_field_layers f
 JOIN LATERAL (
   SELECT v.layer,v.evidence,v.scan_basis FROM catalog_layer_values v WHERE v.release_id=f.release_id
   AND v.track_id IS NOT DISTINCT FROM f.track_id AND v.field=f.field AND v.source=f.source
   AND v.operation_id=f.operation_id AND v.layer=f.layer AND v.valid_context @> '{"stored":true}'
   OFFSET 0
 ) owned ON true
 LEFT JOIN LATERAL (
   SELECT v.scan_basis FROM catalog_layer_values v WHERE v.release_id=f.release_id
   AND v.track_id IS NOT DISTINCT FROM f.track_id AND v.field=f.field AND v.layer='scan'
   OFFSET 0
 ) scan ON true
 WHERE f.release_id=ANY($1::uuid[]) AND NOT f.valid AND f.layer IN ('model','external')
 AND NOT (owned.layer='external' AND coalesce(owned.evidence ? 'snapshot_id',false))
 AND owned.scan_basis<>coalesce(scan.scan_basis,'null'::jsonb) AND (f.track_id IS NULL OR EXISTS
 (SELECT FROM tracks t WHERE t.id=f.track_id AND t.source_status='present'))
 GROUP BY f.release_id,f.track_id,f.operation_id ORDER BY f.release_id,f.track_id,f.operation_id

-- plan S7-all
WITH visible AS (SELECT releases.id FROM releases WHERE EXISTS (
		SELECT 1
		FROM tracks visible_tracks
		JOIN media visible_media ON visible_media.id = visible_tracks.medium_id
		WHERE visible_media.release_id = releases.id
		  AND visible_tracks.source_status = 'present'
	)), correction_status AS (
   SELECT v.id,v.release_id,CASE
 WHEN v.withdrawn_by IS NOT NULL THEN 'reverted'
 WHEN EXISTS(SELECT FROM release_corrections m WHERE v.track_id IS NULL AND m.release_id=v.release_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'album_artist' END))
   OR EXISTS(SELECT FROM track_corrections m WHERE m.track_id=v.track_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'artist' END))
 THEN 'manual'
 WHEN s.directory_key IS NULL THEN 'local_changed'
 WHEN s.operation_id IS DISTINCT FROM v.operation_id THEN 'superseded'
 WHEN v.field='group' OR (v.display_field IS NOT NULL
   AND NOT CASE WHEN v.track_id IS NULL THEN
     EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id IS NULL
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid)
   ELSE
     EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id=v.track_id
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid)
   END)
 THEN 'basis_invalid'
 END AS inactive_reason
   FROM curation_correction_values v JOIN visible e ON e.id=v.release_id LEFT JOIN curation_correction_scopes s ON s.directory_key=v.directory_key
 AND s.source_digest=v.source_digest AND v.release_id=ANY(s.release_ids)
   WHERE NOT (v.before_value IS NOT DISTINCT FROM v.value AND v.album_types IS NULL
 AND NOT EXISTS (SELECT FROM local_credit_parts p WHERE p.operation_id=v.operation_id
   AND p.target_id=coalesce(v.track_id,v.release_id)
   AND p.role=CASE v.field WHEN 'artist' THEN 'track_artist' ELSE v.field END
   AND jsonb_array_length(p.parts)>1))
 ),
 corrected AS (
   SELECT release_id,bool_or(inactive_reason IS NULL) AS active FROM correction_status GROUP BY release_id
 ),
 filtered AS (SELECT release_id FROM corrected WHERE active=$3::boolean),
 paged AS(SELECT r.id AS release_id,r.title,r.group_id,coalesce(nullif(r.album_artist,''),r.artist,'') artist FROM filtered JOIN release_effective r ON r.id=release_id ORDER BY r.id LIMIT $2 OFFSET ($1::bigint-1)*$2),
 paged_fields AS (
   SELECT c.release_id,jsonb_agg(jsonb_build_object('track_id',v.track_id,'track_title',t.title,'field',v.field,'before',v.before_value,'after',v.value,
     'sources',v.sources,'review_basis',v.review_basis,'model',o.origin->>'provider','directory_key',v.directory_key,'operation_id',v.operation_id,
     'active',c.inactive_reason IS NULL,'inactive_reason',c.inactive_reason) ORDER BY v.id DESC) AS fields
   FROM paged p JOIN correction_status c USING (release_id) JOIN curation_correction_values v ON v.id=c.id JOIN operations o ON o.id=v.operation_id LEFT JOIN track_effective t ON t.id=v.track_id
   WHERE NOT $3::boolean OR c.inactive_reason IS NULL
   GROUP BY c.release_id
 )
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(p)||jsonb_build_object('fields',f.fields) ORDER BY p.release_id)
 FROM paged p JOIN paged_fields f USING (release_id)),'[]'),
 'pagination',jsonb_build_object('page',$1::bigint,'page_size',$2::int,'total',(SELECT count(*) FROM filtered)),
 'summary',(SELECT jsonb_build_object('active',count(*) FILTER (WHERE active),'inactive',count(*) FILTER (WHERE NOT active)) FROM corrected))

-- plan S7-single
WITH visible AS (SELECT releases.id FROM releases WHERE EXISTS (
		SELECT 1
		FROM tracks visible_tracks
		JOIN media visible_media ON visible_media.id = visible_tracks.medium_id
		WHERE visible_media.release_id = releases.id
		  AND visible_tracks.source_status = 'present'
	)), correction_status AS (
   SELECT v.id,v.release_id,CASE
 WHEN v.withdrawn_by IS NOT NULL THEN 'reverted'
 WHEN EXISTS(SELECT FROM release_corrections m WHERE v.track_id IS NULL AND m.release_id=v.release_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'album_artist' END))
   OR EXISTS(SELECT FROM track_corrections m WHERE m.track_id=v.track_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'artist' END))
 THEN 'manual'
 WHEN s.directory_key IS NULL THEN 'local_changed'
 WHEN s.operation_id IS DISTINCT FROM v.operation_id THEN 'superseded'
 WHEN v.field='group' OR (v.display_field IS NOT NULL
   AND NOT CASE WHEN v.track_id IS NULL THEN
     EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id IS NULL
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid)
   ELSE
     EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id=v.track_id
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid)
   END)
 THEN 'basis_invalid'
 END AS inactive_reason
   FROM curation_correction_values v JOIN visible e ON e.id=v.release_id LEFT JOIN curation_correction_scopes s ON s.directory_key=v.directory_key
 AND s.source_digest=v.source_digest AND v.release_id=ANY(s.release_ids)
   WHERE v.release_id=$4::uuid AND NOT (v.before_value IS NOT DISTINCT FROM v.value AND v.album_types IS NULL
 AND NOT EXISTS (SELECT FROM local_credit_parts p WHERE p.operation_id=v.operation_id
   AND p.target_id=coalesce(v.track_id,v.release_id)
   AND p.role=CASE v.field WHEN 'artist' THEN 'track_artist' ELSE v.field END
   AND jsonb_array_length(p.parts)>1))
 ),
 corrected AS (
   SELECT release_id,bool_or(inactive_reason IS NULL) AS active FROM correction_status GROUP BY release_id
 ),
 filtered AS (SELECT release_id FROM corrected WHERE active=$3::boolean),
 paged AS(SELECT r.id AS release_id,r.title,r.group_id,coalesce(nullif(r.album_artist,''),r.artist,'') artist FROM filtered JOIN release_effective r ON r.id=release_id ORDER BY r.id LIMIT $2 OFFSET ($1::bigint-1)*$2),
 paged_fields AS (
   SELECT c.release_id,jsonb_agg(jsonb_build_object('track_id',v.track_id,'track_title',t.title,'field',v.field,'before',v.before_value,'after',v.value,
     'sources',v.sources,'review_basis',v.review_basis,'model',o.origin->>'provider','directory_key',v.directory_key,'operation_id',v.operation_id,
     'active',c.inactive_reason IS NULL,'inactive_reason',c.inactive_reason) ORDER BY v.id DESC) AS fields
   FROM paged p JOIN correction_status c USING (release_id) JOIN curation_correction_values v ON v.id=c.id JOIN operations o ON o.id=v.operation_id LEFT JOIN track_effective t ON t.id=v.track_id
   WHERE NOT $3::boolean OR c.inactive_reason IS NULL
   GROUP BY c.release_id
 )
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(p)||jsonb_build_object('fields',f.fields) ORDER BY p.release_id)
 FROM paged p JOIN paged_fields f USING (release_id)),'[]'),
 'pagination',jsonb_build_object('page',$1::bigint,'page_size',$2::int,'total',(SELECT count(*) FROM filtered)),
 'summary',(SELECT jsonb_build_object('active',count(*) FILTER (WHERE active),'inactive',count(*) FILTER (WHERE NOT active)) FROM corrected))

-- plan S9-delete
DELETE FROM curation_correction_scopes WHERE directory_key=ANY($1::text[])

-- plan S9-members
UPDATE curation_correction_scopes s SET release_ids=item.members
 FROM jsonb_to_recordset($1::jsonb) AS item(key text,members uuid[],digest text) WHERE s.directory_key=item.key AND s.release_ids<>item.members

-- plan S9-retry
UPDATE curation_correction_scopes SET
 status=CASE WHEN status='shelved' THEN 'waiting' ELSE status END,
 redo_requested_at=CASE WHEN status='done' THEN $1::timestamptz END,
 attempts=0,last_error=NULL,next_attempt_at=NULL WHERE status='shelved' OR (status='done' AND run_id IS NULL)

-- plan S9-upsert
INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,verify_version)
 SELECT key,members,digest,$2 FROM jsonb_to_recordset($1::jsonb) AS item(key text,members uuid[],digest text) ORDER BY key COLLATE "C"
 ON CONFLICT(directory_key) DO UPDATE SET release_ids=excluded.release_ids,source_digest=excluded.source_digest,
 verify_version=excluded.verify_version,status='waiting',attempts=0,run_id=NULL,claimed_at=NULL,next_attempt_at=NULL,last_error=NULL,result='[]',finished_at=NULL,model=NULL,operation_id=NULL,redo_requested_at=NULL
 WHERE curation_correction_scopes.source_digest<>excluded.source_digest

