CREATE FUNCTION scan_path_directory(path text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
RETURN regexp_replace(path,'(^|/)[^/]*$','');

CREATE FUNCTION scan_track_directory(kind text,sheet text,path text) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN scan_path_directory(CASE WHEN kind='cue_virtual' THEN sheet ELSE path END);

-- 长目录只把摘要放进索引，查到候选后仍按完整目录比较。
CREATE FUNCTION scan_same_directory(actual text,wanted text) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN md5(actual)=md5(wanted) AND actual=wanted;

-- 原索引只收录非空目录，局部扫描也可能指向登记根本身。
DROP INDEX tracks_audio_directory_idx;
CREATE INDEX tracks_audio_directory_idx ON tracks(source_root_id,md5(scan_path_directory(coalesce(cue_parent_relative_path,relative_path))))
WHERE source_status='present';
CREATE INDEX tracks_sheet_directory_idx ON tracks(source_root_id,md5(scan_path_directory(cue_sheet_path)))
WHERE source_status='present' AND cue_sheet_path IS NOT NULL;
CREATE INDEX tracks_scan_directory_idx ON tracks(source_root_id,md5(scan_track_directory(source_kind,cue_sheet_path,relative_path)))
WHERE source_status='present';
CREATE INDEX tracks_present_source_path_idx ON tracks(source_root_id,md5(relative_path)) WHERE source_status='present';
CREATE INDEX tracks_missing_directory_idx ON tracks(source_root_id,md5(scan_track_directory(source_kind,cue_sheet_path,relative_path)))
WHERE source_status='missing';

-- 单轨的两个文件路径在此归一。范围查询可分别按音频和 sheet 的目录取曲目。
CREATE VIEW scan_track_paths AS
SELECT medium_id,source_root_id AS root_id,coalesce(cue_parent_relative_path,relative_path) AS audio_path,
       source_size,cue_sheet_path AS sheet_path
FROM tracks WHERE source_status='present';

CREATE OR REPLACE VIEW curation_scan_files AS
SELECT DISTINCT m.release_id,t.root_id,f.path,f.size FROM scan_track_paths t JOIN media m ON m.id=t.medium_id
CROSS JOIN LATERAL (VALUES (t.audio_path,t.source_size),(t.sheet_path,NULL::bigint)) f(path,size)
WHERE f.path IS NOT NULL;

CREATE VIEW scan_replaced_tracks AS
SELECT missing_track.id, missing_track.medium_id, missing_track.source_root_id,
       scan_track_directory(missing_track.source_kind,missing_track.cue_sheet_path,missing_track.relative_path) AS directory
FROM tracks missing_track
WHERE missing_track.source_status='missing' AND EXISTS (SELECT FROM tracks present
		WHERE present.source_root_id=missing_track.source_root_id AND md5(present.relative_path)=md5(missing_track.relative_path)
		  AND present.relative_path=missing_track.relative_path
		  AND present.source_status='present'
		  AND (present.source_kind='cue_virtual') IS NOT DISTINCT FROM (missing_track.source_kind='cue_virtual')
		  AND (missing_track.source_kind<>'cue_virtual' OR (present.cue_index_frames IS NOT DISTINCT FROM missing_track.cue_index_frames
            AND present.cue_sheet_path IS NOT DISTINCT FROM missing_track.cue_sheet_path
            AND present.cue_parent_relative_path IS NOT DISTINCT FROM missing_track.cue_parent_relative_path)));

CREATE OR REPLACE VIEW replaced_missing_sources AS SELECT id FROM scan_replaced_tracks;
