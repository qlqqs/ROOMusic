package program

import "testing"

// 复用规模诊断曲库，额外构造实际命中各修正谓词的样本。
func (f scaleFixture) seedCatalogIndexData(t *testing.T) string {
	t.Helper()
	f.seedDistribution(t)
	f.exec(t, `UPDATE tracks t SET relative_path='artist-'||((n-1)/64)||'/album-'||((n-1)/4)||'/'||i||'.flac',
		scan_tags=coalesce(scan_tags,'{}') || jsonb_build_object('lyrics',(SELECT string_agg(md5(i||'/'||k),'' ORDER BY k) FROM generate_series(1,96) k))
		FROM generate_series(1,98500) i CROSS JOIN LATERAL (SELECT 1+(i-1)%6500 n) parent
		WHERE t.id=scale_id('t',i)`)
	f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id,created_at,origin)
		SELECT scale_id(kind,i),$1,operation_type,'release',scale_id('r',1+(i-1)%6500),gen_random_uuid(),'scale',1,2,'{}','{}','{}','scale',
			CASE WHEN kind='prune' THEN '2026-01-01'::timestamptz ELSE '2026-02-01'::timestamptz END,
			CASE WHEN kind='model' THEN '{"mode":"model_correction","provider":"synthetic"}'::jsonb ELSE '{}'::jsonb END
		FROM (VALUES ('model','model_correction',6500),('groupop','local_model_grouping',6500),
			('undo','model_correction_withdrawal',1000),('prune','release_correction',1000),
			('archive','release_correction',84999)) kinds(kind,operation_type,n)
		CROSS JOIN LATERAL generate_series(1,n) i`, f.adminID)
	f.exec(t, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id,attempts,finished_at)
		SELECT 'scope-'||n,ARRAY[scale_id('r',n)],'digest-'||n,
		(ARRAY['done','done','shelved','waiting'])[1+n%4],scale_id('model',n),1,
		CASE WHEN n%4 IN (0,1) THEN '2026-02-01'::timestamptz END FROM generate_series(1,6500) n`)
	f.exec(t, `INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,before_value,value,sources,
		display_field,withdrawn_by,operation_id,scan_basis)
		SELECT 'scope-'||n,'digest-'||n,scale_id('r',n),CASE WHEN shape%5<>0 THEN scale_id('t',j) END,
		CASE WHEN shape%5=0 THEN 'album' WHEN shape%5=1 THEN 'composer' WHEN shape%5=2 THEN 'artist' ELSE 'title' END,
		'scan-'||j,CASE WHEN i%7=0 THEN 'scan-'||j ELSE 'corrected-'||j END,
		'[{"tag":"TAG","occurrence_index":0}]',
		CASE WHEN i%11=0 THEN NULL WHEN shape%5=1 THEN 'role_credits' WHEN shape%5=2 THEN 'artist' ELSE 'title' END,
		CASE WHEN i%13=0 THEN scale_id('undo',1+i%1000) END,scale_id('model',n),'"扫描依据"'
		FROM generate_series(1,300000) i CROSS JOIN LATERAL (SELECT 1+(i-1)%98500 j) track
		CROSS JOIN LATERAL (SELECT 1+(j-1)%6500 n, i+(i-1)/6500 shape) album`)
	f.exec(t, `INSERT INTO local_credit_parts(operation_id,target_id,role,source_ref,raw,parts,joins)
		SELECT operation_id,track_id,CASE WHEN field='artist' THEN 'track_artist' ELSE field END,
			track_id::text||'/TAG/0',before_value,jsonb_build_array('合成署名','第二署名'),'[]'
		FROM curation_correction_values WHERE field IN ('artist','composer') ON CONFLICT DO NOTHING`)
	f.exec(t, `INSERT INTO artist_tag_evidence(track_id,role,tag_key,occurrence_index,raw_value,source_kind)
		SELECT scale_id('t',i),'track_artist','TAG',0,'scan-'||i,'tag' FROM generate_series(1,98500) i`)
	f.exec(t, `INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown,operation_id)
		SELECT DISTINCT ON (release_id,track_id,display_field) release_id,track_id,display_field,'model','synthetic',30,
			to_jsonb(value),id%5<>0,id%5<>0,operation_id
		FROM curation_correction_values WHERE display_field IS NOT NULL AND withdrawn_by IS NULL
		ORDER BY release_id,track_id,display_field,id`)
	f.exec(t, `INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown)
		SELECT m.release_id,t.id,v.field,'scan','',10,v.value,true,
			NOT EXISTS(SELECT FROM catalog_field_layers f WHERE f.track_id=t.id AND f.field=v.field AND f.shown)
		FROM tracks t JOIN media m ON m.id=t.medium_id
		CROSS JOIN LATERAL (VALUES ('lyrics',t.scan_tags->'lyrics'),('title',to_jsonb(t.title))) v(field,value)`)
	f.exec(t, `INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		SELECT scale_id('r',n),'edition','stale','set','"旧版本"',scale_id('model',n),'"旧扫描依据"',2
		FROM generate_series(1,6500) n;
		INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown,operation_id)
		SELECT release_id,field,'model',source,30,value,false,false,operation_id FROM release_unscoped_model_values`)
	f.exec(t, `INSERT INTO local_model_groupings(root_id,directory_key,operation_id,source_digest,directories,assignments,other_paths)
		SELECT $1,'group-'||i,scale_id('groupop',i),'synthetic',ARRAY['synthetic'],
			jsonb_build_array(jsonb_build_object('path',t.relative_path)),'{}'
		FROM generate_series(1,6500) i JOIN tracks t ON t.id=scale_id('t',i)`, f.rootID)
	f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
		SELECT scale_id('link',i),'musicbrainz','track',scale_id('t',i),scale_id('external',i)::text,'fixture','high',
			scale_id('model',1+(i-1)%6500) FROM generate_series(1,50000) i`)
	f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		SELECT scale_id('artistlink',i),'musicbrainz','artist',scale_id('a',i),scale_id('externala',i)::text,'fixture','high'
		FROM generate_series(1,10000) i`)
	f.exec(t, `INSERT INTO play_skips(user_id,track_id,played_seconds)
		SELECT $1,scale_id('t',i),10 FROM generate_series(1,98500) i`, f.adminID)
	f.exec(t, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,started_at)
		SELECT $1,scale_id('t',i),gen_random_uuid(),60,now() FROM generate_series(101,98500) i`, f.adminID)

	f.exec(t, `INSERT INTO curation_match_names(release_id,target_type,target_id,field,mb_value,external_id,basis_link_id,basis_operation_id)
		SELECT scale_id('r',1+(i-1)%6500),'track',l.object_id,'artist','合成署名',l.external_id,l.id,l.operation_id
		FROM generate_series(1,50000) i JOIN external_links l ON l.id=scale_id('link',i) WHERE i%11<>0`)
	f.exec(t, `INSERT INTO release_match_credit_parts(release_id,track_id,role,position,local_text,name,artist_mbid,basis_link_id,operation_id)
		SELECT scale_id('r',1+(i-1)%6500),l.object_id,'track_artist',1,'扫描署名','匹配署名',scale_id('externala',i),l.id,l.operation_id
		FROM generate_series(1,50000) i JOIN external_links l ON l.id=scale_id('link',i)`)
	f.exec(t, `UPDATE artist_name_keys k SET normalized_key=bracketed.name,key_hash=sha256(convert_to(bracketed.name,'UTF8'))
		FROM (SELECT scale_id('k',i) id,'合成艺人'||(i-1)||'(第二署名'||i||')' name FROM generate_series(3,1000) i) bracketed
		WHERE k.id=bracketed.id;
		UPDATE artist_names n SET spelling=k.normalized_key,spelling_hash=k.key_hash FROM artist_name_keys k
		WHERE n.key_id=k.id AND k.normalized_key LIKE '%)'`)
	f.exec(t, `UPDATE operations SET origin='{"source":"curation","provider":"musicbrainz"}' WHERE id=scale_id('archive',2);
		INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
		VALUES(scale_id('rel-link',2),'musicbrainz','release',scale_id('r',2),scale_id('external-r',2)::text,'fixture','high',scale_id('archive',2));
		INSERT INTO curation_release_match_results(release_id,source,status,match_operation_id,accepted_differences)
		VALUES(scale_id('r',2),'musicbrainz','matched',scale_id('archive',2),ARRAY['title_mismatch'])`)

	var scopes, values, operations, lyrics, localParts, stale int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM curation_correction_scopes),
		(SELECT count(*) FROM curation_correction_values),
		(SELECT count(*) FROM operations),
		(SELECT count(*) FROM tracks WHERE octet_length(scan_tags->>'lyrics')=3072),
		(SELECT count(*) FROM local_credit_parts),
		(SELECT count(*) FROM catalog_field_layers WHERE layer='model' AND NOT valid)`).Scan(&scopes, &values, &operations, &lyrics, &localParts, &stale))
	if scopes != 6500 || values != 300000 || operations != 100000 || lyrics != 98500 || localParts == 0 || stale == 0 {
		t.Fatalf("规模夹具不符：范围 %d、修正值 %d、操作 %d、歌词 %d、分段 %d、失效层 %d", scopes, values, operations, lyrics, localParts, stale)
	}
	return "6,500 个范围、300,000 条修正值、100,000 条操作、98,500 首曲目（每首 scan_tags 歌词 3,072 字节）、24,000 位艺人和两级目录。"
}
