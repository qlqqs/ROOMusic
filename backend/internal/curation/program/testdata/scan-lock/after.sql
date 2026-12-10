-- plan K1
WITH dirs AS (
		SELECT * FROM unnest($1::uuid[],$2::text[]) d(root_id,directory)
	), media_in_scope AS (
		SELECT t.medium_id FROM dirs d JOIN scan_track_paths t ON t.root_id=d.root_id
			AND scan_same_directory(scan_path_directory(t.audio_path),d.directory)
		UNION
		SELECT t.medium_id FROM dirs d JOIN scan_track_paths t ON t.root_id=d.root_id
			AND t.sheet_path IS NOT NULL AND scan_same_directory(scan_path_directory(t.sheet_path),d.directory)
	)
	SELECT DISTINCT m.release_id::text FROM media_in_scope s JOIN media m ON m.id=s.medium_id

-- plan K2
WITH selected_releases(id) AS (
 SELECT unnest($3::uuid[])
 UNION
 SELECT release_id FROM media WHERE id=ANY(ARRAY(
   SELECT DISTINCT t.medium_id FROM tracks t WHERE t.source_root_id=ANY($1::uuid[]) AND t.source_status='present'
     AND t.observed_at>=(SELECT started_at FROM scan_runs WHERE id=$2::uuid)))
), files AS MATERIALIZED (
 SELECT f.*,regexp_replace(f.path,'[^/]*$','') AS directory_prefix FROM curation_scan_files f
 WHERE f.release_id=ANY(ARRAY(SELECT id FROM selected_releases))
) SELECT * FROM files

-- plan K3
WITH candidates AS NOT MATERIALIZED (
		SELECT t.id,t.source_root_id,scan_track_directory(t.source_kind,t.cue_sheet_path,t.relative_path) AS directory FROM tracks t
		WHERE t.source_status='present' AND t.observed_at<(SELECT started_at FROM scan_runs WHERE id=$4::uuid)
	), covered AS (
	SELECT c.* FROM candidates c WHERE c.source_root_id=ANY($1::uuid[])
	UNION ALL
	SELECT c.* FROM (SELECT DISTINCT root_id,directory FROM unnest($2::uuid[],$3::text[]) d(root_id,directory)) d
	JOIN candidates c ON c.source_root_id=d.root_id AND scan_same_directory(c.directory,d.directory))
	SELECT id FROM covered

-- plan K5
WITH candidates AS NOT MATERIALIZED (SELECT * FROM scan_replaced_tracks), covered AS (
	SELECT c.* FROM candidates c WHERE c.source_root_id=ANY($1::uuid[])
	UNION ALL
	SELECT c.* FROM (SELECT DISTINCT root_id,directory FROM unnest($2::uuid[],$3::text[]) d(root_id,directory)) d
	JOIN candidates c ON c.source_root_id=d.root_id AND scan_same_directory(c.directory,d.directory))
		SELECT c.id AS track_id,m.release_id,r.group_id FROM covered c
		JOIN media m ON m.id=c.medium_id JOIN releases r ON r.id=m.release_id

-- plan K7
WITH dirs AS (SELECT unnest($2::text[]) AS directory),
			refs AS NOT MATERIALIZED (
				SELECT scan_path_directory(sheet_path) AS sheet,
					scan_path_directory(audio_path) AS parent
				FROM scan_track_paths WHERE root_id=$1::uuid AND sheet_path IS NOT NULL
			)
			SELECT sheet FROM dirs JOIN refs ON scan_same_directory(parent,dirs.directory)
			UNION SELECT parent FROM dirs JOIN refs ON scan_same_directory(sheet,dirs.directory) UNION SELECT unnest(array_replace(g.directories,'.','')) FROM local_model_groupings g
			WHERE g.root_id=$1 AND array_replace(g.directories,'.','') && $2::text[]
