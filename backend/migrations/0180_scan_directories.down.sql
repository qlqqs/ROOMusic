CREATE OR REPLACE VIEW replaced_missing_sources AS
SELECT missing_track.id FROM tracks missing_track
WHERE missing_track.source_status='missing' AND EXISTS (SELECT FROM tracks present
		WHERE present.source_root_id=missing_track.source_root_id AND present.relative_path=missing_track.relative_path
		  AND present.source_status='present'
		  AND (present.source_kind='cue_virtual') IS NOT DISTINCT FROM (missing_track.source_kind='cue_virtual')
		  AND (missing_track.source_kind<>'cue_virtual' OR (present.cue_index_frames IS NOT DISTINCT FROM missing_track.cue_index_frames
            AND present.cue_sheet_path IS NOT DISTINCT FROM missing_track.cue_sheet_path
            AND present.cue_parent_relative_path IS NOT DISTINCT FROM missing_track.cue_parent_relative_path)));
DROP VIEW scan_replaced_tracks;
CREATE OR REPLACE VIEW curation_scan_files AS
SELECT DISTINCT m.release_id, t.source_root_id AS root_id, f.path, f.size
FROM tracks t JOIN media m ON m.id=t.medium_id
CROSS JOIN LATERAL (VALUES
    (COALESCE(t.cue_parent_relative_path,t.relative_path),t.source_size),
    (t.cue_sheet_path,NULL::bigint)
) AS f(path,size)
WHERE t.source_status='present' AND f.path IS NOT NULL;

DROP VIEW scan_track_paths;
DROP INDEX tracks_present_source_path_idx;
DROP INDEX tracks_missing_directory_idx;
DROP INDEX tracks_scan_directory_idx;
DROP INDEX tracks_sheet_directory_idx;
DROP INDEX tracks_audio_directory_idx;
CREATE INDEX tracks_audio_directory_idx ON tracks(source_root_id,md5(regexp_replace(coalesce(cue_parent_relative_path,relative_path),'(^|/)[^/]*$',''))) WHERE source_status='present' AND regexp_replace(coalesce(cue_parent_relative_path,relative_path),'(^|/)[^/]*$','')<>'';
DROP FUNCTION scan_same_directory(text,text);
DROP FUNCTION scan_track_directory(text,text,text);
DROP FUNCTION scan_path_directory(text);
