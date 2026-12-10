-- plan K1
SELECT DISTINCT release_id::text FROM curation_scan_files
	WHERE ($1::jsonb->root_id::text) ? regexp_replace(path,'(^|/)[^/]*$','')

-- plan K2
WITH files AS MATERIALIZED (
 SELECT f.*,regexp_replace(f.path,'[^/]*$','') AS directory_prefix FROM curation_scan_files f
 WHERE f.release_id=ANY($3::uuid[]) OR EXISTS (SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=f.release_id
   AND t.source_root_id=ANY($1::uuid[]) AND t.source_status='present'
   AND t.observed_at>=(SELECT started_at FROM scan_runs WHERE id=$2::uuid))
) SELECT * FROM files

-- plan K3
SELECT t.id FROM tracks t WHERE source_status='present' AND source_root_id=ANY($1::uuid[])
	AND ($3::jsonb IS NULL OR ($3::jsonb->t.source_root_id::text)='null'::jsonb OR ($3::jsonb->t.source_root_id::text) ? (regexp_replace(CASE WHEN t.source_kind='cue_virtual' THEN t.cue_sheet_path ELSE t.relative_path END, '(^|/)[^/]*$', '')))
	AND observed_at<(SELECT started_at FROM scan_runs WHERE id=$2::uuid)

-- plan K5
SELECT t.id AS track_id, m.release_id, r.group_id
		FROM replaced_missing_sources replaced JOIN tracks t ON t.id=replaced.id JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id
		WHERE t.source_root_id=ANY($1::uuid[])
		AND ($2::jsonb IS NULL OR ($2::jsonb->t.source_root_id::text)='null'::jsonb OR ($2::jsonb->t.source_root_id::text) ? (regexp_replace(CASE WHEN t.source_kind='cue_virtual' THEN t.cue_sheet_path ELSE t.relative_path END, '(^|/)[^/]*$', '')))

-- plan K7
WITH refs AS (
			SELECT DISTINCT regexp_replace(cue_sheet_path,'(^|/)[^/]*$','') AS sheet,
			regexp_replace(coalesce(cue_parent_relative_path,relative_path),'(^|/)[^/]*$','') AS parent
			FROM tracks WHERE source_root_id=$1::uuid AND source_status='present' AND cue_sheet_path IS NOT NULL
		) SELECT sheet FROM refs WHERE parent=ANY($2::text[]) UNION SELECT parent FROM refs WHERE sheet=ANY($2::text[]) UNION SELECT unnest(array_replace(g.directories,'.','')) FROM local_model_groupings g
			WHERE g.root_id=$1 AND array_replace(g.directories,'.','') && $2::text[]
