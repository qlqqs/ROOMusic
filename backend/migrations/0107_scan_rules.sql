ALTER TABLE scan_schedule ADD COLUMN parser_version integer, ADD COLUMN grouping_version integer;
ALTER TABLE scan_reports ADD COLUMN waiting_for_write bigint NOT NULL DEFAULT 0;
ALTER TABLE scan_runs DROP CONSTRAINT scan_runs_trigger_kind_check,
    ADD CONSTRAINT scan_runs_trigger_kind_check CHECK (trigger_kind IN ('manual','scheduled','upgrade')),
    ADD COLUMN upgrade_pending boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX scan_runs_upgrade_pending ON scan_runs(upgrade_pending) WHERE upgrade_pending;

-- 身份已腾空的旧来源仍可由根、路径和虚拟轨位置找到对应的在库曲目。
CREATE VIEW replaced_missing_sources AS
SELECT missing_track.id FROM tracks missing_track
WHERE missing_track.source_status='missing' AND EXISTS (SELECT FROM tracks present
		WHERE present.source_root_id=missing_track.source_root_id AND present.relative_path=missing_track.relative_path
		  AND present.source_status='present'
		  AND (present.source_kind='cue_virtual') IS NOT DISTINCT FROM (missing_track.source_kind='cue_virtual')
		  AND (missing_track.source_kind<>'cue_virtual' OR (present.cue_index_frames IS NOT DISTINCT FROM missing_track.cue_index_frames
            AND present.cue_sheet_path IS NOT DISTINCT FROM missing_track.cue_sheet_path
            AND present.cue_parent_relative_path IS NOT DISTINCT FROM missing_track.cue_parent_relative_path)));
